package models

import "time"

// ConsentFields is embedded in Contact, Prospect and Lead: whether the
// person agreed to marketing messages, and when/where that was recorded.
// Set through PUT /open/{contacts,prospects,leads}/:id/consent (never by the
// records' own full-replace PUT, which keeps these as stored). nil
// MarketingConsent means "never asked".
type ConsentFields struct {
	MarketingConsent *bool      `json:"marketing_consent"`
	ConsentUpdatedAt *time.Time `json:"consent_updated_at"`
	ConsentSource    *string    `gorm:"type:varchar(100)" json:"consent_source"`
	// UnsubscribedAt is set when consent is withdrawn and cleared when it's
	// given again.
	UnsubscribedAt *time.Time `json:"unsubscribed_at"`
}
