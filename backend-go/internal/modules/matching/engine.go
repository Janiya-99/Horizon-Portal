package matching

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/aiclient"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
)

const (
	MatchThreshold         = 0.72
	DefaultReferralFeeCent = int64(50000)

	WeightSkills     = 0.25
	WeightFTS        = 0.15
	WeightVector     = 0.45
	WeightLocAndExp  = 0.15
)

// OccupationCode mirrors ISCO classification entries in JSONB.
type OccupationCode struct {
	Code  string `json:"code"`
	Title string `json:"title"`
}

// MatchExplanation is stored in referral_applications.match_explanation JSONB.
type MatchExplanation struct {
	CompositeScore    float64  `json:"composite_score"`
	MatchedSkills     []string `json:"matched_skills"`
	MissingSkills     []string `json:"missing_skills"`
	OccupationMatch   bool     `json:"occupation_match"`
	LocationFit       bool     `json:"location_fit"`
	WorkPreferenceFit bool     `json:"work_preference_fit"`
	VectorSimilarity  float64  `json:"vector_similarity"`
	SummaryReason     string   `json:"summary_reason"`
}

// MatchInput holds the extracted candidate and job signals for deterministic scoring.
type MatchInput struct {
	CandidateWorkPref   string
	CandidateDistrict   string
	CandidateExpYears   float64
	CandidateSkills     []string
	CandidateOccCodes   []OccupationCode
	JobEmploymentType   string
	JobLocation         string
	JobRequiredSkills   []string
	JobOccCodes         []OccupationCode
	VectorSimilarity    float64
	FTSRank             float64
}

// OpportunityDTO represents a candidate's MATCHED job opportunity.
type OpportunityDTO struct {
	ID                  uuid.UUID        `json:"id"`
	JobListingID        uuid.UUID        `json:"job_listing_id"`
	JobTitle            string           `json:"job_title"`
	CompanyName         string           `json:"company_name"`
	JobLocation         string           `json:"job_location,omitempty"`
	EmploymentType      string           `json:"employment_type"`
	SourceType          string           `json:"source_type"`
	SourcePriority      string           `json:"source_priority"`
	SourceURL           string           `json:"source_url,omitempty"`
	JobStatus           string           `json:"job_status"`
	MatchScore          float64          `json:"match_score"`
	MatchExplanation    MatchExplanation `json:"match_explanation"`
	ReferralFeeCents    int64            `json:"referral_fee_cents"`
	PaymentStatus       string           `json:"payment_status"`
	PipelineStatus      string           `json:"pipeline_status"`
	ApplicationDeadline *time.Time       `json:"application_deadline,omitempty"`
}

// Engine executes the 5-signal hybrid explainable matcher and pre-apply active verification.
type Engine struct {
	queries *db.Queries
	ai      aiclient.Client
}

// NewEngine constructs a matching Engine.
func NewEngine(queries *db.Queries, aiClient aiclient.Client) *Engine {
	return &Engine{
		queries: queries,
		ai:      aiClient,
	}
}

// ScoreMatch computes the 5-signal composite score and human-readable explanation.
func ScoreMatch(in MatchInput) (float64, MatchExplanation, bool) {
	// 1. Hard Eligibility Filter: work_preference
	workPrefFit := strings.EqualFold(in.CandidateWorkPref, "BOTH") ||
		strings.EqualFold(in.CandidateWorkPref, in.JobEmploymentType)
	if !workPrefFit {
		return 0, MatchExplanation{WorkPreferenceFit: false}, false
	}

	// 2. Standardized Competency & Skill Overlap (25%)
	candSkillSet := make(map[string]struct{}, len(in.CandidateSkills))
	for _, s := range in.CandidateSkills {
		candSkillSet[strings.ToLower(strings.TrimSpace(s))] = struct{}{}
	}

	var matchedSkills []string
	var missingSkills []string
	for _, reqSkill := range in.JobRequiredSkills {
		trimmed := strings.TrimSpace(reqSkill)
		if trimmed == "" {
			continue
		}
		if _, ok := candSkillSet[strings.ToLower(trimmed)]; ok {
			matchedSkills = append(matchedSkills, trimmed)
		} else {
			missingSkills = append(missingSkills, trimmed)
		}
	}

	if matchedSkills == nil {
		matchedSkills = []string{}
	}
	if missingSkills == nil {
		missingSkills = []string{}
	}

	skillScore := 1.0
	if len(in.JobRequiredSkills) > 0 {
		skillScore = float64(len(matchedSkills)) / float64(len(in.JobRequiredSkills))
	}

	occMatch := hasOccupationOverlap(in.CandidateOccCodes, in.JobOccCodes)
	if occMatch && skillScore < 1.0 {
		skillScore = math.Min(1.0, skillScore+0.15)
	}

	// 3. Keyword & Full-Text Relevance (15%)
	ftsScore := 0.0
	if in.FTSRank > 0 {
		ftsScore = in.FTSRank / (1.0 + in.FTSRank)
	}

	// 4. Semantic Vector Similarity (45%)
	vecScore := math.Max(0.0, math.Min(1.0, in.VectorSimilarity))

	// 5. Location & Experience Alignment (15%)
	locFit := isLocationFit(in.CandidateDistrict, in.JobLocation)
	locScore := 0.25
	if locFit {
		locScore = 0.65
	}
	expScore := 0.20
	if in.CandidateExpYears >= 2.0 {
		expScore = 0.35
	} else if in.CandidateExpYears >= 1.0 {
		expScore = 0.28
	}
	locExpScore := math.Min(1.0, locScore+expScore)

	composite := (skillScore * WeightSkills) +
		(ftsScore * WeightFTS) +
		(vecScore * WeightVector) +
		(locExpScore * WeightLocAndExp)
	composite = math.Round(composite*10000) / 10000

	reason := fmt.Sprintf(
		"Matched %d/%d required skills; vector similarity %.0f%%; %s.",
		len(matchedSkills),
		len(in.JobRequiredSkills),
		vecScore*100,
		map[bool]string{true: "location aligned", false: "open location"}[locFit],
	)

	return composite, MatchExplanation{
		CompositeScore:    composite,
		MatchedSkills:     matchedSkills,
		MissingSkills:     missingSkills,
		OccupationMatch:   occMatch,
		LocationFit:       locFit,
		WorkPreferenceFit: true,
		VectorSimilarity:  math.Round(vecScore*10000) / 10000,
		SummaryReason:     reason,
	}, true
}

