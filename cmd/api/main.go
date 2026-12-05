// Package main is the sales-system-api server entrypoint.
//
// @title Sales System API
// @version 1.0
// @description CRM/sales-pipeline API. Covers most staff routes and every
// @description /open/* (X-API-Key) route — tests/open_api_key_gate_test.go fails
// @description when an /open route is missing here. biz_spec/api-system-spec.md
// @description stays the complete contract. Run `go run github.com/swaggo/swag/cmd/swag@v1.16.6
// @description init -g cmd/api/main.go -o docs --parseDependency --parseInternal` from the
// @description repo root to regenerate docs/ after editing annotations (the two flags are
// @description required to resolve gorm.DeletedAt across package boundaries).
// @BasePath /api/v1
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Bearer JWT, e.g. "Bearer <token>".
// @securityDefinitions.apikey ApiKeyAuth
// @in header
// @name X-API-Key
// @description Open API key for the /open/* routes (docs/OPEN_API_GUIDE.md).
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	// Embedded zoneinfo, so TZ (e.g. Asia/Bangkok, set in the Dockerfile)
	// works on the alpine image, which ships none.
	_ "time/tzdata"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/igeargeek/sales-system-api/internal/clientip"
	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/database"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/notifier"
	"github.com/igeargeek/sales-system-api/internal/server"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

