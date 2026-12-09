package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/config"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/database"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/candidates"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/identity"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/jobs"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/matching"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/storage"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/server"
)

type stubAIClient struct {
	verifyActive bool
	verifyReason string
}

func (s *stubAIClient) ParseCV(context.Context, uuid.UUID, string) error  { return nil }
func (s *stubAIClient) EnrichJob(context.Context, uuid.UUID) error        { return nil }
func (s *stubAIClient) CrawlBatch(context.Context, []string, string) error { return nil }
func (s *stubAIClient) VerifyListing(context.Context, string) (bool, string, error) {
	return s.verifyActive, s.verifyReason, nil
}

func TestStage3ReviewGateMatchingAndExpiry(t *testing.T) {
	dbURL := envOr("DATABASE_URL", "")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set; skipping Stage 3 integration test")
	}

	ctx := context.Background()
	cfg := &config.Config{
		Port:                "8080",
		DatabaseURL:         dbURL,
		JWTSecret:           "stage3-integration-test-secret-key-32bytes",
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
	queries := db.New(pool)

	riverClient, err := river.NewClient(riverpgxv5.New(pool), &river.Config{})
	if err != nil {
		t.Fatalf("init river: %v", err)
	}

	stubAI := &stubAIClient{verifyActive: false, verifyReason: "position filled"}
	deps := server.Dependencies{
		Config:      cfg,
		Pool:        pool,
		Queries:     queries,
		Storage:     storageSvc,
		RiverClient: riverClient,
		AI:          stubAI,
	}
	app := server.NewApp(deps)

	suffix := uuid.NewString()[:8]
	var cleanupUserIDs []uuid.UUID
	var cleanupCompanyIDs []uuid.UUID
	var cleanupJobIDs []uuid.UUID

	t.Cleanup(func() {
		for _, jid := range cleanupJobIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM referral_applications WHERE job_listing_id = $1`, jid)
			_, _ = pool.Exec(ctx, `DELETE FROM job_listings WHERE id = $1`, jid)
		}
		for _, cid := range cleanupCompanyIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM hiring_companies WHERE id = $1`, cid)
		}
		for _, uid := range cleanupUserIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM river_job WHERE args->>'candidate_profile_id' IN (SELECT id::text FROM candidate_profiles WHERE user_id = $1)`, uid)
			_, _ = pool.Exec(ctx, `DELETE FROM candidate_profiles WHERE user_id = $1`, uid)
			_, _ = pool.Exec(ctx, `DELETE FROM user_subscriptions WHERE user_id = $1`, uid)
			_, _ = pool.Exec(ctx, `DELETE FROM user_settings WHERE user_id = $1`, uid)
			_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, uid)
		}
	})

	// 1. Register candidate (starts in PENDING_REVIEW)
	candEmail := fmt.Sprintf("s3_cand_%s@horizon.test", suffix)
	candPhone := fmt.Sprintf("+9472%07d", time.Now().UnixNano()%10000000)
	status, regBody := doJSON(t, app, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"email":        candEmail,
		"phone_e164":   candPhone,
		"password":     "Stage3Pass#2026",
		"primary_role": "CANDIDATE",
		"full_name":    "Kasun Bandara",
	})
	if status != http.StatusCreated {
		t.Fatalf("register = %d (%s)", status, string(regBody))
	}
	var candAuth identity.AuthResponse
	mustUnmarshal(t, regBody, &candAuth)
	cleanupUserIDs = append(cleanupUserIDs, candAuth.User.ID)

	// Confirm raw CV upload -> enqueues parse_cv River job
	status, confirmUploadBody := doJSON(t, app, http.MethodPost, "/api/v1/candidate/cv/confirm-upload", candAuth.AccessToken, map[string]any{
		"raw_cv_s3_key": "raw/test/kasun_cv.pdf",
		"raw_cv_sha256": strings.Repeat("a", 64),
	})
	if status != http.StatusOK {
		t.Fatalf("confirm-upload = %d (%s)", status, string(confirmUploadBody))
	}
	var cpDTO candidates.CandidateProfileDTO
	mustUnmarshal(t, confirmUploadBody, &cpDTO)

	var parseJobCount int
	err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM river_job WHERE kind = 'parse_cv' AND args->>'candidate_profile_id' = $1`, cpDTO.ID.String()).Scan(&parseJobCount)
	if err != nil || parseJobCount != 1 {
		t.Fatalf("expected 1 parse_cv river_job, got %d (err=%v)", parseJobCount, err)
	}

	// Create a hiring company + active DIRECT_EMPLOYER job + 1536-dim identical vectors
	company, err := queries.CreateHiringCompany(ctx, db.CreateHiringCompanyParams{
		CompanyName:        "Horizon Tech " + suffix,
		HrContactEmail:     "hr@horizontech.test",
		VerificationStatus: "VERIFIED",
	})
	if err != nil {
		t.Fatalf("create company: %v", err)
	}
	companyUUID := uuid.UUID(company.ID.Bytes)
	cleanupCompanyIDs = append(cleanupCompanyIDs, companyUUID)

	vecSlice := make([]float32, 1536)
	vecSlice[0] = 1.0
	vec := pgvector.NewVector(vecSlice)

	dedup := jobs.ComputeDedupHash("Backend Go Developer", company.CompanyName, "Colombo")
	jobRow, err := queries.UpsertPrioritizedJobListing(ctx, db.UpsertPrioritizedJobListingParams{
		HiringCompanyID:  company.ID,
		SourceType:       "DIRECT_EMPLOYER",
		SourcePriority:   "DIRECT_EMPLOYER",
		DedupHash:        dedup,
		Title:            "Backend Go Developer",
		DescriptionClean: "Build Go PostgreSQL and Docker microservices in Colombo",
		RequiredSkills:   []byte(`["Go","PostgreSQL","Docker"]`),
		OccupationCodes:  []byte(`[{"code":"2512","title":"Software Developers"}]`),
		Location:         pgtype.Text{String: "Colombo", Valid: true},
		EmploymentType:   "FULL_TIME",
		ScrapedAt:        pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
		ExpiresAt:        pgtype.Timestamptz{Time: time.Now().UTC().Add(30 * 24 * time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatalf("upsert direct job: %v", err)
	}
	jobUUID := uuid.UUID(jobRow.ID.Bytes)
	cleanupJobIDs = append(cleanupJobIDs, jobUUID)

	// Verify source priority preservation: SCRAPED upsert with same dedup_hash must NOT downgrade DIRECT_EMPLOYER
	downgradeAttempt, err := queries.UpsertPrioritizedJobListing(ctx, db.UpsertPrioritizedJobListingParams{
		HiringCompanyID:  company.ID,
		SourceType:       "SCRAPED",
		SourcePriority:   "SCRAPED",
		DedupHash:        dedup,
		Title:            "Backend Go Developer",
		DescriptionClean: "Scraped copy",
		RequiredSkills:   []byte(`["Go"]`),
		OccupationCodes:  []byte(`[]`),
		Location:         pgtype.Text{String: "Colombo", Valid: true},
		EmploymentType:   "FULL_TIME",
	})
	if err != nil {
		t.Fatalf("upsert scraped duplicate: %v", err)
	}
	if downgradeAttempt.SourcePriority != "DIRECT_EMPLOYER" {
		t.Fatalf("expected DIRECT_EMPLOYER preserved, got %s", downgradeAttempt.SourcePriority)
	}

	_, err = pool.Exec(ctx, `UPDATE job_listings SET job_embedding = $1 WHERE id = $2`, vec, jobUUID)
	if err != nil {
		t.Fatalf("set job_embedding: %v", err)
	}
	_, err = pool.Exec(ctx, `UPDATE candidate_profiles SET profile_embedding = $1 WHERE id = $2`, vec, cpDTO.ID)
	if err != nil {
		t.Fatalf("set profile_embedding: %v", err)
	}

	// 2. Mandatory CV Review Gate: matching MUST produce 0 matches while PENDING_REVIEW
	matcher := matching.NewEngine(queries, stubAI)
	preCount, err := matcher.MatchCandidate(ctx, cpDTO.ID)
	if err != nil {
		t.Fatalf("MatchCandidate while PENDING_REVIEW: %v", err)
	}
	if preCount != 0 {
		t.Fatalf("expected 0 matches while PENDING_REVIEW, got %d", preCount)
	}

	// 3. Confirm Review -> CONFIRMED_BY_CANDIDATE + match_candidate River job enqueued
	status, confirmRevBody := doJSON(t, app, http.MethodPut, "/api/v1/candidate/profile/confirm-review", candAuth.AccessToken, map[string]any{
		"extracted_skills": []string{"Go", "PostgreSQL", "Docker"},
		"occupation_codes": []map[string]string{{"code": "2512", "title": "Software Developers"}},
		"experience_years": 3.5,
		"district":         "Colombo",
		"work_preference":  "BOTH",
	})
	if status != http.StatusOK {
		t.Fatalf("confirm-review = %d (%s)", status, string(confirmRevBody))
	}

	var matchJobCount int
	err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM river_job WHERE kind = 'match_candidate' AND args->>'candidate_profile_id' = $1`, cpDTO.ID.String()).Scan(&matchJobCount)
	if err != nil || matchJobCount != 1 {
		t.Fatalf("expected 1 match_candidate river_job, got %d (err=%v)", matchJobCount, err)
	}

	// Run matcher now that candidate is CONFIRMED_BY_CANDIDATE
	postCount, err := matcher.MatchCandidate(ctx, cpDTO.ID)
	if err != nil {
		t.Fatalf("MatchCandidate after confirmation: %v", err)
	}
	if postCount < 1 {
		t.Fatalf("expected >= 1 match after confirmation, got %d", postCount)
	}

	// Verify GET /api/v1/candidate/opportunities returns match_explanation
	status, oppsBody := doJSON(t, app, http.MethodGet, "/api/v1/candidate/opportunities", candAuth.AccessToken, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /candidate/opportunities = %d (%s)", status, string(oppsBody))
	}
	var oppsResp struct {
		Opportunities []matching.OpportunityDTO `json:"opportunities"`
	}
	if err := json.Unmarshal(oppsBody, &oppsResp); err != nil || len(oppsResp.Opportunities) == 0 {
		t.Fatalf("expected >= 1 opportunity, got %s", string(oppsBody))
	}
	opp := oppsResp.Opportunities[0]
	if opp.MatchExplanation.CompositeScore < matching.MatchThreshold || len(opp.MatchExplanation.MatchedSkills) == 0 {
		t.Fatalf("unexpected match_explanation: %+v", opp.MatchExplanation)
	}

	// 4. Pre-apply active check: mark job as stale SCRAPED (10h ago) -> stubAI returns expired -> 410 Gone
	_, err = pool.Exec(ctx, `
		UPDATE job_listings
		SET source_type = 'SCRAPED',
		    source_url = 'https://example.com/jobs/expired-123',
		    last_verified_at = NOW() - INTERVAL '10 hours'
		WHERE id = $1
	`, jobUUID)
	if err != nil {
		t.Fatalf("mark job stale scraped: %v", err)
	}

	status, verifyBody := doJSON(t, app, http.MethodPost, "/api/v1/candidate/opportunities/"+opp.ID.String()+"/verify-active", candAuth.AccessToken, nil)
	if status != http.StatusGone {
		t.Fatalf("expected 410 Gone for expired scraped listing, got %d (%s)", status, string(verifyBody))
	}
}

