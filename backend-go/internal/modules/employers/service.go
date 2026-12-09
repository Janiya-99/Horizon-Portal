package employers

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/storage"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
)

var sha256Regex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// CompanyProvider exposes read-only company verification lookup across module boundaries.
type CompanyProvider interface {
	GetCompanyByOwner(ctx context.Context, ownerUserID uuid.UUID) (*CompanyDTO, error)
}

// RegisterCompanyRequest is the payload for POST /api/v1/employer/register.
type RegisterCompanyRequest struct {
	CompanyName            string `json:"company_name"`
	BusinessRegistrationNo string `json:"business_registration_no"`
	BRCertificateS3Key     string `json:"br_certificate_s3_key"`
	BRCertificateSHA256    string `json:"br_certificate_sha256"`
	Industry               string `json:"industry"`
	HRContactEmail         string `json:"hr_contact_email"`
}

// VerifyCompanyRequest is the payload for PATCH /api/v1/admin/employers/:id/verify.
type VerifyCompanyRequest struct {
	VerificationStatus string `json:"verification_status"`
}

// CompanyDTO represents a hiring company record with an optional short-lived BR certificate URL.
type CompanyDTO struct {
	ID                     uuid.UUID `json:"id"`
	OwnerUserID            uuid.UUID `json:"owner_user_id"`
	CompanyName            string    `json:"company_name"`
	BusinessRegistrationNo string    `json:"business_registration_no,omitempty"`
	BRCertificateS3Key     string    `json:"br_certificate_s3_key,omitempty"`
	BRCertificateSHA256    string    `json:"br_certificate_sha256,omitempty"`
	BRCertificateURL       string    `json:"br_certificate_url,omitempty"`
	Industry               string    `json:"industry,omitempty"`
	HRContactEmail         string    `json:"hr_contact_email"`
	VerificationStatus     string    `json:"verification_status"`
	CreatedAt              time.Time `json:"created_at"`
}

// EmployerApplicationDTO represents a dispatched/interviewing/placed candidate application for an employer.
type EmployerApplicationDTO struct {
	ID                 uuid.UUID  `json:"id"`
	CandidateProfileID uuid.UUID  `json:"candidate_profile_id"`
	JobListingID       uuid.UUID  `json:"job_listing_id"`
	JobTitle           string     `json:"job_title"`
	CandidateFullName  string     `json:"candidate_full_name"`
	CandidateDistrict  string     `json:"candidate_district,omitempty"`
	ExperienceYears    string     `json:"experience_years"`
	MatchScore         string     `json:"match_score"`
	PipelineStatus     string     `json:"pipeline_status"`
	DispatchedAt       *time.Time `json:"dispatched_at,omitempty"`
	StandardizedCVURL  string     `json:"standardized_cv_url,omitempty"`
}

// Service implements employer registration, admin verification, and dispatched application queries.
type Service struct {
	queries *db.Queries
	storage storage.Client
}

// NewService constructs an employers Service.
func NewService(queries *db.Queries, storageClient storage.Client) *Service {
	return &Service{
		queries: queries,
		storage: storageClient,
	}
}

// RegisterCompany creates a hiring_companies record with PENDING verification status.
func (s *Service) RegisterCompany(ctx context.Context, ownerUserID uuid.UUID, req RegisterCompanyRequest) (*CompanyDTO, error) {
	req.CompanyName = strings.TrimSpace(req.CompanyName)
	req.HRContactEmail = strings.ToLower(strings.TrimSpace(req.HRContactEmail))
	req.BusinessRegistrationNo = strings.TrimSpace(req.BusinessRegistrationNo)
	req.BRCertificateS3Key = strings.TrimSpace(req.BRCertificateS3Key)
	req.BRCertificateSHA256 = strings.TrimSpace(req.BRCertificateSHA256)
	req.Industry = strings.TrimSpace(req.Industry)

	if req.CompanyName == "" {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_COMPANY_NAME", "company_name is required")
	}
	if req.HRContactEmail == "" || !strings.Contains(req.HRContactEmail, "@") {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_EMAIL", "a valid hr_contact_email is required")
	}
	if req.BRCertificateSHA256 != "" && !sha256Regex.MatchString(req.BRCertificateSHA256) {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_CHECKSUM", "br_certificate_sha256 must be a 64-character hex string")
	}

	pgOwner := pgtype.UUID{Bytes: ownerUserID, Valid: true}
	if existing, err := s.queries.GetHiringCompanyByOwnerUserID(ctx, pgOwner); err == nil && existing.ID.Valid {
		return nil, httperr.New(http.StatusConflict, "COMPANY_ALREADY_REGISTERED", "employer already has a registered hiring company")
	}

	created, err := s.queries.CreateHiringCompany(ctx, db.CreateHiringCompanyParams{
		OwnerUserID:            pgOwner,
		CompanyName:            req.CompanyName,
		BusinessRegistrationNo: textOrNull(req.BusinessRegistrationNo),
		BrCertificateS3Key:     textOrNull(req.BRCertificateS3Key),
		BrCertificateSha256:    textOrNull(req.BRCertificateSHA256),
		Industry:               textOrNull(req.Industry),
		HrContactEmail:         req.HRContactEmail,
		VerificationStatus:     "PENDING",
	})
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "COMPANY_CREATE_FAILED", "failed to register hiring company", err)
	}

	return toCompanyDTO(created), nil
}

