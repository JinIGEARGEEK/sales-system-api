package apitests

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// TestStageDescription: a Deal or Potential Customer stage's lane subtitle
// is trimmed (blank = null), capped at 100 characters, kept by an update
// that omits it, and cleared by an explicit null.
func TestStageDescription(t *testing.T) {
	app, db := testutil.App(t)
	keepSeedConfig(t, db)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)

	var deal models.PipelineStage
	require.NoError(t, db.Where("name = ?", "Negotiation").First(&deal).Error)
	var prospect models.ProspectStage
	require.NoError(t, db.Where("is_disqualified_stage = ?", true).First(&prospect).Error)

	cases := []struct {
		name   string
		path   string
		base   map[string]interface{}
		reload func() *string
	}{
		{
			name: "deal",
			path: "/api/v1/admin/pipeline-stages/" + itoa(deal.ID),
			base: map[string]interface{}{"name": deal.Name, "sort_order": deal.SortOrder, "is_won_stage": false, "is_lost_stage": false},
			reload: func() *string {
				var s models.PipelineStage
				require.NoError(t, db.First(&s, deal.ID).Error)
				return s.Description
			},
		},
		{
			name: "prospect",
			path: "/api/v1/admin/prospect-stages/" + itoa(prospect.ID),
			base: map[string]interface{}{"name": prospect.Name, "sort_order": prospect.SortOrder, "is_disqualified_stage": true},
			reload: func() *string {
				var s models.ProspectStage
				require.NoError(t, db.First(&s, prospect.ID).Error)
				return s.Description
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			patch := func(extra map[string]interface{}) int {
				body := map[string]interface{}{}
				for k, v := range tc.base {
					body[k] = v
				}
				for k, v := range extra {
					body[k] = v
				}
				req := testutil.AuthRequest(t, http.MethodPatch, tc.path, body, admin.ID, admin.Role)
				return doJSON(t, app, req, nil).StatusCode
			}

			require.Equal(t, fiber.StatusOK, patch(map[string]interface{}{"description": "  ไม่เหมาะสม  "}))
			require.NotNil(t, tc.reload())
			assert.Equal(t, "ไม่เหมาะสม", *tc.reload())

			require.Equal(t, fiber.StatusOK, patch(nil))
			require.NotNil(t, tc.reload(), "omitting description keeps it")

			assert.Equal(t, fiber.StatusUnprocessableEntity, patch(map[string]interface{}{"description": strings.Repeat("ก", 101)}))
			assert.Equal(t, "ไม่เหมาะสม", *tc.reload())

			require.Equal(t, fiber.StatusOK, patch(map[string]interface{}{"description": "   "}))
			assert.Nil(t, tc.reload(), "blank clears it")

			require.Equal(t, fiber.StatusOK, patch(map[string]interface{}{"description": "x"}))
			require.Equal(t, fiber.StatusOK, patch(map[string]interface{}{"description": nil}))
			assert.Nil(t, tc.reload(), "null clears it")
		})
	}

	// Create takes it too.
	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/pipeline-stages",
		map[string]interface{}{"name": "Demo", "sort_order": 9, "description": "Demo booked"}, admin.ID, admin.Role)
	var created struct {
		Data models.PipelineStage `json:"data"`
	}
	require.Equal(t, fiber.StatusCreated, doJSON(t, app, req, &created).StatusCode)
	require.NotNil(t, created.Data.Description)
	assert.Equal(t, "Demo booked", *created.Data.Description)
}
