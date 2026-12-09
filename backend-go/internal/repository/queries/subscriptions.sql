-- name: CreateUserSubscription :one
INSERT INTO user_subscriptions (
    user_id,
    plan_id,
    billing_phase,
    trial_ends_at,
    intro_ends_at,
    current_period_starts_at,
    current_period_ends_at,
    preferred_payment_provider,
    auto_renew
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING *;

-- name: GetUserSubscriptionByUserID :one
SELECT *
FROM user_subscriptions
WHERE user_id = $1
  AND deleted_at IS NULL;

-- name: UpdateUserSubscriptionPhase :one
UPDATE user_subscriptions
SET billing_phase            = $2,
    current_period_starts_at = $3,
    current_period_ends_at   = $4,
    auto_renew               = $5,
    updated_at               = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: ListExpiringUserSubscriptions :many
SELECT *
FROM user_subscriptions
WHERE deleted_at IS NULL
  AND auto_renew = TRUE
  AND billing_phase IN ('TRIAL_FREE', 'INTRODUCTORY', 'RECURRING_PAID')
  AND current_period_ends_at <= $1
ORDER BY current_period_ends_at ASC
LIMIT $2;

-- name: SoftDeleteUserSubscription :one
UPDATE user_subscriptions
SET auto_renew      = FALSE,
    deleted_at      = NOW(),
    deleted_by      = $2,
    deletion_reason = $3,
    updated_at      = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

