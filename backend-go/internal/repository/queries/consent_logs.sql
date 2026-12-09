-- consent_audit_logs is strictly append-only: only INSERT and SELECT queries are permitted.

-- name: CreateConsentAuditLog :one
INSERT INTO consent_audit_logs (
    user_id,
    consent_type,
    hiring_company_id,
    job_listing_id,
    target_entity_id,
    disclosed_data_scope,
    terms_version,
    terms_snapshot_hash,
    verification_reference,
    ip_address,
    user_agent,
    consent_status
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
)
RETURNING *;

-- name: GetConsentAuditLogByID :one
SELECT *
FROM consent_audit_logs
WHERE id = $1;

-- name: VerifyActiveDispatchConsent :one
SELECT *
FROM consent_audit_logs
WHERE user_id = $1
  AND consent_type = 'CV_REFERRAL_DISPATCH'
  AND hiring_company_id = $2
  AND job_listing_id = $3
  AND consent_status = 'ACTIVE'
ORDER BY consented_at DESC
LIMIT 1;

-- name: ListConsentAuditLogsByUser :many
SELECT *
FROM consent_audit_logs
WHERE user_id = $1
ORDER BY consented_at DESC
LIMIT $2 OFFSET $3;
