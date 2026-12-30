package handlers

import "github.com/igeargeek/sales-system-api/internal/models"

// OpenAPIDocs carries swagger annotations for /open routes that reuse a
// staff handler (whose own annotations document the staff path). Never
// called; the methods exist only so swag has a function to attach each
// /open operation to. Keep in step with internal/routes/routes.go.
type OpenAPIDocs struct{}

// models is imported for swag to resolve the models.* response types above.
var _ models.Company

// CompaniesList godoc
// @Summary List companies (Open API)
// @Description Needs the companies:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param search query string false "Name, website or tax ID"
// @Param status query string false "active/archived"
// @Param tag query string false "Tag"
// @Param tax_id query string false "Exact tax ID"
// @Param branch_code query string false "Exact branch code"
// @Param sort query string false "Sort field (created_at, updated_at, name, industry), prefix - for descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated Company list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/companies [get]
func (OpenAPIDocs) CompaniesList() {}

// CompaniesCreate godoc
// @Summary Create a company (Open API)
// @Description Deduped by website domain and tax ID + branch (409). Send Idempotency-Key to retry safely. Needs the companies:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param body body handlers.companyForm true "Fields"
// @Success 201 {object} models.Company
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/companies [post]
func (OpenAPIDocs) CompaniesCreate() {}

// CompaniesRegistryLookup godoc
// @Summary Look a company up in the official registry (Open API)
// @Description Asks the Department of Business Development's open data registry for the juristic person with this 13-digit tax ID. Returns its snapshot (names, type, status, operating, registration date, capital, objective, head-office address) plus existing_companies: the Companies already in the CRM with this tax ID, so you can link to one instead of creating a duplicate. Nothing is saved. By tax ID only (the registry has no name search, directors or contact people). Cached 24 h per tax ID; 30 lookups a minute per key owner. Needs the companies:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param tax_id query string true "13-digit tax ID (spaces/dashes allowed)"
// @Success 200 {object} handlers.registryLookupResult
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Failure 404 {object} map[string]interface{} "REGISTRY_NOT_FOUND"
// @Failure 422 {object} map[string]interface{} "Invalid tax ID"
// @Failure 429 {object} map[string]interface{} "REGISTRY_BUSY (Retry-After) or TOO_MANY_REQUESTS"
// @Failure 503 {object} map[string]interface{} "REGISTRY_UNAVAILABLE"
// @Router /open/companies/registry-lookup [get]
func (OpenAPIDocs) CompaniesRegistryLookup() {}

// CompaniesGet godoc
// @Summary Get a company (Open API)
// @Description Needs the companies:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Company
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/companies/{id} [get]
func (OpenAPIDocs) CompaniesGet() {}

// CompaniesUpdate godoc
// @Summary Replace a company (Open API)
// @Description Full replace; omitted fields are cleared except status, branch_code and postal_code. Needs the companies:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Param body body handlers.companyForm true "Fields"
// @Success 200 {object} models.Company
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/companies/{id} [put]
func (OpenAPIDocs) CompaniesUpdate() {}

// CompanyProducts godoc
// @Summary List a company's products (Open API)
// @Description CustomerProduct links: which catalog products the company has and their status. Needs the customer_products:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param companyId path int true "Company ID"
// @Success 200 {array} models.CustomerProduct
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/companies/{companyId}/products [get]
func (OpenAPIDocs) CompanyProducts() {}

// ContactsList godoc
// @Summary List contacts (Open API)
// @Description Needs the contacts:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param marketing_consent query string false "true, false or unknown"
// @Param company_id query int false "Company ID"
// @Param search query string false "Name or email"
// @Param sort query string false "Sort field (created_at, updated_at, name, email, company_name), prefix - for descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated Contact list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/contacts [get]
func (OpenAPIDocs) ContactsList() {}

