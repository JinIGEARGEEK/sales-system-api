package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

func Connect(cfg *config.Config) (*gorm.DB, error) {
	// Railway/Heroku/Render-style platforms inject a single DATABASE_URL for their
	// managed Postgres add-on rather than discrete DB_HOST/DB_PORT/etc: prefer it
	// when present instead of requiring the platform's env vars to be remapped.
	dsn := cfg.DatabaseURL
	if dsn == "" {
		dsn = fmt.Sprintf(
			"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
			cfg.DBHost, cfg.DBPort, cfg.DBUser, cfg.DBPassword, cfg.DBName, cfg.DBSSLMode,
		)
	}

	// Never fully silent: a Silent logger means real production DB failures
	// (constraint violations, connection drops) leave no server-side trace at
	// all: the handler layer already returns opaque "Failed to X" messages
	// to the client, so this is the only place they'd be visible.
	logLevel := logger.Error
	if cfg.AppEnv == "development" {
		logLevel = logger.Warn
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}

	// Bound the pool; see config.Config's DBMaxOpenConns doc for why the
	// database/sql defaults (unlimited, forever) don't suit a small managed
	// Postgres. ConnMaxLifetime/IdleTime also recycle connections a
	// failover or server-side idle reaper has silently killed, instead of
	// handing a dead one to the next request.
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get underlying *sql.DB: %w", err)
	}
	sqlDB.SetMaxOpenConns(cfg.DBMaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.DBMaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.DBConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(cfg.DBConnMaxIdleTime)

	return db, nil
}

// bootLockKey is the advisory-lock key WithBootLock holds: any constant
// nothing else in this database uses (testutil's testDBLockKey differs).
const bootLockKey = 4217350

// WithBootLock runs fn while holding the bootLockKey advisory lock, so when
// several replicas boot at once only one at a time runs AutoMigrate, the
// backfills and the seeds (otherwise they race each other's ALTER TABLEs and
// count-then-insert seeds, e.g. both creating an Admin). Later replicas
// block until the first finishes, then find every idempotent step already
// done. ctx only bounds waiting for the lock; fn runs on the normal pool.
func WithBootLock(ctx context.Context, db *gorm.DB, fn func() error) error {
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("get underlying *sql.DB: %w", err)
	}
	release, err := AdvisoryLock(ctx, sqlDB, bootLockKey)
	if err != nil {
		return fmt.Errorf("boot lock: %w", err)
	}
	defer release()
	return fn()
}

// AdvisoryLock blocks until it holds the session-level Postgres advisory
// lock key, and returns the function that releases it. The lock lives on
// one dedicated connection: a session lock belongs to the connection that
// took it, so locking and unlocking through the pool could hit two
// different ones, and conn.Close alone would return the still-locked
// session to the pool. Postgres scopes the lock to sqlDB's database.
func AdvisoryLock(ctx context.Context, sqlDB *sql.DB, key int64) (release func(), err error) {
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("reserve a connection for advisory lock %d: %w", key, err)
	}
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("acquire advisory lock %d: %w", key, err)
	}
	return func() {
		// Background, so a cancelled ctx can't skip the unlock.
		if _, err := conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", key); err != nil {
			log.Printf("database: failed to release advisory lock %d: %v", key, err)
		}
		_ = conn.Close()
	}, nil
}

