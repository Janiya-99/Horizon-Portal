package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/config"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/database"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/accounting"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/identity"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/jobs"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/storage"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/server"
)

func setupIntegrationApp(t *testing.T) (*fiber.App, *server.Dependencies) {
	t.Helper()

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set; skipping integration tests")
	}

	cfg := &config.Config{
		Port:                "8080",
		DatabaseURL:         dbURL,
		JWTSecret:           "integration-test-jwt-secret-key-at-least-32-bytes",
		JWTIssuer:           "horizon-portal",
		JWTAccessTTLMinutes: 15,
		MinIOEndpoint:       envOr("MINIO_ENDPOINT", "localhost:9000"),
		MinIOAccessKey:      envOr("MINIO_ACCESS_KEY", "horizon_minio"),
		MinIOSecretKey:      envOr("MINIO_SECRET_KEY", "horizon_minio_secret"),
		MinIOUseSSL:         false,
		MinIOBucketCVs:      envOr("MINIO_BUCKET_CVS", "horizon-cvs"),
		MinIOBucketDocs:     envOr("MINIO_BUCKET_DOCS", "horizon-docs"),
		CORSAllowOrigins:    "http://localhost:3000",
	}

	ctx := context.Background()
	pool, err := database.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(pool.Close)

	s3Client, err := storage.NewS3Client(ctx, cfg)
	if err != nil {
		t.Fatalf("init s3: %v", err)
	}
	storageSvc := storage.NewService(s3Client, cfg.MinIOBucketCVs, cfg.MinIOBucketDocs)

	workers := river.NewWorkers()
	river.AddWorker(workers, &jobs.GenerateJobEmbeddingWorker{})
	riverClient, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Workers: workers,
	})
	if err != nil {
		t.Fatalf("init river: %v", err)
	}

	deps := &server.Dependencies{
		Config:      cfg,
		Pool:        pool,
		Queries:     db.New(pool),
		Storage:     storageSvc,
		RiverClient: riverClient,
	}

	return server.NewApp(*deps), deps
}

