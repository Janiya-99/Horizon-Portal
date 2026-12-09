-- name: CreateReferralPayment :one
INSERT INTO referral_payments (
    user_id,
    reference_type,
    reference_id,
    provider,
    idempotency_key,
    amount_cents,
    status,
    provider_reference,
    gateway_response
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING *;

-- name: GetReferralPaymentByID :one
SELECT *
FROM referral_payments
WHERE id = $1;

-- name: GetReferralPaymentByIdempotencyKey :one
SELECT *
FROM referral_payments
WHERE idempotency_key = $1;

-- name: UpdateReferralPaymentStatus :one
UPDATE referral_payments
SET status             = $2,
    provider_reference = COALESCE($3, provider_reference),
    gateway_response   = COALESCE($4, gateway_response),
    reconciled_at      = COALESCE($5, reconciled_at),
    updated_at         = NOW()
WHERE id = $1
RETURNING *;

-- name: ListReferralPaymentsByUser :many
SELECT *
FROM referral_payments
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

