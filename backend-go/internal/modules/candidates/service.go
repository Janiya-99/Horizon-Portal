package candidates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/storage"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
	platformjobs "github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/jobs"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
)

var sha256HexRegex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// OccupationCode represents an ISCO / standardized occupational classification.
type OccupationCode struct {
	Code  string `json:"code"`
	Title string `json:"title"`
}

// ConfirmUploadRequest is the payload for POST /api/v1/candidate/cv/confirm-upload.
type ConfirmUploadRequest struct {
	RawCVS3Key  string `json:"raw_cv_s3_key"`
	RawCVSHA256 string `json:"raw_cv_sha256"`
}

// ConfirmReviewRequest is the payload for PUT /api/v1/candidate/profile/confirm-review.
type ConfirmReviewRequest struct {
	ExtractedSkills []string         `json:"extracted_skills"`
	OccupationCodes []OccupationCode `json:"occupation_codes"`
	ExperienceYears float64          `json:"experience_years"`
	District        string           `json:"district"`
	WorkPreference  string           `json:"work_preference"`
}

// MentorSummary summarizes an optional linked mentor profile on the candidate's profile view.
type MentorSummary struct {
	ID                 uuid.UUID `json:"id"`
	Headline           string    `json:"headline"`
	VerificationStatus string    `json:"verification_status"`
	SessionFeeCents    int64     `json:"session_fee_cents"`
	IsAcceptingMentees bool      `json:"is_accepting_mentees"`
}

// CandidateProfileDTO is the candidate profile response with optional 15-min standardized CV URL.
type CandidateProfileDTO struct {
	ID                 uuid.UUID        `json:"id"`
	UserID             uuid.UUID        `json:"user_id"`
	FullName           string           `json:"full_name"`
	District           string           `json:"district,omitempty"`
	WorkPreference     string           `json:"work_preference"`
	RawCVS3Key         string           `json:"raw_cv_s3_key,omitempty"`
	StandardizedCVURL  string           `json:"standardized_cv_url,omitempty"`
	ExtractedSkills    []string         `json:"extracted_skills"`
	OccupationCodes    []OccupationCode `json:"occupation_codes"`
	ExperienceYears    string           `json:"experience_years"`
	CVReviewStatus     string           `json:"cv_review_status"`
	MentorProfile      *MentorSummary   `json:"mentor_profile,omitempty"`
}

// Service implements candidate CV upload confirmation and the mandatory review gate.
type Service struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	storage storage.Client
	river   *river.Client[pgx.Tx]
}

// NewService constructs a candidates Service.
func NewService(
	pool *pgxpool.Pool,
	queries *db.Queries,
	storageClient storage.Client,
	riverClient *river.Client[pgx.Tx],
) *Service {
	return &Service{
		pool:    pool,
		queries: queries,
		storage: storageClient,
		river:   riverClient,
	}
}