// ContactsCreate godoc
// @Summary Create a contact (Open API)
// @Description Needs the contacts:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param allow_duplicate query bool false "Skip the email/phone duplicate check"
// @Param body body handlers.contactForm true "Fields"
// @Success 201 {object} models.Contact
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/contacts [post]
func (OpenAPIDocs) ContactsCreate() {}

// ContactsGet godoc
// @Summary Get a contact (Open API)
// @Description Needs the contacts:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Contact
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/contacts/{id} [get]
func (OpenAPIDocs) ContactsGet() {}

// ContactsUpdate godoc
// @Summary Replace a contact (Open API)
// @Description Full replace; marketing consent is kept (use /consent). Needs the contacts:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Param body body handlers.contactForm true "Fields"
// @Success 200 {object} models.Contact
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/contacts/{id} [put]
func (OpenAPIDocs) ContactsUpdate() {}

// ProjectsList godoc
// @Summary List projects (Open API)
// @Description Needs the projects:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param status query string false "Project status"
// @Param company_id query int false "Company ID"
// @Param sort query string false "Sort field (created_at, updated_at, name, target_end_date), prefix - for descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated Project list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/projects [get]
func (OpenAPIDocs) ProjectsList() {}

// ProjectsGet godoc
// @Summary Get a project (Open API)
// @Description Needs the projects:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Project
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/projects/{id} [get]
func (OpenAPIDocs) ProjectsGet() {}

// ProjectsUpdate godoc
// @Summary Update a project (Open API)
// @Description Partial update. An Operation-owned key may change only status and production_reference. Needs the projects:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Param body body handlers.projectForm true "Fields"
// @Success 200 {object} models.Project
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/projects/{id} [patch]
func (OpenAPIDocs) ProjectsUpdate() {}

// ProductsList godoc
// @Summary List products (Open API)
// @Description Needs the products:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param category query string false "Category"
// @Param search query string false "Name"
// @Param sort query string false "Sort field (created_at, updated_at, name), prefix - for descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated Product list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/products [get]
func (OpenAPIDocs) ProductsList() {}

// ProductsCreate godoc
// @Summary Create a product (Open API)
// @Description The key's owner must be an Admin (as on the staff POST /products). Needs the products:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param body body handlers.productForm true "Fields"
// @Success 201 {object} models.Product
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/products [post]
func (OpenAPIDocs) ProductsCreate() {}

// ProductsGet godoc
// @Summary Get a product (Open API)
// @Description Needs the products:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Product
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/products/{id} [get]
func (OpenAPIDocs) ProductsGet() {}

// ProductsUpdate godoc
// @Summary Replace a product (Open API)
// @Description The key's owner must be an Admin (as on the staff PATCH /products/:id). Needs the products:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Param body body handlers.productForm true "Fields"
// @Success 200 {object} models.Product
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/products/{id} [patch]
func (OpenAPIDocs) ProductsUpdate() {}

// CustomerProductUpdate godoc
// @Summary Update a company's product link (Open API)
// @Description Same body as PATCH /customer-products/{id}: status and dates of a product the company has. Needs the customer_products:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.CustomerProduct
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/customer-products/{id} [patch]
func (OpenAPIDocs) CustomerProductUpdate() {}

// ProspectsList godoc
// @Summary List potential customers (Open API)
// @Description Needs the prospects:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param marketing_consent query string false "true, false or unknown"
// @Param status query string false "Potential customer stage"
// @Param source query string false "Source"
// @Param assigned_to query string false "User ID or unassigned"
// @Param company_id query int false "Company ID"
// @Param search query string false "Name, email or company name"
// @Param sort query string false "Sort field (created_at, updated_at, name), prefix - for descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated potential customer list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/prospects [get]
func (OpenAPIDocs) ProspectsList() {}

// ProspectsCreate godoc
// @Summary Create a potential customer (Open API)
// @Description Needs the prospects:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param allow_duplicate query bool false "Skip the email/phone duplicate check"
// @Success 201 {object} models.Prospect
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/prospects [post]
func (OpenAPIDocs) ProspectsCreate() {}

