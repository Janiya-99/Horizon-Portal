-- name: ListActiveSubscriptionPlans :many
SELECT *
FROM subscription_plans
WHERE is_active = TRUE
  AND deleted_at IS NULL
ORDER BY recurring_fee_cents ASC;

-- name: GetSubscriptionPlanByID :one
SELECT *
FROM subscription_plans
WHERE id = $1
  AND deleted_at IS NULL;

-- name: GetSubscriptionPlanByCode :one
SELECT *
FROM subscription_plans
WHERE code = $1
  AND deleted_at IS NULL;

-- name: CreateSubscriptionPlan :one
INSERT INTO subscription_plans (
    code,
    name,
    target_role,
    trial_duration_days,
    intro_duration_days,
    intro_fee_cents,
    recurring_fee_cents,
    monthly_referral_quota,
    features,
    is_active
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING *;

-- name: SoftDeleteSubscriptionPlan :one
UPDATE subscription_plans
SET is_active       = FALSE,
    deleted_at      = NOW(),
    deleted_by      = $2,
    deletion_reason = $3,
    updated_at      = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

