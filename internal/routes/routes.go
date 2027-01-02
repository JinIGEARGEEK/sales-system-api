package routes

import (
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/docs"
	"github.com/igeargeek/sales-system-api/internal/clientip"
	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/handlers"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/registry"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// swaggerUIHTML renders swagger-ui-dist (CDN-hosted, not a Go dependency)
// against the embedded /swagger/doc.json; see docs.JSON's doc for why this
// is a static page instead of the swaggo/fiber-swagger middleware.
const swaggerUIHTML = `<!DOCTYPE html>
<html>
<head>
  <title>Sales System API · Swagger UI</title>
  <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.onload = () => SwaggerUIBundle({ url: "/swagger/doc.json", dom_id: "#swagger-ui" })
  </script>
</body>
</html>`

// Setup registers every route under /api/v1: api-system-spec.md. storage
// backs Quote/Contract/Attachment uploads and the /uploads download route;
// see biz_spec/s3-migration-plan.md and utils.Storage. proxies keys the
// login rate limiter (see internal/clientip).
func Setup(app *fiber.App, db *gorm.DB, cfg *config.Config, storage utils.Storage, proxies *clientip.Resolver) {
	authH := handlers.NewAuthHandler(db, cfg)
	authH.ClientIP = proxies.ClientIP
	userH := handlers.NewUserHandler(db, cfg)
	leadH := handlers.NewLeadHandler(db)
	prospectH := handlers.NewProspectHandler(db)
	companyH := handlers.NewCompanyHandler(db)
	// Official company registry (internal/registry): DBD open data, cached;
	// switched off when DBD_REGISTRY_URL is empty.
	if cfg.DBDRegistryURL != "" {
		registry.SetDefault(registry.NewCached(registry.NewDBD(cfg.DBDRegistryURL)))
	} else {
		registry.SetDefault(nil)
	}
	contactH := handlers.NewContactHandler(db)
	importH := handlers.NewImportHandler(db)
	dealH := handlers.NewDealHandler(db)
	activityH := handlers.NewActivityHandler(db)
	tagH := handlers.NewTagHandler(db)
	quoteH := handlers.NewQuoteHandler(db, storage)
	quoteTemplateH := handlers.NewQuoteTemplateHandler(db)
	paymentH := handlers.NewPaymentHandler(db)
	paymentInstallmentH := handlers.NewPaymentInstallmentHandler(db)
	taskH := handlers.NewTaskHandler(db)
	teamBoardH := handlers.NewTeamBoardHandler(db)
	teamBoardLaneH := handlers.NewTeamBoardLaneHandler(db)
	teamBoardCommentH := handlers.NewTeamBoardCommentHandler(db)
	campaignH := handlers.NewCampaignHandler(db)
	adCampaignH := handlers.NewAdCampaignHandler(db)
	contentH := handlers.NewContentHandler(db)
	marketingResearchH := handlers.NewMarketingResearchHandler(db)
	socialH := handlers.NewSocialHandler(db)
	contractH := handlers.NewContractHandler(db, storage)
	productH := handlers.NewProductHandler(db)
	projectH := handlers.NewProjectHandler(db, storage)
	exportH := handlers.NewExportHandler(db)
	reportH := handlers.NewReportHandler(db)
	auditLogH := handlers.NewAuditLogHandler(db)
	dashboardH := handlers.NewDashboardHandler(db)
	pipelineOverviewH := handlers.NewPipelineOverviewHandler(db)
	attachmentH := handlers.NewAttachmentHandler(db, storage)
	pipelineStageH := handlers.NewPipelineStageHandler(db)
	customFieldH := handlers.NewCustomFieldHandler(db)
	leadSourceH := handlers.NewLeadSourceHandler(db)
	prospectStageH := handlers.NewProspectStageHandler(db)
	leadStageH := handlers.NewLeadStageHandler(db)
	industryOptionH := handlers.NewIndustryOptionHandler(db)
	companySizeOptionH := handlers.NewCompanySizeOptionHandler(db)
	revenueSizeOptionH := handlers.NewRevenueSizeOptionHandler(db)
	jobTitleOptionH := handlers.NewJobTitleOptionHandler(db)
	productCategoryOptionH := handlers.NewProductCategoryOptionHandler(db)
	leadScoringCriteriaH := handlers.NewLeadScoringCriteriaHandler(db)
	leadScoringModelH := handlers.NewLeadScoringModelHandler(db)
	leadEventH := handlers.NewLeadEventHandler(db)
	outcomeH := handlers.NewOutcomeHandler(db)
	notificationRuleH := handlers.NewNotificationRuleHandler(db)
	notificationLogH := handlers.NewNotificationLogHandler(db)
	notificationH := handlers.NewNotificationHandler(db)
	settingsH := handlers.NewSettingsHandler(db, cfg)
	salesTargetH := handlers.NewSalesTargetHandler(db)
	apiKeyH := handlers.NewAPIKeyHandler(db)
	openOptionsH := handlers.NewOpenOptionsHandler(db)
	consentH := handlers.NewConsentHandler(db)
	externalRefH := handlers.NewExternalRefHandler(db)
	briefH := handlers.NewProjectBriefHandler(db)
	estimateH := handlers.NewEstimateHandler(db)
	changeRequestH := handlers.NewChangeRequestHandler(db)
	caseStudyH := handlers.NewCaseStudyHandler(db)
	webhookH := handlers.NewWebhookHandler(db, cfg.WebhookAllowPrivate)

	// /swagger/index.html: browsable OpenAPI docs generated from handler
	// annotations (see docs.JSON's own doc for the regen command). Covers
	// most routes and every /open one (tests/open_api_key_gate_test.go).
	// Development-only: integrators get docs/OPEN_API_GUIDE.md rather than a
	// live UI on the production host. Serves the embedded spec + a CDN-loaded Swagger UI directly
	// (see swaggerUIHTML) rather than depending on swaggo/swag's runtime
	// package; see docs.JSON's doc for why.
	if cfg.AppEnv == "development" {
		app.Get("/swagger/doc.json", func(c *fiber.Ctx) error {
			c.Set("Content-Type", "application/json")
			return c.Send(docs.JSON)
		})
		app.Get("/swagger/*", func(c *fiber.Ctx) error {
			c.Set("Content-Type", "text/html")
			return c.SendString(swaggerUIHTML)
		})
	}

	api := app.Group("/api/v1")

	// Auth: POST /auth/login and /auth/google are the only unauthenticated
	// sign-in routes, so they're what a brute-force credential-stuffing
	// attempt could hit without a token at all. Rate-limit by IP: generous enough for a mistyped password
	// but not for scripted guessing. Behind Railway's edge proxy the socket
	// peer is the proxy, so the key comes from X-Forwarded-For: read only
	// from TRUSTED_PROXIES peers, right to left (see internal/clientip).
	loginLimiter := limiter.New(limiter.Config{
		Max:          10,
		Expiration:   1 * time.Minute,
		KeyGenerator: proxies.ClientIP,
		LimitReached: func(c *fiber.Ctx) error {
			return utils.ErrorResponse(c, fiber.StatusTooManyRequests, "TOO_MANY_REQUESTS", "Too many login attempts. Try again shortly.")
		},
	})
	auth := api.Group("/auth")
	auth.Post("/login", loginLimiter, authH.Login)
	// Sign in with Google: same limiter as /login (both mint tokens without
	// one); /google/config tells the login page whether to show the button.
	auth.Get("/google/config", authH.GoogleConfig)
	auth.Post("/google", loginLimiter, authH.GoogleLogin)

	// Uploaded files (Quote PDFs, signed Contracts, Attachments): Storage.Save
	// returns a root-level "/uploads/<key>" URL (not under /api/v1), so this is
	// registered on app directly rather than inside the authed group below.
	// These are business documents, so require auth, and FileHandler then
	// checks access to the record the file belongs to.
	//
	// Streams through storage.Open rather than fiber's Static/os-backed
	// serving: the backend may be S3 (see utils.Storage), and this keeps the
	// same auth gate in front of a download regardless of where the bytes
	// actually live, matching the "proxy, not presigned URLs" design in
	// biz_spec/s3-migration-plan.md.
	//
	// RequirePasswordChanged too, same as `authed` below: otherwise an
	// account still on an Admin-assigned password could download documents
	// it can't reach through any /api/v1 route yet.
	app.Use("/uploads", middleware.RequireAuth(cfg, db), middleware.RequirePasswordChanged(db, cfg.PasswordLoginEnabled))
	// Access follows the record the file belongs to (handlers.FileHandler).
	app.Get("/uploads/:key", handlers.NewFileHandler(db, storage).Download)

	// Open API: external/integration access to Company, Contact, Project,
	// Product, Prospect, and Lead, plus a read-only Deal payment schedule:
	// the resources partner systems most commonly need to sync (CRM/marketing
	// tool sources of truth, plus the pipeline entities feeding them). Authenticated by X-API-Key
	// (RequireAPIKey) instead of the staff Bearer-JWT flow `authed` below,
	// since a server-to-server caller has no user session to log in as; the
	// key acts as its configured owner_user_id, so these reuse the exact same
	// handler methods `authed`'s own resource groups use (same validation,
	// same created_by/updated_by attribution, same CanWrite ownership rules
	// for Prospect/Lead) rather than duplicating that logic. Deliberately
	// excludes Delete/Trash/Restore/bulk/Convert endpoints and every other
	// resource: scope is create/update/read only (read only for Deal
	// payment schedules).
	//
	// Registered BEFORE `authed` below rather than alongside it: `authed :=
	// api.Group("", middleware.RequireAuth(...), ...)` registers those
	// middlewares as a fiber.Use("/api/v1", ...) catch-all, since fiber
	// matches middleware in registration order against every overlapping
	// path, any route added under `api` AFTER that point (even one not built
	// off the `authed` variable, like this group) would still be forced
	// through RequireAuth's Bearer-JWT check first. Registering this group
	// earlier in the stack keeps it on its own X-API-Key gate only.
	//
	// Rate-limited per key (not per IP, unlike loginLimiter: many
	// integration calls legitimately come from one shared egress IP) so one
	// runaway/misconfigured integration can't exhaust capacity shared with
	// every other key or the staff-facing API.
	//
	// Keyed on the validated API-key ID (CurrentAPIKeyID), not the raw
	// X-API-Key header value, and RequireAPIKey now runs BEFORE this
	// limiter, not after: an unauthenticated caller spraying garbage/random
	// key values would otherwise each mint their own distinct rate-limit
	// bucket (the raw header string) before ever being rejected, an
	// unbounded-memory-growth vector the limiter's own storage has no
	// defense against. Running auth first means every invalid key is
	// rejected with a 401 before it ever reaches the limiter at all; the one
	// case CurrentAPIKeyID can still come back unset (which never actually
	// happens given this ordering) falls back to the raw header so the
	// limiter still has *something* to key on rather than panicking.
	openLimiter := limiter.New(limiter.Config{
		Max:        300,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c *fiber.Ctx) string {
			if keyID, ok := middleware.CurrentAPIKeyID(c); ok {
				return strconv.FormatUint(uint64(keyID), 10)
			}
			return c.Get("X-API-Key")
		},
		LimitReached: func(c *fiber.Ctx) error {
			return utils.ErrorResponse(c, fiber.StatusTooManyRequests, "TOO_MANY_REQUESTS", "Too many requests. Try again shortly.")
		},
	})
	// Bad keys: OPEN_API_KEY_FAILURE_LIMIT (default 20) refused keys per
	// client IP per 10 minutes, then 429 without a database lookup
	// (middleware.APIKeyFailureGuard). 0 turns it off.
	openMiddleware := []fiber.Handler{}
	if cfg.OpenAPIKeyFailureLimit > 0 {
		openMiddleware = append(openMiddleware, middleware.APIKeyFailureGuard(proxies.ClientIP, cfg.OpenAPIKeyFailureLimit, 10*time.Minute))
	}
	openMiddleware = append(openMiddleware, middleware.RequireAPIKey(db), openLimiter, middleware.LogOpenAPIWrites(db))
	open := api.Group("/open", openMiddleware...)

	open.Get("/options", openOptionsH.List)
	open.Get("/me", openOptionsH.Me)

	// Idempotency-Key support (middleware.RequireIdempotency) is only wired
	// onto Create: the endpoint where a client retrying a timed-out call
	// risks a duplicate Company/Contact; List/Get/Update have no such risk
	// (a re-sent Update just re-applies the same full-replace it always
	// would).
	idempotency := middleware.RequireIdempotency(db)

	// Sales-pipeline roles; every role but Operation (Marketing has Sales
	// Rep parity, feature-spec.md FR-CRM-123). Declared ahead of the Open API
	// so an API key owned by an Operation user gets the same 403s on
	// Companies/Contacts/Leads/Prospects/Deals as the staff routes.
	salesPipelineRoles := middleware.RequireRoles(models.SalesPipelineRoles...)
	// managerRoles (Admin/Sales Manager), also declared here for the Open
	// API's /reports, which carry the staff reports' gate.
	managerRoles := middleware.RequireRoles(models.RoleAdmin, models.RoleSalesManager)
	// catalogRoles (Admin/Sales Manager/Marketing): catalog Product writes,
	// staff and /open alike.
	catalogRoles := middleware.RequireRoles(models.ProductCatalogRoles...)
	adminOnly := middleware.RequireRoles(models.RoleAdmin)

	// Official-registry lookups/refreshes (staff and /open alike) each cost a
	// call to a public government API: one shared limiter, keyed by the
	// acting user (an API key acts as its owner), so one person or script
	// can't use up the registry's process-wide request spacing for everyone.
	registryLimiter := limiter.New(limiter.Config{
		Max:        30,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c *fiber.Ctx) string {
			return "registry:" + strconv.FormatUint(uint64(middleware.CurrentUserID(c)), 10)
		},
		LimitReached: func(c *fiber.Ctx) error {
			return utils.ErrorResponse(c, fiber.StatusTooManyRequests, "TOO_MANY_REQUESTS", "Too many registry lookups. Try again shortly.")
		},
	})

	// Every /open route below is gated twice: by the key's scopes
	// (middleware.RequireScope, models.ValidAPIKeyScopes) and by its owner's
	// role, the same gate the matching staff route has. A scope never grants
	// what the owner's role couldn't do in the staff app.
	scope := middleware.RequireScope

	openCompanies := open.Group("/companies", salesPipelineRoles)
	openCompanies.Get("/", scope(models.ScopeCompaniesRead), companyH.List)
	openCompanies.Post("/", scope(models.ScopeCompaniesWrite), idempotency, companyH.Create)
	// Official registry (DBD) lookup by tax ID, with the CRM's existing
	// matches, before /:id.
	openCompanies.Get("/registry-lookup", scope(models.ScopeCompaniesRead), registryLimiter, companyH.RegistryLookup)
	openCompanies.Get("/:id", scope(models.ScopeCompaniesRead), companyH.Get)
	openCompanies.Put("/:id", scope(models.ScopeCompaniesWrite), companyH.Update)
	// The Company's products (CustomerProduct links): what operations
	// delivers and supports.
	openCompanies.Get("/:companyId/products", scope(models.ScopeCustomerProductsRead), productH.ListForCompany)

	openContacts := open.Group("/contacts", salesPipelineRoles)
	openContacts.Get("/", scope(models.ScopeContactsRead), contactH.List)
	openContacts.Post("/", scope(models.ScopeContactsWrite), idempotency, contactH.Create)
	openContacts.Get("/:id", scope(models.ScopeContactsRead), contactH.Get)
	openContacts.Put("/:id", scope(models.ScopeContactsWrite), contactH.Update)
	openContacts.Put("/:id/consent", scope(models.ScopeContactsWrite), consentH.Contact)

	// Projects: List/Update are the same handler methods the staff-facing
	// /projects routes use; Create is a dedicated CreateOpen (company_id in
	// the body instead of a path segment, since there's no company-scoped
	// nesting here). Update is PATCH, matching ProjectHandler.Update's own
	// partial-update semantics (not a full-replace PUT like Company/Contact).
	openProjects := open.Group("/projects")
	openProjects.Get("/", scope(models.ScopeProjectsRead), projectH.List)
	openProjects.Post("/", scope(models.ScopeProjectsWrite), idempotency, projectH.CreateOpen)
	openProjects.Get("/:id", scope(models.ScopeProjectsRead), projectH.Get)
	openProjects.Patch("/:id", scope(models.ScopeProjectsWrite), projectH.Update)

	// Products: List/Create/Update are already top-level (not
	// company-nested), so these reuse the exact same ProductHandler methods
	// the staff-facing /products routes use, same as Company/Contact above.
	openProducts := open.Group("/products")
	openProducts.Get("/", scope(models.ScopeProductsRead), productH.List)
	// Writes carry the staff routes' catalogRoles gate: products:write alone
	// doesn't let a Sales Rep's key edit the catalogue.
	openProducts.Post("/", catalogRoles, scope(models.ScopeProductsWrite), idempotency, productH.Create)
	openProducts.Get("/:id", scope(models.ScopeProductsRead), productH.Get)
	openProducts.Patch("/:id", catalogRoles, scope(models.ScopeProductsWrite), productH.Update)

	// Customer-Product link status (delivery/installation progress), same
	// salesPipelineRoles gate as the staff route.
	open.Patch("/customer-products/:id", salesPipelineRoles, scope(models.ScopeCustomerProductsWrite), productH.UpdateCustomerProduct)

	// Prospects: full List/Create/Get/Update already exist top-level;
	// reused as-is (same CanWrite ownership rule the staff /prospects routes
	// enforce, evaluated against the API key's owner_user_id/role).
	openProspects := open.Group("/prospects", salesPipelineRoles)
	openProspects.Get("/", scope(models.ScopeProspectsRead), prospectH.List)
	openProspects.Post("/", scope(models.ScopeProspectsWrite), idempotency, prospectH.Create)
	openProspects.Get("/:id", scope(models.ScopeProspectsRead), prospectH.Get)
	openProspects.Put("/:id", scope(models.ScopeProspectsWrite), prospectH.Update)
	openProspects.Patch("/:id/status", scope(models.ScopeProspectsWrite), prospectH.UpdateStatus)
	// Convert creates a Lead (and possibly a Company/Contact), so it needs
	// leads:write as well.
	openProspects.Post("/:id/convert", scope(models.ScopeProspectsWrite), scope(models.ScopeLeadsWrite), idempotency, prospectH.Convert)
	openProspects.Put("/:id/consent", scope(models.ScopeProspectsWrite), consentH.Prospect)

	// Leads, same treatment as Prospects above.
	openLeads := open.Group("/leads", salesPipelineRoles)
	openLeads.Get("/", scope(models.ScopeLeadsRead), leadH.List)
	openLeads.Post("/", scope(models.ScopeLeadsWrite), idempotency, leadH.Create)
	// Static routes before "/:id".
	openLeads.Get("/scoring-model", scope(models.ScopeLeadsRead), leadScoringModelH.Get)
	openLeads.Get("/:id", scope(models.ScopeLeadsRead), leadH.Get)
	openLeads.Put("/:id", scope(models.ScopeLeadsWrite), leadH.Update)
	openLeads.Patch("/:id/status", scope(models.ScopeLeadsWrite), leadH.UpdateStatus)
	openLeads.Get("/:id/score-breakdown", scope(models.ScopeLeadsRead), leadH.ScoreBreakdown)
	openLeads.Put("/:id/consent", scope(models.ScopeLeadsWrite), consentH.Lead)
	// A website/marketing tool records a Lead's signals (email opens, page
	// visits, demo requests, ...) for lead scoring.
	openLeads.Post("/:id/events", scope(models.ScopeLeadsWrite), idempotency, leadEventH.CreateFromAPI)

	// Deals: read-only, with their quotes, contracts, payments and payment
	// schedules: what the expense system books costs against and what
	// operations kicks a project off from. Reuses the staff handlers as-is,
	// so their access rules carry over: salesPipelineRoles (Operation keys
	// 403), and the payment schedule's dealForSubResource CanWrite check (a
	// Sales Rep/Marketing key only sees schedules on its own or unassigned
	// Deals).
	openDeals := open.Group("/deals", salesPipelineRoles)
	openDeals.Get("/", scope(models.ScopeDealsRead), dealH.List)
	openDeals.Get("/:id", scope(models.ScopeDealsRead), dealH.Get)
	openDeals.Get("/:dealId/quotes", scope(models.ScopeDealsRead), quoteH.List)
	openDeals.Get("/:dealId/contracts", scope(models.ScopeDealsRead), contractH.List)
	openDeals.Get("/:dealId/payments", scope(models.ScopePaymentsRead), paymentH.List)
	openDeals.Get("/:dealId/payment-installments", scope(models.ScopePaymentsRead, models.ScopePaymentSchedulesRead), paymentInstallmentH.List)
	open.Get("/quotes/:id", salesPipelineRoles, scope(models.ScopeDealsRead), quoteH.Get)

	// Campaigns, Tasks, Activities, Attachments: no role gate, like their
	// staff routes; ownership is checked per record inside the handlers.
	openCampaigns := open.Group("/campaigns")
	openCampaigns.Get("/", scope(models.ScopeCampaignsRead), campaignH.List)
	openCampaigns.Post("/", scope(models.ScopeCampaignsWrite), idempotency, campaignH.Create)
	openCampaigns.Post("/:id/tasks", scope(models.ScopeCampaignsWrite), scope(models.ScopeTasksWrite), idempotency, campaignH.BulkCreateTasks)
	openCampaigns.Get("/:id/progress", scope(models.ScopeCampaignsRead), campaignH.Progress)

	openTasks := open.Group("/tasks")
	openTasks.Get("/", scope(models.ScopeTasksRead), taskH.List)
	openTasks.Post("/", scope(models.ScopeTasksWrite), idempotency, taskH.Create)
	openTasks.Patch("/:id/toggle", scope(models.ScopeTasksWrite), taskH.Toggle)
	openTasks.Patch("/:id", scope(models.ScopeTasksWrite), taskH.Patch)

	openActivities := open.Group("/activities")
	openActivities.Get("/", scope(models.ScopeActivitiesRead), activityH.List)
	openActivities.Post("/", scope(models.ScopeActivitiesWrite), idempotency, activityH.Create)

	open.Get("/attachments", scope(models.ScopeAttachmentsRead), attachmentH.List)

	// Active staff (id, name, email, role) for mapping people across systems.
	open.Get("/users", scope(models.ScopeUsersRead), userH.TeamMembers)

	// Reports: the staff reports' own role gates (managerRoles, or
	// salesPipelineRoles for Prospect-source conversion) plus reports:read.
	openReports := open.Group("/reports", scope(models.ScopeReportsRead))
	openReports.Get("/outstanding-balance", managerRoles, reportH.OutstandingBalance)
	openReports.Get("/lead-source-conversion", managerRoles, reportH.LeadSourceConversion)
	openReports.Get("/source-performance", managerRoles, reportH.SourcePerformance)
	openReports.Get("/projects-at-risk", managerRoles, reportH.ProjectsAtRisk)
	openReports.Get("/stalled-deals", managerRoles, reportH.StalledDeals)
	openReports.Get("/win-loss-reasons", managerRoles, reportH.WinLossReasons)
	openReports.Get("/prospect-source-conversion", salesPipelineRoles, reportH.ProspectSourceConversion)

	// External id mappings; each integration's own ids for CRM records.
	open.Get("/external-refs", scope(models.ScopeExternalRefsRead), externalRefH.List)
	open.Put("/external-refs", scope(models.ScopeExternalRefsWrite), externalRefH.Upsert)
	open.Delete("/external-refs/:id", scope(models.ScopeExternalRefsWrite), externalRefH.Delete)

	authed := api.Group("", middleware.RequireAuth(cfg, db), middleware.RequirePasswordChanged(db, cfg.PasswordLoginEnabled))

	authed.Post("/auth/logout", authH.Logout)
	authed.Get("/auth/me", authH.Me)
	// The rules contract (internal/rulescontract): fixed per build.
	authed.Get("/meta/rules", handlers.Rules)
	authed.Post("/auth/change-password", authH.ChangePassword)

	// Role gates (declared above the Open API group). salesPipelineRoles is
	// every role but Operation. managerRoles (Admin/Sales Manager) guards
	// bulk actions, Trash/Restore, exports, Company/Contact delete and merge,
	// Deal reassign, tag writes and the /reports group. adminOnly guards
	// users, settings and catalogue writes.

	// Users: Admin only, except /team-members.
	users := authed.Group("/users", adminOnly)
	users.Get("/", userH.List)
	users.Post("/", userH.Create)
	// Static routes before "/:id" so e.g. "trash" isn't captured as an id.
	users.Get("/trash", userH.Trash)
	users.Patch("/bulk-activate", userH.BulkActivate)
	users.Patch("/bulk-deactivate", userH.BulkDeactivate)
	users.Get("/:id", userH.Get)
	users.Put("/:id", userH.Update)
	users.Delete("/:id", userH.Delete)
	users.Post("/:id/restore", userH.Restore)
	authed.Get("/team-members", userH.TeamMembers)

	// Leads: salesPipelineRoles on every route except the single-record
	// reads, which stay open so Operation can follow a link to a Lead.
	leads := authed.Group("/leads")
	leads.Get("/", salesPipelineRoles, leadH.List)
	leads.Post("/", salesPipelineRoles, leadH.Create)
	// Static routes before "/:id" so e.g. "trash" isn't captured as an id.
	leads.Get("/status-counts", salesPipelineRoles, leadH.StatusCounts)
	leads.Get("/scoring-model", salesPipelineRoles, leadScoringModelH.Get)
	leads.Get("/trash", managerRoles, leadH.Trash)
	leads.Patch("/bulk-reassign", managerRoles, leadH.BulkReassign)
	leads.Patch("/bulk-tag", managerRoles, leadH.BulkTag)
	leads.Patch("/bulk-archive", managerRoles, leadH.BulkArchive)
	leads.Get("/:id", leadH.Get)
	// Same gating as Get above (no extra role restriction beyond `authed`);
	// this is read-only detail about a Lead a caller can already view.
	leads.Get("/:id/score-breakdown", leadH.ScoreBreakdown)
	// Possible duplicates (same email/phone) among Leads, Contacts and
	// Prospects, "Not a duplicate", and merging duplicate Leads.
	leads.Get("/:id/duplicates", salesPipelineRoles, leadH.Duplicates)
	leads.Post("/:id/duplicates/dismiss", salesPipelineRoles, leadH.DismissDuplicate)
	leads.Post("/:id/merge", managerRoles, leadH.Merge)
	// Marketing/buying signals that feed event-based scoring criteria.
	leads.Get("/:id/events", salesPipelineRoles, leadEventH.List)
	leads.Post("/:id/events", salesPipelineRoles, leadEventH.Create)
	leads.Delete("/:id/events/:eventId", salesPipelineRoles, leadEventH.Delete)
	// Outcome reviews/notes (outcomes.go): why it was Qualified/Disqualified.
	leads.Get("/:id/outcome-reviews", salesPipelineRoles, outcomeH.ListLeadReviews)
	leads.Post("/:id/outcome-reviews", salesPipelineRoles, outcomeH.CreateLeadReview)
	leads.Get("/:id/outcome-notes", salesPipelineRoles, outcomeH.ListLeadNotes)
	leads.Post("/:id/outcome-notes", salesPipelineRoles, outcomeH.CreateLeadNote)
	// The project brief; the Deal this Lead becomes shares it.
	leads.Get("/:id/brief", salesPipelineRoles, briefH.GetForLead)
	leads.Put("/:id/brief", salesPipelineRoles, briefH.SaveForLead)
	leads.Put("/:id", salesPipelineRoles, leadH.Update)
	leads.Patch("/:id", salesPipelineRoles, leadH.Patch)
	// Kanban drag-and-drop's own narrow-PATCH move endpoint (status+position
	// only); see leadH.UpdateStatus's doc comment for why this exists
	// alongside the full-record PUT above.
	leads.Patch("/:id/status", salesPipelineRoles, leadH.UpdateStatus)
	// Marketing consent (PDPA): the same handler as the Open API route; no
	// ownership rule, so whoever hears "stop messaging me" can record it.
	leads.Put("/:id/consent", salesPipelineRoles, consentH.Lead)
	leads.Delete("/:id", salesPipelineRoles, leadH.Delete)
	leads.Post("/:id/convert", salesPipelineRoles, leadH.Convert)
	leads.Post("/:id/restore", managerRoles, leadH.Restore)

	// Prospects: the pre-Lead marketing funnel, owned day-to-day by
	// Marketing; every salesPipelineRoles role reads and writes it.
	prospects := authed.Group("/prospects", salesPipelineRoles)
	prospects.Get("/", prospectH.List)
	prospects.Post("/", prospectH.Create)
	// Static routes before "/:id" so e.g. "trash" isn't captured as an id.
	prospects.Get("/trash", managerRoles, prospectH.Trash)
	prospects.Patch("/bulk-reassign", managerRoles, prospectH.BulkReassign)
	prospects.Patch("/bulk-tag", managerRoles, prospectH.BulkTag)
	prospects.Patch("/bulk-archive", managerRoles, prospectH.BulkArchive)
	prospects.Get("/:id", prospectH.Get)
	prospects.Get("/:id/duplicates", prospectH.Duplicates)
	prospects.Post("/:id/duplicates/dismiss", prospectH.DismissDuplicate)
	prospects.Put("/:id", prospectH.Update)
	prospects.Patch("/:id", prospectH.Patch)
	// Kanban drag-and-drop's own narrow-PATCH move endpoint (status+position
	// only); see prospectH.UpdateStatus's doc comment for why this exists
	// alongside the full-record PUT above.
	prospects.Patch("/:id/status", prospectH.UpdateStatus)
	prospects.Put("/:id/consent", consentH.Prospect)
	prospects.Delete("/:id", prospectH.Delete)
	prospects.Post("/:id/convert", prospectH.Convert)
	prospects.Post("/:id/restore", managerRoles, prospectH.Restore)

	// Companies: salesPipelineRoles (Operation has no access, spec §1.7;
	// its Projects page reads company_name off GET /projects instead).
	companies := authed.Group("/companies", salesPipelineRoles)
	companies.Get("/", companyH.List)
	companies.Post("/", companyH.Create)
	companies.Post("/import", importH.ImportCompanies)
	// The generic import's column-mapped rows (JSON), FR-CRM-014.
	companies.Post("/import/rows", importH.ImportMappedRows)
	// Static routes before "/:id" so e.g. "trash" isn't captured as an id.
	companies.Get("/trash", managerRoles, companyH.Trash)
	// Official registry (DBD) lookup for prefilling the form, before /:id.
	companies.Get("/registry-lookup", registryLimiter, companyH.RegistryLookup)
	companies.Get("/export", managerRoles, exportH.Companies)
	companies.Get("/:id", companyH.Get)
	companies.Put("/:id", companyH.Update)
	companies.Patch("/:id", companyH.Patch)
	companies.Delete("/:id", managerRoles, companyH.Delete)
	companies.Post("/:id/restore", managerRoles, companyH.Restore)
	companies.Post("/:id/merge", managerRoles, companyH.Merge)
	companies.Post("/:id/registry/refresh", registryLimiter, companyH.RefreshRegistry)
	companies.Get("/:companyId/products", productH.ListForCompany)
	companies.Post("/:companyId/products", productH.AddForCompany)
	companies.Get("/:companyId/projects", projectH.ListForCompany)
	companies.Post("/:companyId/projects", projectH.Create)

	// Contacts, same gates as Companies.
	contacts := authed.Group("/contacts", salesPipelineRoles)
	contacts.Get("/", contactH.List)
	contacts.Post("/", contactH.Create)
	contacts.Post("/import", importH.ImportContacts)
	// Static routes before "/:id" so e.g. "trash" isn't captured as an id.
	contacts.Get("/trash", managerRoles, contactH.Trash)
	contacts.Get("/export", managerRoles, exportH.Contacts)
	contacts.Get("/:id", contactH.Get)
	contacts.Get("/:id/duplicates", contactH.Duplicates)
	contacts.Post("/:id/duplicates/dismiss", contactH.DismissDuplicate)
	contacts.Put("/:id", contactH.Update)
	contacts.Patch("/:id", contactH.Patch)
	contacts.Put("/:id/consent", consentH.Contact)
	contacts.Delete("/:id", managerRoles, contactH.Delete)
	contacts.Post("/:id/restore", managerRoles, contactH.Restore)
	contacts.Post("/:id/merge", managerRoles, contactH.Merge)

	// Deals: salesPipelineRoles, including every Quote/Payment/Contract
	// sub-resource nested under a Deal (Operation has no access, spec §1.7).
	deals := authed.Group("/deals", salesPipelineRoles)
	deals.Get("/", dealH.List)
	deals.Post("/", dealH.Create)
	// Static routes before "/:id" so e.g. "trash" isn't captured as an id.
	deals.Get("/trash", managerRoles, dealH.Trash)
	deals.Patch("/bulk-reassign", managerRoles, dealH.BulkReassign)
	deals.Patch("/bulk-tag", managerRoles, dealH.BulkTag)
	deals.Patch("/bulk-archive", managerRoles, dealH.BulkArchive)
	deals.Get("/export", managerRoles, exportH.Deals)
	deals.Get("/:id", dealH.Get)
	deals.Put("/:id", dealH.Update)
	deals.Patch("/:id", dealH.Patch)
	deals.Delete("/:id", dealH.Delete)
	deals.Patch("/:id/stage", dealH.UpdateStage)
	deals.Patch("/:id/reassign", managerRoles, dealH.Reassign)
	deals.Post("/:id/restore", managerRoles, dealH.Restore)
	// Outcome reviews/notes (outcomes.go): why it was Won/Lost.
	deals.Get("/:id/outcome-reviews", outcomeH.ListDealReviews)
	deals.Post("/:id/outcome-reviews", outcomeH.CreateDealReview)
	deals.Get("/:id/outcome-notes", outcomeH.ListDealNotes)
	deals.Post("/:id/outcome-notes", outcomeH.CreateDealNote)
	deals.Get("/:dealId/quotes", quoteH.List)
	deals.Post("/:dealId/quotes", quoteH.Create)
	deals.Post("/:dealId/quotes/upload", quoteH.Upload)
	deals.Get("/:dealId/payments", paymentH.List)
	deals.Post("/:dealId/payments", paymentH.Create)
	deals.Get("/:dealId/payment-installments", paymentInstallmentH.List)
	deals.Post("/:dealId/payment-installments", paymentInstallmentH.Create)
	deals.Post("/:dealId/payment-installments/bulk", paymentInstallmentH.BulkCreate)
	deals.Get("/:dealId/contracts", contractH.List)
	deals.Post("/:dealId/contracts", contractH.Create)
	// Scoping (api-system-spec.md §7.11): brief, estimate, matching case
	// studies, and extra scope once the Deal is Won.
	deals.Get("/:id/brief", briefH.GetForDeal)
	deals.Put("/:id/brief", briefH.SaveForDeal)
	deals.Get("/:id/estimate", estimateH.Get)
	deals.Put("/:id/estimate", estimateH.Save)
	deals.Get("/:id/case-studies", caseStudyH.ForDeal)
	deals.Get("/:dealId/change-requests", changeRequestH.List)
	deals.Post("/:dealId/change-requests", changeRequestH.Create)

	// Activities
	activities := authed.Group("/activities")
	activities.Get("/", activityH.List)
	activities.Post("/", activityH.Create)
	activities.Put("/:id", activityH.Update)
	activities.Delete("/:id", activityH.Delete)

	// Attachments: Sales/Admin can upload (not Operation). List requires a
	// related_type+related_id and checks the caller can read that record, and
	// Create that they can write it (attachmentParentAccess); Delete's
	// own-uploader-or-manager check is field-level inside the handler
	// (mirrors Activity's CanWrite pattern).
	attachments := authed.Group("/attachments")
	attachments.Get("/", attachmentH.List)
	// Operation only onto a Project (checked in Create).
	attachments.Post("/", middleware.RequireRoles(models.AttachmentUploadRoles...), attachmentH.Create)
	attachments.Delete("/:id", attachmentH.Delete)

	// Tags: shared taxonomy used across Companies/Deals/Contacts; List stays
	// open to every authenticated role (tag pickers need it), but writes are
	// Admin/Sales-Manager only (managerRoles): a Sales Rep renaming or
	// deactivating a shared tag would silently break filtering/reporting for
	// everyone else, the same reasoning PipelineStage/LeadSource are gated on.
	tags := authed.Group("/tags")
	tags.Get("/", tagH.List)
	tags.Post("/", managerRoles, tagH.Create)
	tags.Put("/:id", managerRoles, tagH.Update)
	tags.Delete("/:id", managerRoles, tagH.Delete)

	// Quote Templates, same salesPipelineRoles access as the deals group
	// above (self-serve for any Sales role, not an Admin-curated library).
	quoteTemplates := authed.Group("/quote-templates", salesPipelineRoles)
	quoteTemplates.Get("/", quoteTemplateH.List)
	quoteTemplates.Post("/", quoteTemplateH.Create)
	quoteTemplates.Delete("/:id", quoteTemplateH.Delete)

	// Quotes / Payments / Contracts (top-level, non-nested routes): the same
	// salesPipelineRoles gate as the /deals sub-resources they belong to
	// (Operation has no Deal access). Search before "/:id".
	authed.Get("/quotes", salesPipelineRoles, quoteH.Search)
	authed.Get("/quotes/:id", salesPipelineRoles, quoteH.Get)
	authed.Put("/quotes/:id", salesPipelineRoles, quoteH.Update)
	authed.Delete("/quotes/:id", salesPipelineRoles, quoteH.Delete)
	authed.Get("/quotes/:id/export-pdf", salesPipelineRoles, quoteH.ExportPDF)
	authed.Post("/quotes/:id/duplicate", salesPipelineRoles, quoteH.Duplicate)
	// Payments CSV: Admin/Sales Manager, like the other exports. Before
	// "/payments/:id".
	authed.Get("/payments/export", managerRoles, exportH.Payments)
	authed.Put("/payments/:id", salesPipelineRoles, paymentH.Update)
	authed.Delete("/payments/:id", salesPipelineRoles, paymentH.Delete)
	authed.Put("/payment-installments/:id", salesPipelineRoles, paymentInstallmentH.Update)
	authed.Delete("/payment-installments/:id", salesPipelineRoles, paymentInstallmentH.Delete)
	authed.Patch("/change-requests/:id", salesPipelineRoles, changeRequestH.Patch)
	authed.Delete("/change-requests/:id", salesPipelineRoles, changeRequestH.Delete)
	authed.Post("/change-requests/:id/approve", salesPipelineRoles, changeRequestH.Approve)
	authed.Post("/change-requests/:id/cancel", managerRoles, changeRequestH.Cancel)
	// The rate card estimates are priced from. day_cost is null for anyone
	// but a manager.
	authed.Get("/estimate-roles", salesPipelineRoles, estimateH.ListRoles)
	authed.Post("/estimate-roles", adminOnly, estimateH.CreateRole)
	authed.Patch("/estimate-roles/:id", adminOnly, estimateH.PatchRole)
	authed.Put("/contracts/:id", salesPipelineRoles, contractH.Update)
	authed.Post("/contracts/:id/upload", salesPipelineRoles, contractH.Upload)
	authed.Get("/contracts/:id/export-pdf", salesPipelineRoles, contractH.ExportPDF)
	// A Deal's or Lead's outcome review/note by its own id; permission is
	// checked against the parent record in the handler.
	authed.Put("/outcome-reviews/:id", salesPipelineRoles, outcomeH.UpdateReview)
	authed.Put("/outcome-notes/:id", salesPipelineRoles, outcomeH.UpdateNote)
	authed.Delete("/outcome-notes/:id", salesPipelineRoles, outcomeH.DeleteNote)

	// Tasks
	tasks := authed.Group("/tasks")
	tasks.Get("/", taskH.List)
	tasks.Post("/", taskH.Create)
	// Not managerRoles-gated like Deals'/Leads' bulk endpoints: ownership is
	// enforced per row inside the handlers instead (CanWrite), same as
	// Toggle/Delete below, since a Sales Rep bulk-acting on their own tasks
	// is the primary use case for a personal task list.
	tasks.Patch("/bulk-mark-done", taskH.BulkMarkDone)
	tasks.Patch("/bulk-reassign", taskH.BulkReassign)
	tasks.Patch("/:id/toggle", taskH.Toggle)
	tasks.Patch("/:id", taskH.Patch)
	tasks.Delete("/:id", taskH.Delete)

	// Team Board: standalone team Kanban, open to every authenticated role
	// (delete is creator/manager, checked in the handler).
	authed.Get("/team-board/lanes", teamBoardLaneH.ListActive)
	authed.Get("/team-board/labels", teamBoardH.Labels)
	authed.Put("/team-board/comments/:id", teamBoardCommentH.Update)
	authed.Delete("/team-board/comments/:id", teamBoardCommentH.Delete)
	teamBoard := authed.Group("/team-board/cards")
	teamBoard.Get("/", teamBoardH.List)
	teamBoard.Post("/", teamBoardH.Create)
	// Static routes before "/:id" so "trash" isn't captured as an id.
	teamBoard.Get("/trash", managerRoles, teamBoardH.Trash)
	teamBoard.Get("/:id", teamBoardH.Get)
	teamBoard.Patch("/:id/move", teamBoardH.Move)
	teamBoard.Get("/:id/comments", teamBoardCommentH.List)
	teamBoard.Post("/:id/comments", teamBoardCommentH.Create)
	teamBoard.Get("/:id/history", teamBoardH.History)
	teamBoard.Post("/:id/restore", managerRoles, teamBoardH.Restore)
	teamBoard.Patch("/:id", teamBoardH.Patch)
	teamBoard.Delete("/:id", teamBoardH.Delete)

	// Campaigns: named, typed batches of outreach (e.g. dormant-company
	// win-back) that group Tasks via Task.campaign_id. Deliberately not
	// role-gated, same as the /tasks group above and for the same reason:
	// BulkCreateTasks enforces ownership per assignee via CanWrite rather
	// than restricting who may launch a campaign, since both Sales and
	// Marketing (via the guided /crm/campaigns/new flow) are meant to
	// self-serve this.
	campaigns := authed.Group("/campaigns")
	campaigns.Get("/", campaignH.List)
	campaigns.Post("/", campaignH.Create)
	campaigns.Post("/:id/tasks", campaignH.BulkCreateTasks)
	campaigns.Get("/:id/progress", campaignH.Progress)

	// Ad campaigns (paid ads) and their monthly spend: read by the Sales
	// roles (record forms pick one), written by Admin/Sales Manager/
	// Marketing. Operation: neither. Not on the Open API.
	adCampaignRead := middleware.RequireRoles(models.AdCampaignReadRoles...)
	adCampaignWrite := middleware.RequireRoles(models.AdCampaignWriteRoles...)
	adCampaigns := authed.Group("/ad-campaigns")
	adCampaigns.Get("/", adCampaignRead, adCampaignH.List)
	adCampaigns.Post("/", adCampaignWrite, adCampaignH.Create)
	// Static route before "/:id".
	adCampaigns.Post("/spend/import", adCampaignWrite, adCampaignH.ImportSpend)
	adCampaigns.Get("/:id", adCampaignRead, adCampaignH.Get)
	adCampaigns.Put("/:id", adCampaignWrite, adCampaignH.Update)
	adCampaigns.Delete("/:id", adCampaignWrite, adCampaignH.Delete)
	adCampaigns.Put("/:id/spend", adCampaignWrite, adCampaignH.UpsertSpend)
	adCampaigns.Delete("/:id/spend/:month", adCampaignWrite, adCampaignH.DeleteSpend)

	// Marketing mode (api-system-spec.md §7.10). The content board is also
	// open to Operation, who edit only their own cards (checked in Patch), and
	// Sales Reps get a few routes of their own; everything else is the
	// marketing roles'. Not on the Open API.
	marketingRoles := middleware.RequireRoles(models.MarketingRoles...)
	contentRoles := middleware.RequireRoles(models.MarketingContentRoles...)
	marketing := authed.Group("/marketing")
	marketing.Get("/contents", contentRoles, contentH.List)
	marketing.Post("/contents", marketingRoles, contentH.Create)
	marketing.Get("/contents/:id", contentRoles, contentH.Get)
	marketing.Patch("/contents/:id", contentRoles, contentH.Patch)
	marketing.Delete("/contents/:id", marketingRoles, contentH.Delete)
	marketing.Get("/contents/:id/history", contentRoles, contentH.History)
	marketing.Put("/contents/:id/schedule", marketingRoles, contentH.Schedule)
	marketing.Delete("/contents/:id/schedule", marketingRoles, contentH.CancelSchedule)
	marketing.Patch("/posts/:id", marketingRoles, contentH.PatchPost)
	marketing.Put("/posts/:id/results", marketingRoles, contentH.SaveResults)
	// What Sales uses of marketing mode: send an idea in, find posts to pass
	// on, and say which post brought a customer.
	marketing.Get("/idea-requests", salesPipelineRoles, contentH.ListIdeaRequests)
	marketing.Post("/idea-requests", salesPipelineRoles, contentH.CreateIdeaRequest)
	marketing.Get("/shared-content", salesPipelineRoles, contentH.SharedContent)
	marketing.Get("/post-options", salesPipelineRoles, contentH.PostOptions)
	// What Sales did with what Marketing brought in.
	marketing.Get("/handover", marketingRoles, contentH.Handover)
	marketing.Get("/content-leads", marketingRoles, contentH.ContentLeads)
	marketing.Get("/settings", contentRoles, contentH.GetSettings)
	marketing.Put("/settings", marketingRoles, contentH.UpdateSettings)
	marketing.Get("/insights", marketingRoles, socialH.Insights)
	marketing.Get("/social-posts", marketingRoles, socialH.ListPosts)
	marketing.Post("/social-posts", marketingRoles, socialH.CreatePost)
	marketing.Post("/social-posts/import", marketingRoles, socialH.ImportPosts)
	marketing.Patch("/social-posts/:id", marketingRoles, socialH.PatchPost)
	marketing.Delete("/social-posts/:id", marketingRoles, socialH.DeletePost)
	marketing.Get("/social-stats", marketingRoles, socialH.ListStats)
	marketing.Put("/social-stats", marketingRoles, socialH.UpsertStat)
	marketing.Post("/social-stats/import", marketingRoles, socialH.ImportStats)
	marketing.Delete("/social-stats/:id", marketingRoles, socialH.DeleteStat)
	marketing.Get("/competitors", marketingRoles, marketingResearchH.ListCompetitors)
	marketing.Post("/competitors", marketingRoles, marketingResearchH.CreateCompetitor)
	marketing.Patch("/competitors/:id", marketingRoles, marketingResearchH.PatchCompetitor)
	marketing.Delete("/competitors/:id", marketingRoles, marketingResearchH.DeleteCompetitor)
	marketing.Get("/trends", marketingRoles, marketingResearchH.ListTrends)
	marketing.Post("/trends", marketingRoles, marketingResearchH.CreateTrend)
	marketing.Patch("/trends/:id", marketingRoles, marketingResearchH.PatchTrend)
	marketing.Delete("/trends/:id", marketingRoles, marketingResearchH.DeleteTrend)
	marketing.Get("/hooks", marketingRoles, marketingResearchH.Hooks)
	marketing.Post("/hooks", marketingRoles, marketingResearchH.CreateHook)
	marketing.Delete("/hooks/:id", marketingRoles, marketingResearchH.DeleteHook)

	// Case studies: kept by the marketing roles, read by everyone who sells.
	caseStudies := authed.Group("/case-studies")
	caseStudies.Get("/", salesPipelineRoles, caseStudyH.List)
	caseStudies.Post("/", marketingRoles, caseStudyH.Create)
	caseStudies.Patch("/:id", marketingRoles, caseStudyH.Patch)
	caseStudies.Delete("/:id", marketingRoles, caseStudyH.Delete)

	// Products: catalog writes are Admin/Sales Manager/Marketing
	// (models.ProductCatalogRoles; Admin only until 2026-12-05). List is open
	// to every role, since Deal/Quote line-item forms need the catalog.
	products := authed.Group("/products")
	products.Get("/", productH.List)
	products.Post("/", catalogRoles, productH.Create)
	products.Get("/export", managerRoles, exportH.Products)
	products.Patch("/:id", catalogRoles, productH.Update)
	products.Patch("/:id/deactivate", catalogRoles, productH.Deactivate)

	// Customer-Product link: salesPipelineRoles, same as AddForCompany.
	authed.Patch("/customer-products/:id", salesPipelineRoles, productH.UpdateCustomerProduct)

	// Projects: field-level RBAC enforced inside the handler.
	authed.Get("/projects", projectH.List)
	authed.Get("/projects/export", managerRoles, exportH.Projects)
	authed.Patch("/projects/:id", projectH.Update)
	// Closing a job (note + evidence): Sales roles and Operation.
	authed.Post("/projects/:id/complete", middleware.RequireRoles(models.ProjectCloseRoles...), projectH.Complete)

	// Ad performance: Admin/Sales Manager/Marketing. Registered before the
	// managerRoles /reports group: that group's gate is prefix middleware
	// and would 403 Marketing otherwise.
	adReportRoles := middleware.RequireRoles(models.AdReportRoles...)
	// Marketing's own funnel report: deliberately NOT under the `reports`
	// group below (Sales Manager/Admin only): Marketing has no access to any
	// Deal/Lead-derived report, but does need visibility into its own
	// Prospect-source conversion, the one funnel it actually owns. Sales Rep
	// is included too: the same salesPipelineRoles as /prospects. Registered
	// BEFORE that group: its managerRoles middleware covers every /reports/*
	// path registered after it, which 403'd Marketing here until 2026-12-05.
	authed.Get("/reports/prospect-source-conversion", salesPipelineRoles, reportH.ProspectSourceConversion)
	authed.Get("/reports/prospect-source-conversion/export", salesPipelineRoles, reportH.ProspectSourceConversionExport)
	authed.Get("/reports/ad-performance", adReportRoles, reportH.AdPerformance)
	authed.Get("/reports/ad-performance/export", adReportRoles, reportH.AdPerformanceExport)
	authed.Get("/reports/ad-performance/monthly", adReportRoles, reportH.AdPerformanceMonthly)

	// Reports: Sales Manager/Admin only.
	reports := authed.Group("/reports", managerRoles)
	reports.Get("/lead-source-conversion", reportH.LeadSourceConversion)
	reports.Get("/lead-source-conversion/export", reportH.LeadSourceConversionExport)
	reports.Get("/source-performance", reportH.SourcePerformance)
	reports.Get("/source-performance/export", reportH.SourcePerformanceExport)
	reports.Get("/top-referrers", reportH.TopReferrers)
	reports.Get("/top-referrers/export", reportH.TopReferrersExport)
	reports.Get("/customers-by-product-status", reportH.CustomersByProductStatus)
	reports.Get("/customers-by-product-status/export", reportH.CustomersByProductStatusExport)
	reports.Get("/win-loss-reasons", reportH.WinLossReasons)
	reports.Get("/win-loss-reasons/export", reportH.WinLossReasonsExport)
	reports.Get("/outcomes", reportH.Outcomes)
	reports.Get("/outcome-competitors", reportH.OutcomeCompetitors)
	reports.Get("/stalled-deals", reportH.StalledDeals)
	reports.Get("/stalled-deals/export", reportH.StalledDealsExport)
	reports.Get("/outstanding-balance", reportH.OutstandingBalance)
	reports.Get("/outstanding-balance/export", reportH.OutstandingBalanceExport)
	reports.Get("/quotes-expiring-soon", reportH.QuotesExpiringSoon)
	reports.Get("/quotes-expiring-soon/export", reportH.QuotesExpiringSoonExport)
	reports.Get("/contracts-stuck", reportH.ContractsStuck)
	reports.Get("/contracts-stuck/export", reportH.ContractsStuckExport)
	reports.Get("/projects-at-risk", reportH.ProjectsAtRisk)
	reports.Get("/projects-at-risk/export", reportH.ProjectsAtRiskExport)
	reports.Get("/sales-cycle", reportH.SalesCycle)

	// Audit log: read-only (NFR-007). Full/unrestricted browsing (any
	// entity_type, actor_id, date range) stays Admin-only; List itself
	// further restricts non-Admin callers to a fixed slice of Deal history
	// (entity_type=deal) (see its own comment) so Sales Rep/Sales Manager
	// can pull that in as read-only context on the Activities/Deal-detail
	// pages without gaining the Admin audit viewer's full reach. Sales
	// Manager's slice is wider than Sales Rep's (also includes
	// reassigned/bulk_reassigned, for the Deal detail page's Owner History
	// card: FR-CRM-025/M-8).
	authed.Get("/audit-log", salesPipelineRoles, auditLogH.List)

	// Admin config option lists (pipeline stages, lead/prospect sources,
	// prospect stages, industries, sizes, job titles, product categories):
	// writes are Admin only; List is open to every authenticated role, since
	// every role's create/edit forms, filters and the Dashboard read them
	// for their dropdowns.
	authed.Get("/admin/pipeline-stages", pipelineStageH.List)
	pipelineStages := authed.Group("/admin/pipeline-stages", adminOnly)
	pipelineStages.Post("/", pipelineStageH.Create)
	pipelineStages.Patch("/:id", pipelineStageH.Update)
	pipelineStages.Delete("/:id", pipelineStageH.Delete)

	authed.Get("/admin/lead-sources", leadSourceH.List)
	leadSources := authed.Group("/admin/lead-sources", adminOnly)
	leadSources.Post("/", leadSourceH.Create)
	leadSources.Patch("/:id", leadSourceH.Update)
	leadSources.Delete("/:id", leadSourceH.Delete)

	// Prospect stages: Marketing's working stages ("Converted" isn't in
	// this table; see ProspectStage's doc).
	authed.Get("/admin/prospect-stages", prospectStageH.List)
	prospectStages := authed.Group("/admin/prospect-stages", adminOnly)
	prospectStages.Post("/", prospectStageH.Create)
	prospectStages.Patch("/:id", prospectStageH.Update)
	prospectStages.Delete("/:id", prospectStageH.Delete)

	// Lead statuses: Admin-configurable (see LeadStage's doc); the list is
	// open to every role since Lead forms and boards need it.
	authed.Get("/admin/lead-stages", leadStageH.List)
	leadStages := authed.Group("/admin/lead-stages", adminOnly)
	leadStages.Post("/", leadStageH.Create)
	leadStages.Patch("/:id", leadStageH.Update)
	leadStages.Delete("/:id", leadStageH.Delete)

	// Team Board lanes: Admin-configurable like the Lead statuses; GET
	// /team-board/lanes (every role) is the board's own list.
	authed.Get("/admin/team-board-lanes", teamBoardLaneH.List)
	teamBoardLanes := authed.Group("/admin/team-board-lanes", adminOnly)
	teamBoardLanes.Post("/", teamBoardLaneH.Create)
	teamBoardLanes.Put("/:id", teamBoardLaneH.Update)
	teamBoardLanes.Patch("/:id", teamBoardLaneH.Update)
	teamBoardLanes.Delete("/:id", teamBoardLaneH.Delete)

	// Company industry / size / revenue size.
	authed.Get("/admin/industries", industryOptionH.List)
	industries := authed.Group("/admin/industries", adminOnly)
	industries.Post("/", industryOptionH.Create)
	industries.Patch("/:id", industryOptionH.Update)
	industries.Delete("/:id", industryOptionH.Delete)

	authed.Get("/admin/company-sizes", companySizeOptionH.List)
	companySizes := authed.Group("/admin/company-sizes", adminOnly)
	companySizes.Post("/", companySizeOptionH.Create)
	companySizes.Patch("/:id", companySizeOptionH.Update)
	companySizes.Delete("/:id", companySizeOptionH.Delete)

	authed.Get("/admin/revenue-sizes", revenueSizeOptionH.List)
	revenueSizes := authed.Group("/admin/revenue-sizes", adminOnly)
	revenueSizes.Post("/", revenueSizeOptionH.Create)
	revenueSizes.Patch("/:id", revenueSizeOptionH.Update)
	revenueSizes.Delete("/:id", revenueSizeOptionH.Delete)

	// Contact job titles.
	authed.Get("/admin/job-titles", jobTitleOptionH.List)
	jobTitles := authed.Group("/admin/job-titles", adminOnly)
	jobTitles.Post("/", jobTitleOptionH.Create)
	jobTitles.Patch("/:id", jobTitleOptionH.Update)
	jobTitles.Delete("/:id", jobTitleOptionH.Delete)

	// Product categories (the Projects page's Products tab, open to every
	// role including Operation, reads this).
	authed.Get("/admin/product-categories", productCategoryOptionH.List)
	productCategories := authed.Group("/admin/product-categories", adminOnly)
	productCategories.Post("/", productCategoryOptionH.Create)
	productCategories.Patch("/:id", productCategoryOptionH.Update)
	productCategories.Delete("/:id", productCategoryOptionH.Delete)

	// Custom field definitions for Deals/Companies/Contacts (FR-CRM-081):
	// List open to every role (forms render them), writes Admin only.
	authed.Get("/admin/custom-fields", customFieldH.List)
	customFields := authed.Group("/admin/custom-fields", adminOnly)
	customFields.Post("/", customFieldH.Create)
	customFields.Patch("/:id", customFieldH.Update)
	customFields.Delete("/:id", customFieldH.Delete)

	// Lead scoring criteria: Admin-only config, FR-CRM-006.
	leadScoringCriteria := authed.Group("/admin/lead-scoring-criteria", adminOnly)
	leadScoringCriteria.Get("/", leadScoringCriteriaH.List)
	leadScoringCriteria.Post("/", leadScoringCriteriaH.Create)
	leadScoringCriteria.Patch("/:id", leadScoringCriteriaH.Update)
	leadScoringCriteria.Delete("/:id", leadScoringCriteriaH.Delete)
	// The score's caps, Recency window and MQL threshold as one full PUT.
	authed.Put("/admin/lead-scoring-model", adminOnly, leadScoringModelH.Update)

	// Workflow notification rules: Admin-only config, FR-CRM-100/101/102.
	notificationRules := authed.Group("/admin/notification-rules", adminOnly)
	notificationRules.Get("/", notificationRuleH.List)
	notificationRules.Post("/", notificationRuleH.Create)
	notificationRules.Patch("/:id", notificationRuleH.Update)
	notificationRules.Delete("/:id", notificationRuleH.Delete)

	// Recent rule firings, in-app: any authenticated role; per-row CanWrite
	// scoping happens inside the handler, not via adminOnly/RequireRoles.
	authed.Get("/notification-log", notificationLogH.List)

	// The caller's own in-app notifications (top-bar bell): task due/overdue
	// reminders and @mentions: any authenticated role, every route acts on
	// the caller's rows only. read-all before /:id/read so it isn't an id.
	notifications := authed.Group("/notifications")
	notifications.Get("/", notificationH.List)
	notifications.Get("/unread-count", notificationH.UnreadCount)
	notifications.Patch("/read-all", notificationH.MarkAllRead)
	notifications.Patch("/:id/read", notificationH.MarkRead)

	// App settings (e.g. quarterly sales quota): Admin-only to configure,
	// FR-CRM-058. Get is opened to salesPipelineRoles (not adminOnly) so a
	// Sales Rep's Deal page can read require_signed_contract_before_won and
	// warn before they hit the 422 blocking Won, same "reads open, writes
	// gated" split Tags/PipelineStage already use.
	settings := authed.Group("/admin/settings")
	settings.Get("/", salesPipelineRoles, settingsH.Get)
	settings.Patch("/", adminOnly, settingsH.Update)
	// Weekly digest (FR-CRM-123): preview what Monday's email would say, or
	// send it to yourself; the schedule itself is notifier.StartWeeklyDigest.
	authed.Get("/admin/weekly-digest/preview", adminOnly, settingsH.WeeklyDigestPreview)
	authed.Post("/admin/weekly-digest/test", adminOnly, settingsH.SendWeeklyDigestTest)

	// Per-quarter/per-year sales targets: Admin-only config, FR-CRM-092.
	// Overrides AppSettings.QuarterlySalesTarget/4 for a specific period.
	salesTargets := authed.Group("/admin/sales-targets", adminOnly)
	salesTargets.Get("/", salesTargetH.List)
	salesTargets.Post("/", salesTargetH.Create)
	salesTargets.Patch("/:id", salesTargetH.Update)
	salesTargets.Delete("/:id", salesTargetH.Delete)

	// API keys: Admin-only, credentials for the /open/* integration group
	// below (middleware.RequireAPIKey). Revoke rather than Delete: keeping the
	// row (IsActive=false) preserves who created/revoked it, matching the
	// soft-delete convention elsewhere instead of losing that audit trail.
	apiKeys := authed.Group("/admin/api-keys", adminOnly)
	apiKeys.Get("/", apiKeyH.List)
	apiKeys.Post("/", apiKeyH.Create)
	// Static before "/:id".
	apiKeys.Get("/scopes", apiKeyH.Scopes)
	apiKeys.Post("/:id/revoke", apiKeyH.Revoke)
	apiKeys.Put("/:id/scopes", apiKeyH.UpdateScopes)
	apiKeys.Get("/:id/logs", apiKeyH.Logs)

	// Outbound webhooks: Admin-only, like API keys: tell the expense,
	// marketing and operations systems about CRM changes as they happen.
	webhookAdmin := authed.Group("/admin/webhooks", adminOnly)
	webhookAdmin.Get("/", webhookH.List)
	webhookAdmin.Post("/", webhookH.Create)
	webhookAdmin.Get("/events", webhookH.Events)
	webhookAdmin.Patch("/:id", webhookH.Update)
	webhookAdmin.Delete("/:id", webhookH.Delete)
	webhookAdmin.Post("/:id/rotate-secret", webhookH.RotateSecret)
	webhookAdmin.Post("/:id/test", webhookH.Test)
	webhookAdmin.Get("/:id/deliveries", webhookH.Deliveries)
	webhookAdmin.Post("/:id/deliveries/:deliveryId/redeliver", webhookH.Redeliver)

	// Dashboard
	authed.Get("/dashboard/summary", dashboardH.Summary)
	// Marketing's own dashboard tab (FR-CRM-107), not role-gated at the
	// route, same as the Deal-centric summary above; the frontend decides
	// which role sees which tab.
	authed.Get("/dashboard/prospect-summary", dashboardH.ProspectSummary)
	// Lead stats for the Sales tab, same "not role-gated, frontend decides"
	// convention as the two dashboard routes above.
	authed.Get("/dashboard/lead-summary", dashboardH.LeadSummary)

	// Overview Pipeline (FR-CRM-123): Prospect/Lead/Deal lanes plus the
	// period summary strip in one payload. Same salesPipelineRoles gate as
	// the Lead/Deal routes it reads from (Operation has no access).
	authed.Get("/pipeline/overview", salesPipelineRoles, pipelineOverviewH.Overview)
	// Forecast accuracy history (Commit/Best Case/Pipeline forecast rigor),
	// same "not role-gated, frontend decides" convention as the routes above.
	authed.Get("/dashboard/forecast-accuracy", dashboardH.ForecastAccuracy)
}