// ProspectsGet godoc
// @Summary Get a potential customer (Open API)
// @Description Needs the prospects:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Prospect
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/prospects/{id} [get]
func (OpenAPIDocs) ProspectsGet() {}

// ProspectsUpdate godoc
// @Summary Replace a potential customer (Open API)
// @Description Needs the prospects:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Prospect
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/prospects/{id} [put]
func (OpenAPIDocs) ProspectsUpdate() {}

// ProspectsStatus godoc
// @Summary Move a potential customer to another stage (Open API)
// @Description Body: {"status": "<stage>", "position": <optional int>}. Converted can't be set here; use /convert. Needs the prospects:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Prospect
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/prospects/{id}/status [patch]
func (OpenAPIDocs) ProspectsStatus() {}

// ProspectsConvert godoc
// @Summary Convert a potential customer to a lead (Open API)
// @Description Same body as the staff POST /prospects/{id}/convert. The potential customer's marketing consent is copied to the Lead. Needs the prospects:write and leads:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 201 {object} map[string]interface{} "lead, company, contact"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/prospects/{id}/convert [post]
func (OpenAPIDocs) ProspectsConvert() {}

// LeadsList godoc
// @Summary List leads (Open API)
// @Description Needs the leads:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param marketing_consent query string false "true, false or unknown"
// @Param status query string false "Lead status"
// @Param source query string false "Source"
// @Param assigned_to query string false "User ID or unassigned"
// @Param company_id query int false "Company ID"
// @Param search query string false "Name, email or company name"
// @Param sort query string false "Sort field (created_at, updated_at, name, status, score), prefix - for descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated Lead list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/leads [get]
func (OpenAPIDocs) LeadsList() {}

// LeadsCreate godoc
// @Summary Create a lead (Open API)
// @Description Needs the leads:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param allow_duplicate query bool false "Skip the email/phone duplicate check"
// @Success 201 {object} models.Lead
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/leads [post]
func (OpenAPIDocs) LeadsCreate() {}

// LeadsGet godoc
// @Summary Get a lead (Open API)
// @Description Needs the leads:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Lead
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/leads/{id} [get]
func (OpenAPIDocs) LeadsGet() {}

// LeadsUpdate godoc
// @Summary Replace a lead (Open API)
// @Description Needs the leads:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Lead
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/leads/{id} [put]
func (OpenAPIDocs) LeadsUpdate() {}

// LeadsStatus godoc
// @Summary Move a lead to another status (Open API)
// @Description Body: {"status": "<status>", "position": <optional int>}. Needs the leads:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Lead
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/leads/{id}/status [patch]
func (OpenAPIDocs) LeadsStatus() {}

// LeadsScore godoc
// @Summary Explain a lead's score (Open API)
// @Description Needs the leads:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} map[string]interface{} "Score parts and matched criteria"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/leads/{id}/score-breakdown [get]
func (OpenAPIDocs) LeadsScore() {}

// LeadsScoringModel godoc
// @Summary Get the lead scoring model (Open API)
// @Description Needs the leads:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Weights, bands, recency tiers"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/leads/scoring-model [get]
func (OpenAPIDocs) LeadsScoringModel() {}

// LeadsEvents godoc
// @Summary Record a lead signal (Open API)
// @Description Body: {"type": "<event type>", "occurred_at": "<RFC 3339>", "note": "..."}. Rescores the Lead. Needs the leads:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 201 {object} models.LeadEvent
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/leads/{id}/events [post]
func (OpenAPIDocs) LeadsEvents() {}

