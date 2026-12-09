-- Dedicated 8-Table Optional Recruitment Agent Domain Queries

-- name: CreateAgentProfile :one
INSERT INTO agent_profiles (
    user_id,
    display_name,
    headline,
    bio,
    experience_years,
    verification_status,
    is_accepting_clients
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
RETURNING *;

-- name: GetAgentProfileByID :one
SELECT *
FROM agent_profiles
WHERE id = $1
  AND deleted_at IS NULL;

-- name: ListVerifiedAvailableAgents :many
SELECT *
FROM agent_profiles
WHERE verification_status = 'VERIFIED'
  AND is_accepting_clients = TRUE
  AND deleted_at IS NULL
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: SoftDeleteAgentProfile :one
UPDATE agent_profiles
SET is_accepting_clients = FALSE,
    deleted_at           = NOW(),
    deleted_by           = $2,
    deletion_reason      = $3,
    updated_at           = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: CreateAgentQualification :one
INSERT INTO agent_qualifications (
    agent_profile_id,
    title,
    issuing_body,
    issued_year,
    certificate_s3_key,
    certificate_sha256,
    is_verified
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
RETURNING *;

-- name: ListAgentQualifications :many
SELECT *
FROM agent_qualifications
WHERE agent_profile_id = $1
ORDER BY issued_year DESC;

-- name: ListActiveAgentServiceCatalog :many
SELECT *
FROM agent_service_catalog
WHERE is_active = TRUE
ORDER BY code ASC;

-- name: UpsertAgentServicePricing :one
INSERT INTO agent_service_pricing (
    agent_profile_id,
    service_catalog_id,
    fee_cents,
    terms_summary,
    is_active
) VALUES (
    $1, $2, $3, $4, $5
)
ON CONFLICT (agent_profile_id, service_catalog_id) DO UPDATE
SET fee_cents     = EXCLUDED.fee_cents,
    terms_summary = EXCLUDED.terms_summary,
    is_active     = EXCLUDED.is_active
RETURNING *;

-- name: ListAgentServicePricingByAgent :many
SELECT asp.*, asc_cat.code AS service_code, asc_cat.name AS service_name
FROM agent_service_pricing asp
JOIN agent_service_catalog asc_cat ON asc_cat.id = asp.service_catalog_id
WHERE asp.agent_profile_id = $1
  AND asp.is_active = TRUE
ORDER BY asc_cat.code ASC;

-- name: CreateAgentServiceOrder :one
INSERT INTO agent_service_orders (
    referral_application_id,
    candidate_profile_id,
    agent_profile_id,
    service_pricing_id,
    consent_audit_log_id,
    agreed_fee_cents,
    order_status
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
RETURNING *;

-- name: GetAgentServiceOrderByID :one
SELECT *
FROM agent_service_orders
WHERE id = $1;

-- name: UpdateAgentServiceOrderStatus :one
UPDATE agent_service_orders
SET order_status = $2,
    updated_at   = NOW()
WHERE id = $1
RETURNING *;

-- name: CreateAgentPayment :one
INSERT INTO agent_payments (
    agent_service_order_id,
    candidate_user_id,
    provider,
    idempotency_key,
    amount_cents,
    status,
    gateway_response
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
RETURNING *;

-- name: GetAgentPaymentByIdempotencyKey :one
SELECT *
FROM agent_payments
WHERE idempotency_key = $1;

-- name: UpdateAgentPaymentStatus :one
UPDATE agent_payments
SET status           = $2,
    gateway_response = COALESCE($3, gateway_response),
    reconciled_at    = COALESCE($4, reconciled_at),
    updated_at       = NOW()
WHERE id = $1
RETURNING *;

-- name: CreateAgentAssignment :one
INSERT INTO agent_assignments (
    agent_service_order_id,
    agent_payment_id,
    referral_application_id,
    agent_profile_id,
    assignment_status
) VALUES (
    $1, $2, $3, $4, $5
)
RETURNING *;

-- name: UpdateAgentAssignmentStatus :one
UPDATE agent_assignments
SET assignment_status = $2,
    completed_at      = $3
WHERE id = $1
RETURNING *;

-- name: CreateAgentWorkLog :one
INSERT INTO agent_work_logs (
    agent_assignment_id,
    logged_by_user_id,
    activity_type,
    notes,
    duration_minutes
) VALUES (
    $1, $2, $3, $4, $5
)
RETURNING *;

-- name: ListAgentWorkLogsByAssignment :many
SELECT *
FROM agent_work_logs
WHERE agent_assignment_id = $1
ORDER BY logged_at DESC;