// AutoMigrate creates/updates every table this API owns. Kept as a single explicit
// list (rather than reflection over a registry) so adding a resource is a one-line diff.
func AutoMigrate(db *gorm.DB) error {
	// GORM's AutoMigrate never drops columns (by design, to avoid accidental data
	// loss), so the retired `username` column, NOT NULL on existing databases:
	// has to be dropped explicitly or every insert against models.User fails.
	if db.Migrator().HasColumn(&models.User{}, "username") {
		if err := db.Migrator().DropColumn(&models.User{}, "username"); err != nil {
			return fmt.Errorf("drop legacy username column: %w", err)
		}
	}
	if db.Migrator().HasColumn(&models.Product{}, "sku") {
		if err := db.Migrator().DropColumn(&models.Product{}, "sku"); err != nil {
			return fmt.Errorf("drop legacy sku column: %w", err)
		}
	}

	// One-time: before Lead.SalesReady existed, a rep's manual "Mark Sales
	// Ready" was stored only as classification "sql" (the score could never
	// produce "sql" then). Checked before AutoMigrate adds the column.
	backfillSalesReady := db.Migrator().HasTable(&models.Lead{}) && !db.Migrator().HasColumn(&models.Lead{}, "sales_ready")
	// One-time: Task.OverdueNotifiedAt arrived with in-app notifications
	// (2026-12-02). Tasks already past due then are stamped as reminded, so
	// the first notifier pass doesn't drop the whole backlog on everyone.
	backfillOverdueNotified := db.Migrator().HasTable(&models.Task{}) && !db.Migrator().HasColumn(&models.Task{}, "overdue_notified_at")

	if err := db.AutoMigrate(
		&models.User{},
		&models.Lead{},
		&models.Prospect{},
		&models.Company{},
		&models.Contact{},
		&models.Deal{},
		&models.Activity{},
		&models.Tag{},
		&models.Quote{},
		&models.Payment{},
		&models.PaymentInstallment{},
		&models.Task{},
		&models.Campaign{},
		&models.Contract{},
		&models.Product{},
		&models.CustomerProduct{},
		&models.Project{},
		&models.TeamBoardLane{},
		&models.TeamBoardCard{},
		&models.TeamBoardCardAssignee{},
		&models.TeamBoardComment{},
		&models.AuditLogEntry{},
		&models.Attachment{},
		&models.PipelineStage{},
		&models.LeadSourceOption{},
		&models.ProspectStage{},
		&models.LeadStage{},
		&models.IndustryOption{},
		&models.CompanySizeOption{},
		&models.RevenueSizeOption{},
		&models.JobTitleOption{},
		&models.ProductCategoryOption{},
		&models.LeadScoringCriterion{},
		&models.LeadEvent{},
		&models.NotificationRule{},
		&models.NotificationLog{},
		&models.Notification{},
		&models.AppSettings{},
		&models.SalesTarget{},
		&models.DocumentSequence{},
		&models.DataMigration{},
		&models.ForecastSnapshot{},
		&models.QuoteTemplate{},
		&models.APIKey{},
		&models.IdempotencyKey{},
		&models.OpenAPIRequestLog{},
		&models.ExternalRef{},
		&models.WebhookSubscription{},
		&models.WebhookDelivery{},
		&models.CustomFieldDefinition{},
		&models.AdCampaign{},
		&models.AdSpend{},
		&models.DuplicateDismissal{},
		&models.OutcomeReview{},
		&models.OutcomeNote{},
		&models.ContentCard{},
		&models.ContentCardAssignee{},
		&models.ContentPost{},
		&models.MarketingSettings{},
		&models.MarketingCompetitor{},
		&models.MarketingCompetitorCount{},
		&models.MarketingTrend{},
		&models.MarketingHook{},
		&models.SocialPost{},
		&models.SocialDailyStat{},
		&models.ProjectBrief{},
		&models.EstimateRole{},
		&models.Estimate{},
		&models.ChangeRequest{},
		&models.CaseStudy{},
	); err != nil {
		return err
	}
	if err := migrateOutcomeNoteTypes(db); err != nil {
		return err
	}
	if err := MergeProductionIntoOperation(db); err != nil {
		return err
	}
	if backfillSalesReady {
		if err := db.Exec("UPDATE leads SET sales_ready = true WHERE classification = 'sql'").Error; err != nil {
			return fmt.Errorf("backfill leads.sales_ready: %w", err)
		}
	}
	if backfillOverdueNotified {
		if err := db.Exec("UPDATE tasks SET overdue_notified_at = now() WHERE status = 'pending' AND due_date <= now()").Error; err != nil {
			return fmt.Errorf("backfill tasks.overdue_notified_at: %w", err)
		}
	}

	if err := ensureQuoteRevisionFK(db); err != nil {
		return err
	}
	if err := ensureDealValueQuoteFK(db); err != nil {
		return err
	}
	// Lead/Prospect status names may be up to 25 characters (2026-12-05;
	// was varchar(16)). AutoMigrate may not widen a sized varchar on its
	// own; widening is safe and idempotent.
	for _, table := range []string{"leads", "prospects"} {
		if err := db.Exec("ALTER TABLE " + table + " ALTER COLUMN status TYPE varchar(25)").Error; err != nil {
			return fmt.Errorf("widen %s.status: %w", table, err)
		}
	}
	// Team Board card statuses are lane keys (up to 32 characters; were
	// varchar(16) when the lanes were fixed).
	if err := db.Exec("ALTER TABLE team_board_cards ALTER COLUMN status TYPE varchar(32)").Error; err != nil {
		return fmt.Errorf("widen team_board_cards.status: %w", err)
	}
	if err := SeedTeamBoardLanes(db); err != nil {
		return err
	}
	if err := BackfillTeamBoardAssignees(db); err != nil {
		return err
	}
	if err := backfillCompanyDomains(db); err != nil {
		return err
	}
	// Must run after backfillCompanyDomains; it needs Domain already
	// populated on every pre-existing row to check for real conflicts.
	if err := ensureCompanyDomainUniqueIndex(db); err != nil {
		return err
	}
	if err := NormalizeCompanyTaxIDs(db); err != nil {
		return err
	}
	if err := BackfillLowercaseTags(db); err != nil {
		return err
	}
	if err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_companies_industry_lower ON companies (LOWER(industry))`).Error; err != nil {
		return fmt.Errorf("create companies industry lower index: %w", err)
	}
	// An Ad campaign's utm_campaign is unique case-insensitively among live
	// campaigns (the handler answers 409 first; this backs it up).
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_ad_campaigns_utm_campaign_unique ON ad_campaigns (LOWER(TRIM(utm_campaign))) WHERE deleted_at IS NULL AND utm_campaign <> ''`).Error; err != nil {
		return fmt.Errorf("create ad_campaigns utm_campaign unique index: %w", err)
	}

	// Lead.CompanyID (FK) replaces the old free-text CompanyName column:
	// backfill every existing Lead's link from that text BEFORE dropping the
	// column, same ordering constraint as the username/sku drops above (this
	// one just can't happen at the top since it needs the data first).
	if err := backfillLeadCompanyIDs(db); err != nil {
		return err
	}
	if db.Migrator().HasColumn(&models.Lead{}, "company_name") {
		if err := db.Migrator().DropColumn(&models.Lead{}, "company_name"); err != nil {
			return fmt.Errorf("drop legacy company_name column: %w", err)
		}
	}
	if err := BackfillLeadContactIDs(db); err != nil {
		return err
	}
	if err := BackfillCardPositions(db); err != nil {
		return err
	}
	if err := BackfillStageEnteredAt(db); err != nil {
		return err
	}
	// After BackfillStageEnteredAt: won_at is filled from stage_entered_at.
	if err := BackfillDealWonAt(db); err != nil {
		return err
	}
	if err := MigrateCompanySizeDefaults(db); err != nil {
		return err
	}
	if err := BackfillProjectCompletionFiles(db); err != nil {
		return err
	}
	if err := BackfillInstallmentAlertContexts(db); err != nil {
		return err
	}
	// Before BackfillDealValueQuotes: that one links Deals by their Accepted
	// quote's taxable amount, which this changes for the quotes it converts.
	if err := KeepLegacyInclTaxQuoteTotals(db); err != nil {
		return err
	}
	if err := BackfillDealValueQuotes(db); err != nil {
		return err
	}
	return nil
}