func main() {
	// Maintenance subcommands run instead of the server.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "storage-cleanup":
			os.Exit(runStorageCleanup(os.Args[2:]))
		case "storage-backup":
			os.Exit(runStorageBackup(os.Args[2:]))
		}
	}

	cfg := config.Load()

	// An unset APP_ENV defaults to "development" (config.Load), which skips
	// the production checks below — warn rather than fail, so a deployment
	// that never set it isn't turned into an outage.
	if _, appEnvSet := os.LookupEnv("APP_ENV"); !appEnvSet {
		log.Println("WARNING: APP_ENV is not set — defaulting to \"development\", which skips the JWT_SECRET/CORS_ORIGINS production checks below. Set APP_ENV explicitly if this is a real deployment.")
	}

	// Deny-by-default: only the explicit "development" env may run with the
	// placeholder secret/wildcard CORS, so a misspelled APP_ENV (e.g. "prod")
	// fails closed rather than booting with a guessable JWT secret.
	if cfg.AppEnv != "development" {
		if cfg.JWTSecret == "change-me-in-production" {
			log.Fatal("refusing to start outside development with the default JWT_SECRET — set a real secret")
		}
		if cfg.CORSOrigins == "*" {
			log.Fatal("refusing to start outside development with CORS_ORIGINS=\"*\" — set an explicit allow-list")
		}
	}

	storageBackend, err := newStorageBackend(cfg)
	if err != nil {
		log.Fatal(err)
	}
	if warning := localStorageWarning(cfg, utils.UploadDir, os.Getenv("RAILWAY_VOLUME_MOUNT_PATH")); warning != "" {
		log.Print(warning)
	}

	// Parsed before anything else touches the database, so a malformed
	// TRUSTED_PROXIES fails the boot rather than the first login.
	proxies, err := clientip.New(cfg.TrustedProxies)
	if err != nil {
		log.Fatalf("TRUSTED_PROXIES: %v", err)
	}
	for _, warning := range signInWarnings(cfg) {
		log.Print(warning)
	}
	if len(cfg.TrustedProxies) > 0 {
		log.Printf("trusting X-Forwarded-For from %s", strings.Join(cfg.TrustedProxies, ", "))
	}

	db, err := database.Connect(cfg)
	if err != nil {
		log.Fatalf("failed to connect to database: %v", err)
	}

	// Cancelled on SIGTERM (what Railway sends to stop/replace a deploy) or
	// SIGINT (Ctrl-C locally) — the start of a graceful shutdown below.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Migrations and seeds under one cross-replica lock — see
	// database.WithBootLock. The ctx only bounds waiting for the lock: a
	// SIGTERM while another replica holds it aborts this boot.
	err = database.WithBootLock(ctx, db, func() error {
		if err := database.AutoMigrate(db); err != nil {
			return fmt.Errorf("failed to run migrations: %w", err)
		}
		seedInitialAdmin(db, cfg)
		seedPipelineConfig(db)
		seedLeadScoringCriteria(db)
		seedAppSettings(db)
		seedNotificationRules(db)
		if cfg.AppEnv == "development" {
			seedDemoData(db)
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}

	app := server.New(cfg, db, storageBackend, proxies, true)

	// Background jobs. All safe to run without SMTP configured (see
	// internal/utils/mailer.go): their in-app work (rule-created Tasks,
	// notification log, forecast snapshots) runs either way, and email is
	// skipped silently — LogMailStatus says so once here instead. Each stops
	// ticking when ctx is cancelled.
	utils.LogMailStatus(cfg)
	notifier.StartTaskDueReminders(ctx, db, cfg)
	notifier.StartWorkflowRuleReminders(ctx, db, cfg)
	// Daily forecast-accuracy snapshot — see internal/notifier/forecast_snapshots.go.
	notifier.StartForecastSnapshots(ctx, db, cfg)
	notifier.StartWeeklyDigest(ctx, db, cfg)
	// Lead score refresh — Recency decays daily; see internal/notifier/lead_scores.go.
	notifier.StartLeadScoreRefresh(ctx, db)
	// Outbound webhooks — see internal/webhooks and internal/notifier/webhooks.go.
	notifier.StartWebhookDelivery(ctx, db, cfg)

	listenErr := make(chan error, 1)
	go func() { listenErr <- app.Listen(":" + cfg.Port) }()

	select {
	case err := <-listenErr:
		// Listen only returns on its own (before any shutdown) when it
		// couldn't bind — nothing to drain.
		log.Fatalf("server stopped: %v", err)
	case <-ctx.Done():
	}
	// Restore default signal handling: a second SIGTERM/Ctrl-C during the
	// drain below kills the process immediately, as an operator expects.
	stop()
	log.Println("shutdown signal received — draining in-flight requests")

	// Stop accepting connections and wait for in-flight requests (an upload
	// or export mid-stream) to finish, up to shutdownTimeout — kept inside
	// railway.toml's drainingSeconds so Railway's SIGKILL doesn't land
	// first. Then give a background job pass already underway a few seconds
	// to finish (its ticker stopped when ctx was cancelled) before closing
	// the pool under it.
	if err := app.ShutdownWithTimeout(shutdownTimeout); err != nil {
		log.Printf("http shutdown: %v", err)
	}
	if !notifier.Wait(jobShutdownTimeout) {
		log.Printf("background jobs still running after %s — exiting anyway", jobShutdownTimeout)
	}
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
	log.Println("shutdown complete")
}

// Shutdown budget: shutdownTimeout for HTTP requests plus jobShutdownTimeout
// for a background pass, together under railway.toml's drainingSeconds (30).
const (
	shutdownTimeout    = 20 * time.Second
	jobShutdownTimeout = 5 * time.Second
)

// newStorageBackend builds the Storage implementation config.StorageBackend
// selects (biz_spec/s3-migration-plan.md). With STORAGE_BACKEND=s3 a missing
// S3_* var fails the boot rather than the first upload, like the
// JWT_SECRET/CORS_ORIGINS checks above. STORAGE_BACKEND=local outside
// development only warns (localStorageWarning): a hard failure would take a
// local-disk deployment down instead of telling it what to fix.
func newStorageBackend(cfg *config.Config) (utils.Storage, error) {
	switch cfg.StorageBackend {
	case "", "local":
		return utils.NewLocalStorage(utils.UploadDir), nil
	case "s3":
		if missing := missingVars(
			"S3_BUCKET", cfg.S3Bucket,
			"S3_REGION", cfg.S3Region,
			"S3_ACCESS_KEY_ID", cfg.S3AccessKeyID,
			"S3_SECRET_ACCESS_KEY", cfg.S3SecretAccessKey,
		); len(missing) > 0 {
			return nil, fmt.Errorf("STORAGE_BACKEND=s3 requires %s to be set", strings.Join(missing, ", "))
		}
		return utils.NewS3Storage(context.Background(), cfg.S3Bucket, cfg.S3Region, cfg.S3Endpoint, cfg.S3AccessKeyID, cfg.S3SecretAccessKey, cfg.S3ForcePathStyle)
	default:
		return nil, fmt.Errorf("unknown STORAGE_BACKEND %q (expected \"local\" or \"s3\")", cfg.StorageBackend)
	}
}

// missingVars takes name, value pairs and returns the names whose value is
// empty, in the order given.
func missingVars(pairs ...string) []string {
	var missing []string
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			missing = append(missing, pairs[i])
		}
	}
	return missing
}

