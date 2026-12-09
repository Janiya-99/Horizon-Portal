-- name: CreateCandidateProfile :one
INSERT INTO candidate_profiles (
    user_id,
    full_name,
    district,
    work_preference,
    raw_cv_s3_key,
    raw_cv_sha256,
    standardized_cv_s3_key,
    standardized_cv_sha256,
    extracted_skills,
    occupation_codes,
    experience_years,
    cv_review_status,
    profile_embedding
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13
)
RETURNING *;

-- name: GetCandidateProfileByID :one
SELECT *
FROM candidate_profiles
WHERE id = $1
  AND deleted_at IS NULL;

-- name: GetCandidateProfileByUserID :one
SELECT *
FROM candidate_profiles
WHERE user_id = $1
  AND deleted_at IS NULL;

-- name: UpdateCandidateCVArtifacts :one
UPDATE candidate_profiles
SET raw_cv_s3_key          = COALESCE($2, raw_cv_s3_key),
    raw_cv_sha256          = COALESCE($3, raw_cv_sha256),
    standardized_cv_s3_key = COALESCE($4, standardized_cv_s3_key),
    standardized_cv_sha256 = COALESCE($5, standardized_cv_sha256),
    extracted_skills       = $6,
    occupation_codes       = $7,
    experience_years       = $8,
    cv_review_status       = 'PENDING_REVIEW',
    updated_at             = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: ConfirmCandidateCVReview :one
UPDATE candidate_profiles
SET extracted_skills  = $2,
    occupation_codes  = $3,
    experience_years  = $4,
    cv_review_status  = 'CONFIRMED_BY_CANDIDATE',
    updated_at        = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: ConfirmRawCVUpload :one
UPDATE candidate_profiles
SET raw_cv_s3_key    = $2,
    raw_cv_sha256    = $3,
    cv_review_status = 'PENDING_REVIEW',
    updated_at       = NOW()
WHERE user_id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: ConfirmCandidateProfileReview :one
UPDATE candidate_profiles
SET extracted_skills = $2,
    occupation_codes = $3,
    experience_years = $4,
    district         = COALESCE($5, district),
    work_preference  = $6,
    cv_review_status = 'CONFIRMED_BY_CANDIDATE',
    updated_at       = NOW()
WHERE user_id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: UpdateCandidateEmbedding :one
UPDATE candidate_profiles
SET profile_embedding = $2,
    updated_at        = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: MatchCandidatesByJobEmbedding :many
SELECT
    id,
    user_id,
    full_name,
    district,
    work_preference,
    extracted_skills,
    occupation_codes,
    experience_years,
    (1 - (profile_embedding <=> $1::vector))::float8 AS similarity_score
FROM candidate_profiles
WHERE deleted_at IS NULL
  AND cv_review_status = 'CONFIRMED_BY_CANDIDATE'
  AND profile_embedding IS NOT NULL
ORDER BY profile_embedding <=> $1::vector ASC
LIMIT $2;

-- name: SoftDeleteCandidateProfile :one
UPDATE candidate_profiles
SET deleted_at      = NOW(),
    deleted_by      = $2,
    deletion_reason = $3,
    updated_at      = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;
