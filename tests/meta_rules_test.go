package apitests

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/rulescontract"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// GET /meta/rules serves the rules contract to any signed-in user.
func TestMetaRules(t *testing.T) {
	app, db := testutil.App(t)
	ops := testutil.CreateUser(t, db, models.RoleOperation)

	var out struct {
		Data json.RawMessage `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/meta/rules", nil, ops.ID, ops.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Cache-Control"), "max-age")
	want, err := rulescontract.JSON()
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(out.Data))

	resp = doJSON(t, app, testutil.NewRequest(t, http.MethodGet, "/api/v1/meta/rules", nil, ""), nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}
