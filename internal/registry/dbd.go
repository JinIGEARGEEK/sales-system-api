package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/igeargeek/sales-system-api/internal/models"
)

// DefaultDBDURL is the Department of Business Development's open data
// endpoint for one juristic person (Open-DBD dataset_11_03, "ข้อมูลทะเบียน
// นิติบุคคล"): GET <url>/<13-digit juristic ID>.
const DefaultDBDURL = "https://openapi.dbd.go.th/api/v1/juristic_person"

// DBD statuses in the response envelope.
const (
	dbdStatusOK       = "1000"
	dbdStatusNotFound = "1004"
	// dbdOperating is the "still operating" juristic status.
	dbdOperating = "ยังดำเนินกิจการอยู่"
	// dbdHeadOffice is the head office's branch name.
	dbdHeadOffice = "สำนักงานใหญ่"
)

// DBD calls the DBD open data API.
type DBD struct {
	BaseURL string
	HTTP    *http.Client
	Now     func() time.Time
}

// NewDBD returns a DBD client for baseURL with a short timeout: a lookup is
// done while a user waits on a form.
func NewDBD(baseURL string) *DBD {
	return &DBD{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTP:    &http.Client{Timeout: 8 * time.Second},
		Now:     time.Now,
	}
}

// maxDBDBody caps how much of a response is read (one record is ~2 KB).
const maxDBDBody = 1 << 20

func (d *DBD) Lookup(ctx context.Context, taxID string) (*models.CompanyRegistry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.BaseURL+"/"+taxID, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := d.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDBDBody))
	if err != nil {
		return nil, fmt.Errorf("%w: read body: %v", ErrUnavailable, err)
	}
	return ParseDBD(body, d.Now())
}

// dbdEnvelope is the response shape. DBD serves it with a text/html content
// type, and every key carries an XML-style namespace prefix (cd:, cr:, td:).
type dbdEnvelope struct {
	Status struct {
		Code        string `json:"code"`
		Description string `json:"description"`
	} `json:"status"`
	Data []struct {
		Person dbdPerson `json:"cd:OrganizationJuristicPerson"`
	} `json:"data"`
}

type dbdPerson struct {
	ID              string          `json:"cd:OrganizationJuristicID"`
	NameTH          string          `json:"cd:OrganizationJuristicNameTH"`
	NameEN          string          `json:"cd:OrganizationJuristicNameEN"`
	Type            string          `json:"cd:OrganizationJuristicType"`
	RegisterDate    string          `json:"cd:OrganizationJuristicRegisterDate"`
	Status          string          `json:"cd:OrganizationJuristicStatus"`
	Objective       json.RawMessage `json:"cd:OrganizationJuristicObjective"`
	RegisterCapital string          `json:"cd:OrganizationJuristicRegisterCapital"`
	PaidUpCapital   string          `json:"cd:OrganizationJuristicPaidUpCapital"`
	BranchName      string          `json:"cd:OrganizationJuristicBranchName"`
	Address         json.RawMessage `json:"cd:OrganizationJuristicAddress"`
}

type dbdObjective struct {
	Code   string `json:"td:JuristicObjectiveCode"`
	TextTH string `json:"td:JuristicObjectiveTextTH"`
	TextEN string `json:"td:JuristicObjectiveTextEN"`
}

type dbdAddress struct {
	Address     *string `json:"cd:Address"`
	Building    *string `json:"cd:Building"`
	RoomNo      *string `json:"cd:RoomNo"`
	Floor       *string `json:"cd:Floor"`
	AddressNo   *string `json:"cd:AddressNo"`
	Moo         *string `json:"cd:Moo"`
	Yaek        *string `json:"cd:Yaek"`
	Soi         *string `json:"cd:Soi"`
	Trok        *string `json:"cd:Trok"`
	Village     *string `json:"cd:Village"`
	Road        *string `json:"cd:Road"`
	SubDivision struct {
		Text string `json:"cr:CitySubDivisionTextTH"`
	} `json:"cd:CitySubDivision"`
	City struct {
		Text string `json:"cr:CityTextTH"`
	} `json:"cd:City"`
	Province struct {
		Text string `json:"cr:CountrySubDivisionTextTH"`
	} `json:"cd:CountrySubDivision"`
}

// ParseDBD reads one DBD response body into a snapshot checked at now.
// "No data available" is ErrNotFound; anything unreadable is ErrUnavailable,
// so a format change shows as "registry unavailable", never as wrong data.
func ParseDBD(body []byte, now time.Time) (*models.CompanyRegistry, error) {
	var env dbdEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("%w: decode: %v", ErrUnavailable, err)
	}
	switch env.Status.Code {
	case dbdStatusNotFound:
		return nil, ErrNotFound
	case dbdStatusOK:
	default:
		return nil, fmt.Errorf("%w: status %s %s", ErrUnavailable, env.Status.Code, env.Status.Description)
	}
	if len(env.Data) == 0 {
		return nil, ErrNotFound
	}
	p := env.Data[0].Person
	if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.NameTH) == "" {
		return nil, fmt.Errorf("%w: record without an ID or name", ErrUnavailable)
	}

	snap := &models.CompanyRegistry{
		Source:            "dbd",
		JuristicID:        strings.TrimSpace(p.ID),
		NameTH:            clean(p.NameTH),
		NameEN:            clean(p.NameEN),
		JuristicType:      clean(p.Type),
		Status:            clean(p.Status),
		Operating:         clean(p.Status) == dbdOperating,
		RegisteredOn:      dbdDate(p.RegisterDate),
		RegisteredCapital: dbdMoney(p.RegisterCapital),
		PaidUpCapital:     dbdMoney(p.PaidUpCapital),
		BranchName:        clean(p.BranchName),
		HeadOffice:        clean(p.BranchName) == dbdHeadOffice,
		CheckedAt:         now.UTC(),
	}
	if obj, ok := dbdObjectiveOf(p.Objective); ok {
		snap.ObjectiveCode, snap.ObjectiveTH, snap.ObjectiveEN = clean(obj.Code), clean(obj.TextTH), clean(obj.TextEN)
	}
	if addr, ok := dbdAddressOf(p.Address); ok {
		snap.SubDistrict, snap.District, snap.Province = clean(addr.SubDivision.Text), clean(addr.City.Text), clean(addr.Province.Text)
		snap.Address = formatDBDAddress(addr)
	}
	return snap, nil
}

