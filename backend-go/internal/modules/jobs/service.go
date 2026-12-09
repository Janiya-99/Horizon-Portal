package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/employers"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
	platformjobs "github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/jobs"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
)

// CreateDirectJobRequest is the payload for POST /api/v1/employer/jobs.
type CreateDirectJobRequest struct {
	Title               string     `json:"title"`
	DescriptionClean    string     `json:"description_clean"`
	RequiredSkills      []string   `json:"required_skills"`
	OccupationCodes     []string   `json:"occupation_codes"`
	Location            string     `json:"location"`
	EmploymentType      string     `json:"employment_type"`
	ApplicationDeadline *time.Time `json:"application_deadline,omitempty"`
}

// JobDTO represents a created job listing.
type JobDTO struct {
	ID              uuid.UUID `json:"id"`
	HiringCompanyID uuid.UUID `json:"hiring_company_id"`
	SourceType      string    `json:"source_type"`
	SourcePriority  string    `json:"source_priority"`
	DedupHash       string    `json:"dedup_hash"`
	Title           string    `json:"title"`
	Location        string    `json:"location,omitempty"`
	EmploymentType  string    `json:"employment_type"`
	Status          string    `json:"status"`
	LastVerifiedAt  time.Time `json:"last_verified_at"`
}

// Service implements direct employer vacancy creation and River embedding job dispatch.
type Service struct {
	pool      *pgxpool.Pool
	queries   *db.Queries
	companies employers.CompanyProvider
	river     *river.Client[pgx.Tx]
}

// NewService constructs a jobs Service.
func NewService(
	pool *pgxpool.Pool,
	queries *db.Queries,
	companies employers.CompanyProvider,
	riverClient *river.Client[pgx.Tx],
) *Service {
	return &Service{
		pool:      pool,
		queries:   queries,
		companies: companies,
		river:     riverClient,
	}
}

// ComputeDedupHash computes sha256(lowercase(trim(title) + "|" + trim(company_name) + "|" + trim(location))).
func ComputeDedupHash(title, companyName, location string) string {
	raw := strings.ToLower(
		strings.TrimSpace(title) + "|" +
			strings.TrimSpace(companyName) + "|" +
			strings.TrimSpace(location),
	)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// CreateDirectJob verifies employer status, inserts a direct job listing, and enqueues embedding generation atomically.
func (s *Service) CreateDirectJob(ctx context.Context, employerUserID uuid.UUID, req CreateDirectJobRequest) (*JobDTO, error) {
	company, err := s.companies.GetCompanyByOwner(ctx, employerUserID)
	if err != nil {
		return nil, err
	}
	if company.VerificationStatus != "VERIFIED" {
		return nil, httperr.New(http.StatusForbidden, "EMPLOYER_NOT_VERIFIED", "only VERIFIED hiring companies can post job listings")
	}

	req.Title = strings.TrimSpace(req.Title)
	req.DescriptionClean = strings.TrimSpace(req.DescriptionClean)
	req.Location = strings.TrimSpace(req.Location)
	req.EmploymentType = strings.ToUpper(strings.TrimSpace(req.EmploymentType))

	if req.Title == "" {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_TITLE", "title is required")
	}
	if req.DescriptionClean == "" {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_DESCRIPTION", "description_clean is required")
	}
	if req.EmploymentType == "" {
		req.EmploymentType = "FULL_TIME"
	}

	skillsJSON, err := json.Marshal(nonNilSlice(req.RequiredSkills))
	if err != nil {
		return nil, httperr.Wrap(http.StatusBadRequest, "INVALID_SKILLS", "failed to encode required_skills", err)
	}
	occJSON, err := json.Marshal(nonNilSlice(req.OccupationCodes))
	if err != nil {
		return nil, httperr.Wrap(http.StatusBadRequest, "INVALID_OCCUPATION_CODES", "failed to encode occupation_codes", err)
	}

	dedupHash := ComputeDedupHash(req.Title, company.CompanyName, req.Location)
	now := time.Now().UTC()

	var deadline pgtype.Timestamptz
	if req.ApplicationDeadline != nil {
		deadline = pgtype.Timestamptz{Time: *req.ApplicationDeadline, Valid: true}
	}

	var loc pgtype.Text
	if req.Location != "" {
		loc = pgtype.Text{String: req.Location, Valid: true}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TX_BEGIN_FAILED", "failed to begin job creation transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := s.queries.WithTx(tx)
	created, err := qtx.CreateJobListing(ctx, db.CreateJobListingParams{
		HiringCompanyID:     pgtype.UUID{Bytes: company.ID, Valid: true},
		SourceType:          "DIRECT_EMPLOYER",
		SourcePriority:      "DIRECT_EMPLOYER",
		DedupHash:           dedupHash,
		Title:               req.Title,
		DescriptionClean:    req.DescriptionClean,
		RequiredSkills:      skillsJSON,
		OccupationCodes:     occJSON,
		Location:            loc,
		EmploymentType:      req.EmploymentType,
		Status:              "ACTIVE",
		ApplicationDeadline: deadline,
		LastVerifiedAt:      pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, httperr.New(http.StatusConflict, "DUPLICATE_JOB_LISTING", "an identical job listing already exists")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "JOB_CREATE_FAILED", "failed to create job listing", err)
	}

	jobUUID := uuid.UUID(created.ID.Bytes)
	if s.river != nil {
		if _, err := s.river.InsertTx(ctx, tx, platformjobs.GenerateJobEmbeddingArgs{
			JobListingID: jobUUID,
		}, nil); err != nil {
			return nil, httperr.Wrap(http.StatusInternalServerError, "JOB_ENQUEUE_FAILED", "failed to enqueue job embedding task", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TX_COMMIT_FAILED", "failed to commit job listing", err)
	}

	return &JobDTO{
		ID:              jobUUID,
		HiringCompanyID: uuid.UUID(created.HiringCompanyID.Bytes),
		SourceType:      created.SourceType,
		SourcePriority:  created.SourcePriority,
		DedupHash:       created.DedupHash,
		Title:           created.Title,
		Location:        created.Location.String,
		EmploymentType:  created.EmploymentType,
		Status:          created.Status,
		LastVerifiedAt:  created.LastVerifiedAt.Time,
	}, nil
}

func nonNilSlice(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

