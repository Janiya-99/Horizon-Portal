-- name: CreateUser :one
INSERT INTO users (
    email,
    phone_e164,
    password_hash,
    primary_role,
    is_active
) VALUES (
    $1, $2, $3, $4, $5
)
RETURNING *;

-- name: GetUserByID :one
SELECT *
FROM users
WHERE id = $1
  AND deleted_at IS NULL;

-- name: GetUserByEmail :one
SELECT *
FROM users
WHERE email = $1
  AND deleted_at IS NULL;

-- name: GetUserByPhoneE164 :one
SELECT *
FROM users
WHERE phone_e164 = $1
  AND deleted_at IS NULL;

-- name: GetUserByEmailOrPhone :one
SELECT *
FROM users
WHERE (email = $1 OR phone_e164 = $1)
  AND deleted_at IS NULL;

-- name: UpdateUserRoleAndStatus :one
UPDATE users
SET primary_role = $2,
    is_active    = $3,
    updated_at   = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteUser :one
UPDATE users
SET is_active       = FALSE,
    deleted_at      = NOW(),
    deleted_by      = $2,
    deletion_reason = $3,
    updated_at      = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: UpsertUserSettings :one
INSERT INTO user_settings (
    user_id,
    notify_sms,
    notify_email,
    notify_job_matches,
    profile_visibility,
    preferred_language,
    updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, NOW()
)
ON CONFLICT (user_id) DO UPDATE
SET notify_sms         = EXCLUDED.notify_sms,
    notify_email       = EXCLUDED.notify_email,
    notify_job_matches = EXCLUDED.notify_job_matches,
    profile_visibility = EXCLUDED.profile_visibility,
    preferred_language = EXCLUDED.preferred_language,
    updated_at         = NOW()
RETURNING *;

-- name: GetUserSettings :one
SELECT *
FROM user_settings
WHERE user_id = $1;