// GetCompanyByOwner returns the hiring company owned by the given user ID.
func (s *Service) GetCompanyByOwner(ctx context.Context, ownerUserID uuid.UUID) (*CompanyDTO, error) {
	row, err := s.queries.GetHiringCompanyByOwnerUserID(ctx, pgtype.UUID{Bytes: ownerUserID, Valid: true})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httperr.New(http.StatusForbidden, "EMPLOYER_NOT_REGISTERED", "employer company profile is not registered")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "COMPANY_LOOKUP_FAILED", "failed to look up hiring company", err)
	}
	return toCompanyDTO(row), nil
}

// VerifyCompany updates a hiring company's verification status to VERIFIED or SUSPENDED.
func (s *Service) VerifyCompany(ctx context.Context, companyID uuid.UUID, status string) (*CompanyDTO, error) {
	status = strings.ToUpper(strings.TrimSpace(status))
	if status != "VERIFIED" && status != "SUSPENDED" {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_STATUS", "verification_status must be VERIFIED or SUSPENDED")
	}

	updated, err := s.queries.UpdateHiringCompanyVerification(ctx, db.UpdateHiringCompanyVerificationParams{
		ID:                 pgtype.UUID{Bytes: companyID, Valid: true},
		VerificationStatus: status,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httperr.New(http.StatusNotFound, "COMPANY_NOT_FOUND", "hiring company not found")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "COMPANY_VERIFY_FAILED", "failed to update verification status", err)
	}

	return toCompanyDTO(updated), nil
}

// ListCompaniesForAdmin lists hiring companies filtered by status and attaches 15-minute BR presigned URLs.
func (s *Service) ListCompaniesForAdmin(ctx context.Context, status string, limit, offset int32) ([]CompanyDTO, error) {
	status = strings.ToUpper(strings.TrimSpace(status))
	if status != "" {
		switch status {
		case "UNVERIFIED", "PENDING", "VERIFIED", "SUSPENDED":
		default:
			return nil, httperr.New(http.StatusBadRequest, "INVALID_STATUS", "invalid verification_status filter")
		}
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}

	rows, err := s.queries.ListHiringCompaniesByStatus(ctx, db.ListHiringCompaniesByStatusParams{
		Column1: status,
		Limit:   limit,
		Offset:  offset,
	})
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "COMPANY_LIST_FAILED", "failed to list hiring companies", err)
	}

	out := make([]CompanyDTO, 0, len(rows))
	for _, r := range rows {
		dto := *toCompanyDTO(r)
		if dto.BRCertificateS3Key != "" && s.storage != nil {
			url, err := s.storage.PresignDownload(ctx, s.storage.BucketDocs(), dto.BRCertificateS3Key, storage.PresignExpiry)
			if err != nil {
				return nil, err
			}
			dto.BRCertificateURL = url
		}
		out = append(out, dto)
	}
	return out, nil
}

// ListDispatchedApplications returns only DISPATCHED, INTERVIEWING, or PLACED applications with 15-min CV download URLs.
func (s *Service) ListDispatchedApplications(ctx context.Context, employerUserID uuid.UUID, limit, offset int32) ([]EmployerApplicationDTO, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}

	rows, err := s.queries.ListDispatchedApplicationsForEmployer(ctx, db.ListDispatchedApplicationsForEmployerParams{
		OwnerUserID: pgtype.UUID{Bytes: employerUserID, Valid: true},
		Limit:       limit,
		Offset:      offset,
	})
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "APPLICATIONS_LIST_FAILED", "failed to fetch dispatched applications", err)
	}

	out := make([]EmployerApplicationDTO, 0, len(rows))
	for _, r := range rows {
		item := EmployerApplicationDTO{
			ID:                 uuid.UUID(r.ID.Bytes),
			CandidateProfileID: uuid.UUID(r.CandidateProfileID.Bytes),
			JobListingID:       uuid.UUID(r.JobListingID.Bytes),
			JobTitle:           r.JobTitle,
			CandidateFullName:  r.CandidateFullName,
			CandidateDistrict:  r.CandidateDistrict.String,
			ExperienceYears:    numericToString(r.ExperienceYears),
			MatchScore:         numericToString(r.MatchScore),
			PipelineStatus:     r.PipelineStatus,
		}
		if r.DispatchedAt.Valid {
			t := r.DispatchedAt.Time
			item.DispatchedAt = &t
		}
		if r.StandardizedCvS3Key.Valid && r.StandardizedCvS3Key.String != "" && s.storage != nil {
			url, err := s.storage.PresignDownload(ctx, s.storage.BucketCVs(), r.StandardizedCvS3Key.String, storage.PresignExpiry)
			if err != nil {
				return nil, err
			}
			item.StandardizedCVURL = url
		}
		out = append(out, item)
	}
	return out, nil
}

func toCompanyDTO(c db.HiringCompany) *CompanyDTO {
	dto := &CompanyDTO{
		ID:                     uuid.UUID(c.ID.Bytes),
		CompanyName:            c.CompanyName,
		BusinessRegistrationNo: c.BusinessRegistrationNo.String,
		BRCertificateS3Key:     c.BrCertificateS3Key.String,
		BRCertificateSHA256:    c.BrCertificateSha256.String,
		Industry:               c.Industry.String,
		HRContactEmail:         c.HrContactEmail,
		VerificationStatus:     c.VerificationStatus,
		CreatedAt:              c.CreatedAt.Time,
	}
	if c.OwnerUserID.Valid {
		dto.OwnerUserID = uuid.UUID(c.OwnerUserID.Bytes)
	}
	return dto
}

func textOrNull(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}

func numericToString(n pgtype.Numeric) string {
	if !n.Valid || n.Int == nil {
		return "0"
	}
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return n.Int.String()
	}
	return strings.TrimRight(strings.TrimRight(
		func() string {
			v, _ := n.MarshalJSON()
			return strings.Trim(string(v), `"`)
		}(), "0"), ".")
}

