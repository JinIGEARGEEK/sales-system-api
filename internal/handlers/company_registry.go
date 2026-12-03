package handlers

import (
	"errors"
	"log"

	"github.com/gofiber/fiber/v2"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/registry"
	"github.com/igeargeek/sales-system-api/internal/utils"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

// Error codes for the official-registry endpoints (api-system-spec §4,
// "Official company registry").
const (
	registryNotFoundCode    = "REGISTRY_NOT_FOUND"
	registryUnavailableCode = "REGISTRY_UNAVAILABLE"
)

// registryError writes the response for a failed registry lookup.
func registryError(c *fiber.Ctx, taxID string, err error) error {
	if errors.Is(err, registry.ErrNotFound) {
		return utils.ErrorResponse(c, fiber.StatusNotFound, registryNotFoundCode, "No registered juristic person has this tax ID")
	}
	log.Printf("registry: lookup %s: %v", taxID, err)
	return utils.ErrorResponse(c, fiber.StatusServiceUnavailable, registryUnavailableCode, "The company registry can't be reached right now")
}

// RegistryLookup godoc
// @Summary Look a company up in the official registry
// @Description Asks the Department of Business Development's open data registry for the juristic person with this 13-digit tax ID and returns its snapshot (names, type, status, registration date, capital, head office, objective, address — no postcode), for prefilling a Company form. Nothing is saved. Cached 24 h per tax ID. 422 for a tax ID that isn't 13 digits with a valid check digit; 404 REGISTRY_NOT_FOUND when the registry has no such juristic person; 503 REGISTRY_UNAVAILABLE when it can't be reached.
// @Tags companies
// @Security BearerAuth
// @Produce json
// @Param tax_id query string true "13-digit tax ID (spaces/dashes allowed)"
// @Success 200 {object} models.CompanyRegistry
// @Failure 404 {object} map[string]interface{} "Not in the registry"
// @Failure 422 {object} map[string]interface{} "Invalid tax ID"
// @Failure 503 {object} map[string]interface{} "Registry unavailable"
// @Router /companies/registry-lookup [get]
func (h *CompanyHandler) RegistryLookup(c *fiber.Ctx) error {
	taxID := utils.NormalizeTaxID(c.Query("tax_id"))
	if !utils.IsValidThaiTaxID(taxID) {
		return utils.ValidationError(c, "tax_id must be a valid 13-digit tax ID", map[string][]string{"tax_id": {"invalid"}})
	}
	snap, err := registry.Default().Lookup(c.UserContext(), taxID)
	if err != nil {
		return registryError(c, taxID, err)
	}
	return utils.OK(c, snap)
}

// RefreshRegistry godoc
// @Summary Refresh a company's registry snapshot
// @Description Looks the Company's own tax_id up in the official registry (as GET /companies/registry-lookup) and saves the result as its `registry` snapshot — the only way that field is written. Doesn't touch any other field. 422 when the Company has no valid tax_id; 404 REGISTRY_NOT_FOUND (the old snapshot is kept); 503 REGISTRY_UNAVAILABLE.
// @Tags companies
// @Security BearerAuth
// @Produce json
// @Param id path int true "Company ID"
// @Success 200 {object} models.Company
// @Failure 404 {object} map[string]interface{} "Company not found, or not in the registry"
// @Failure 422 {object} map[string]interface{} "No valid tax_id"
// @Failure 503 {object} map[string]interface{} "Registry unavailable"
// @Router /companies/{id}/registry/refresh [post]
func (h *CompanyHandler) RefreshRegistry(c *fiber.Ctx) error {
	var company models.Company
	if err := utils.FindByID(c, h.DB, &company, "Company not found"); err != nil {
		return nil
	}
	taxID := ""
	if company.TaxID != nil {
		taxID = utils.NormalizeTaxID(*company.TaxID)
	}
	if !utils.IsValidThaiTaxID(taxID) {
		return utils.ValidationError(c, "The company needs a valid 13-digit tax ID first", map[string][]string{"tax_id": {"invalid"}})
	}
	snap, err := registry.Default().Lookup(c.UserContext(), taxID)
	if err != nil {
		return registryError(c, taxID, err)
	}
	actorID := middleware.CurrentUserID(c)
	company.Registry = snap
	company.UpdatedBy = &actorID
	if err := h.DB.Model(&company).Select("registry", "updated_by", "updated_at").Updates(&company).Error; err != nil {
		return utils.Internal(c, "Failed to save the registry snapshot")
	}
	webhooks.Emit(h.DB, models.EventCompanyUpdated, company)
	return utils.OK(c, company)
}