// DealsList godoc
// @Summary List deals (Open API)
// @Description Read-only. Needs the deals:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param stage query string false "Stage"
// @Param status query string false "open, won or lost"
// @Param company_id query int false "Company ID"
// @Param assigned_to query string false "User ID or unassigned"
// @Param search query string false "Title"
// @Param sort query string false "Sort field (created_at, updated_at, title, value, company_name), prefix - for descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated Deal list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/deals [get]
func (OpenAPIDocs) DealsList() {}

// DealsGet godoc
// @Summary Get a deal (Open API)
// @Description Needs the deals:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} handlers.dealDetail
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/deals/{id} [get]
func (OpenAPIDocs) DealsGet() {}

// DealQuotes godoc
// @Summary List a deal's quotes (Open API)
// @Description With line items, totals and effective status. Needs the deals:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param dealId path int true "Deal ID"
// @Success 200 {array} models.Quote
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/deals/{dealId}/quotes [get]
func (OpenAPIDocs) DealQuotes() {}

// DealContracts godoc
// @Summary List a deal's contracts (Open API)
// @Description Needs the deals:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param dealId path int true "Deal ID"
// @Success 200 {array} models.Contract
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/deals/{dealId}/contracts [get]
func (OpenAPIDocs) DealContracts() {}

// DealPayments godoc
// @Summary List a deal's payments (Open API)
// @Description Needs the payments:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param dealId path int true "Deal ID"
// @Success 200 {object} map[string]interface{} "payments, total_paid, total_wht, total_settled"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/deals/{dealId}/payments [get]
func (OpenAPIDocs) DealPayments() {}

// QuoteGet godoc
// @Summary Get a quote (Open API)
// @Description Needs the deals:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} map[string]interface{} "Quote with deal_title"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/quotes/{id} [get]
func (OpenAPIDocs) QuoteGet() {}

// CampaignsList godoc
// @Summary List campaigns (Open API)
// @Description Needs the campaigns:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated Campaign list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/campaigns [get]
func (OpenAPIDocs) CampaignsList() {}

// CampaignsCreate godoc
// @Summary Create a campaign (Open API)
// @Description Body: {"name": "...", "type": "win_back|upsell|cross_sell|renewal|re_engagement|lead_nurturing|promotion|event_follow_up"}. Needs the campaigns:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Success 201 {object} models.Campaign
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/campaigns [post]
func (OpenAPIDocs) CampaignsCreate() {}

// CampaignTasks godoc
// @Summary Create a campaign's tasks (Open API)
// @Description One Task per target (company, lead or contact). Needs the campaigns:write and tasks:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 201 {object} map[string]interface{} "Created tasks"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/campaigns/{id}/tasks [post]
func (OpenAPIDocs) CampaignTasks() {}

// CampaignProgress godoc
// @Summary Get a campaign's progress (Open API)
// @Description Needs the campaigns:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} map[string]interface{} "Task counts"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/campaigns/{id}/progress [get]
func (OpenAPIDocs) CampaignProgress() {}

// TasksList godoc
// @Summary List tasks (Open API)
// @Description Needs the tasks:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param related_type query string false "contact, company, deal, prospect or lead"
// @Param related_id query int false "Related record ID"
// @Param status query string false "pending or done"
// @Param assigned_to query string false "User ID"
// @Param campaign_id query int false "Campaign ID"
// @Param due_from query string false "Due on/after"
// @Param due_before query string false "Due before"
// @Param sort query string false "Sort field (created_at, updated_at, due_date, title), prefix - for descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated Task list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/tasks [get]
func (OpenAPIDocs) TasksList() {}

// TasksCreate godoc
// @Summary Create a task (Open API)
// @Description Needs the tasks:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Success 201 {object} models.Task
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/tasks [post]
func (OpenAPIDocs) TasksCreate() {}

// TasksUpdate godoc
// @Summary Update a task (Open API)
// @Description title, description, due_date, priority, assigned_to (all sent). Needs the tasks:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Task
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/tasks/{id} [patch]
func (OpenAPIDocs) TasksUpdate() {}

