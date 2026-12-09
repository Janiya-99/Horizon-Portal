-- Multi-signal hybrid matching and candidate opportunity queries

-- name: ScoreActiveJobsForCandidate :many
SELECT
    jl.id,
    jl.hiring_company_id,
    jl.title,
    jl.required_skills,
    jl.occupation_codes,
    jl.location,
    jl.employment_type,
    jl.source_priority,
    CASE
        WHEN cp.profile_embedding IS NOT NULL AND jl.job_embedding IS NOT NULL
        THEN GREATEST(0.0, LEAST(1.0, (1.0 - (cp.profile_embedding <=> jl.job_embedding))::float8))
        ELSE 0.0
    END AS vector_similarity,
    ts_rank_cd(
        to_tsvector('english', jl.title || ' ' || jl.description_clean),
        plainto_tsquery('english', $2::text)
    )::float8 AS fts_rank
FROM candidate_profiles cp
JOIN job_listings jl ON jl.status = 'ACTIVE' AND jl.deleted_at IS NULL
WHERE cp.id = $1
  AND cp.deleted_at IS NULL
  AND cp.cv_review_status = 'CONFIRMED_BY_CANDIDATE'
  AND (
      cp.work_preference = 'BOTH'
      OR jl.employment_type = cp.work_preference
  )
ORDER BY vector_similarity DESC, fts_rank DESC
LIMIT $3;

-- name: UpsertMatchedReferralApplication :one
INSERT INTO referral_applications (
    candidate_profile_id,
    job_listing_id,
    match_score,
    match_explanation,
    referral_fee_cents,
    payment_status,
    pipeline_status
) VALUES (
    $1, $2, $3, $4, $5, 'UNPAID', 'MATCHED'
)
ON CONFLICT (candidate_profile_id, job_listing_id) DO UPDATE
SET match_score       = EXCLUDED.match_score,
    match_explanation = EXCLUDED.match_explanation,
    updated_at        = NOW()
WHERE referral_applications.pipeline_status = 'MATCHED'
RETURNING *;

-- name: ListCandidateMatchedOpportunities :many
SELECT
    ra.id,
    ra.candidate_profile_id,
    ra.job_listing_id,
    ra.match_score,
    ra.match_explanation,
    ra.referral_fee_cents,
    ra.payment_status,
    ra.pipeline_status,
    jl.title AS job_title,
    jl.location AS job_location,
    jl.employment_type,
    jl.source_type,
    jl.source_priority,
    jl.source_url,
    jl.status AS job_status,
    jl.application_deadline,
    jl.last_verified_at,
    hc.company_name
FROM referral_applications ra
JOIN candidate_profiles cp ON cp.id = ra.candidate_profile_id
JOIN job_listings jl ON jl.id = ra.job_listing_id
JOIN hiring_companies hc ON hc.id = jl.hiring_company_id
WHERE cp.user_id = $1
  AND cp.deleted_at IS NULL
  AND jl.deleted_at IS NULL
  AND ra.pipeline_status = 'MATCHED'
ORDER BY ra.match_score DESC, ra.created_at DESC
LIMIT $2 OFFSET $3;

-- name: GetCandidateOpportunityForVerify :one
SELECT
    ra.id AS referral_application_id,
    jl.id AS job_listing_id,
    jl.source_type,
    jl.source_url,
    jl.status AS job_status,
    jl.application_deadline,
    jl.expires_at,
    jl.last_verified_at
FROM referral_applications ra
JOIN candidate_profiles cp ON cp.id = ra.candidate_profile_id
JOIN job_listings jl ON jl.id = ra.job_listing_id
WHERE ra.id = $1
  AND cp.user_id = $2
  AND cp.deleted_at IS NULL
  AND jl.deleted_at IS NULL;