// BackfillTeamBoardAssignees copies team_board_cards.assigned_to into
// team_board_card_assignees for cards that have no assignee rows yet (cards
// written before multiple assignees, soft-deleted ones included). Idempotent.
func BackfillTeamBoardAssignees(db *gorm.DB) error {
	err := db.Exec(`INSERT INTO team_board_card_assignees (card_id, user_id, created_at)
SELECT c.id, c.assigned_to, NOW() FROM team_board_cards c
WHERE c.assigned_to IS NOT NULL
AND NOT EXISTS (SELECT 1 FROM team_board_card_assignees a WHERE a.card_id = c.id)
ORDER BY c.id`).Error
	if err != nil {
		return fmt.Errorf("backfill team board assignees: %w", err)
	}
	return nil
}

// SeedTeamBoardLanes creates the four default Team Board lanes when the
// table is empty, so existing cards (whose statuses are those lanes' keys)
// keep working. Idempotent: once any lane exists nothing is touched, so a
// lane an Admin deleted is not brought back.
func SeedTeamBoardLanes(db *gorm.DB) error {
	var n int64
	if err := db.Model(&models.TeamBoardLane{}).Count(&n).Error; err != nil {
		return fmt.Errorf("count team board lanes: %w", err)
	}
	if n > 0 {
		return nil
	}
	lanes := append([]models.TeamBoardLane{}, models.DefaultTeamBoardLanes...)
	if err := db.Create(&lanes).Error; err != nil {
		return fmt.Errorf("seed team board lanes: %w", err)
	}
	return nil
}

// legacyInclTaxQuotesBackfill names KeepLegacyInclTaxQuoteTotals'
// data_migrations row.
const legacyInclTaxQuotesBackfill = "legacy_incl_tax_quote_totals"

// inclTaxFixMergedAt is when the tax-inclusive VAT fix (PR #77) merged to
// main. Every quote created before it was priced by the old rule, which added
// 7% VAT on top of the item prices whatever price_type said.
var inclTaxFixMergedAt = time.Date(2026, 10, 1, 4, 43, 48, 0, time.UTC)

