-- name: CreateReferralApplication :one
INSERT INTO referral_applications (
    candidate_profile_id,
    job_listing_id,
    match_score,
    match_explanation,
    referral_fee_cents,
    payment_status,
    pipeline_status
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
RETURNING *;

-- name: GetReferralApplicationByID :one
SELECT *
FROM referral_applications
WHERE id = $1;

-- name: ListReferralsByCandidate :many
SELECT *
FROM referral_applications
WHERE candidate_profile_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: ListDispatchedApplicationsForEmployer :many
SELECT
    ra.id,
    ra.candidate_profile_id,
    ra.job_listing_id,
    ra.match_score,
    ra.pipeline_status,
    ra.dispatched_at,
    jl.title AS job_title,
    cp.full_name AS candidate_full_name,
    cp.district AS candidate_district,
    cp.experience_years,
    cp.standardized_cv_s3_key
FROM referral_applications ra
JOIN job_listings jl ON jl.id = ra.job_listing_id
JOIN hiring_companies hc ON hc.id = jl.hiring_company_id
JOIN candidate_profiles cp ON cp.id = ra.candidate_profile_id
WHERE hc.owner_user_id = $1
  AND hc.deleted_at IS NULL
  AND jl.deleted_at IS NULL
  AND cp.deleted_at IS NULL
  AND ra.pipeline_status IN ('DISPATCHED', 'INTERVIEWING', 'PLACED')
ORDER BY ra.dispatched_at DESC NULLS LAST, ra.created_at DESC
LIMIT $2 OFFSET $3;

-- name: RecordReferralConsent :one
UPDATE referral_applications
SET consent_audit_log_id = $2,
    pipeline_status      = 'CONSENTED',
    updated_at           = NOW()
WHERE id = $1
  AND pipeline_status = 'MATCHED'
RETURNING *;

-- name: UpdateReferralApplicationPaymentStatus :one
UPDATE referral_applications
SET payment_status = $2,
    updated_at     = NOW()
WHERE id = $1
RETURNING *;

-- name: MarkReferralDispatched :one
UPDATE referral_applications ra
SET pipeline_status = 'DISPATCHED',
    dispatched_at   = NOW(),
    updated_at      = NOW()
FROM job_listings jl,
     consent_audit_logs cal,
     candidate_profiles cp
WHERE ra.id = $1
  AND ra.job_listing_id = jl.id
  AND ra.candidate_profile_id = cp.id
  AND ra.consent_audit_log_id = cal.id
  AND ra.payment_status = 'PAID'
  AND cal.user_id = cp.user_id
  AND cal.consent_type = 'CV_REFERRAL_DISPATCH'
  AND cal.consent_status = 'ACTIVE'
  AND cal.job_listing_id = jl.id
  AND cal.hiring_company_id = jl.hiring_company_id
RETURNING ra.*;

-- name: UpdateReferralPipelineStatus :one
UPDATE referral_applications
SET pipeline_status = $2,
    updated_at      = NOW()
WHERE id = $1
RETURNING *;