// signInWarnings are the boot-log lines for a sign-in setup that needs
// attention: nobody able to sign in, or email + password sign-in switched
// on outside development. The latter is the emergency way back in (Google
// sign-in down or misconfigured); it should be on only for as long as the
// emergency lasts, so it's logged on every boot until it's turned off.
func signInWarnings(cfg *config.Config) []string {
	var warnings []string
	if !cfg.PasswordLoginEnabled && cfg.GoogleClientID == "" {
		warnings = append(warnings, "WARNING: password sign-in is off and GOOGLE_CLIENT_ID is unset — nobody can sign in. "+
			"Set GOOGLE_CLIENT_ID, or PASSWORD_LOGIN_ENABLED=true as a temporary way back in.")
	}
	if cfg.PasswordLoginEnabled && cfg.AppEnv != "development" {
		warnings = append(warnings, "WARNING: PASSWORD_LOGIN_ENABLED=true outside development — email + password sign-in is ON. "+
			"This is the emergency way back in: unset it as soon as Google sign-in works again.")
	}
	return warnings
}

// localStorageWarning is the boot-log line for uploads that won't survive a
// redeploy: STORAGE_BACKEND=local outside development, with no Railway
// Volume (RAILWAY_VOLUME_MOUNT_PATH, set by Railway when one is attached)
// mounted over the upload directory. Not a boot failure — see
// newStorageBackend — but production lost every uploaded file on each
// deploy without anyone noticing, so it must at least be loud. "" when fine.
func localStorageWarning(cfg *config.Config, uploadDir, volumeMount string) string {
	if (cfg.StorageBackend != "" && cfg.StorageBackend != "local") || cfg.AppEnv == "development" {
		return ""
	}
	dir, err := filepath.Abs(uploadDir)
	if err != nil {
		dir = uploadDir
	}
	if volumeMount != "" {
		mount := filepath.Clean(volumeMount)
		if dir == mount || strings.HasPrefix(dir, mount+string(filepath.Separator)) {
			return ""
		}
	}
	return fmt.Sprintf("WARNING: uploaded files are stored on local disk (%s) and are wiped on every redeploy — "+
		"set STORAGE_BACKEND=s3 (see biz_spec/s3-migration-plan.md) or mount a Railway Volume at that path", dir)
}

// seedInitialAdmin creates the first Admin, INITIAL_ADMIN_EMAIL, when the
// users table is empty — the only way in on a fresh deploy, since Admins
// create every other account. It has no password (an empty hash never
// matches): that person signs in with Google, so no credential is generated,
// stored or printed. WithBootLock keeps it to one replica.
func seedInitialAdmin(db *gorm.DB, cfg *config.Config) {
	var count int64
	db.Model(&models.User{}).Count(&count)
	if count > 0 {
		return
	}

	email := strings.ToLower(cfg.InitialAdminEmail)
	if email == "" {
		if cfg.AppEnv != "development" { // development gets seedDemoData's Admin
			log.Printf("WARNING: no users yet and INITIAL_ADMIN_EMAIL is unset — nobody can sign in. " +
				"Set it to your Google Workspace address and restart.")
		}
		return
	}
	if !utils.IsValidCompanyEmail(email) {
		log.Fatalf("INITIAL_ADMIN_EMAIL must be a valid @%s address", utils.AllowedEmailDomain)
	}

	admin := models.User{
		FirstName: "Admin",
		Email:     email,
		Role:      models.RoleAdmin,
		IsActive:  true,
	}
	if err := db.Create(&admin).Error; err != nil {
		log.Fatalf("failed to seed initial admin user: %v", err)
	}
	log.Printf("Seeded initial Admin %s — sign in with Google", email)
}

