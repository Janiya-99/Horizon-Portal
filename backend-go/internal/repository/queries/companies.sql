-- name: CreateHiringCompany :one
INSERT INTO hiring_companies (
    owner_user_id,
    company_name,
    business_registration_no,
    br_certificate_s3_key,
    br_certificate_sha256,
    industry,
    hr_contact_email,
    verification_status
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
)
RETURNING *;

-- name: GetHiringCompanyByID :one
SELECT *
FROM hiring_companies
WHERE id = $1
  AND deleted_at IS NULL;

-- name: GetHiringCompanyByOwnerUserID :one
SELECT *
FROM hiring_companies
WHERE owner_user_id = $1
  AND deleted_at IS NULL
ORDER BY created_at DESC
LIMIT 1;

-- name: ListHiringCompanies :many
SELECT *
FROM hiring_companies
WHERE deleted_at IS NULL
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: ListHiringCompaniesByStatus :many
SELECT *
FROM hiring_companies
WHERE deleted_at IS NULL
  AND ($1::text = '' OR verification_status = $1::text)
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: UpdateHiringCompanyVerification :one
UPDATE hiring_companies
SET verification_status = $2,
    updated_at          = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteHiringCompany :one
UPDATE hiring_companies
SET deleted_at      = NOW(),
    deleted_by      = $2,
    deletion_reason = $3,
    updated_at      = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;