// TasksToggle godoc
// @Summary Toggle a task done/pending (Open API)
// @Description Needs the tasks:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Record ID"
// @Success 200 {object} models.Task
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/tasks/{id}/toggle [patch]
func (OpenAPIDocs) TasksToggle() {}

// ActivitiesList godoc
// @Summary List activities (Open API)
// @Description Needs the activities:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param updated_since query string false "Only rows changed at or after this RFC 3339 time or YYYY-MM-DD date"
// @Param related_type query string false "Related type"
// @Param related_id query int false "Related record ID"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size (default 20, max 100)"
// @Success 200 {object} map[string]interface{} "Paginated Activity list"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/activities [get]
func (OpenAPIDocs) ActivitiesList() {}

// ActivitiesCreate godoc
// @Summary Log an activity (Open API)
// @Description Body: type, subject, notes (sanitized HTML or plain text, max 20000 bytes), related_type, related_id. Shows on the record's timeline in the CRM. type is call, email, meeting, line or note. A call, email, meeting or LINE chat on a Lead still in its first status moves it to the next one when the key also has leads:write; lead_status is then the new status, absent otherwise. Needs the activities:write scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Success 201 {object} handlers.createdActivity
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/activities [post]
func (OpenAPIDocs) ActivitiesCreate() {}

// AttachmentsList godoc
// @Summary List a record's attachments (Open API)
// @Description Needs the attachments:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param related_type query string true "Related type"
// @Param related_id query int true "Related record ID"
// @Success 200 {array} models.Attachment
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/attachments [get]
func (OpenAPIDocs) AttachmentsList() {}

// UsersList godoc
// @Summary List active staff (Open API)
// @Description id, name, email and role of every active user. Needs the users:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {array} handlers.teamMember
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/users [get]
func (OpenAPIDocs) UsersList() {}

// ReportOutstanding godoc
// @Summary Outstanding balance report (Open API)
// @Description Needs the reports:read (Admin/Sales Manager owner) scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Report rows"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/reports/outstanding-balance [get]
func (OpenAPIDocs) ReportOutstanding() {}

// ReportLeadSource godoc
// @Summary Lead source conversion report (Open API)
// @Description Needs the reports:read (Admin/Sales Manager owner) scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Report rows"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/reports/lead-source-conversion [get]
func (OpenAPIDocs) ReportLeadSource() {}

// ReportSourcePerf godoc
// @Summary Source performance report (Open API)
// @Description Needs the reports:read (Admin/Sales Manager owner) scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Report rows"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/reports/source-performance [get]
func (OpenAPIDocs) ReportSourcePerf() {}

// ReportProjectsRisk godoc
// @Summary Projects at risk report (Open API)
// @Description Needs the reports:read (Admin/Sales Manager owner) scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Report rows"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/reports/projects-at-risk [get]
func (OpenAPIDocs) ReportProjectsRisk() {}

// ReportStalled godoc
// @Summary Stalled deals report (Open API)
// @Description Needs the reports:read (Admin/Sales Manager owner) scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Report rows"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/reports/stalled-deals [get]
func (OpenAPIDocs) ReportStalled() {}

// ReportWinLoss godoc
// @Summary Win/loss reasons report (Open API)
// @Description Needs the reports:read (Admin/Sales Manager owner) scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Report rows"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/reports/win-loss-reasons [get]
func (OpenAPIDocs) ReportWinLoss() {}

// ReportProspectSource godoc
// @Summary Potential customer source conversion report (Open API)
// @Description Needs the reports:read scope. See docs/OPEN_API_GUIDE.md.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Report rows"
// @Failure 401 {object} map[string]interface{} "Missing or invalid X-API-Key"
// @Failure 403 {object} map[string]interface{} "Key lacks the scope, or its owner's role can't do this"
// @Router /open/reports/prospect-source-conversion [get]
func (OpenAPIDocs) ReportProspectSource() {}
