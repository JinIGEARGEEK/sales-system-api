package handlers

import (
	"encoding/json"
	"sync"

	"github.com/gofiber/fiber/v2"

	"github.com/igeargeek/sales-system-api/internal/rulescontract"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

var (
	rulesOnce sync.Once
	rulesJSON json.RawMessage
	rulesErr  error
)

// Rules godoc
// @Summary The business rules the app mirrors (rules contract)
// @Description Read-only, any signed-in user. The same document as contracts/rules.json (internal/rulescontract), wrapped in data: version, vat_percent, upload limits, campaign types and max-targets bounds, the quote status transitions, the role lists and the lead scoring metadata (parts, bands, defaults, fields, event types). Fixed per build, so it is cacheable (Cache-Control private, 1 hour). api-system-spec.md §1.8.
// @Tags meta
// @Security BearerAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "data: the rules contract"
// @Router /meta/rules [get]
func Rules(c *fiber.Ctx) error {
	rulesOnce.Do(func() {
		var out []byte
		out, rulesErr = rulescontract.JSON()
		rulesJSON = out
	})
	if rulesErr != nil {
		return utils.Internal(c, "Failed to build the rules contract")
	}
	c.Set(fiber.HeaderCacheControl, "private, max-age=3600")
	return utils.OK(c, rulesJSON)
}