// seedPipelineConfig inserts the default PipelineStage/LeadSourceOption/...
// option rows if their tables are empty, same first-run-only idiom as
// seedInitialAdmin above.
func seedPipelineConfig(db *gorm.DB) {
	var stageCount int64
	db.Model(&models.PipelineStage{}).Count(&stageCount)
	if stageCount == 0 {
		if err := db.Create(&models.DefaultPipelineStages).Error; err != nil {
			log.Fatalf("failed to seed default pipeline stages: %v", err)
		}
		log.Printf("Seeded %d default pipeline stages", len(models.DefaultPipelineStages))
	}

	var sourceCount int64
	db.Model(&models.LeadSourceOption{}).Count(&sourceCount)
	if sourceCount == 0 {
		if err := db.Create(&models.DefaultLeadSourceOptions).Error; err != nil {
			log.Fatalf("failed to seed default lead sources: %v", err)
		}
		log.Printf("Seeded %d default lead sources", len(models.DefaultLeadSourceOptions))
	}

	var prospectSourceCount int64
	db.Model(&models.ProspectSourceOption{}).Count(&prospectSourceCount)
	if prospectSourceCount == 0 {
		if err := db.Create(&models.DefaultProspectSourceOptions).Error; err != nil {
			log.Fatalf("failed to seed default prospect sources: %v", err)
		}
		log.Printf("Seeded %d default prospect sources", len(models.DefaultProspectSourceOptions))
	}

	var leadStageCount int64
	db.Model(&models.LeadStage{}).Count(&leadStageCount)
	if leadStageCount == 0 {
		if err := db.Create(&models.DefaultLeadStages).Error; err != nil {
			log.Fatalf("failed to seed default lead stages: %v", err)
		}
		log.Printf("Seeded %d default lead stages", len(models.DefaultLeadStages))
	}

	var prospectStageCount int64
	db.Model(&models.ProspectStage{}).Count(&prospectStageCount)
	if prospectStageCount == 0 {
		if err := db.Create(&models.DefaultProspectStages).Error; err != nil {
			log.Fatalf("failed to seed default prospect stages: %v", err)
		}
		log.Printf("Seeded %d default prospect stages", len(models.DefaultProspectStages))
	}

	var industryCount int64
	db.Model(&models.IndustryOption{}).Count(&industryCount)
	if industryCount == 0 {
		if err := db.Create(&models.DefaultIndustryOptions).Error; err != nil {
			log.Fatalf("failed to seed default industries: %v", err)
		}
		log.Printf("Seeded %d default industries", len(models.DefaultIndustryOptions))
	}

	var companySizeCount int64
	db.Model(&models.CompanySizeOption{}).Count(&companySizeCount)
	if companySizeCount == 0 {
		if err := db.Create(&models.DefaultCompanySizeOptions).Error; err != nil {
			log.Fatalf("failed to seed default company sizes: %v", err)
		}
		log.Printf("Seeded %d default company sizes", len(models.DefaultCompanySizeOptions))
	}

	var revenueSizeCount int64
	db.Model(&models.RevenueSizeOption{}).Count(&revenueSizeCount)
	if revenueSizeCount == 0 {
		if err := db.Create(&models.DefaultRevenueSizeOptions).Error; err != nil {
			log.Fatalf("failed to seed default revenue sizes: %v", err)
		}
		log.Printf("Seeded %d default revenue sizes", len(models.DefaultRevenueSizeOptions))
	}

	var jobTitleCount int64
	db.Model(&models.JobTitleOption{}).Count(&jobTitleCount)
	if jobTitleCount == 0 {
		if err := db.Create(&models.DefaultJobTitleOptions).Error; err != nil {
			log.Fatalf("failed to seed default job titles: %v", err)
		}
		log.Printf("Seeded %d default job titles", len(models.DefaultJobTitleOptions))
	}

	var productCategoryCount int64
	db.Model(&models.ProductCategoryOption{}).Count(&productCategoryCount)
	if productCategoryCount == 0 {
		if err := db.Create(&models.DefaultProductCategoryOptions).Error; err != nil {
			log.Fatalf("failed to seed default product categories: %v", err)
		}
		log.Printf("Seeded %d default product categories", len(models.DefaultProductCategoryOptions))
	}
}