// ConfirmUpload records the uploaded raw CV key/checksum, sets PENDING_REVIEW, and enqueues ParseCVArgs.
func (s *Service) ConfirmUpload(ctx context.Context, userID uuid.UUID, req ConfirmUploadRequest) (*CandidateProfileDTO, error) {
	req.RawCVS3Key = strings.TrimSpace(req.RawCVS3Key)
	req.RawCVSHA256 = strings.TrimSpace(req.RawCVSHA256)

	if req.RawCVS3Key == "" {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_S3_KEY", "raw_cv_s3_key is required")
	}
	if !sha256HexRegex.MatchString(req.RawCVSHA256) {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_CHECKSUM", "raw_cv_sha256 must be a 64-character hex string")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TX_BEGIN_FAILED", "failed to begin upload confirmation transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := s.queries.WithTx(tx)
	updated, err := qtx.ConfirmRawCVUpload(ctx, db.ConfirmRawCVUploadParams{
		UserID:      pgtype.UUID{Bytes: userID, Valid: true},
		RawCvS3Key:  pgtype.Text{String: req.RawCVS3Key, Valid: true},
		RawCvSha256: pgtype.Text{String: req.RawCVSHA256, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httperr.New(http.StatusNotFound, "CANDIDATE_NOT_FOUND", "candidate profile not found")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "CV_CONFIRM_FAILED", "failed to update raw CV metadata", err)
	}

	profileUUID := uuid.UUID(updated.ID.Bytes)
	if s.river != nil {
		if _, err := s.river.InsertTx(ctx, tx, platformjobs.ParseCVArgs{
			CandidateProfileID: profileUUID,
			RawCVS3Key:         req.RawCVS3Key,
		}, nil); err != nil {
			return nil, httperr.Wrap(http.StatusInternalServerError, "PARSE_CV_ENQUEUE_FAILED", "failed to enqueue CV parsing job", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TX_COMMIT_FAILED", "failed to commit upload confirmation", err)
	}

	return toProfileDTO(updated, nil, ""), nil
}

// GetProfile returns the candidate's profile, optional mentor summary, and 15-minute standardized CV URL.
func (s *Service) GetProfile(ctx context.Context, userID uuid.UUID) (*CandidateProfileDTO, error) {
	pgUserID := pgtype.UUID{Bytes: userID, Valid: true}
	cp, err := s.queries.GetCandidateProfileByUserID(ctx, pgUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httperr.New(http.StatusNotFound, "CANDIDATE_NOT_FOUND", "candidate profile not found")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "CANDIDATE_LOOKUP_FAILED", "failed to load candidate profile", err)
	}

	var mentorSummary *MentorSummary
	if mp, err := s.queries.GetMentorProfileByUserID(ctx, pgUserID); err == nil {
		mentorSummary = &MentorSummary{
			ID:                 uuid.UUID(mp.ID.Bytes),
			Headline:           mp.Headline,
			VerificationStatus: mp.VerificationStatus,
			SessionFeeCents:    mp.SessionFeeCents,
			IsAcceptingMentees: mp.IsAcceptingMentees,
		}
	}

	var stdURL string
	if cp.StandardizedCvS3Key.Valid && cp.StandardizedCvS3Key.String != "" && s.storage != nil {
		url, err := s.storage.PresignDownload(ctx, s.storage.BucketCVs(), cp.StandardizedCvS3Key.String, storage.PresignExpiry)
		if err != nil {
			return nil, err
		}
		stdURL = url
	}

	return toProfileDTO(cp, mentorSummary, stdURL), nil
}

// ConfirmReview saves candidate-reviewed skills/metadata, sets CONFIRMED_BY_CANDIDATE, and enqueues MatchCandidateArgs.
func (s *Service) ConfirmReview(ctx context.Context, userID uuid.UUID, req ConfirmReviewRequest) (*CandidateProfileDTO, error) {
	req.WorkPreference = strings.ToUpper(strings.TrimSpace(req.WorkPreference))
	switch req.WorkPreference {
	case "FULL_TIME", "CONTRACT", "BOTH":
	default:
		return nil, httperr.New(http.StatusBadRequest, "INVALID_WORK_PREFERENCE", "work_preference must be FULL_TIME, CONTRACT, or BOTH")
	}

	if req.ExperienceYears < 0 || req.ExperienceYears > 70 {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_EXPERIENCE_YEARS", "experience_years must be between 0 and 70")
	}

	if req.ExtractedSkills == nil {
		req.ExtractedSkills = []string{}
	}
	if req.OccupationCodes == nil {
		req.OccupationCodes = []OccupationCode{}
	}

	skillsJSON, err := json.Marshal(req.ExtractedSkills)
	if err != nil {
		return nil, httperr.Wrap(http.StatusBadRequest, "INVALID_SKILLS", "failed to encode extracted_skills", err)
	}
	occJSON, err := json.Marshal(req.OccupationCodes)
	if err != nil {
		return nil, httperr.Wrap(http.StatusBadRequest, "INVALID_OCCUPATION_CODES", "failed to encode occupation_codes", err)
	}

	var expNumeric pgtype.Numeric
	if err := expNumeric.Scan(fmt.Sprintf("%.1f", req.ExperienceYears)); err != nil {
		return nil, httperr.Wrap(http.StatusBadRequest, "INVALID_EXPERIENCE_YEARS", "failed to parse experience_years", err)
	}

	var districtText pgtype.Text
	if d := strings.TrimSpace(req.District); d != "" {
		districtText = pgtype.Text{String: d, Valid: true}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TX_BEGIN_FAILED", "failed to begin review confirmation transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := s.queries.WithTx(tx)
	updated, err := qtx.ConfirmCandidateProfileReview(ctx, db.ConfirmCandidateProfileReviewParams{
		UserID:          pgtype.UUID{Bytes: userID, Valid: true},
		ExtractedSkills: skillsJSON,
		OccupationCodes: occJSON,
		ExperienceYears: expNumeric,
		District:        districtText,
		WorkPreference:  req.WorkPreference,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httperr.New(http.StatusNotFound, "CANDIDATE_NOT_FOUND", "candidate profile not found")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "CONFIRM_REVIEW_FAILED", "failed to confirm candidate review", err)
	}

	profileUUID := uuid.UUID(updated.ID.Bytes)
	if s.river != nil {
		if _, err := s.river.InsertTx(ctx, tx, platformjobs.MatchCandidateArgs{
			CandidateProfileID: profileUUID,
		}, nil); err != nil {
			return nil, httperr.Wrap(http.StatusInternalServerError, "MATCH_ENQUEUE_FAILED", "failed to enqueue candidate matching job", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TX_COMMIT_FAILED", "failed to commit review confirmation", err)
	}

	return toProfileDTO(updated, nil, ""), nil
}

func toProfileDTO(cp db.CandidateProfile, mentor *MentorSummary, stdURL string) *CandidateProfileDTO {
	var skills []string
	_ = json.Unmarshal(cp.ExtractedSkills, &skills)
	if skills == nil {
		skills = []string{}
	}

	var occs []OccupationCode
	_ = json.Unmarshal(cp.OccupationCodes, &occs)
	if occs == nil {
		occs = []OccupationCode{}
	}

	expStr := "0.0"
	if raw, err := cp.ExperienceYears.MarshalJSON(); err == nil {
		expStr = strings.Trim(string(raw), `"`)
	}

	return &CandidateProfileDTO{
		ID:                uuid.UUID(cp.ID.Bytes),
		UserID:            uuid.UUID(cp.UserID.Bytes),
		FullName:          cp.FullName,
		District:          cp.District.String,
		WorkPreference:    cp.WorkPreference,
		RawCVS3Key:        cp.RawCvS3Key.String,
		StandardizedCVURL: stdURL,
		ExtractedSkills:   skills,
		OccupationCodes:   occs,
		ExperienceYears:   expStr,
		CVReviewStatus:    cp.CvReviewStatus,
		MentorProfile:     mentor,
	}
}