// MatchCandidate runs hybrid matching for a CONFIRMED_BY_CANDIDATE profile and persists matches >= 0.72.
func (e *Engine) MatchCandidate(ctx context.Context, candidateProfileID uuid.UUID) (int, error) {
	cp, err := e.queries.GetCandidateProfileByID(ctx, pgtype.UUID{Bytes: candidateProfileID, Valid: true})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}

	// Mandatory CV review gate: never match PENDING_REVIEW profiles.
	if cp.CvReviewStatus != "CONFIRMED_BY_CANDIDATE" || cp.DeletedAt.Valid {
		return 0, nil
	}

	var candSkills []string
	_ = json.Unmarshal(cp.ExtractedSkills, &candSkills)
	var candOccs []OccupationCode
	_ = json.Unmarshal(cp.OccupationCodes, &candOccs)

	expYears := 0.0
	if f, err := cp.ExperienceYears.Float64Value(); err == nil && f.Valid {
		expYears = f.Float64
	}

	ftsQuery := strings.Join(candSkills, " ")
	if ftsQuery == "" {
		ftsQuery = "professional"
	}

	candidates, err := e.queries.ScoreActiveJobsForCandidate(ctx, db.ScoreActiveJobsForCandidateParams{
		ID:      cp.ID,
		Column2: ftsQuery,
		Limit:   50,
	})
	if err != nil {
		return 0, err
	}

	matchedCount := 0
	for _, jobRow := range candidates {
		var jobSkills []string
		_ = json.Unmarshal(jobRow.RequiredSkills, &jobSkills)
		var jobOccs []OccupationCode
		_ = json.Unmarshal(jobRow.OccupationCodes, &jobOccs)

		score, explanation, eligible := ScoreMatch(MatchInput{
			CandidateWorkPref: cp.WorkPreference,
			CandidateDistrict: cp.District.String,
			CandidateExpYears: expYears,
			CandidateSkills:   candSkills,
			CandidateOccCodes: candOccs,
			JobEmploymentType: jobRow.EmploymentType,
			JobLocation:       jobRow.Location.String,
			JobRequiredSkills: jobSkills,
			JobOccCodes:       jobOccs,
			VectorSimilarity:  jobRow.VectorSimilarity,
			FTSRank:           jobRow.FtsRank,
		})
		if !eligible || score < MatchThreshold {
			continue
		}

		var scoreNumeric pgtype.Numeric
		_ = scoreNumeric.Scan(fmt.Sprintf("%.4f", score))
		explJSON, _ := json.Marshal(explanation)

		if _, err := e.queries.UpsertMatchedReferralApplication(ctx, db.UpsertMatchedReferralApplicationParams{
			CandidateProfileID: cp.ID,
			JobListingID:       jobRow.ID,
			MatchScore:         scoreNumeric,
			MatchExplanation:   explJSON,
			ReferralFeeCents:   DefaultReferralFeeCent,
		}); err != nil {
			return matchedCount, err
		}
		matchedCount++
	}

	return matchedCount, nil
}