// seedLeadScoringCriteria inserts the default LeadScoringCriterion rows on
// first run. On an existing install it adds a category's defaults only when
// that category has no rows at all (active or not), so a deployment that
// predates the 4-part score gets starter Behavior/Intent criteria once, and
// an Admin who deactivates or edits them never has them re-created.
func seedLeadScoringCriteria(db *gorm.DB) {
	var existing []models.LeadScoringCriterion
	if err := db.Find(&existing).Error; err != nil {
		log.Fatalf("failed to read lead scoring criteria: %v", err)
	}
	hasCategory := map[models.LeadScoreCategory]bool{}
	for _, cr := range existing {
		hasCategory[cr.Category] = true
	}
	var toCreate []models.LeadScoringCriterion
	for _, cr := range models.DefaultLeadScoringCriteria {
		cr.Normalize()
		if !hasCategory[cr.Category] {
			toCreate = append(toCreate, cr)
		}
	}
	if len(toCreate) == 0 {
		return
	}
	// ON CONFLICT DO NOTHING: an Admin's own row may already use a default's name.
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&toCreate).Error; err != nil {
		log.Fatalf("failed to seed default lead scoring criteria: %v", err)
	}
	log.Printf("Seeded %d default lead scoring criteria", len(toCreate))
}

// seedNotificationRules inserts each models.DefaultNotificationRules row
// whose entity type has no rule yet (active or not), so an existing
// deployment gets the new renewal rules once, and an Admin who deactivates
// or edits one never has it re-created. ON CONFLICT DO NOTHING covers an
// Admin-made rule that already uses the default's name.
func seedNotificationRules(db *gorm.DB) {
	for _, def := range models.DefaultNotificationRules {
		var count int64
		db.Model(&models.NotificationRule{}).Where("entity_type = ?", def.EntityType).Count(&count)
		if count > 0 {
			continue
		}
		rule := def
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rule).Error; err != nil {
			log.Fatalf("failed to seed default notification rule %q: %v", def.Name, err)
		}
		log.Printf("Seeded default notification rule %q", def.Name)
	}
}

// seedAppSettings inserts the singleton AppSettings row (ID=1) if the table
// is empty, same first-run-only idiom as seedInitialAdmin/seedPipelineConfig above.
func seedAppSettings(db *gorm.DB) {
	var count int64
	db.Model(&models.AppSettings{}).Count(&count)
	if count > 0 {
		return
	}
	if err := db.Create(&models.DefaultAppSettings).Error; err != nil {
		log.Fatalf("failed to seed app settings: %v", err)
	}
	log.Printf("Seeded default app settings (quarterly_sales_target=%d, annual_revenue_goal=%d)", models.DefaultAppSettings.QuarterlySalesTarget, models.DefaultAppSettings.AnnualRevenueGoal)
}

func uintPtr(v uint) *uint           { return &v }
func timePtr(v time.Time) *time.Time { return &v }

// demoPassword is the login for every seedDemoData staff account — fixed
// since the whole point of this dev-only data is fast, frictionless visual
// checking, not exercising the forced-password-change flow. Never used
// outside APP_ENV=development — see the guard in main().
const demoPassword = "Password123!"