func TestStage2EndToEndFlow(t *testing.T) {
	app, deps := setupIntegrationApp(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	// Cleanup test data in reverse FK order after test finishes.
	var createdUserIDs []uuid.UUID
	var createdPeriodIDs []uuid.UUID
	var createdJobIDs []uuid.UUID
	var createdCompanyIDs []uuid.UUID
	var createdReferralIDs []uuid.UUID
	var createdConsentIDs []uuid.UUID
	var createdJournalIDs []uuid.UUID

	t.Cleanup(func() {
		for _, id := range createdJournalIDs {
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM journal_entry_lines WHERE journal_entry_id = $1`, id)
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM journal_entries WHERE id = $1`, id)
		}
		for _, id := range createdPeriodIDs {
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM accounting_periods WHERE id = $1`, id)
		}
		for _, id := range createdReferralIDs {
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM referral_applications WHERE id = $1`, id)
		}
		for _, id := range createdJobIDs {
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM river_job WHERE args->>'job_listing_id' = $1`, id.String())
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM job_listings WHERE id = $1`, id)
		}
		for _, id := range createdCompanyIDs {
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM hiring_companies WHERE id = $1`, id)
		}
		for _, id := range createdConsentIDs {
			_, _ = deps.Pool.Exec(ctx, `ALTER TABLE consent_audit_logs DISABLE TRIGGER trg_consent_audit_logs_append_only`)
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM consent_audit_logs WHERE id = $1`, id)
			_, _ = deps.Pool.Exec(ctx, `ALTER TABLE consent_audit_logs ENABLE TRIGGER trg_consent_audit_logs_append_only`)
		}
		for _, uid := range createdUserIDs {
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM candidate_profiles WHERE user_id = $1`, uid)
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM user_subscriptions WHERE user_id = $1`, uid)
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM user_settings WHERE user_id = $1`, uid)
			_, _ = deps.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, uid)
		}
	})

	// 1. Operational Health & Readiness
	status, _ := doJSON(t, app, http.MethodGet, "/health/live", "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /health/live = %d, want 200", status)
	}
	status, readyBody := doJSON(t, app, http.MethodGet, "/health/ready", "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /health/ready = %d (%s), want 200", status, string(readyBody))
	}

	// 2. Candidate Registration Atomicity + Trial + Review Gate
	candEmail := fmt.Sprintf("cand_%s@horizon.test", suffix)
	candPhone := fmt.Sprintf("+9477%07d", time.Now().UnixNano()%10000000)
	status, candRegBody := doJSON(t, app, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"email":        candEmail,
		"phone_e164":   candPhone,
		"password":     "CandidatePass#2026",
		"primary_role": "CANDIDATE",
		"full_name":    "Amaya Perera",
	})
	if status != http.StatusCreated {
		t.Fatalf("candidate register = %d (%s), want 201", status, string(candRegBody))
	}
	var candAuth identity.AuthResponse
	mustUnmarshal(t, candRegBody, &candAuth)
	createdUserIDs = append(createdUserIDs, candAuth.User.ID)

	// Duplicate registration returns 409 Conflict
	status, _ = doJSON(t, app, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"email":        candEmail,
		"phone_e164":   candPhone,
		"password":     "CandidatePass#2026",
		"primary_role": "CANDIDATE",
		"full_name":    "Amaya Perera",
	})
	if status != http.StatusConflict {
		t.Fatalf("duplicate register = %d, want 409", status)
	}

	// Login via phone_e164
	status, _ = doJSON(t, app, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"phone_e164": candPhone,
		"password":   "CandidatePass#2026",
	})
	if status != http.StatusOK {
		t.Fatalf("login by phone_e164 = %d, want 200", status)
	}

	// /auth/me verifies settings, TRIAL_FREE subscription, and PENDING_REVIEW candidate profile
	status, meBody := doJSON(t, app, http.MethodGet, "/api/v1/auth/me", candAuth.AccessToken, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /auth/me = %d (%s), want 200", status, string(meBody))
	}
	var me identity.MeResponse
	mustUnmarshal(t, meBody, &me)
	if me.Subscription == nil || me.Subscription.BillingPhase != "TRIAL_FREE" {
		t.Fatalf("expected TRIAL_FREE subscription, got %+v", me.Subscription)
	}
	if me.RoleProfileStatus["cv_review_status"] != "PENDING_REVIEW" {
		t.Fatalf("expected PENDING_REVIEW, got %+v", me.RoleProfileStatus)
	}

	// 3. RBAC Guards
	status, _ = doJSON(t, app, http.MethodGet, "/api/v1/auth/me", "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /auth/me = %d, want 401", status)
	}
	status, _ = doJSON(t, app, http.MethodPost, "/api/v1/employer/register", candAuth.AccessToken, map[string]any{
		"company_name":     "Wrong Role Co",
		"hr_contact_email": "hr@wrong.test",
	})
	if status != http.StatusForbidden {
		t.Fatalf("candidate calling employer/register = %d, want 403", status)
	}

	// 4. Pre-Signed Upload Validation
	status, _ = doJSON(t, app, http.MethodPost, "/api/v1/storage/presign-upload", candAuth.AccessToken, map[string]any{
		"purpose":         "CANDIDATE_CV",
		"file_name":       "huge.pdf",
		"content_type":    "application/pdf",
		"file_size_bytes": storage.MaxUploadBytes + 1,
		"sha256_checksum": strings.Repeat("a", 64),
	})
	if status != http.StatusBadRequest {
		t.Fatalf("oversized presign = %d, want 400", status)
	}

	status, presignBody := doJSON(t, app, http.MethodPost, "/api/v1/storage/presign-upload", candAuth.AccessToken, map[string]any{
		"purpose":         "CANDIDATE_CV",
		"file_name":       "amaya_cv.pdf",
		"content_type":    "application/pdf",
		"file_size_bytes": 102400,
		"sha256_checksum": strings.Repeat("b", 64),
	})
	if status != http.StatusOK {
		t.Fatalf("valid presign = %d (%s), want 200", status, string(presignBody))
	}
	var presignResp storage.PresignUploadResponse
	mustUnmarshal(t, presignBody, &presignResp)
	if presignResp.Bucket != deps.Config.MinIOBucketCVs || !strings.HasPrefix(presignResp.S3Key, "raw/") || presignResp.ExpiresInSeconds != 900 {
		t.Fatalf("unexpected presign response: %+v", presignResp)
	}

	// 5. Employer Registration, Admin Verification Gate, Direct Job + River Enqueue & Dispatched Applications
	empEmail := fmt.Sprintf("emp_%s@horizon.test", suffix)
	empPhone := fmt.Sprintf("+9471%07d", time.Now().UnixNano()%10000000)
	status, empRegBody := doJSON(t, app, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"email":        empEmail,
		"phone_e164":   empPhone,
		"password":     "EmployerPass#2026",
		"primary_role": "EMPLOYER",
	})
	if status != http.StatusCreated {
		t.Fatalf("employer register = %d (%s), want 201", status, string(empRegBody))
	}
	var empAuth identity.AuthResponse
	mustUnmarshal(t, empRegBody, &empAuth)
	createdUserIDs = append(createdUserIDs, empAuth.User.ID)

	status, compBody := doJSON(t, app, http.MethodPost, "/api/v1/employer/register", empAuth.AccessToken, map[string]any{
		"company_name":             "Horizon FinTech Ltd " + suffix,
		"business_registration_no": "PV-99881",
		"br_certificate_s3_key":    "br/test/cert.pdf",
		"br_certificate_sha256":    strings.Repeat("c", 64),
		"industry":                 "Financial Services",
		"hr_contact_email":         "hr@horizonfintech.test",
	})
	if status != http.StatusCreated {
		t.Fatalf("POST /employer/register = %d (%s), want 201", status, string(compBody))
	}
	var company struct {
		ID                 uuid.UUID `json:"id"`
		VerificationStatus string    `json:"verification_status"`
	}
	mustUnmarshal(t, compBody, &company)
	createdCompanyIDs = append(createdCompanyIDs, company.ID)
	if company.VerificationStatus != "PENDING" {
		t.Fatalf("expected PENDING status, got %s", company.VerificationStatus)
	}

	// Unverified employer cannot post jobs
	status, _ = doJSON(t, app, http.MethodPost, "/api/v1/employer/jobs", empAuth.AccessToken, map[string]any{
		"title":             "Senior Go Engineer",
		"description_clean": "Build modular monolith APIs",
		"location":          "Colombo",
		"employment_type":   "FULL_TIME",
	})
	if status != http.StatusForbidden {
		t.Fatalf("unverified employer job post = %d, want 403", status)
	}

	// Create ADMIN user directly in DB and issue JWT for admin actions
	adminID := uuid.New()
	adminHash, _ := identity.HashPassword("AdminPass#2026")
	_, err := deps.Pool.Exec(ctx, `
		INSERT INTO users (id, email, phone_e164, password_hash, primary_role, is_active)
		VALUES ($1, $2, $3, $4, 'ADMIN', TRUE)
	`, adminID, fmt.Sprintf("admin_%s@horizon.test", suffix), fmt.Sprintf("+9476%07d", time.Now().UnixNano()%10000000), adminHash)
	if err != nil {
		t.Fatalf("insert admin user: %v", err)
	}
	createdUserIDs = append(createdUserIDs, adminID)

	tokens := identity.NewTokenManager(deps.Config.JWTSecret, deps.Config.JWTIssuer, 15*time.Minute)
	adminToken, _, err := tokens.IssueAccessToken(adminID, "ADMIN")
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}

	// Employer cannot call admin verify
	status, _ = doJSON(t, app, http.MethodPatch, "/api/v1/admin/employers/"+company.ID.String()+"/verify", empAuth.AccessToken, map[string]any{
		"verification_status": "VERIFIED",
	})
	if status != http.StatusForbidden {
		t.Fatalf("employer calling admin verify = %d, want 403", status)
	}

	// Admin lists pending employers with BR presigned URL, then verifies
	status, listEmpBody := doJSON(t, app, http.MethodGet, "/api/v1/admin/employers?verification_status=PENDING", adminToken, nil)
	if status != http.StatusOK || !strings.Contains(string(listEmpBody), "br_certificate_url") {
		t.Fatalf("GET /admin/employers = %d (%s), expected 200 with br_certificate_url", status, string(listEmpBody))
	}

	status, _ = doJSON(t, app, http.MethodPatch, "/api/v1/admin/employers/"+company.ID.String()+"/verify", adminToken, map[string]any{
		"verification_status": "VERIFIED",
	})
	if status != http.StatusOK {
		t.Fatalf("PATCH /admin/employers/:id/verify = %d, want 200", status)
	}

	// Verified employer posts job -> 201 + River job enqueued
	status, jobBody := doJSON(t, app, http.MethodPost, "/api/v1/employer/jobs", empAuth.AccessToken, map[string]any{
		"title":             "Senior Go Engineer",
		"description_clean": "Build modular monolith APIs",
		"required_skills":   []string{"Go", "PostgreSQL"},
		"location":          "Colombo",
		"employment_type":   "FULL_TIME",
	})
	if status != http.StatusCreated {
		t.Fatalf("verified employer job post = %d (%s), want 201", status, string(jobBody))
	}
	var createdJob struct {
		ID             uuid.UUID `json:"id"`
		SourceType     string    `json:"source_type"`
		SourcePriority string    `json:"source_priority"`
	}
	mustUnmarshal(t, jobBody, &createdJob)
	createdJobIDs = append(createdJobIDs, createdJob.ID)
	if createdJob.SourceType != "DIRECT_EMPLOYER" || createdJob.SourcePriority != "DIRECT_EMPLOYER" {
		t.Fatalf("unexpected job source fields: %+v", createdJob)
	}

	var riverJobCount int
	err = deps.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM river_job WHERE kind = 'generate_job_embedding' AND args->>'job_listing_id' = $1`, createdJob.ID.String()).Scan(&riverJobCount)
	if err != nil || riverJobCount != 1 {
		t.Fatalf("expected 1 river_job for generate_job_embedding, got %d (err=%v)", riverJobCount, err)
	}

	// Verify /employer/applications excludes MATCHED and returns DISPATCHED with standardized_cv_url
	candProfileID := uuid.MustParse(me.RoleProfileStatus["candidate_profile_id"])
	_, err = deps.Pool.Exec(ctx, `UPDATE candidate_profiles SET standardized_cv_s3_key = $1 WHERE id = $2`, "standardized/test/cv.pdf", candProfileID)
	if err != nil {
		t.Fatalf("set standardized_cv_s3_key: %v", err)
	}

	consentID := uuid.New()
	_, err = deps.Pool.Exec(ctx, `
		INSERT INTO consent_audit_logs (
			id, user_id, consent_type, hiring_company_id, job_listing_id,
			target_entity_id, terms_version, terms_snapshot_hash, verification_reference,
			ip_address, consent_status
		) VALUES ($1, $2, 'CV_REFERRAL_DISPATCH', $3, $4, $4, 'v1', $5, 'otp-ref-1', '127.0.0.1', 'ACTIVE')
	`, consentID, candAuth.User.ID, company.ID, createdJob.ID, strings.Repeat("d", 64))
	if err != nil {
		t.Fatalf("insert consent_audit_log: %v", err)
	}
	createdConsentIDs = append(createdConsentIDs, consentID)

	dispatchedRefID := uuid.New()
	_, err = deps.Pool.Exec(ctx, `
		INSERT INTO referral_applications (
			id, candidate_profile_id, job_listing_id, match_score,
			consent_audit_log_id, referral_fee_cents, payment_status, pipeline_status, dispatched_at
		) VALUES ($1, $2, $3, 0.9200, $4, 50000, 'PAID', 'DISPATCHED', NOW())
	`, dispatchedRefID, candProfileID, createdJob.ID, consentID)
	if err != nil {
		t.Fatalf("insert dispatched referral: %v", err)
	}
	createdReferralIDs = append(createdReferralIDs, dispatchedRefID)

	// Also create a second job + MATCHED (unpaid) referral to ensure it is NOT returned
	job2ID := uuid.New()
	_, err = deps.Pool.Exec(ctx, `
		INSERT INTO job_listings (id, hiring_company_id, source_type, source_priority, dedup_hash, title, description_clean, employment_type, status)
		VALUES ($1, $2, 'DIRECT_EMPLOYER', 'DIRECT_EMPLOYER', $3, 'Staff Engineer', 'Desc', 'FULL_TIME', 'ACTIVE')
	`, job2ID, company.ID, strings.Repeat("e", 63)+"1")
	if err != nil {
		t.Fatalf("insert job2: %v", err)
	}
	createdJobIDs = append(createdJobIDs, job2ID)

	matchedRefID := uuid.New()
	_, err = deps.Pool.Exec(ctx, `
		INSERT INTO referral_applications (id, candidate_profile_id, job_listing_id, match_score, payment_status, pipeline_status)
		VALUES ($1, $2, $3, 0.8500, 'UNPAID', 'MATCHED')
	`, matchedRefID, candProfileID, job2ID)
	if err != nil {
		t.Fatalf("insert matched referral: %v", err)
	}
	createdReferralIDs = append(createdReferralIDs, matchedRefID)

	status, appsBody := doJSON(t, app, http.MethodGet, "/api/v1/employer/applications", empAuth.AccessToken, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /employer/applications = %d (%s), want 200", status, string(appsBody))
	}
	var appsResp struct {
		Applications []struct {
			ID                uuid.UUID `json:"id"`
			PipelineStatus    string    `json:"pipeline_status"`
			StandardizedCVURL string    `json:"standardized_cv_url"`
		} `json:"applications"`
	}
	mustUnmarshal(t, appsBody, &appsResp)
	if len(appsResp.Applications) != 1 || appsResp.Applications[0].ID != dispatchedRefID || appsResp.Applications[0].StandardizedCVURL == "" {
		t.Fatalf("expected only 1 dispatched application with presigned CV URL, got %+v", appsResp.Applications)
	}

	// 6. Phase 1 Double-Entry Accounting Core
	accSvc := accounting.NewService(deps.Queries)
	cashAcc, err := deps.Queries.GetAccountByCode(ctx, "1010")
	if err != nil {
		t.Fatalf("lookup account 1010: %v", err)
	}
	revAcc, err := deps.Queries.GetAccountByCode(ctx, "4010")
	if err != nil {
		t.Fatalf("lookup account 4010: %v", err)
	}

	// Open an accounting period for today
	today := time.Now().UTC()
	status, periodBody := doJSON(t, app, http.MethodPost, "/api/v1/admin/accounting/periods", adminToken, map[string]any{
		"period_name": fmt.Sprintf("TestPeriod_%s", suffix),
		"starts_on":   today.AddDate(0, 0, -1).Format("2006-01-02"),
		"ends_on":     today.AddDate(0, 0, 1).Format("2006-01-02"),
	})
	if status != http.StatusCreated {
		t.Fatalf("POST /admin/accounting/periods = %d (%s), want 201", status, string(periodBody))
	}
	var periodResp accounting.AccountingPeriodDTO
	mustUnmarshal(t, periodBody, &periodResp)
	createdPeriodIDs = append(createdPeriodIDs, periodResp.ID)

	// Balanced entry commits cleanly inside pgx.Tx
	tx, err := deps.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin accounting tx: %v", err)
	}
	entryID, err := accSvc.PostBalancedJournalEntry(ctx, tx, accounting.PostJournalEntryInput{
		ReferenceType: "REFERRAL_FEE",
		ReferenceID:   dispatchedRefID,
		Description:   "Stage 2 test referral fee revenue",
		PostedAt:      today,
		CreatedBy:     adminID,
		Lines: []accounting.JournalLineInput{
			{AccountID: uuid.UUID(cashAcc.ID.Bytes), DebitCents: 50000, CreditCents: 0},
			{AccountID: uuid.UUID(revAcc.ID.Bytes), DebitCents: 0, CreditCents: 50000},
		},
	})
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("PostBalancedJournalEntry failed: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit accounting tx: %v", err)
	}
	createdJournalIDs = append(createdJournalIDs, entryID)

	// Trial balance confirms debits == credits
	status, tbBody := doJSON(t, app, http.MethodGet, "/api/v1/admin/accounting/trial-balance", adminToken, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /admin/accounting/trial-balance = %d (%s), want 200", status, string(tbBody))
	}
	var tb accounting.TrialBalanceResponse
	mustUnmarshal(t, tbBody, &tb)
	if !tb.IsBalanced || tb.TotalDebitsCents != tb.TotalCreditsCents || tb.TotalDebitsCents < 50000 {
		t.Fatalf("unexpected trial balance: %+v", tb)
	}
}

func doJSON(t *testing.T, app *fiber.App, method, path, bearerToken string, payload any) (int, []byte) {
	t.Helper()
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		bodyReader = bytes.NewReader(raw)
	}

	req := httptest.NewRequest(method, path, bodyReader)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	return resp.StatusCode, respBytes
}

func mustUnmarshal(t *testing.T, data []byte, dst any) {
	t.Helper()
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatalf("unmarshal %s: %v", string(data), err)
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// Keep unused pgx/pgtype imports satisfied if needed.
var _ = pgx.ErrNoRows
var _ = pgtype.UUID{}