// ListCandidateOpportunities lists MATCHED opportunities for the authenticated candidate.
func (e *Engine) ListCandidateOpportunities(ctx context.Context, userID uuid.UUID, limit, offset int32) ([]OpportunityDTO, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}

	rows, err := e.queries.ListCandidateMatchedOpportunities(ctx, db.ListCandidateMatchedOpportunitiesParams{
		UserID: pgtype.UUID{Bytes: userID, Valid: true},
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "OPPORTUNITIES_FETCH_FAILED", "failed to fetch candidate opportunities", err)
	}

	out := make([]OpportunityDTO, 0, len(rows))
	for _, r := range rows {
		var expl MatchExplanation
		_ = json.Unmarshal(r.MatchExplanation, &expl)
		score := 0.0
		if f, err := r.MatchScore.Float64Value(); err == nil && f.Valid {
			score = f.Float64
		}

		dto := OpportunityDTO{
			ID:               uuid.UUID(r.ID.Bytes),
			JobListingID:     uuid.UUID(r.JobListingID.Bytes),
			JobTitle:         r.JobTitle,
			CompanyName:      r.CompanyName,
			JobLocation:      r.JobLocation.String,
			EmploymentType:   r.EmploymentType,
			SourceType:       r.SourceType,
			SourcePriority:   r.SourcePriority,
			SourceURL:        r.SourceUrl.String,
			JobStatus:        r.JobStatus,
			MatchScore:       score,
			MatchExplanation: expl,
			ReferralFeeCents: r.ReferralFeeCents,
			PaymentStatus:    r.PaymentStatus,
			PipelineStatus:   r.PipelineStatus,
		}
		if r.ApplicationDeadline.Valid {
			t := r.ApplicationDeadline.Time
			dto.ApplicationDeadline = &t
		}
		out = append(out, dto)
	}
	return out, nil
}

// VerifyOpportunityActive performs a pre-apply check on listing status, deadline, and stale SCRAPED URLs.
func (e *Engine) VerifyOpportunityActive(ctx context.Context, userID, referralApplicationID uuid.UUID) (bool, string, error) {
	row, err := e.queries.GetCandidateOpportunityForVerify(ctx, db.GetCandidateOpportunityForVerifyParams{
		ID:     pgtype.UUID{Bytes: referralApplicationID, Valid: true},
		UserID: pgtype.UUID{Bytes: userID, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, "", httperr.New(http.StatusNotFound, "OPPORTUNITY_NOT_FOUND", "matching opportunity not found")
		}
		return false, "", httperr.Wrap(http.StatusInternalServerError, "VERIFY_LOOKUP_FAILED", "failed to inspect opportunity", err)
	}

	now := time.Now().UTC()
	if row.JobStatus != "ACTIVE" {
		return false, "listing is no longer active", httperr.New(http.StatusGone, "LISTING_EXPIRED", "job listing is no longer active")
	}
	if (row.ApplicationDeadline.Valid && row.ApplicationDeadline.Time.Before(now)) ||
		(row.ExpiresAt.Valid && row.ExpiresAt.Time.Before(now)) {
		_, _ = e.queries.MarkJobListingExpired(ctx, row.JobListingID)
		return false, "application deadline has passed", httperr.New(http.StatusGone, "LISTING_EXPIRED", "job listing application deadline has passed")
	}

	if row.SourceType == "SCRAPED" && (!row.LastVerifiedAt.Valid || time.Since(row.LastVerifiedAt.Time) > 6*time.Hour) {
		if e.ai != nil && row.SourceUrl.Valid && row.SourceUrl.String != "" {
			isActive, reason, err := e.ai.VerifyListing(ctx, row.SourceUrl.String)
			if err != nil {
				return false, "", httperr.Wrap(http.StatusServiceUnavailable, "SOURCE_VERIFY_FAILED", "failed to verify external job listing", err)
			}
			if !isActive {
				_, _ = e.queries.MarkJobListingExpired(ctx, row.JobListingID)
				return false, reason, httperr.New(http.StatusGone, "LISTING_EXPIRED", "external job listing is no longer active: "+reason)
			}
			_, _ = e.queries.TouchJobListingVerified(ctx, row.JobListingID)
		}
	}

	return true, "active", nil
}

func hasOccupationOverlap(cand, job []OccupationCode) bool {
	if len(cand) == 0 || len(job) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(cand))
	for _, c := range cand {
		set[strings.TrimSpace(c.Code)] = struct{}{}
	}
	for _, j := range job {
		if _, ok := set[strings.TrimSpace(j.Code)]; ok {
			return true
		}
	}
	return false
}

func isLocationFit(candDistrict, jobLocation string) bool {
	d := strings.ToLower(strings.TrimSpace(candDistrict))
	l := strings.ToLower(strings.TrimSpace(jobLocation))
	if d == "" || l == "" || strings.Contains(l, "remote") || strings.Contains(l, "sri lanka") {
		return true
	}
	return strings.Contains(l, d) || strings.Contains(d, l)
}

