// Package webhooks queues CRM events for outbound webhook subscriptions and
// delivers them. Emit writes one models.WebhookDelivery per matching active
// subscription; DeliverDue (run by notifier.StartWebhookDelivery) POSTs the
// due ones, signed, with retries.
//
// Receivers verify a delivery with the X-Webhook-Signature header:
// "sha256=" + hex(HMAC-SHA256(secret, X-Webhook-Timestamp + "." + body)).
package webhooks

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
)

// Envelope is the JSON body of every delivery.
type Envelope struct {
	ID         string      `json:"id"`
	Event      string      `json:"event"`
	OccurredAt time.Time   `json:"occurred_at"`
	Data       interface{} `json:"data"`
}

// Emit queues event for every active subscription that lists it (or "*").
// It never fails the caller: a CRM write that already succeeded must not
// turn into an error because a webhook couldn't be queued, so problems are
// logged instead. Call it after the write has committed.
func Emit(db *gorm.DB, event string, data interface{}) {
	if err := emit(db, event, data, 0); err != nil {
		log.Printf("webhooks: queue %s: %v", event, err)
	}
}

// EmitTo queues event for one subscription only, whatever its event list —
// the Admin "send test" button.
func EmitTo(db *gorm.DB, subscriptionID uint, event string, data interface{}) error {
	return emit(db, event, data, subscriptionID)
}

func emit(db *gorm.DB, event string, data interface{}, onlyID uint) error {
	query := db.Model(&models.WebhookSubscription{}).Where("is_active = ?", true)
	if onlyID != 0 {
		query = query.Where("id = ?", onlyID)
	} else {
		query = query.Where("? = ANY(events) OR '*' = ANY(events)", event)
	}
	var ids []uint
	if err := query.Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	now := time.Now()
	env := Envelope{ID: uuid.NewString(), Event: event, OccurredAt: now.UTC(), Data: data}
	body, err := json.Marshal(env)
	if err != nil {
		return err
	}
	rows := make([]models.WebhookDelivery, len(ids))
	for i, id := range ids {
		rows[i] = models.WebhookDelivery{
			SubscriptionID: id, EventID: env.ID, Event: event, Payload: body,
			Status: models.WebhookDeliveryPending, NextAttemptAt: now,
		}
	}
	return db.Create(&rows).Error
}

// GenerateSecret returns a new random signing secret ("whsec_" + 64 hex).
func GenerateSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "whsec_" + hex.EncodeToString(b), nil
}

