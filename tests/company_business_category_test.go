package apitests

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
)

// TestCompanyBusinessCategory: business_category (หมวดธุรกิจ) is trimmed on
// write (blank = null), capped at 255 characters, kept by an update that
// omits it, and cleared by an explicit null.
func TestCompanyBusinessCategory(t *testing.T) {
	env, _ := newCompanyTaxEnv(t)
	category := "การจัดทำซอฟต์แวร์สำเร็จรูป (ยกเว้นซอฟต์แวร์เกมสำเร็จรูป)"

	created, status := env.create(map[string]interface{}{"name": "IGG", "business_category": "  " + category + " "})
	require.Equal(t, fiber.StatusCreated, status)
	require.NotNil(t, created.BusinessCategory)
	require.Equal(t, category, *created.BusinessCategory)

	blank, status := env.create(map[string]interface{}{"name": "Blank Co", "business_category": "   "})
	require.Equal(t, fiber.StatusCreated, status)
	require.Nil(t, blank.BusinessCategory)

	var errBody struct {
		Error struct {
			Fields map[string][]string `json:"fields"`
		} `json:"error"`
	}
	require.Equal(t, fiber.StatusUnprocessableEntity, env.do(http.MethodPost, "/api/v1/open/companies",
		map[string]interface{}{"name": "Long Co", "business_category": strings.Repeat("ก", 256)}, &errBody))
	require.Equal(t, []string{"too_long"}, errBody.Error.Fields["business_category"])

	var updated struct {
		Data models.Company `json:"data"`
	}
	path := "/api/v1/open/companies/" + itoa(created.ID)
	require.Equal(t, fiber.StatusOK, env.do(http.MethodPut, path, map[string]interface{}{"name": "IGG Co"}, &updated))
	require.NotNil(t, updated.Data.BusinessCategory, "omitted keeps the saved value")
	require.Equal(t, category, *updated.Data.BusinessCategory)

	require.Equal(t, fiber.StatusOK, env.do(http.MethodPut, path, map[string]interface{}{"name": "IGG Co", "business_category": nil}, &updated))
	require.Nil(t, updated.Data.BusinessCategory, "explicit null clears")
}
