-- name: CreateMentorProfile :one
INSERT INTO mentor_profiles (
    user_id,
    candidate_profile_id,
    headline,
    bio,
    expertise_skills,
    mentorship_topics,
    session_fee_cents,
    verification_status,
    is_accepting_mentees
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING *;

-- name: GetMentorProfileByID :one
SELECT *
FROM mentor_profiles
WHERE id = $1
  AND deleted_at IS NULL;

-- name: GetMentorProfileByUserID :one
SELECT *
FROM mentor_profiles
WHERE user_id = $1
  AND deleted_at IS NULL;

-- name: ListVerifiedMentors :many
SELECT *
FROM mentor_profiles
WHERE verification_status = 'VERIFIED'
  AND is_accepting_mentees = TRUE
  AND deleted_at IS NULL
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: UpdateMentorVerificationStatus :one
UPDATE mentor_profiles
SET verification_status = $2,
    updated_at          = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteMentorProfile :one
UPDATE mentor_profiles
SET is_accepting_mentees = FALSE,
    deleted_at           = NOW(),
    deleted_by           = $2,
    deletion_reason      = $3,
    updated_at           = NOW()
WHERE id = $1
  AND deleted_at IS NULL
RETURNING *;

-- name: CreateMentorBooking :one
INSERT INTO mentor_bookings (
    mentor_profile_id,
    mentee_user_id,
    referral_application_id,
    consent_audit_log_id,
    agreed_fee_cents,
    payment_status,
    session_status,
    scheduled_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
)
RETURNING *;

-- name: GetMentorBookingByID :one
SELECT *
FROM mentor_bookings
WHERE id = $1;

-- name: ListMentorBookingsByMentee :many
SELECT *
FROM mentor_bookings
WHERE mentee_user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: UpdateMentorBookingStatus :one
UPDATE mentor_bookings
SET payment_status = $2,
    session_status = $3
WHERE id = $1
RETURNING *;

