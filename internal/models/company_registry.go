package models

import "time"

// CompanyRegistry is a snapshot of a Company's entry in the official juristic
// person registry — today the Department of Business Development's open data
// API (internal/registry) — taken when someone looked the Company up by its
// tax ID. Stored as one jsonb column (Company.Registry), written only by the
// server (POST /companies/:id/registry/refresh), never by a Company PUT, so
// it always reflects what the registry said at CheckedAt.
type CompanyRegistry struct {
	// Source names the registry ("dbd").
	Source string `json:"source"`
	// JuristicID is the 13-digit juristic registration number, which for a
	// juristic person is also its tax ID.
	JuristicID   string `json:"juristic_id"`
	NameTH       string `json:"name_th"`
	NameEN       string `json:"name_en"`
	JuristicType string `json:"juristic_type"`
	// Status is the registry's own wording (e.g. "ยังดำเนินกิจการอยู่");
	// Operating is true only for that "still operating" status.
	Status    string `json:"status"`
	Operating bool   `json:"operating"`
	// RegisteredOn is the registration date, YYYY-MM-DD.
	RegisteredOn      *string  `json:"registered_on"`
	RegisteredCapital *float64 `json:"registered_capital"`
	PaidUpCapital     *float64 `json:"paid_up_capital"`
	BranchName        string   `json:"branch_name"`
	// HeadOffice is true when the registry lists the head office
	// (branch_code "00000" on a tax invoice).
	HeadOffice bool `json:"head_office"`
	// The registered objective: TSIC-style code and its Thai/English text.
	ObjectiveCode string `json:"objective_code"`
	ObjectiveTH   string `json:"objective_th"`
	ObjectiveEN   string `json:"objective_en"`
	// Address is the head-office address as one Thai line (house number,
	// building, moo, soi, road, sub-district, district, province). The
	// registry gives no postcode.
	Address     string `json:"address"`
	SubDistrict string `json:"sub_district"`
	District    string `json:"district"`
	Province    string `json:"province"`
	// CheckedAt is when the registry was asked.
	CheckedAt time.Time `json:"checked_at"`
}