// seedDemoData populates a small, realistic chain of sample records —
// Companies -> Contacts -> Prospects -> Leads -> Deals -> Tasks -> Projects —
// so a developer can open any page in the app and see it populated instead
// of empty, without clicking through the UI by hand first. Development only
// (see main()'s cfg.AppEnv guard), idempotent same as every seed* function
// above (skips entirely if any Company already exists), and writes through
// the real Go structs/GORM rather than raw SQL so the shapes stay honest —
// but bypasses the handler layer, so anything the handlers compute
// server-side (Lead.Score/Classification, auto-assignment) is just given a
// plausible static value here instead.
func seedDemoData(db *gorm.DB) {
	var companyCount int64
	db.Model(&models.Company{}).Count(&companyCount)
	if companyCount > 0 {
		return
	}

	// Staff accounts, so assignee dropdowns/filters have real people spread
	// across roles to pick from — plus an Admin (last, after the indexed
	// ones below) so development has one without Google sign-in set up.
	staff := []models.User{
		{FirstName: "Nina", LastName: "Sales Rep", Email: "sales.rep@igeargeek.com", Role: models.RoleSalesRep},
		{FirstName: "Somsak", LastName: "Sales Manager", Email: "sales.manager@igeargeek.com", Role: models.RoleSalesManager},
		{FirstName: "Ploy", LastName: "Marketing", Email: "marketing@igeargeek.com", Role: models.RoleMarketing},
		{FirstName: "Ops", LastName: "Operation", Email: "operation@igeargeek.com", Role: models.RoleOperation},
		{FirstName: "Dev", LastName: "Admin", Email: "dev.admin@igeargeek.com", Role: models.RoleAdmin},
	}
	hash, err := utils.HashPassword(demoPassword)
	if err != nil {
		log.Printf("seedDemoData: failed to hash password, skipping: %v", err)
		return
	}
	for i := range staff {
		staff[i].PasswordHash = hash
		staff[i].IsActive = true
		if err := db.Create(&staff[i]).Error; err != nil {
			log.Printf("seedDemoData: failed to seed staff user %s: %v", staff[i].Email, err)
			return
		}
	}
	salesRepID, salesManagerID, marketingID := staff[0].ID, staff[1].ID, staff[2].ID
	log.Printf("Seeded %d demo staff users (password: %s)", len(staff), demoPassword)

	companies := []models.Company{
		{Name: "Siam Tech Solutions", Industry: "Technology", Size: "51-200 คน", RevenueSize: "5M - 20M THB", Website: "https://siamtech.co.th", Status: models.StatusActive},
		{Name: "Blue Ocean Retail", Industry: "Retail", Size: "11-50 คน", RevenueSize: "1M - 5M THB", Website: "https://blueocean.co.th", Status: models.StatusActive},
		{Name: "Golden Grain Manufacturing", Industry: "Manufacturing", Size: "201-500 คน", RevenueSize: "20M - 100M THB", Website: "https://goldengrain.co.th", Status: models.StatusActive},
	}
	for i := range companies {
		if err := db.Create(&companies[i]).Error; err != nil {
			log.Printf("seedDemoData: failed to seed company %s: %v", companies[i].Name, err)
			return
		}
	}
	siamTech, blueOcean, goldenGrain := companies[0], companies[1], companies[2]

	contacts := []models.Contact{
		{CompanyID: siamTech.ID, Name: "Kittipong Wattana", Email: "kittipong@siamtech.co.th", Phone: "081-111-2222", RoleTitle: "CEO", Status: models.StatusActive},
		{CompanyID: siamTech.ID, Name: "Anong Srisuwan", Email: "anong@siamtech.co.th", Phone: "081-111-3333", RoleTitle: "Manager", Status: models.StatusActive},
		{CompanyID: blueOcean.ID, Name: "Suda Boonmee", Email: "suda@blueocean.co.th", Phone: "082-222-4444", RoleTitle: "Owner", Status: models.StatusActive},
		{CompanyID: blueOcean.ID, Name: "Chai Ratanakorn", Email: "chai@blueocean.co.th", Phone: "082-222-5555", RoleTitle: "Manager", Status: models.StatusActive},
		{CompanyID: goldenGrain.ID, Name: "Piya Chaiyasit", Email: "piya@goldengrain.co.th", Phone: "083-333-6666", RoleTitle: "Director", Status: models.StatusActive},
		{CompanyID: goldenGrain.ID, Name: "Malee Thongdee", Email: "malee@goldengrain.co.th", Phone: "083-333-7777", RoleTitle: "Staff", Status: models.StatusActive},
	}
	for i := range contacts {
		if err := db.Create(&contacts[i]).Error; err != nil {
			log.Printf("seedDemoData: failed to seed contact %s: %v", contacts[i].Name, err)
			return
		}
	}
	suda, chai, piya, malee := contacts[2], contacts[3], contacts[4], contacts[5]

	now := time.Now()

	// Prospects — Marketing's funnel, spanning every status incl. one already
	// Converted (with a real Lead behind it, same as a live Convert would leave).
	prospects := []models.Prospect{
		{Name: "Napat Wongsawat", Email: "napat@example.com", Phone: "084-100-1001", Source: "Social Media", Status: models.ProspectStatusNew, AssignedTo: &marketingID},
		{Name: "Sirikan Phromsri", CompanyID: uintPtr(blueOcean.ID), Email: "sirikan@blueocean.co.th", Phone: "084-100-1002", Source: "LINE OA", Status: models.ProspectStatusEngaging, AssignedTo: &marketingID},
		{Name: "Teerapat Suksawat", Email: "teerapat@example.com", Phone: "084-100-1003", Source: "Email Campaign", Status: models.ProspectStatusNurturing, AssignedTo: &marketingID},
		{Name: "Kanya Intharak", Email: "kanya@example.com", Phone: "084-100-1004", Source: "Cold Outreach", Status: models.ProspectStatusDisqualified, AssignedTo: &marketingID},
		{Name: "Worapoj Chaisri", CompanyID: uintPtr(goldenGrain.ID), Email: "worapoj@goldengrain.co.th", Phone: "084-100-1005", Source: "Content/SEO", Status: models.ProspectStatusNew, AssignedTo: &marketingID},
		{Name: "Pattarapong Aksorn", CompanyID: uintPtr(siamTech.ID), Email: "pattarapong@siamtech.co.th", Phone: "084-100-1006", Source: "Marketing Campaign", Status: models.ProspectStatusConverted, AssignedTo: &marketingID},
	}
	for i := range prospects {
		if err := db.Create(&prospects[i]).Error; err != nil {
			log.Printf("seedDemoData: failed to seed prospect %s: %v", prospects[i].Name, err)
			return
		}
	}
	engagingProspect, nurturingProspect, convertedProspect := prospects[1], prospects[2], prospects[5]

	// Leads — a few created directly, plus the one behind convertedProspect
	// above (ProspectID set, mirroring what POST /prospects/:id/convert does).
	leads := []models.Lead{
		{Name: "Nattaya Charoen", CompanyID: uintPtr(blueOcean.ID), Email: "nattaya@blueocean.co.th", Phone: "085-200-2001", Source: models.LeadSourceReferral, Status: models.LeadStatusNew, AssignedTo: &salesRepID},
		{Name: "Somchai Peerapong", CompanyID: uintPtr(goldenGrain.ID), Email: "somchai@goldengrain.co.th", Phone: "085-200-2002", Source: models.LeadSourceWebsite, Status: models.LeadStatusContacted, AssignedTo: &salesRepID},
		{Name: "Ratree Silpakit", CompanyID: uintPtr(siamTech.ID), Email: "ratree@siamtech.co.th", Phone: "085-200-2003", Source: models.LeadSourceEvent, Status: models.LeadStatusQualified, AssignedTo: &salesManagerID, Score: 40, Classification: "mql"},
		{Name: "Pichai Boonrod", Email: "pichai@example.com", Phone: "085-200-2004", Source: models.LeadSourceAds, Status: models.LeadStatusDisqualified, AssignedTo: &salesRepID},
		{Name: convertedProspect.Name, CompanyID: uintPtr(siamTech.ID), Email: convertedProspect.Email, Phone: convertedProspect.Phone, Source: models.LeadSource(convertedProspect.Source), Status: models.LeadStatusNew, AssignedTo: &marketingID, ProspectID: uintPtr(convertedProspect.ID)},
	}
	for i := range leads {
		if err := db.Create(&leads[i]).Error; err != nil {
			log.Printf("seedDemoData: failed to seed lead %s: %v", leads[i].Name, err)
			return
		}
	}
	// Close the loop: mark the source Prospect converted, same as the real
	// Convert transaction does.
	if err := db.Model(&convertedProspect).Update("converted_lead_id", leads[4].ID).Error; err != nil {
		log.Printf("seedDemoData: failed to link converted prospect to its lead: %v", err)
	}

	// Deals — one per pipeline stage, so the Kanban board isn't empty in any column.
	dealSpecs := []struct {
		title   string
		company models.Company
		contact models.Contact
		stage   models.DealStage
		value   float64
		status  models.DealStatus
		lost    *models.LostReason
	}{
		{"Siam Tech - ERP Rollout", siamTech, contacts[0], models.DealStageLead, 850000, models.DealStatusOpen, nil},
		{"Blue Ocean - POS Upgrade", blueOcean, suda, models.DealStageQualified, 320000, models.DealStatusOpen, nil},
		{"Golden Grain - Factory Automation", goldenGrain, piya, models.DealStageProposalSent, 2400000, models.DealStatusOpen, nil},
		{"Siam Tech - Cloud Migration", siamTech, contacts[1], models.DealStageNegotiation, 1100000, models.DealStatusOpen, nil},
		{"Blue Ocean - Loyalty App", blueOcean, chai, models.DealStageWon, 480000, models.DealStatusWon, nil},
		{"Golden Grain - Legacy System Replace", goldenGrain, malee, models.DealStageLost, 900000, models.DealStatusLost, func() *models.LostReason { r := models.LostReasonPrice; return &r }()},
	}
	deals := make([]models.Deal, 0, len(dealSpecs))
	for _, spec := range dealSpecs {
		prob := models.StageDefaultProbability(spec.stage)
		deal := models.Deal{
			CompanyID: spec.company.ID, ContactID: spec.contact.ID, Title: spec.title, Value: spec.value,
			Stage: spec.stage, Status: spec.status, AssignedTo: &salesRepID, Channel: models.LeadSourceReferral,
			Probability: &prob, LostReason: spec.lost,
		}
		if err := db.Create(&deal).Error; err != nil {
			log.Printf("seedDemoData: failed to seed deal %s: %v", spec.title, err)
			return
		}
		deals = append(deals, deal)
	}

	// Tasks — spread across a few different related entities (Deal/Contact/
	// Company/Prospect), matching the polymorphic related_type/related_id shape.
	tasks := []models.Task{
		{RelatedType: models.RelatedTypeDeal, RelatedID: deals[0].ID, Title: "Send ERP proposal draft", DueDate: now.Add(3 * 24 * time.Hour), Priority: models.TaskPriorityMedium, AssignedTo: &salesRepID},
		{RelatedType: models.RelatedTypeContact, RelatedID: suda.ID, Title: "Follow up on POS quote", DueDate: now.Add(2 * 24 * time.Hour), Priority: models.TaskPriorityHigh, AssignedTo: &salesRepID},
		{RelatedType: models.RelatedTypeCompany, RelatedID: goldenGrain.ID, Title: "Schedule factory site visit", DueDate: now.Add(5 * 24 * time.Hour), Priority: models.TaskPriorityMedium, AssignedTo: &salesManagerID},
		{RelatedType: models.RelatedTypeProspect, RelatedID: engagingProspect.ID, Title: "Send LINE OA welcome message", DueDate: now.Add(1 * 24 * time.Hour), Priority: models.TaskPriorityHigh, AssignedTo: &marketingID},
		{RelatedType: models.RelatedTypeProspect, RelatedID: nurturingProspect.ID, Title: "Share case study PDF", DueDate: now.Add(-2 * 24 * time.Hour), Status: models.TaskStatusDone, Priority: models.TaskPriorityLow, AssignedTo: &marketingID},
		{RelatedType: models.RelatedTypeDeal, RelatedID: deals[3].ID, Title: "Prepare contract draft", DueDate: now.Add(4 * 24 * time.Hour), Priority: models.TaskPriorityHigh, AssignedTo: &salesRepID},
	}
	for i := range tasks {
		if tasks[i].Priority == "" {
			tasks[i].Priority = models.TaskPriorityMedium
		}
		if err := db.Create(&tasks[i]).Error; err != nil {
			log.Printf("seedDemoData: failed to seed task %s: %v", tasks[i].Title, err)
			return
		}
	}

	projects := []models.Project{
		{CompanyID: blueOcean.ID, DealID: uintPtr(deals[4].ID), Name: "Loyalty App Rollout", Status: models.ProjectStatusInProgress, StartDate: now.Add(-30 * 24 * time.Hour), TargetEndDate: timePtr(now.Add(60 * 24 * time.Hour))},
		{CompanyID: siamTech.ID, Name: "ERP Implementation Phase 1", Status: models.ProjectStatusNotStarted, StartDate: now.Add(14 * 24 * time.Hour)},
	}
	for i := range projects {
		if err := db.Create(&projects[i]).Error; err != nil {
			log.Printf("seedDemoData: failed to seed project %s: %v", projects[i].Name, err)
			return
		}
	}

	log.Printf("Seeded demo data: %d companies, %d contacts, %d prospects, %d leads, %d deals, %d tasks, %d projects",
		len(companies), len(contacts), len(prospects), len(leads), len(deals), len(tasks), len(projects))
}
