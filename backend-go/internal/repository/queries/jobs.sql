-- name: CreateJobListing :one
INSERT INTO job_listings (
    hiring_company_id,
    source_type,
    source_priority,
    source_url,
    dedup_hash,
    title,
    description_clean,
    required_skills,
    occupation_codes,
    location,
    employment_type,
    job_embedding,
    status,
    application_deadline,
    scraped_at,
    last_verified_at,
    expires_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17
)
RETURNING *;

-- name: GetJobListingByID :one
SELECT *
FROM job_listings
WHERE id = $1
  AND deleted_at IS NULL;

-- name: GetJobListingByDedupHash :one
SELECT *
FROM job_listings
WHERE dedup_hash = $1
  AND deleted_at IS NULL;

-- name: ListActiveJobListings :many
SELECT *
FROM job_listings
WHERE status = 'ACTIVE'
  AND deleted_at IS NULL
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: MatchActiveJobsByCandidateEmbedding :many
SELECT
    id,
    hiring_company_id,
    title,
    location,
    employment_type,
    required_skills,
    occupation_codes,
    status,
    application_deadline,
    (1 - (job_embedding <=> $1::vector))::float8 AS similarity_score
FROM job_listings
WHERE status = 'ACTIVE'
  AND deleted_at IS NULL
  AND job_embedding IS NOT NULL
ORDER BY job_embedding <=> $1::vector ASC
LIMIT $2;

-- name: UpdateJobListingStatus :one
UPDATE job_listings
SET status           = $2,
    last_verified_at = COALESCE($3, last_verified_at),
    updated_at       = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteJobListing :one
UPDATE job_listings
SET status          = 'CLOSED',
    deleted_at      = NOW(),
    deleted_by      = $2,
    deletion_reason = $3,
    updated_at      = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: ExpireStaleJobListings :execrows
UPDATE job_listings
SET status     = 'EXPIRED',
    updated_at = NOW()
WHERE status = 'ACTIVE'
  AND deleted_at IS NULL
  AND (
      (application_deadline IS NOT NULL AND application_deadline < NOW())
      OR (expires_at IS NOT NULL AND expires_at < NOW())
  );

-- name: MarkJobListingExpired :one
UPDATE job_listings
SET status           = 'EXPIRED',
    last_verified_at = NOW(),
    updated_at       = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: TouchJobListingVerified :one
UPDATE job_listings
SET last_verified_at = NOW(),
    updated_at       = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: UpsertPrioritizedJobListing :one
INSERT INTO job_listings (
    hiring_company_id,
    source_type,
    source_priority,
    source_url,
    dedup_hash,
    title,
    description_clean,
    required_skills,
    occupation_codes,
    location,
    employment_type,
    status,
    application_deadline,
    scraped_at,
    last_verified_at,
    expires_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'ACTIVE', $12, $13, NOW(), $14
)
ON CONFLICT (dedup_hash) DO UPDATE
SET last_verified_at = NOW(),
    updated_at       = NOW(),
    source_priority  = CASE
        WHEN job_listings.source_priority = 'DIRECT_EMPLOYER' THEN 'DIRECT_EMPLOYER'
        WHEN job_listings.source_priority = 'OFFICIAL_API' AND EXCLUDED.source_priority IN ('AUTHORIZED_FEED', 'SCRAPED') THEN 'OFFICIAL_API'
        WHEN job_listings.source_priority = 'AUTHORIZED_FEED' AND EXCLUDED.source_priority = 'SCRAPED' THEN 'AUTHORIZED_FEED'
        ELSE EXCLUDED.source_priority
    END
RETURNING *;
