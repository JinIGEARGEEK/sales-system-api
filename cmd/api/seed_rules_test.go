package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// An existing deployment gets each new rule once, active, and one an Admin
// edited or switched off is left alone.
func TestSeedNotificationRules(t *testing.T) {
	_, db := testutil.App(t)
	own := models.NotificationRule{Name: "Our own lead rule", EntityType: models.NotificationEntityLead, ThresholdDays: 3,
		RecipientRole: models.NotificationRecipientOwner, IsActive: true, CreateTask: true}
	require.NoError(t, db.Create(&own).Error)
	require.NoError(t, db.Model(&own).Update("is_active", false).Error)

	seedNotificationRules(db)
	seedNotificationRules(db)

	byType := map[models.NotificationEntityType][]models.NotificationRule{}
	var rules []models.NotificationRule
	require.NoError(t, db.Order("id").Find(&rules).Error)
	for _, r := range rules {
		byType[r.EntityType] = append(byType[r.EntityType], r)
	}
	require.Len(t, byType[models.NotificationEntityLead], 1)
	assert.Equal(t, "Our own lead rule", byType[models.NotificationEntityLead][0].Name)
	assert.Len(t, rules, 4, "the renewal pair and the close date, nothing else")

	closeDate := byType[models.NotificationEntityDealCloseDate]
	require.Len(t, closeDate, 1)
	assert.Equal(t, "Close date passed", closeDate[0].Name)
	assert.Equal(t, 1, closeDate[0].ThresholdDays)
	assert.Equal(t, models.NotificationRecipientOwner, closeDate[0].RecipientRole)
	assert.True(t, closeDate[0].IsActive && closeDate[0].CreateTask)

	require.NoError(t, db.Unscoped().Delete(&own).Error)
	seedNotificationRules(db)
	var lead models.NotificationRule
	require.NoError(t, db.Where("entity_type = ?", models.NotificationEntityLead).First(&lead).Error)
	assert.Equal(t, "New lead not contacted", lead.Name)
	assert.Equal(t, 1, lead.ThresholdDays)
	assert.Equal(t, models.NotificationRecipientOwnerAndManagers, lead.RecipientRole)
	assert.True(t, lead.IsActive && lead.CreateTask)
}