// dbdObjectiveOf unwraps {"td:JuristicObjective": {...}} (one object or a
// list), or reads the objective fields directly if they come unwrapped.
func dbdObjectiveOf(raw json.RawMessage) (dbdObjective, bool) {
	var wrapper struct {
		Objective json.RawMessage `json:"td:JuristicObjective"`
	}
	if len(raw) > 0 && raw[0] == '{' && json.Unmarshal(raw, &wrapper) == nil && len(wrapper.Objective) > 0 {
		return firstOf[dbdObjective](wrapper.Objective)
	}
	obj, ok := firstOf[dbdObjective](raw)
	return obj, ok && obj.Code != ""
}

// dbdAddressOf unwraps {"cr:AddressType": {...}} — one object or, defensively,
// a list whose first entry is used.
func dbdAddressOf(raw json.RawMessage) (dbdAddress, bool) {
	var wrapper struct {
		AddressType json.RawMessage `json:"cr:AddressType"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &wrapper) != nil {
		return dbdAddress{}, false
	}
	return firstOf[dbdAddress](wrapper.AddressType)
}

// firstOf decodes raw as a T, or as a []T and takes the first element —
// DBD gives one object where a record has one entry, and a list may come
// with several.
func firstOf[T any](raw json.RawMessage) (T, bool) {
	var zero T
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return zero, false
	}
	if raw[0] == '[' {
		var list []T
		if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
			return zero, false
		}
		return list[0], true
	}
	var one T
	if json.Unmarshal(raw, &one) != nil {
		return zero, false
	}
	return one, true
}

// formatDBDAddress writes the head-office address as one Thai line, the way
// it's written on a tax invoice. "Address" is DBD's own number + road line;
// the parts it may leave out (building, floor, moo, soi…) are added with
// their usual Thai labels when present and not already in it. Bangkok's
// sub-district/district come labelled differently from the provinces'.
func formatDBDAddress(a dbdAddress) string {
	base := clean(deref(a.Address))
	parts := []string{}
	if base == "" {
		base = clean(deref(a.AddressNo))
	}
	if base != "" {
		parts = append(parts, base)
	}
	add := func(label string, v *string) {
		s := clean(deref(v))
		if s == "" || inAddressLine(base, label, s) {
			return
		}
		parts = append(parts, label+s)
	}
	add("อาคาร", a.Building)
	add("ชั้น ", a.Floor)
	add("ห้อง ", a.RoomNo)
	add("หมู่บ้าน", a.Village)
	add("หมู่ ", a.Moo)
	add("ซอย", a.Soi)
	add("ตรอก", a.Trok)
	add("แยก", a.Yaek)
	add("ถนน", a.Road)

	sub, city, province := clean(a.SubDivision.Text), clean(a.City.Text), clean(a.Province.Text)
	bangkok := province == "กรุงเทพมหานคร"
	if sub != "" {
		if bangkok {
			parts = append(parts, "แขวง"+sub)
		} else {
			parts = append(parts, "ตำบล"+sub)
		}
	}
	if city != "" {
		// DBD already prefixes Bangkok districts ("เขตจตุจักร"); provincial
		// ones come bare.
		if bangkok || strings.HasPrefix(city, "อำเภอ") || strings.HasPrefix(city, "เขต") {
			parts = append(parts, city)
		} else {
			parts = append(parts, "อำเภอ"+city)
		}
	}
	if province != "" {
		if bangkok {
			parts = append(parts, province)
		} else {
			parts = append(parts, "จังหวัด"+province)
		}
	}
	return strings.Join(parts, " ")
}

// inAddressLine reports whether DBD's own address line already has this
// part: with its label ("ถนนวิภาวดีรังสิต", "หมู่ 3"), or — for a value long
// enough not to match by accident — bare. A short value like a floor "5"
// would otherwise "match" inside a house number like "123/45".
func inAddressLine(base, label, value string) bool {
	if strings.Contains(base, label+value) || strings.Contains(base, strings.TrimSpace(label)+value) {
		return true
	}
	return utf8.RuneCountInString(value) >= 4 && strings.Contains(base, value)
}

// dbdDate turns "20011001" into "2001-10-01" (nil if it isn't a date).
func dbdDate(v string) *string {
	t, err := time.Parse("20060102", strings.TrimSpace(v))
	if err != nil {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}

// dbdMoney parses "28324335850.0" (nil if it isn't a number).
func dbdMoney(v string) *float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return nil
	}
	return &f
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// clean trims and collapses runs of whitespace.
func clean(s string) string { return strings.Join(strings.Fields(s), " ") }