// KeepLegacyInclTaxQuoteTotals (called from AutoMigrate) keeps the totals a
// customer already saw on quotes priced before the tax-inclusive VAT fix.
// The old rule treated item prices as tax-exclusive and added VAT on top,
// which is exactly what excl_tax computes now. So each non-draft
// (sent/accepted/rejected) incl_tax quote with VAT on, created before the
// fix, is switched to price_type excl_tax: its subtotal, VAT, grand total,
// PDF and the deal's receivable come out exactly as before. Drafts weren't
// sent to anyone and keep the corrected tax-inclusive calculation.
//
// A Deal whose value is linked to one of these quotes (value_quote_id) is
// unlinked and its value left as it is: the boot never rewrites revenue
// (same rule as BackfillDealValueQuotes); it is linked again the next time one
// of its quotes is accepted. No audit rows: nothing a user did. Runs once
// (runOnce), so a quote made tax-inclusive after the fix is never touched.
func KeepLegacyInclTaxQuoteTotals(db *gorm.DB) error {
	return runOnce(db, legacyInclTaxQuotesBackfill, func(tx *gorm.DB) error {
		var ids []uint
		err := tx.Raw(`
			UPDATE quotes SET price_type = ?
			WHERE price_type = ? AND vat_enabled AND status IN ? AND created_at < ?
			RETURNING id`,
			models.QuotePriceTypeExclTax, models.QuotePriceTypeInclTax,
			[]models.QuoteStatus{models.QuoteStatusSent, models.QuoteStatusAccepted, models.QuoteStatusRejected},
			inclTaxFixMergedAt).Scan(&ids).Error
		if err != nil {
			return fmt.Errorf("keep legacy incl_tax quote totals: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		res := tx.Exec(`UPDATE deals SET value_quote_id = NULL WHERE value_quote_id IN ?`, ids)
		if res.Error != nil {
			return fmt.Errorf("unlink deals from legacy incl_tax quotes: %w", res.Error)
		}
		log.Printf("legacy incl_tax quotes: kept the pre-fix totals of %d sent/accepted/rejected quote(s) by switching them to excl_tax; unlinked %d deal value(s) from them, values unchanged", len(ids), res.RowsAffected)
		return nil
	})
}

// dealValueQuotesBackfill names BackfillDealValueQuotes' data_migrations row.
const dealValueQuotesBackfill = "deal_value_quotes_backfill"

// BackfillDealValueQuotes (called from AutoMigrate) links existing Deals to
// the Accepted quote their value already follows. For each non-deleted Deal
// with no value_quote_id whose latest Accepted quote (created_at, then id)
// has priced items: when the Deal's value already equals the value that
// quote syncs (utils.DealValueFromQuote, to within utils.MoneyEpsilon), set
// value_quote_id to it and value to that exact rounded amount. A Deal whose
// value differs is left untouched (the boot never rewrites revenue) and
// only counted in the log: it stays unlinked, so its value stays editable
// as before, and is linked the next time one of its quotes is accepted. No
// audit rows: nothing a user did. Runs once (runOnce): afterwards the quote handlers
// keep the link in step.
func BackfillDealValueQuotes(db *gorm.DB) error {
	return runOnce(db, dealValueQuotesBackfill, func(tx *gorm.DB) error {
		var rows []struct {
			models.Quote
			DealValue float64
		}
		err := tx.Raw(`
			SELECT DISTINCT ON (q.deal_id) q.*, d.value AS deal_value
			FROM quotes q
			JOIN deals d ON d.id = q.deal_id AND d.deleted_at IS NULL AND d.value_quote_id IS NULL
			WHERE q.status = ?
			ORDER BY q.deal_id, q.created_at DESC, q.id DESC`, models.QuoteStatusAccepted).Scan(&rows).Error
		if err != nil {
			return fmt.Errorf("load accepted quotes for deal value backfill: %w", err)
		}
		linked, mismatched := 0, 0
		for i := range rows {
			value, ok := utils.DealValueFromQuote(&rows[i].Quote)
			if !ok {
				continue
			}
			if !utils.SameMoney(rows[i].DealValue, value) {
				mismatched++
				continue
			}
			if err := tx.Exec(`UPDATE deals SET value = ?, value_quote_id = ? WHERE id = ?`,
				value, rows[i].ID, rows[i].DealID).Error; err != nil {
				return fmt.Errorf("link deal %d to quote %d: %w", rows[i].DealID, rows[i].ID, err)
			}
			linked++
		}
		if linked > 0 || mismatched > 0 {
			log.Printf("deal value backfill: linked %d deal(s) to their accepted quote; left %d deal(s) whose value differs from their accepted quote's taxable amount unlinked and unchanged", linked, mismatched)
		}
		return nil
	})
}

// installmentAlertContextsBackfill names BackfillInstallmentAlertContexts'
// data_migrations row.
const installmentAlertContextsBackfill = "installment_alert_contexts_backfill"

// BackfillInstallmentAlertContexts (called from AutoMigrate)
// re-keys payment_installment NotificationLog rows written before
// the rule's context became the alert state ("due_soon"/"overdue"). Those
// rows have context "", so without this every installment already alerted
// would alert again under its new key. Each row gets the state it fired in:
// "overdue" if the installment was already past due when notified, else
// "due_soon", so a due-soon alert still gets its overdue follow-up later.
// Runs once (runOnce): "" is never written for this rule type afterwards.
func BackfillInstallmentAlertContexts(db *gorm.DB) error {
	return runOnce(db, installmentAlertContextsBackfill, func(tx *gorm.DB) error {
		err := tx.Exec(`
			UPDATE notification_logs nl
			SET context = CASE WHEN pi.due_date < nl.notified_at THEN 'overdue' ELSE 'due_soon' END
			FROM notification_rules r, payment_installments pi
			WHERE nl.rule_id = r.id AND r.entity_type = ? AND nl.context = '' AND pi.id = nl.entity_id`,
			models.NotificationEntityPaymentInstallment).Error
		if err != nil {
			return fmt.Errorf("backfill installment alert contexts: %w", err)
		}
		return nil
	})
}

// companySizeLegacyNames maps each current default Company Size name
// (models.DefaultCompanySizeOptions) to the unit-less name it was seeded
// under before 2026-09-22.
var companySizeLegacyNames = map[string]string{
	"1-10 คน":     "1-10",
	"11-50 คน":    "11-50",
	"51-200 คน":   "51-200",
	"201-500 คน":  "201-500",
	"501-1000 คน": "501-1000",
	"1000+ คน":    "1000+",
}

// companySizeCatchAll is the bucket added to the defaults on 2026-09-22. Its
// presence also marks this migration as done (see below).
const companySizeCatchAll = "> 100 คน"

// MigrateCompanySizeDefaults (called from AutoMigrate)
// brings a database seeded before 2026-09-22 up to the current
// Company Size defaults. The defaults are only inserted into an
// empty table (cmd/api/main.go), so existing databases kept the old
// unit-less names and never got the "> 100 คน" bucket.
//
// It renames each old default to its "… คน" name and repoints every Company
// using it (Company.size stores the option's name, and Create/Update reject a
// size that isn't an active option, so a rename without this would break
// saving those Companies), then adds "> 100 คน". All in one transaction,
// via UpdateColumn so no Company's updated_at moves (it's not a user edit).
//
// Runs once: it does nothing if "> 100 คน" already exists in any state
// (including deactivated), so an Admin's later renames are never undone on a
// restart. It also does nothing on an empty table, which the seed handles.
func MigrateCompanySizeDefaults(db *gorm.DB) error {
	var total, catchAll int64
	if err := db.Model(&models.CompanySizeOption{}).Unscoped().Count(&total).Error; err != nil {
		return fmt.Errorf("count company sizes: %w", err)
	}
	if err := db.Model(&models.CompanySizeOption{}).Unscoped().Where("name = ?", companySizeCatchAll).Count(&catchAll).Error; err != nil {
		return fmt.Errorf("check company size catch-all: %w", err)
	}
	if total == 0 || catchAll > 0 {
		return nil
	}

	return db.Transaction(func(tx *gorm.DB) error {
		for _, def := range models.DefaultCompanySizeOptions {
			legacy, ok := companySizeLegacyNames[def.Name]
			if !ok {
				continue
			}
			var current, old int64
			if err := tx.Model(&models.CompanySizeOption{}).Unscoped().Where("name = ?", def.Name).Count(&current).Error; err != nil {
				return err
			}
			if err := tx.Model(&models.CompanySizeOption{}).Unscoped().Where("name = ?", legacy).Count(&old).Error; err != nil {
				return err
			}
			if old == 0 {
				continue
			}
			// Only rename when the new name is free; either way Companies
			// move to the new name so they stay valid.
			if current == 0 {
				if err := tx.Model(&models.CompanySizeOption{}).Unscoped().Where("name = ?", legacy).UpdateColumn("name", def.Name).Error; err != nil {
					return fmt.Errorf("rename company size %q: %w", legacy, err)
				}
			}
			if err := tx.Model(&models.Company{}).Unscoped().Where("size = ?", legacy).UpdateColumn("size", def.Name).Error; err != nil {
				return fmt.Errorf("repoint companies from size %q: %w", legacy, err)
			}
		}
		if err := tx.Create(&models.CompanySizeOption{Name: companySizeCatchAll, IsActive: true}).Error; err != nil {
			return fmt.Errorf("add company size %q: %w", companySizeCatchAll, err)
		}
		log.Printf("Migrated company sizes to the current defaults (added %q)", companySizeCatchAll)
		return nil
	})
}

// BackfillStageEnteredAt populates the new Deal/Lead/Prospect
// stage_entered_at column (see models/stage_entered.go) for rows created
// before it existed. Only touches rows still NULL, so it's safe to re-run on
// every boot. Best available evidence per table:
//   - deals: the latest stage_changed audit row, else updated_at (older stage
//     edits made through the Overview form weren't audited)
//   - leads/prospects: created_at while still in the initial "New" lane (it
//     never moved), else updated_at (status changes were never audited)
//
// updated_at can only be later than the real move, never earlier, so a
// backfilled "days in stage" can under-count but never over-count.
func BackfillStageEnteredAt(db *gorm.DB) error {
	stmts := []struct{ table, sql string }{
		{"deals", `
			UPDATE deals d SET stage_entered_at = COALESCE(
				(SELECT MAX(a.created_at) FROM audit_log_entries a
				 WHERE a.entity_type = 'deal' AND a.entity_id = d.id AND a.action = 'stage_changed'),
				d.updated_at)
			WHERE d.stage_entered_at IS NULL`},
		{"leads", `
			UPDATE leads SET stage_entered_at = CASE WHEN status = 'New' THEN created_at ELSE updated_at END
			WHERE stage_entered_at IS NULL`},
		// A converted Lead sits in the Overview's Converted lane from the
		// moment it converted, which its Deal's created_at records exactly.
		// Before 2026-09-23 conversion didn't restamp stage_entered_at when
		// the Lead was already Qualified, so move any earlier value up to
		// the conversion. Idempotent: conversions since then already match.
		// previous_stage (added 2026-09-24) for Deals that moved before it
		// existed: the "before" stage of their latest stage_changed audit
		// row. Leads/Prospects have no stage audit, so theirs start filling
		// in from their next move. Only touches rows still NULL.
		//
		// Driven from the NULL deals, one entity_id-indexed lookup each,
		// rather than a DISTINCT ON over every deal's stage_changed rows;
		// that scanned and sorted the whole audit log on every boot to find
		// the handful of rows (usually none) left to fill. Kept re-runnable
		// rather than runOnce: a stage move made by an instance still on the
		// old code during a rolling deploy lands after a one-shot run would
		// have fired, and this picks it up on the next boot.
		{"deals (previous_stage)", `
			UPDATE deals d SET previous_stage = a.stage
			FROM (
				SELECT n.id, (
					SELECT al.before->>'stage' FROM audit_log_entries al
					WHERE al.entity_type = 'deal' AND al.entity_id = n.id AND al.action = 'stage_changed'
					ORDER BY al.created_at DESC, al.id DESC LIMIT 1
				) AS stage
				FROM deals n WHERE n.previous_stage IS NULL
			) a
			WHERE a.id = d.id AND a.stage IS NOT NULL`},
		{"leads (converted)", `
			UPDATE leads l SET stage_entered_at = d.created_at
			FROM deals d
			WHERE d.id = l.converted_deal_id
			  AND (l.stage_entered_at IS NULL OR l.stage_entered_at < d.created_at)`},
		{"prospects", `
			UPDATE prospects SET stage_entered_at = CASE WHEN status = 'New' THEN created_at ELSE updated_at END
			WHERE stage_entered_at IS NULL`},
	}
	for _, st := range stmts {
		if err := db.Exec(st.sql).Error; err != nil {
			return fmt.Errorf("backfill %s stage_entered_at: %w", st.table, err)
		}
	}
	return nil
}

// BackfillDealWonAt brings deals.won_at (added 2026-10-01, see
// models.Deal.WonAt) in line with status for rows written before it existed,
// or by an instance still on older code mid rolling deploy:
//   - a won Deal with no won_at gets the best evidence of when it became
//     Won: stage_entered_at (when it entered its current, Won, lane),
//     else updated_at. A Deal won at an open stage (status won without a
//     stage move) can only be dated that way approximately.
//   - a Deal that isn't won but still has a won_at (reopened by old code,
//     which didn't know to clear it) has it cleared.
//
// Both statements only touch rows that disagree, so it's re-runnable on
// every boot, like BackfillStageEnteredAt. UPDATE without GORM: no
// updated_at bump, these aren't user edits.
func BackfillDealWonAt(db *gorm.DB) error {
	stmts := []string{
		`UPDATE deals SET won_at = COALESCE(stage_entered_at, updated_at, created_at)
		 WHERE status = 'won' AND won_at IS NULL`,
		`UPDATE deals SET won_at = NULL WHERE status <> 'won' AND won_at IS NOT NULL`,
	}
	for _, sql := range stmts {
		if err := db.Exec(sql).Error; err != nil {
			return fmt.Errorf("backfill deals won_at: %w", err)
		}
	}
	return nil
}

// runOnce runs fn and records name in data_migrations in one transaction,
// or does nothing if name is already recorded, for data migrations whose
// "already done" state can't be read back off the data itself.
func runOnce(db *gorm.DB, name string, fn func(tx *gorm.DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var done int64
		if err := tx.Model(&models.DataMigration{}).Where("name = ?", name).Count(&done).Error; err != nil {
			return fmt.Errorf("check data migration %q: %w", name, err)
		}
		if done > 0 {
			return nil
		}
		if err := fn(tx); err != nil {
			return err
		}
		return tx.Create(&models.DataMigration{Name: name, AppliedAt: time.Now()}).Error
	})
}

// cardPositionsBackfill names BackfillCardPositions' data_migrations row.
const cardPositionsBackfill = "card_positions_backfill"

// BackfillCardPositions (called from AutoMigrate)
// gives every Deal/Lead/Prospect still at position 0 a real Kanban position
// (see Deal.Position's doc comment), appended after the lane's highest
// non-zero position in created_at order. Partitioned per lane (Stage for
// deals, Status for leads/prospects) since positions are only compared
// within a lane.
//
// Runs once (runOnce): 0 is also a valid drag-move result (e.g. the midpoint
// of -1 and 1), so a "still at 0" check alone would move such a card on
// every boot. The single run covers both databases from before the column
// existed (every row at 0) and rows created at 0 by the Lead/Prospect
// conversion paths before they assigned positions.
func BackfillCardPositions(db *gorm.DB) error {
	return runOnce(db, cardPositionsBackfill, func(tx *gorm.DB) error {
		backfills := []struct {
			table     string
			laneField string
		}{
			{"deals", "stage"},
			{"leads", "status"},
			{"prospects", "status"},
		}
		for _, b := range backfills {
			sql := fmt.Sprintf(`
				UPDATE %[1]s SET position = sub.base + sub.rn
				FROM (
					SELECT z.id,
						ROW_NUMBER() OVER (PARTITION BY z.%[2]s ORDER BY z.created_at, z.id) AS rn,
						COALESCE((SELECT MAX(o.position) FROM %[1]s o WHERE o.%[2]s = z.%[2]s AND o.position <> 0), 0) AS base
					FROM %[1]s z WHERE z.position = 0
				) sub
				WHERE %[1]s.id = sub.id`, b.table, b.laneField)
			if err := tx.Exec(sql).Error; err != nil {
				return fmt.Errorf("backfill %s position: %w", b.table, err)
			}
		}
		return nil
	})
}

// backfillCompanyDomains populates the new Company.Domain column (added
// alongside the indexed-domain-lookup optimization in ImportCompanies) for
// any pre-existing row AutoMigrate didn't/couldn't set: the column is new,
// so every row created before this migration has it blank. Idempotent and
// cheap to re-run: it only touches rows where domain is still empty.
func backfillCompanyDomains(db *gorm.DB) error {
	// A shared platform host (facebook.com, line.me, ...) is never a
	// company's identity (utils.CompanyDomain): clear any stored before that.
	for _, host := range utils.SharedWebsiteHosts() {
		if err := db.Model(&models.Company{}).Where("domain = ? OR domain LIKE ?", host, "%."+host).Update("domain", "").Error; err != nil {
			return fmt.Errorf("clear shared website host %s: %w", host, err)
		}
	}
	var companies []models.Company
	if err := db.Where("website <> '' AND domain = ''").Find(&companies).Error; err != nil {
		return fmt.Errorf("load companies for domain backfill: %w", err)
	}
	for _, co := range companies {
		domain := utils.CompanyDomain(co.Website)
		if domain == "" {
			continue
		}
		if err := db.Model(&models.Company{}).Where("id = ?", co.ID).Update("domain", domain).Error; err != nil {
			return fmt.Errorf("backfill domain for company %d: %w", co.ID, err)
		}
	}
	return nil
}

// NormalizeCompanyTaxIDs (called from AutoMigrate)
// rewrites every stored tax_id into utils.NormalizeTaxID's form, the form
// Create/Update now save and ?tax_id= matches, so a row saved earlier as
// "0-1055-55555-55-5" is still found by its 13 digits. A value that
// normalizes to nothing becomes NULL. Includes soft-deleted rows, so a
// restored Company matches too. UpdateColumn leaves updated_at alone: this
// fixes the stored format, it isn't an edit, so it mustn't show up in an
// ?updated_since= sync. Cheap to re-run on every boot: it only loads rows
// that aren't already plain digits.
func NormalizeCompanyTaxIDs(db *gorm.DB) error {
	var companies []models.Company
	if err := db.Unscoped().Select("id", "tax_id").Where("tax_id !~ '^[0-9]+$'").Find(&companies).Error; err != nil {
		return fmt.Errorf("load companies for tax_id normalization: %w", err)
	}
	for _, co := range companies {
		normalized := utils.NormalizeTaxID(*co.TaxID)
		if normalized == *co.TaxID {
			continue
		}
		var value interface{}
		if normalized != "" {
			value = normalized
		}
		if err := db.Unscoped().Model(&models.Company{}).Where("id = ?", co.ID).UpdateColumn("tax_id", value).Error; err != nil {
			return fmt.Errorf("normalize tax_id for company %d: %w", co.ID, err)
		}
	}
	return nil
}

// ensureQuoteRevisionFK makes quotes.revision_of_id a real foreign key to
// quotes(id). Added by hand rather than through a GORM association, which
// would put a RevisionOf field on the Quote JSON. ON DELETE SET NULL: only a
// Draft can be deleted, and its copies just lose the link.
func ensureQuoteRevisionFK(db *gorm.DB) error {
	err := db.Exec(`
		DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_quotes_revision_of') THEN
				ALTER TABLE quotes ADD CONSTRAINT fk_quotes_revision_of
					FOREIGN KEY (revision_of_id) REFERENCES quotes(id) ON DELETE SET NULL;
			END IF;
		END $$`).Error
	if err != nil {
		return fmt.Errorf("add quotes revision_of_id foreign key: %w", err)
	}
	return nil
}

// ensureDealValueQuoteFK makes deals.value_quote_id a real foreign key to
// quotes(id), by hand for the same reason as ensureQuoteRevisionFK. ON
// DELETE SET NULL: a deleted quote unlinks the Deal, which keeps its value.
func ensureDealValueQuoteFK(db *gorm.DB) error {
	err := db.Exec(`
		DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_deals_value_quote') THEN
				ALTER TABLE deals ADD CONSTRAINT fk_deals_value_quote
					FOREIGN KEY (value_quote_id) REFERENCES quotes(id) ON DELETE SET NULL;
			END IF;
		END $$`).Error
	if err != nil {
		return fmt.Errorf("add deals value_quote_id foreign key: %w", err)
	}
	return nil
}

// ensureCompanyDomainUniqueIndex backs conflictingCompanyDomain's app-level
// pre-check (companies.go) with a real DB constraint; that check alone is a
// check-then-act race: two concurrent Creates for the same domain can both
// pass it before either commits. This partial unique index (excluding blank
// domains and soft-deleted rows) is what actually makes the second one fail,
// which Create/Update then turn back into the same friendly 409.
//
// Not fatal if it can't be created: a deployment with real pre-existing
// duplicate domains (from before this feature existed) would fail the index
// creation outright, and that's a data problem for a human to resolve (merge
// or clear one side), not something that should block the whole app from
// starting. Logged so it isn't silently unenforced.
func ensureCompanyDomainUniqueIndex(db *gorm.DB) error {
	err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_companies_domain_unique
		ON companies (domain) WHERE domain <> '' AND deleted_at IS NULL
	`).Error
	if err != nil {
		log.Printf("database: could not create unique company domain index (likely pre-existing duplicate domains, needs manual cleanup): %v", err)
	}
	return nil
}

// BackfillLowercaseTags normalizes every Company/Contact Tags array to
// lowercase/trimmed/deduplicated: what normalizeTags (handlers/companies.go)
// applies on every write, so the case-insensitive `?tag=` filter can stay a
// plain `= ANY(tags)` the GIN index serves. Only rewrites rows that need it
// (tagsNeedNormalizing), so on clean data it writes nothing; kept
// re-runnable rather than runOnce to heal rows a non-normalizing writer
// (e.g. an old instance mid rolling deploy) leaves behind.
func BackfillLowercaseTags(db *gorm.DB) error {
	for _, table := range []string{"companies", "contacts"} {
		if err := db.Exec(fmt.Sprintf(`
			UPDATE %s SET tags = ARRAY(SELECT DISTINCT LOWER(TRIM(t)) FROM unnest(tags) t WHERE TRIM(t) <> '')
			WHERE tags IS NOT NULL AND array_length(tags, 1) > 0 AND %s`, table, tagsNeedNormalizing),
		).Error; err != nil {
			return fmt.Errorf("backfill lowercase %s tags: %w", table, err)
		}
	}
	return nil
}

// tagsNeedNormalizing matches a tags array the normalization above would
// change: an element that isn't already lowercase/trimmed, is blank or
// NULL, or a duplicate. Compared element-wise rather than as `tags <>
// ARRAY(SELECT DISTINCT ...)`, since DISTINCT's output order isn't stable
// and an already-normalized row could still compare unequal.
const tagsNeedNormalizing = `(
	EXISTS (SELECT 1 FROM unnest(tags) t WHERE t IS NULL OR t <> LOWER(TRIM(t)) OR TRIM(t) = '')
	OR (SELECT COUNT(*) FROM unnest(tags)) <> (SELECT COUNT(DISTINCT t) FROM unnest(tags) t)
)`

// backfillLeadCompanyIDs links every pre-existing Lead's old free-text
// company_name to a real Company via the new CompanyID column, run once
// (per row) as part of the 2026-08-24 migration off free-text company_name
// entirely. Reads company_name via raw SQL rather than models.Lead, since
// that field no longer exists on the struct by the time this runs: the
// column itself is still physically present (AutoMigrate never drops
// columns, so it's there to read right up until the DropColumn call after
// this), but couldn't be read through GORM's usual model-scan path.
// Idempotent and cheap to re-run: WHERE company_id IS NULL means every row
// this successfully processes drops out of the query on the next run.
func backfillLeadCompanyIDs(db *gorm.DB) error {
	if !db.Migrator().HasColumn(&models.Lead{}, "company_name") {
		return nil // already dropped by a prior run; nothing left to read
	}

	type leadCompanyName struct {
		ID          uint
		CompanyName string
	}
	var rows []leadCompanyName
	if err := db.Table("leads").
		Select("id, company_name").
		Where("company_id IS NULL AND company_name IS NOT NULL AND company_name <> ''").
		Find(&rows).Error; err != nil {
		return fmt.Errorf("load leads for company_id backfill: %w", err)
	}

	for _, row := range rows {
		var company models.Company
		// Same case/whitespace-insensitive match as stores/companies.ts's
		// findByName getter on the frontend: reuse an existing Company
		// rather than creating a near-duplicate for a differently-cased or
		// padded spelling of the same name.
		err := db.Where("LOWER(TRIM(name)) = LOWER(TRIM(?))", row.CompanyName).First(&company).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			company = models.Company{Name: row.CompanyName, Status: models.StatusActive}
			if err := db.Create(&company).Error; err != nil {
				return fmt.Errorf("create company %q for lead %d backfill: %w", row.CompanyName, row.ID, err)
			}
		} else if err != nil {
			return fmt.Errorf("look up company %q for lead %d backfill: %w", row.CompanyName, row.ID, err)
		}
		if err := db.Model(&models.Lead{}).Where("id = ?", row.ID).Update("company_id", company.ID).Error; err != nil {
			return fmt.Errorf("backfill company_id for lead %d: %w", row.ID, err)
		}
	}
	return nil
}

// BackfillLeadContactIDs links each Lead converted from a Potential
// Customer (prospect_id set) that has a Company but no contact_id to the
// Contact that conversion resolved or created: the lowest-id non-deleted
// Contact at the Lead's Company with the same email (trimmed, lowercased),
// else the same phone (utils.NormalizePhone). Lead.contact_id arrived on
// 2026-12-12; Prospect Convert sets it from then on. Only rows with a match
// are written, so a re-run touches nothing.
func BackfillLeadContactIDs(db *gorm.DB) error {
	phoneL, phoneC := utils.NormalizedPhoneSQL("l.phone"), utils.NormalizedPhoneSQL("c.phone")
	err := db.Exec(`
		WITH m AS (
			SELECT l.id, COALESCE(
				(SELECT c.id FROM contacts c
				 WHERE c.deleted_at IS NULL AND c.company_id = l.company_id
				   AND LOWER(TRIM(l.email)) <> '' AND LOWER(TRIM(c.email)) = LOWER(TRIM(l.email))
				 ORDER BY c.id LIMIT 1),
				(SELECT c.id FROM contacts c
				 WHERE c.deleted_at IS NULL AND c.company_id = l.company_id
				   AND c.phone <> '' AND ` + phoneL + ` <> '' AND ` + phoneC + ` = ` + phoneL + `
				 ORDER BY c.id LIMIT 1)
			) AS contact_id
			FROM leads l
			WHERE l.prospect_id IS NOT NULL AND l.company_id IS NOT NULL AND l.contact_id IS NULL
		)
		UPDATE leads SET contact_id = m.contact_id, updated_at = NOW()
		FROM m WHERE leads.id = m.id AND m.contact_id IS NOT NULL`).Error
	if err != nil {
		return fmt.Errorf("backfill leads.contact_id: %w", err)
	}
	return nil
}

// BackfillProjectCompletionFiles copies a Project's single evidence file
// (completion_file_url/name, from before a closure took several files)
// into completion_files. Only touches rows with a file and an empty list,
// so it's re-runnable on every boot.
func BackfillProjectCompletionFiles(db *gorm.DB) error {
	err := db.Exec(`UPDATE projects
		SET completion_files = jsonb_build_array(jsonb_build_object('url', completion_file_url, 'name', COALESCE(completion_file_name, '')))
		WHERE completion_file_url IS NOT NULL AND completion_files = '[]'::jsonb`).Error
	if err != nil {
		return fmt.Errorf("backfill projects.completion_files: %w", err)
	}
	return nil
}

// MergeProductionIntoOperation moves every Production user to Operation
// (2026-12-05: the two roles were merged; Operation does everything
// Production did plus Tasks). Bumping token_version signs them out once, so
// the app reloads their new role. Runs on every boot; a no-op once done.
func MergeProductionIntoOperation(db *gorm.DB) error {
	if err := db.Exec(
		"UPDATE users SET role = ?, token_version = token_version + 1 WHERE role = ?",
		models.RoleOperation, models.RoleProduction,
	).Error; err != nil {
		return fmt.Errorf("merge Production users into Operation: %w", err)
	}
	return nil
}

// migrateOutcomeNoteTypes moves a post-closure note's single required
// note_type (2026-12-14 first release) into the note_types tag list, then
// drops the old column. Idempotent: does nothing once note_type is gone.
func migrateOutcomeNoteTypes(db *gorm.DB) error {
	if !db.Migrator().HasColumn(&models.OutcomeNote{}, "note_type") {
		return nil
	}
	if err := db.Exec(`UPDATE outcome_notes SET note_types = ARRAY[note_type] WHERE note_type <> '' AND note_types = '{}'`).Error; err != nil {
		return fmt.Errorf("backfill outcome_notes.note_types: %w", err)
	}
	if err := db.Migrator().DropColumn(&models.OutcomeNote{}, "note_type"); err != nil {
		return fmt.Errorf("drop outcome_notes.note_type: %w", err)
	}
	return nil
}
