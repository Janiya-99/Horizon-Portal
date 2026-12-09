package jobs

import (
	"github.com/google/uuid"
	"github.com/riverqueue/river"
)

// GenerateJobEmbeddingArgs is the River job payload for enriching and embedding a job listing.
type GenerateJobEmbeddingArgs struct {
	JobListingID uuid.UUID `json:"job_listing_id"`
}

func (GenerateJobEmbeddingArgs) Kind() string { return "generate_job_embedding" }

// ParseCVArgs is the River job payload for AI CV extraction, PII redaction, and PDF generation.
type ParseCVArgs struct {
	CandidateProfileID uuid.UUID `json:"candidate_profile_id"`
	RawCVS3Key         string    `json:"raw_cv_s3_key"`
}

func (ParseCVArgs) Kind() string { return "parse_cv" }

// MatchCandidateArgs is the River job payload for running hybrid matching after candidate review confirmation.
type MatchCandidateArgs struct {
	CandidateProfileID uuid.UUID `json:"candidate_profile_id"`
}

func (MatchCandidateArgs) Kind() string { return "match_candidate" }

// VacancyMaintenanceArgs is the periodic River job payload for expiry sweeps and feed ingestion.
type VacancyMaintenanceArgs struct{}

func (VacancyMaintenanceArgs) Kind() string { return "vacancy_maintenance" }

// InsertOpts returns default options; kept here for callers needing river.InsertOpts.
var _ river.JobArgs = GenerateJobEmbeddingArgs{}
var _ river.JobArgs = ParseCVArgs{}
var _ river.JobArgs = MatchCandidateArgs{}
var _ river.JobArgs = VacancyMaintenanceArgs{}

