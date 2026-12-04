package models

// CampaignType: structured (type + const block + Valid*/IsValid* pair) the
// same way TaskPriority is. Any type can target any Companies, Leads or
// Contacts; the type only says why the batch of follow-ups exists.
type CampaignType string

const (
	CampaignTypeWinBack       CampaignType = "win_back"        // ดึงลูกค้าเก่ากลับมา
	CampaignTypeUpsell        CampaignType = "upsell"          // ขายเพิ่ม
	CampaignTypeCrossSell     CampaignType = "cross_sell"      // ขายสินค้าที่เกี่ยวข้อง
	CampaignTypeRenewal       CampaignType = "renewal"         // ต่ออายุ
	CampaignTypeReEngagement  CampaignType = "re_engagement"   // กระตุ้นลูกค้าที่เงียบหาย
	CampaignTypeLeadNurturing CampaignType = "lead_nurturing"  // ติดตามลีด
	CampaignTypePromotion     CampaignType = "promotion"       // โปรโมชัน
	CampaignTypeEventFollowUp CampaignType = "event_follow_up" // ติดตามหลังงาน (Event/Webinar)

	// CampaignTypeNewChannel was retired from the offered list on
	// 2026-12-05. Existing campaigns keep it, and it is still accepted so an
	// Open API client that sends it doesn't break, but it isn't advertised.
	CampaignTypeNewChannel CampaignType = "new_channel"
)

// ValidCampaignTypes lists the types offered for new campaigns (the app's
// picker and /open/options), in display order. Every value fits the
// varchar(16) column.
var ValidCampaignTypes = []CampaignType{
	CampaignTypeWinBack, CampaignTypeUpsell, CampaignTypeCrossSell, CampaignTypeRenewal,
	CampaignTypeReEngagement, CampaignTypeLeadNurturing, CampaignTypePromotion, CampaignTypeEventFollowUp,
}

func IsValidCampaignType(t CampaignType) bool {
	if t == CampaignTypeNewChannel {
		return true
	}
	for _, v := range ValidCampaignTypes {
		if v == t {
			return true
		}
	}
	return false
}

// Campaign — a named, typed batch of outreach (e.g. a dormant-company
// win-back push) that Tasks can be tagged against via Task.CampaignID, so
// progress on the batch can be tracked as a whole (see CampaignHandler.Progress).
type Campaign struct {
	HardDeleteModel
	Name      string       `gorm:"not null" json:"name"`
	Type      CampaignType `gorm:"type:varchar(16)" json:"type"`
	CreatedBy *uint        `json:"created_by"`
}

func (Campaign) TableName() string { return "campaigns" }
