// Package googleauth verifies the ID token "Sign in with Google" (Google
// Identity Services) hands the browser, so POST /auth/google can trust the
// email inside it. The token is a JWT signed with one of Google's rotating
// RSA keys, published as a JWKS (CertsURL); it is checked locally — signature,
// issuer, audience (our OAuth client ID), expiry, a verified email and the
// Workspace domain — with no call to Google per sign-in beyond refreshing
// those keys.
package googleauth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// DefaultCertsURL is where Google publishes the keys it signs ID tokens with.
const DefaultCertsURL = "https://www.googleapis.com/oauth2/v3/certs"

var (
	// ErrInvalidToken: not a Google ID token for this app (bad signature,
	// wrong audience/issuer, expired, malformed).
	ErrInvalidToken = errors.New("invalid Google ID token")
	// ErrEmailNotVerified: Google hasn't verified the account's email.
	ErrEmailNotVerified = errors.New("google account email is not verified")
	// ErrDomainNotAllowed: the account isn't in the allowed Workspace domain.
	ErrDomainNotAllowed = errors.New("google account is outside the allowed domain")
)

// Identity is what a verified token says about the person signing in.
type Identity struct {
	Subject string // Google's stable account id
	Email   string
	Name    string
}

// Verifier checks ID tokens for one OAuth client.
type Verifier struct {
	ClientID string
	// HostedDomain, when set, is the only Google Workspace domain accepted —
	// checked on the token's `hd` claim (set by Google for Workspace accounts
	// only, so a personal Gmail with a look-alike address can't pass).
	HostedDomain string
	keys         *keySet
}

// New returns a Verifier that fetches Google's keys from certsURL
// (DefaultCertsURL when empty).
func New(clientID, hostedDomain, certsURL string) *Verifier {
	if certsURL == "" {
		certsURL = DefaultCertsURL
	}
	return &Verifier{
		ClientID:     clientID,
		HostedDomain: strings.ToLower(strings.TrimSpace(hostedDomain)),
		keys:         &keySet{url: certsURL, http: &http.Client{Timeout: 8 * time.Second}},
	}
}

type claims struct {
	jwt.RegisteredClaims
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"` // bool, or "true" in older tokens
	HostedDomain  string `json:"hd"`
	Name          string `json:"name"`
}

// Verify returns the identity in a valid token, or one of the Err* values
// above (wrapped). With ErrEmailNotVerified and ErrDomainNotAllowed the
// identity is returned too: the token is genuine, only not allowed in, and
// the sign-in audit records which account it was.
func (v *Verifier) Verify(ctx context.Context, token string) (*Identity, error) {
	var c claims
	_, err := jwt.ParseWithClaims(token, &c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.keys.key(ctx, kid)
	},
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithAudience(v.ClientID),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(30*time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	if c.Issuer != "accounts.google.com" && c.Issuer != "https://accounts.google.com" {
		return nil, fmt.Errorf("%w: issuer %q", ErrInvalidToken, c.Issuer)
	}
	id := &Identity{Subject: c.Subject, Email: strings.ToLower(c.Email), Name: c.Name}
	if c.Email == "" || !truthy(c.EmailVerified) {
		return id, ErrEmailNotVerified
	}
	if v.HostedDomain != "" && !strings.EqualFold(c.HostedDomain, v.HostedDomain) {
		return id, ErrDomainNotAllowed
	}
	return id, nil
}

func truthy(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return b == "true"
	}
	return false
}

// keySet caches Google's public keys by key id, refreshing them when they
// expire (the response's Cache-Control max-age) or when a token names a key
// we don't have yet (Google rotated) — at most once a minute for the latter,
// so a flood of forged `kid`s can't turn into a flood of fetches.
type keySet struct {
	url  string
	http *http.Client

	mu          sync.Mutex
	keys        map[string]*rsa.PublicKey
	expires     time.Time
	lastFetched time.Time
}

func (s *keySet) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	k, ok := s.keys[kid]
	stale := now.After(s.expires)
	if ok && !stale {
		return k, nil
	}
	if stale || now.Sub(s.lastFetched) > time.Minute {
		if err := s.fetch(ctx); err != nil {
			if ok { // keep using a known key if Google is briefly unreachable
				return k, nil
			}
			return nil, err
		}
		if k, ok = s.keys[kid]; ok {
			return k, nil
		}
	}
	return nil, fmt.Errorf("unknown signing key %q", kid)
}

func (s *keySet) fetch(ctx context.Context) error {
	s.lastFetched = time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("fetch Google keys: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch Google keys: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return fmt.Errorf("decode Google keys: %w", err)
	}
	keys := make(map[string]*rsa.PublicKey, len(body.Keys))
	for _, k := range body.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if errN != nil || errE != nil {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if len(keys) == 0 {
		return errors.New("fetch Google keys: none usable")
	}
	s.keys = keys
	s.expires = time.Now().Add(maxAge(resp.Header.Get("Cache-Control")))
	return nil
}

// maxAge reads Cache-Control's max-age (Google sends ~6h); 1h when absent.
func maxAge(header string) time.Duration {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "max-age="); ok {
			if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
				return time.Duration(secs) * time.Second
			}
		}
	}
	return time.Hour
}