// Sign is the X-Webhook-Signature value for body sent at timestamp.
func Sign(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// retryDelays is the wait before attempt n+1 after n failures. After the
// last one fails the delivery is marked failed (an Admin can redeliver).
var retryDelays = []time.Duration{
	time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour,
	3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

// MaxAttempts is how many times a delivery is tried before it's failed.
var MaxAttempts = len(retryDelays) + 1

// claimLease is how long a claimed delivery is hidden from other workers
// (other replicas, the next tick) while it's being sent.
const claimLease = 2 * time.Minute

// Options configures delivery.
type Options struct {
	// AllowPrivate lets deliveries reach loopback/private/link-local
	// addresses. Off outside development, so a subscription URL can't be
	// pointed at internal services (SSRF).
	AllowPrivate bool
	Timeout      time.Duration
}

// DeliverDue sends up to batch due deliveries and returns how many it tried.
func DeliverDue(db *gorm.DB, opts Options, batch int) (int, error) {
	now := time.Now()
	var claimed []models.WebhookDelivery
	// Claim by pushing next_attempt_at past the lease, so a second replica
	// (or a slow previous tick) skips these rows.
	err := db.Raw(`
		UPDATE webhook_deliveries SET next_attempt_at = ?, updated_at = ?
		WHERE id IN (
			SELECT id FROM webhook_deliveries
			WHERE status = ? AND next_attempt_at <= ?
			ORDER BY next_attempt_at, id
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		RETURNING *`,
		now.Add(claimLease), now, models.WebhookDeliveryPending, now, batch,
	).Scan(&claimed).Error
	if err != nil {
		return 0, err
	}
	if len(claimed) == 0 {
		return 0, nil
	}
	client := newClient(opts)
	subs := map[uint]*models.WebhookSubscription{}
	for i := range claimed {
		d := &claimed[i]
		sub, ok := subs[d.SubscriptionID]
		if !ok {
			var s models.WebhookSubscription
			if err := db.First(&s, d.SubscriptionID).Error; err != nil {
				sub = nil
			} else {
				sub = &s
			}
			subs[d.SubscriptionID] = sub
		}
		attempt(db, client, sub, d)
	}
	return len(claimed), nil
}

func attempt(db *gorm.DB, client *http.Client, sub *models.WebhookSubscription, d *models.WebhookDelivery) {
	now := time.Now()
	updates := map[string]interface{}{"attempts": d.Attempts + 1, "updated_at": now}
	if sub == nil || !sub.IsActive {
		updates["status"] = models.WebhookDeliveryFailed
		updates["last_error"] = "subscription deleted or inactive"
		db.Model(&models.WebhookDelivery{}).Where("id = ?", d.ID).Updates(updates)
		return
	}

	code, sendErr := send(client, sub, d)
	if code != 0 {
		updates["last_status_code"] = code
	}
	switch {
	case sendErr == nil:
		updates["status"] = models.WebhookDeliveryDelivered
		updates["delivered_at"] = now
		updates["last_error"] = ""
	case d.Attempts+1 >= MaxAttempts:
		updates["status"] = models.WebhookDeliveryFailed
		updates["last_error"] = truncate(sendErr.Error(), 500)
	default:
		updates["next_attempt_at"] = now.Add(retryDelays[d.Attempts])
		updates["last_error"] = truncate(sendErr.Error(), 500)
	}
	if err := db.Model(&models.WebhookDelivery{}).Where("id = ?", d.ID).Updates(updates).Error; err != nil {
		log.Printf("webhooks: record delivery %d: %v", d.ID, err)
	}
}

func send(client *http.Client, sub *models.WebhookSubscription, d *models.WebhookDelivery) (int, error) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req, err := http.NewRequest(http.MethodPost, sub.URL, bytes.NewReader(d.Payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "sales-system-webhooks/1")
	req.Header.Set("X-Webhook-Id", d.EventID)
	req.Header.Set("X-Webhook-Event", d.Event)
	req.Header.Set("X-Webhook-Timestamp", ts)
	req.Header.Set("X-Webhook-Signature", Sign(sub.Secret, ts, d.Payload))
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, fmt.Errorf("receiver answered %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

// Retention is how long finished (delivered or failed) deliveries are kept
// for the Admin delivery history before Prune removes them.
const Retention = 30 * 24 * time.Hour

// Prune deletes finished deliveries last touched before now-Retention and
// returns how many it removed. Pending ones are never pruned.
func Prune(db *gorm.DB, now time.Time) (int64, error) {
	res := db.Where("status IN ? AND updated_at < ?",
		[]models.WebhookDeliveryStatus{models.WebhookDeliveryDelivered, models.WebhookDeliveryFailed},
		now.Add(-Retention)).Delete(&models.WebhookDelivery{})
	return res.RowsAffected, res.Error
}

var errPrivateAddress = errors.New("webhook URL resolves to a private or loopback address")

func newClient(opts Options) *http.Client {
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout}
	if !opts.AllowPrivate {
		// Checked on the resolved address at connect time, so a public
		// hostname that resolves to an internal IP is refused too.
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || isPrivate(ip) {
				return errPrivateAddress
			}
			return nil
		}
	}
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: timeout,
		MaxIdleConns:        10,
		IdleConnTimeout:     30 * time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		// A redirect could point anywhere; the receiver must answer at the
		// URL it registered.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func isPrivate(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) ||
		// 100.64.0.0/10 (carrier-grade NAT, also used for cloud-internal networks).
		(ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xC0 == 64)
}

// ValidateURL checks a subscription URL: absolute http(s) with a host, and
// https unless allowHTTP. It doesn't resolve the host; the dialer refuses
// private addresses at send time.
func ValidateURL(raw string, allowHTTP bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("url must be an absolute http(s) URL without credentials")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowHTTP {
			return errors.New("url must use https")
		}
	default:
		return errors.New("url must be an absolute http(s) URL without credentials")
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
