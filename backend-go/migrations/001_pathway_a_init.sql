-- ============================================================================
-- Horizon Business School — Pathway A PostgreSQL 16 Initialization Migration
-- Phase 1 Active Scope: Candidate Acquisition, Hybrid Matching & Referrals
-- ============================================================================

CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS vector;

-- ----------------------------------------------------------------------------
-- 1. Identity & Settings
-- ----------------------------------------------------------------------------
CREATE TABLE users (
    id              UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_users PRIMARY KEY,
    email           TEXT        NOT NULL CONSTRAINT uq_users_email UNIQUE,
    phone_e164      TEXT        NOT NULL CONSTRAINT uq_users_phone_e164 UNIQUE CONSTRAINT chk_users_phone_e164 CHECK (phone_e164 ~ '^\+[1-9][0-9]{1,14}$'),
    password_hash   TEXT        NOT NULL,
    primary_role    TEXT        NOT NULL CONSTRAINT chk_users_primary_role CHECK (primary_role IN ('CANDIDATE', 'EMPLOYER', 'AGENT', 'ADMIN', 'COOP_PARTNER')),
    is_active       BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at      TIMESTAMPTZ,
    deleted_by      UUID        CONSTRAINT fk_users_deleted_by REFERENCES users(id),
    deletion_reason TEXT
);

CREATE INDEX idx_users_active_role ON users (primary_role) WHERE deleted_at IS NULL;

CREATE TABLE user_settings (
    user_id            UUID        CONSTRAINT pk_user_settings PRIMARY KEY CONSTRAINT fk_user_settings_user REFERENCES users(id),
    notify_sms         BOOLEAN     NOT NULL DEFAULT TRUE,
    notify_email       BOOLEAN     NOT NULL DEFAULT TRUE,
    notify_job_matches BOOLEAN     NOT NULL DEFAULT TRUE,
    profile_visibility TEXT        NOT NULL DEFAULT 'VERIFIED_EMPLOYERS' CONSTRAINT chk_user_settings_profile_visibility CHECK (profile_visibility IN ('PUBLIC', 'VERIFIED_EMPLOYERS', 'PRIVATE')),
    preferred_language TEXT        NOT NULL DEFAULT 'en' CONSTRAINT chk_user_settings_preferred_language CHECK (preferred_language IN ('en', 'si', 'ta')),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ----------------------------------------------------------------------------
-- 2. Employers & Reliable Vacancies
-- ----------------------------------------------------------------------------
CREATE TABLE hiring_companies (
    id                       UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_hiring_companies PRIMARY KEY,
    owner_user_id            UUID        CONSTRAINT fk_hiring_companies_owner REFERENCES users(id),
    company_name             TEXT        NOT NULL,
    business_registration_no TEXT,
    br_certificate_s3_key    TEXT,
    br_certificate_sha256    CHAR(64)    CONSTRAINT chk_hiring_companies_br_sha256 CHECK (br_certificate_sha256 IS NULL OR char_length(br_certificate_sha256) = 64),
    industry                 TEXT,
    hr_contact_email         TEXT        NOT NULL,
    verification_status      TEXT        NOT NULL DEFAULT 'UNVERIFIED' CONSTRAINT chk_hiring_companies_verification CHECK (verification_status IN ('UNVERIFIED', 'PENDING', 'VERIFIED', 'SUSPENDED')),
    created_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at               TIMESTAMPTZ,
    deleted_by               UUID        CONSTRAINT fk_hiring_companies_deleted_by REFERENCES users(id),
    deletion_reason          TEXT
);

CREATE INDEX idx_hiring_companies_verification ON hiring_companies (verification_status) WHERE deleted_at IS NULL;

CREATE TABLE job_listings (
    id                   UUID         DEFAULT gen_random_uuid() CONSTRAINT pk_job_listings PRIMARY KEY,
    hiring_company_id    UUID         NOT NULL CONSTRAINT fk_job_listings_company REFERENCES hiring_companies(id),
    source_type          TEXT         NOT NULL CONSTRAINT chk_job_listings_source_type CHECK (source_type IN ('DIRECT_EMPLOYER', 'OFFICIAL_API', 'AUTHORIZED_FEED', 'SCRAPED')),
    source_url           TEXT,
    dedup_hash           CHAR(64)     NOT NULL CONSTRAINT uq_job_listings_dedup_hash UNIQUE CONSTRAINT chk_job_listings_dedup_hash_len CHECK (char_length(dedup_hash) = 64),
    title                TEXT         NOT NULL,
    description_clean    TEXT         NOT NULL,
    required_skills      JSONB        NOT NULL DEFAULT '[]'::jsonb,
    occupation_codes     JSONB        NOT NULL DEFAULT '[]'::jsonb,
    location             TEXT,
    employment_type      TEXT         NOT NULL,
    job_embedding        VECTOR(1536),
    status               TEXT         NOT NULL DEFAULT 'ACTIVE' CONSTRAINT chk_job_listings_status CHECK (status IN ('ACTIVE', 'EXPIRED', 'CLOSED')),
    application_deadline TIMESTAMPTZ,
    scraped_at           TIMESTAMPTZ,
    last_verified_at     TIMESTAMPTZ,
    expires_at           TIMESTAMPTZ,
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at           TIMESTAMPTZ,
    deleted_by           UUID         CONSTRAINT fk_job_listings_deleted_by REFERENCES users(id),
    deletion_reason      TEXT
);

CREATE INDEX idx_job_listings_embedding_hnsw
    ON job_listings
    USING hnsw (job_embedding vector_cosine_ops);

CREATE INDEX idx_job_listings_active_status ON job_listings (status, expires_at) WHERE deleted_at IS NULL;

-- ----------------------------------------------------------------------------
-- 3. Granular Employer- & Vacancy-Scoped Consent Governance (Strictly Append-Only)
-- ----------------------------------------------------------------------------
CREATE TABLE consent_audit_logs (
    id                     UUID         DEFAULT gen_random_uuid() CONSTRAINT pk_consent_audit_logs PRIMARY KEY,
    user_id                UUID         NOT NULL CONSTRAINT fk_consent_audit_logs_user REFERENCES users(id),
    consent_type           TEXT         NOT NULL CONSTRAINT chk_consent_audit_logs_type CHECK (consent_type IN ('CV_REFERRAL_DISPATCH', 'AGENT_SERVICE_AGREEMENT', 'MENTOR_BOOKING_AGREEMENT', 'SME_DATA_ROOM_ACCESS', 'SME_SERVICE_AGREEMENT')),
    hiring_company_id      UUID         CONSTRAINT fk_consent_audit_logs_company REFERENCES hiring_companies(id),
    job_listing_id         UUID         CONSTRAINT fk_consent_audit_logs_job REFERENCES job_listings(id),
    target_entity_id       UUID         NOT NULL,
    disclosed_data_scope   JSONB        NOT NULL DEFAULT '[]'::jsonb,
    terms_version          VARCHAR(32)  NOT NULL,
    terms_snapshot_hash    CHAR(64)     NOT NULL CONSTRAINT chk_consent_audit_logs_hash_len CHECK (char_length(terms_snapshot_hash) = 64),
    verification_reference VARCHAR(128) NOT NULL,
    ip_address             INET         NOT NULL,
    user_agent             TEXT,
    consent_status         TEXT         NOT NULL DEFAULT 'ACTIVE' CONSTRAINT chk_consent_audit_logs_status CHECK (consent_status IN ('ACTIVE', 'REVOKED', 'EXPIRED')),
    consented_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_consent_audit_logs_scope
    ON consent_audit_logs (user_id, consent_type, hiring_company_id, job_listing_id, consent_status, consented_at DESC);

CREATE OR REPLACE FUNCTION prevent_consent_audit_logs_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'consent_audit_logs is strictly append-only; % is not allowed', TG_OP;
END;
$$;

CREATE TRIGGER trg_consent_audit_logs_append_only
    BEFORE UPDATE OR DELETE ON consent_audit_logs
    FOR EACH ROW
    EXECUTE FUNCTION prevent_consent_audit_logs_mutation();

-- ----------------------------------------------------------------------------
-- 4. 3-Phase Subscription Plans
-- ----------------------------------------------------------------------------
CREATE TABLE subscription_plans (
    id                     UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_subscription_plans PRIMARY KEY,
    code                   TEXT        NOT NULL CONSTRAINT uq_subscription_plans_code UNIQUE,
    name                   TEXT        NOT NULL,
    target_role            TEXT        NOT NULL CONSTRAINT chk_subscription_plans_target_role CHECK (target_role IN ('CANDIDATE', 'EMPLOYER')),
    trial_duration_days    INTEGER     NOT NULL CONSTRAINT chk_subscription_plans_trial_days CHECK (trial_duration_days >= 0),
    intro_duration_days    INTEGER     NOT NULL CONSTRAINT chk_subscription_plans_intro_days CHECK (intro_duration_days >= 0),
    intro_fee_cents        BIGINT      NOT NULL CONSTRAINT chk_subscription_plans_intro_fee CHECK (intro_fee_cents >= 0),
    recurring_fee_cents    BIGINT      NOT NULL CONSTRAINT chk_subscription_plans_recurring_fee CHECK (recurring_fee_cents >= 0),
    monthly_referral_quota INTEGER     NOT NULL CONSTRAINT chk_subscription_plans_quota CHECK (monthly_referral_quota >= 0),
    features               JSONB       NOT NULL DEFAULT '{}'::jsonb,
    is_active              BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at             TIMESTAMPTZ,
    deleted_by             UUID        CONSTRAINT fk_subscription_plans_deleted_by REFERENCES users(id),
    deletion_reason        TEXT
);

INSERT INTO subscription_plans (
    code, name, target_role, trial_duration_days, intro_duration_days,
    intro_fee_cents, recurring_fee_cents, monthly_referral_quota, features, is_active
) VALUES
    (
        'STARTER',
        'Starter Career Plan',
        'CANDIDATE',
        30,
        30,
        99000,
        199000,
        5,
        '{"cv_standardization": true, "vector_matching": true, "max_active_referrals": 5}'::jsonb,
        TRUE
    ),
    (
        'GROWTH',
        'Growth Career Plan',
        'CANDIDATE',
        30,
        30,
        199000,
        399000,
        20,
        '{"cv_standardization": true, "vector_matching": true, "priority_dispatch": true, "max_active_referrals": 20}'::jsonb,
        TRUE
    ),
    (
        'PRO_MENTOR',
        'Pro Mentor & Career Plan',
        'CANDIDATE',
        30,
        30,
        299000,
        599000,
        50,
        '{"cv_standardization": true, "vector_matching": true, "priority_dispatch": true, "mentor_eligibility": true, "max_active_referrals": 50}'::jsonb,
        TRUE
    )
ON CONFLICT (code) DO NOTHING;

CREATE TABLE user_subscriptions (
    id                         UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_user_subscriptions PRIMARY KEY,
    user_id                    UUID        NOT NULL CONSTRAINT uq_user_subscriptions_user_id UNIQUE CONSTRAINT fk_user_subscriptions_user REFERENCES users(id),
    plan_id                    UUID        NOT NULL CONSTRAINT fk_user_subscriptions_plan REFERENCES subscription_plans(id),
    billing_phase              TEXT        NOT NULL DEFAULT 'TRIAL_FREE' CONSTRAINT chk_user_subscriptions_billing_phase CHECK (billing_phase IN ('TRIAL_FREE', 'INTRODUCTORY', 'RECURRING_PAID', 'PAST_DUE', 'CANCELLED')),
    trial_ends_at              TIMESTAMPTZ,
    intro_ends_at              TIMESTAMPTZ,
    current_period_starts_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    current_period_ends_at     TIMESTAMPTZ NOT NULL,
    preferred_payment_provider TEXT        NOT NULL DEFAULT 'PAYHERE',
    auto_renew                 BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at                 TIMESTAMPTZ,
    deleted_by                 UUID        CONSTRAINT fk_user_subscriptions_deleted_by REFERENCES users(id),
    deletion_reason            TEXT
);

CREATE INDEX idx_user_subscriptions_phase_period ON user_subscriptions (billing_phase, current_period_ends_at) WHERE deleted_at IS NULL;

-- ----------------------------------------------------------------------------
-- 5. Candidates (with Mandatory Review Gate) & Mentors
-- ----------------------------------------------------------------------------
CREATE TABLE candidate_profiles (
    id                     UUID         DEFAULT gen_random_uuid() CONSTRAINT pk_candidate_profiles PRIMARY KEY,
    user_id                UUID         NOT NULL CONSTRAINT uq_candidate_profiles_user_id UNIQUE CONSTRAINT fk_candidate_profiles_user REFERENCES users(id),
    full_name              TEXT         NOT NULL,
    district               TEXT,
    work_preference        TEXT         NOT NULL DEFAULT 'BOTH' CONSTRAINT chk_candidate_profiles_work_pref CHECK (work_preference IN ('FULL_TIME', 'CONTRACT', 'BOTH')),
    raw_cv_s3_key          TEXT,
    raw_cv_sha256          CHAR(64)     CONSTRAINT chk_candidate_profiles_raw_sha256 CHECK (raw_cv_sha256 IS NULL OR char_length(raw_cv_sha256) = 64),
    standardized_cv_s3_key TEXT,
    standardized_cv_sha256 CHAR(64)     CONSTRAINT chk_candidate_profiles_std_sha256 CHECK (standardized_cv_sha256 IS NULL OR char_length(standardized_cv_sha256) = 64),
    extracted_skills       JSONB        NOT NULL DEFAULT '[]'::jsonb,
    occupation_codes       JSONB        NOT NULL DEFAULT '[]'::jsonb,
    experience_years       NUMERIC(4,1) NOT NULL DEFAULT 0.0 CONSTRAINT chk_candidate_profiles_exp_years CHECK (experience_years >= 0),
    cv_review_status       TEXT         NOT NULL DEFAULT 'PENDING_REVIEW' CONSTRAINT chk_candidate_profiles_review_status CHECK (cv_review_status IN ('PENDING_REVIEW', 'CONFIRMED_BY_CANDIDATE')),
    profile_embedding      VECTOR(1536),
    created_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at             TIMESTAMPTZ,
    deleted_by             UUID         CONSTRAINT fk_candidate_profiles_deleted_by REFERENCES users(id),
    deletion_reason        TEXT
);

CREATE INDEX idx_candidate_profiles_embedding_hnsw
    ON candidate_profiles
    USING hnsw (profile_embedding vector_cosine_ops);

CREATE INDEX idx_candidate_profiles_review_status ON candidate_profiles (cv_review_status) WHERE deleted_at IS NULL;

CREATE TABLE mentor_profiles (
    id                   UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_mentor_profiles PRIMARY KEY,
    user_id              UUID        NOT NULL CONSTRAINT uq_mentor_profiles_user_id UNIQUE CONSTRAINT fk_mentor_profiles_user REFERENCES users(id),
    candidate_profile_id UUID        NOT NULL CONSTRAINT fk_mentor_profiles_candidate REFERENCES candidate_profiles(id),
    headline             TEXT        NOT NULL,
    bio                  TEXT        NOT NULL,
    expertise_skills     JSONB       NOT NULL DEFAULT '[]'::jsonb,
    mentorship_topics    JSONB       NOT NULL DEFAULT '[]'::jsonb,
    session_fee_cents    BIGINT      NOT NULL CONSTRAINT chk_mentor_profiles_session_fee CHECK (session_fee_cents >= 0),
    verification_status  TEXT        NOT NULL DEFAULT 'PENDING' CONSTRAINT chk_mentor_profiles_verification CHECK (verification_status IN ('PENDING', 'VERIFIED', 'REJECTED', 'SUSPENDED')),
    is_accepting_mentees BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at           TIMESTAMPTZ,
    deleted_by           UUID        CONSTRAINT fk_mentor_profiles_deleted_by REFERENCES users(id),
    deletion_reason      TEXT
);

-- ----------------------------------------------------------------------------
-- 6. Referrals & Platform Referral Payments (Isolated from Agent Payments)
-- ----------------------------------------------------------------------------
CREATE TABLE referral_applications (
    id                   UUID          DEFAULT gen_random_uuid() CONSTRAINT pk_referral_applications PRIMARY KEY,
    candidate_profile_id UUID          NOT NULL CONSTRAINT fk_referral_applications_candidate REFERENCES candidate_profiles(id),
    job_listing_id       UUID          NOT NULL CONSTRAINT fk_referral_applications_job REFERENCES job_listings(id),
    match_score          NUMERIC(5,4)  NOT NULL CONSTRAINT chk_referral_applications_match_score CHECK (match_score >= 0 AND match_score <= 1),
    match_explanation    JSONB         NOT NULL DEFAULT '{}'::jsonb,
    consent_audit_log_id UUID          CONSTRAINT fk_referral_applications_consent REFERENCES consent_audit_logs(id),
    referral_fee_cents   BIGINT        NOT NULL DEFAULT 0 CONSTRAINT chk_referral_applications_fee CHECK (referral_fee_cents >= 0),
    payment_status       TEXT          NOT NULL DEFAULT 'UNPAID' CONSTRAINT chk_referral_applications_payment_status CHECK (payment_status IN ('UNPAID', 'PENDING_CONFIRMATION', 'PAID', 'FAILED', 'REFUNDED')),
    pipeline_status      TEXT          NOT NULL DEFAULT 'MATCHED' CONSTRAINT chk_referral_applications_pipeline_status CHECK (pipeline_status IN ('MATCHED', 'CONSENTED', 'DISPATCHED', 'INTERVIEWING', 'PLACED', 'CLOSED')),
    dispatched_at        TIMESTAMPTZ,
    created_at           TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_referral_applications_candidate_job UNIQUE (candidate_profile_id, job_listing_id),
    CONSTRAINT chk_referral_applications_consent_gate CHECK (
        (pipeline_status NOT IN ('DISPATCHED', 'INTERVIEWING', 'PLACED') AND dispatched_at IS NULL)
        OR (consent_audit_log_id IS NOT NULL AND payment_status = 'PAID')
    )
);

CREATE INDEX idx_referral_applications_pipeline ON referral_applications (candidate_profile_id, pipeline_status);

CREATE TABLE referral_payments (
    id                 UUID         DEFAULT gen_random_uuid() CONSTRAINT pk_referral_payments PRIMARY KEY,
    user_id            UUID         NOT NULL CONSTRAINT fk_referral_payments_user REFERENCES users(id),
    reference_type     TEXT         NOT NULL CONSTRAINT chk_referral_payments_ref_type CHECK (reference_type IN ('REFERRAL_FEE', 'SUBSCRIPTION_INTRO', 'SUBSCRIPTION_RECURRING', 'MENTOR_SESSION_FEE')),
    reference_id       UUID         NOT NULL,
    provider           TEXT         NOT NULL CONSTRAINT chk_referral_payments_provider CHECK (provider IN ('DIALOG_DCB', 'MOBITEL_DCB', 'PAYHERE', 'BANK_TRANSFER')),
    idempotency_key    VARCHAR(128) NOT NULL CONSTRAINT uq_referral_payments_idempotency_key UNIQUE,
    amount_cents       BIGINT       NOT NULL CONSTRAINT chk_referral_payments_amount CHECK (amount_cents >= 0),
    status             TEXT         NOT NULL DEFAULT 'INITIATED' CONSTRAINT chk_referral_payments_status CHECK (status IN ('INITIATED', 'PENDING_CONFIRMATION', 'CONFIRMED', 'FAILED', 'REFUND_PENDING', 'REFUNDED')),
    provider_reference TEXT,
    gateway_response   JSONB        NOT NULL DEFAULT '{}'::jsonb,
    reconciled_at      TIMESTAMPTZ,
    created_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_referral_payments_user_ref ON referral_payments (user_id, reference_type, reference_id);

-- ----------------------------------------------------------------------------
-- 7. Dedicated 8-Table Optional Recruitment Agent Domain & Mentor Bookings
-- ----------------------------------------------------------------------------
CREATE TABLE agent_profiles (
    id                   UUID         DEFAULT gen_random_uuid() CONSTRAINT pk_agent_profiles PRIMARY KEY,
    user_id              UUID         NOT NULL CONSTRAINT uq_agent_profiles_user_id UNIQUE CONSTRAINT fk_agent_profiles_user REFERENCES users(id),
    display_name         TEXT         NOT NULL,
    headline             TEXT         NOT NULL,
    bio                  TEXT         NOT NULL,
    experience_years     NUMERIC(4,1) NOT NULL DEFAULT 0.0 CONSTRAINT chk_agent_profiles_exp_years CHECK (experience_years >= 0),
    verification_status  TEXT         NOT NULL DEFAULT 'PENDING' CONSTRAINT chk_agent_profiles_verification CHECK (verification_status IN ('PENDING', 'VERIFIED', 'SUSPENDED')),
    is_accepting_clients BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at           TIMESTAMPTZ,
    deleted_by           UUID         CONSTRAINT fk_agent_profiles_deleted_by REFERENCES users(id),
    deletion_reason      TEXT
);

CREATE TABLE agent_qualifications (
    id                 UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_agent_qualifications PRIMARY KEY,
    agent_profile_id   UUID        NOT NULL CONSTRAINT fk_agent_qualifications_agent REFERENCES agent_profiles(id),
    title              TEXT        NOT NULL,
    issuing_body       TEXT        NOT NULL,
    issued_year        INTEGER     NOT NULL CONSTRAINT chk_agent_qualifications_year CHECK (issued_year >= 1950),
    certificate_s3_key TEXT        NOT NULL,
    certificate_sha256 CHAR(64)    NOT NULL CONSTRAINT chk_agent_qualifications_sha256 CHECK (char_length(certificate_sha256) = 64),
    is_verified        BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE agent_service_catalog (
    id          UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_agent_service_catalog PRIMARY KEY,
    code        TEXT        NOT NULL CONSTRAINT uq_agent_service_catalog_code UNIQUE,
    name        TEXT        NOT NULL,
    description TEXT        NOT NULL,
    is_active   BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO agent_service_catalog (code, name, description, is_active) VALUES
    ('CV_OPTIMIZATION', 'CV Optimization & Positioning', 'Tailored CV structuring and role-alignment review by a verified recruitment specialist.', TRUE),
    ('MOCK_INTERVIEW', 'Mock Interview Coaching', 'Structured 1-on-1 mock interview and role-specific feedback session.', TRUE),
    ('FULL_PLACEMENT_COACHING', 'Full Placement Coaching', 'End-to-end interview prep, employer follow-up guidance, and offer negotiation coaching.', TRUE)
ON CONFLICT (code) DO NOTHING;

CREATE TABLE agent_service_pricing (
    id                 UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_agent_service_pricing PRIMARY KEY,
    agent_profile_id   UUID        NOT NULL CONSTRAINT fk_agent_service_pricing_agent REFERENCES agent_profiles(id),
    service_catalog_id UUID        NOT NULL CONSTRAINT fk_agent_service_pricing_catalog REFERENCES agent_service_catalog(id),
    fee_cents          BIGINT      NOT NULL CONSTRAINT chk_agent_service_pricing_fee CHECK (fee_cents >= 0),
    terms_summary      TEXT        NOT NULL,
    is_active          BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_agent_service_pricing_agent_catalog UNIQUE (agent_profile_id, service_catalog_id)
);

CREATE TABLE agent_service_orders (
    id                      UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_agent_service_orders PRIMARY KEY,
    referral_application_id UUID        NOT NULL CONSTRAINT fk_agent_service_orders_referral REFERENCES referral_applications(id),
    candidate_profile_id    UUID        NOT NULL CONSTRAINT fk_agent_service_orders_candidate REFERENCES candidate_profiles(id),
    agent_profile_id        UUID        NOT NULL CONSTRAINT fk_agent_service_orders_agent REFERENCES agent_profiles(id),
    service_pricing_id      UUID        NOT NULL CONSTRAINT fk_agent_service_orders_pricing REFERENCES agent_service_pricing(id),
    consent_audit_log_id    UUID        NOT NULL CONSTRAINT fk_agent_service_orders_consent REFERENCES consent_audit_logs(id),
    agreed_fee_cents        BIGINT      NOT NULL CONSTRAINT chk_agent_service_orders_fee CHECK (agreed_fee_cents >= 0),
    order_status            TEXT        NOT NULL DEFAULT 'AWAITING_PAYMENT' CONSTRAINT chk_agent_service_orders_status CHECK (order_status IN ('AWAITING_PAYMENT', 'PAID', 'CANCELLED', 'REFUNDED')),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE agent_payments (
    id                     UUID         DEFAULT gen_random_uuid() CONSTRAINT pk_agent_payments PRIMARY KEY,
    agent_service_order_id UUID         NOT NULL CONSTRAINT uq_agent_payments_order UNIQUE CONSTRAINT fk_agent_payments_order REFERENCES agent_service_orders(id),
    candidate_user_id      UUID         NOT NULL CONSTRAINT fk_agent_payments_user REFERENCES users(id),
    provider               TEXT         NOT NULL CONSTRAINT chk_agent_payments_provider CHECK (provider IN ('DIALOG_DCB', 'MOBITEL_DCB', 'PAYHERE', 'BANK_TRANSFER')),
    idempotency_key        VARCHAR(128) NOT NULL CONSTRAINT uq_agent_payments_idempotency_key UNIQUE,
    amount_cents           BIGINT       NOT NULL CONSTRAINT chk_agent_payments_amount CHECK (amount_cents >= 0),
    status                 TEXT         NOT NULL DEFAULT 'INITIATED' CONSTRAINT chk_agent_payments_status CHECK (status IN ('INITIATED', 'PENDING_CONFIRMATION', 'CONFIRMED', 'FAILED', 'REFUND_PENDING', 'REFUNDED')),
    gateway_response       JSONB        NOT NULL DEFAULT '{}'::jsonb,
    reconciled_at          TIMESTAMPTZ,
    created_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE TABLE agent_assignments (
    id                      UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_agent_assignments PRIMARY KEY,
    agent_service_order_id  UUID        NOT NULL CONSTRAINT uq_agent_assignments_order UNIQUE CONSTRAINT fk_agent_assignments_order REFERENCES agent_service_orders(id),
    agent_payment_id        UUID        NOT NULL CONSTRAINT uq_agent_assignments_payment UNIQUE CONSTRAINT fk_agent_assignments_payment REFERENCES agent_payments(id),
    referral_application_id UUID        NOT NULL CONSTRAINT fk_agent_assignments_referral REFERENCES referral_applications(id),
    agent_profile_id        UUID        NOT NULL CONSTRAINT fk_agent_assignments_agent REFERENCES agent_profiles(id),
    assignment_status       TEXT        NOT NULL DEFAULT 'ACTIVE' CONSTRAINT chk_agent_assignments_status CHECK (assignment_status IN ('ACTIVE', 'COMPLETED', 'CANCELLED')),
    assigned_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at            TIMESTAMPTZ
);

CREATE TABLE agent_work_logs (
    id                  UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_agent_work_logs PRIMARY KEY,
    agent_assignment_id UUID        NOT NULL CONSTRAINT fk_agent_work_logs_assignment REFERENCES agent_assignments(id),
    logged_by_user_id   UUID        NOT NULL CONSTRAINT fk_agent_work_logs_user REFERENCES users(id),
    activity_type       TEXT        NOT NULL,
    notes               TEXT        NOT NULL,
    duration_minutes    INTEGER     NOT NULL CONSTRAINT chk_agent_work_logs_duration CHECK (duration_minutes >= 0),
    logged_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE mentor_bookings (
    id                      UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_mentor_bookings PRIMARY KEY,
    mentor_profile_id       UUID        NOT NULL CONSTRAINT fk_mentor_bookings_mentor REFERENCES mentor_profiles(id),
    mentee_user_id          UUID        NOT NULL CONSTRAINT fk_mentor_bookings_mentee REFERENCES users(id),
    referral_application_id UUID        CONSTRAINT fk_mentor_bookings_referral REFERENCES referral_applications(id),
    consent_audit_log_id    UUID        NOT NULL CONSTRAINT fk_mentor_bookings_consent REFERENCES consent_audit_logs(id),
    agreed_fee_cents        BIGINT      NOT NULL CONSTRAINT chk_mentor_bookings_fee CHECK (agreed_fee_cents >= 0),
    payment_status          TEXT        NOT NULL DEFAULT 'PENDING' CONSTRAINT chk_mentor_bookings_payment_status CHECK (payment_status IN ('PENDING', 'PAID', 'REFUNDED', 'FAILED')),
    session_status          TEXT        NOT NULL DEFAULT 'REQUESTED' CONSTRAINT chk_mentor_bookings_session_status CHECK (session_status IN ('REQUESTED', 'CONFIRMED', 'COMPLETED', 'CANCELLED', 'NO_SHOW')),
    scheduled_at            TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ----------------------------------------------------------------------------
-- 8. Phase 1 Double-Entry Accounting Foundation
-- ----------------------------------------------------------------------------
CREATE TABLE chart_of_accounts (
    id           UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_chart_of_accounts PRIMARY KEY,
    account_code VARCHAR(32) NOT NULL CONSTRAINT uq_chart_of_accounts_code UNIQUE,
    account_name TEXT        NOT NULL,
    account_type TEXT        NOT NULL CONSTRAINT chk_chart_of_accounts_type CHECK (account_type IN ('ASSET', 'LIABILITY', 'EQUITY', 'REVENUE', 'EXPENSE')),
    is_active    BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO chart_of_accounts (account_code, account_name, account_type, is_active) VALUES
    ('1010', 'Cash/Clearing', 'ASSET', TRUE),
    ('2010', 'Unsettled Gateway Hold', 'LIABILITY', TRUE),
    ('4010', 'Referral Fee Revenue', 'REVENUE', TRUE),
    ('4020', 'Subscription Revenue', 'REVENUE', TRUE),
    ('4030', 'Agent Service Commission', 'REVENUE', TRUE),
    ('5010', 'Gateway & Telco Fees', 'EXPENSE', TRUE)
ON CONFLICT (account_code) DO NOTHING;

CREATE TABLE accounting_periods (
    id          UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_accounting_periods PRIMARY KEY,
    period_name TEXT        NOT NULL CONSTRAINT uq_accounting_periods_name UNIQUE,
    starts_on   DATE        NOT NULL,
    ends_on     DATE        NOT NULL,
    status      TEXT        NOT NULL DEFAULT 'OPEN' CONSTRAINT chk_accounting_periods_status CHECK (status IN ('OPEN', 'CLOSED')),
    closed_at   TIMESTAMPTZ,
    closed_by   UUID        CONSTRAINT fk_accounting_periods_closed_by REFERENCES users(id),
    CONSTRAINT chk_accounting_periods_dates CHECK (ends_on >= starts_on)
);

CREATE TABLE journal_entries (
    id                   UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_journal_entries PRIMARY KEY,
    accounting_period_id UUID        NOT NULL CONSTRAINT fk_journal_entries_period REFERENCES accounting_periods(id),
    reference_type       TEXT        NOT NULL,
    reference_id         UUID        NOT NULL,
    description          TEXT        NOT NULL,
    posted_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_by           UUID        NOT NULL CONSTRAINT fk_journal_entries_created_by REFERENCES users(id)
);

CREATE INDEX idx_journal_entries_period_ref ON journal_entries (accounting_period_id, reference_type, reference_id);

CREATE TABLE journal_entry_lines (
    id               UUID   DEFAULT gen_random_uuid() CONSTRAINT pk_journal_entry_lines PRIMARY KEY,
    journal_entry_id UUID   NOT NULL CONSTRAINT fk_journal_entry_lines_entry REFERENCES journal_entries(id),
    account_id       UUID   NOT NULL CONSTRAINT fk_journal_entry_lines_account REFERENCES chart_of_accounts(id),
    debit_cents      BIGINT NOT NULL DEFAULT 0 CONSTRAINT chk_journal_entry_lines_debit CHECK (debit_cents >= 0),
    credit_cents     BIGINT NOT NULL DEFAULT 0 CONSTRAINT chk_journal_entry_lines_credit CHECK (credit_cents >= 0),
    CONSTRAINT chk_journal_entry_lines_single_side CHECK (
        (debit_cents > 0 AND credit_cents = 0)
        OR (credit_cents > 0 AND debit_cents = 0)
    )
);

CREATE TABLE expense_vouchers (
    id             UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_expense_vouchers PRIMARY KEY,
    voucher_number TEXT        NOT NULL CONSTRAINT uq_expense_vouchers_number UNIQUE,
    category       TEXT        NOT NULL,
    description    TEXT        NOT NULL,
    amount_cents   BIGINT      NOT NULL CONSTRAINT chk_expense_vouchers_amount CHECK (amount_cents >= 0),
    receipt_s3_key TEXT,
    status         TEXT        NOT NULL DEFAULT 'DRAFT' CONSTRAINT chk_expense_vouchers_status CHECK (status IN ('DRAFT', 'APPROVED', 'POSTED')),
    approved_by    UUID        CONSTRAINT fk_expense_vouchers_approved_by REFERENCES users(id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE bank_reconciliations (
    id                  UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_bank_reconciliations PRIMARY KEY,
    provider            TEXT        NOT NULL,
    statement_date      DATE        NOT NULL,
    system_total_cents  BIGINT      NOT NULL,
    gateway_total_cents BIGINT      NOT NULL,
    variance_cents      BIGINT      NOT NULL,
    status              TEXT        NOT NULL DEFAULT 'PENDING' CONSTRAINT chk_bank_reconciliations_status CHECK (status IN ('PENDING', 'RECONCILED', 'DISCREPANCY')),
    reconciled_by       UUID        CONSTRAINT fk_bank_reconciliations_by REFERENCES users(id),
    reconciled_at       TIMESTAMPTZ
);

CREATE TABLE profit_allocation_records (
    id                       UUID        DEFAULT gen_random_uuid() CONSTRAINT pk_profit_allocation_records PRIMARY KEY,
    accounting_period_id     UUID        NOT NULL CONSTRAINT fk_profit_allocation_records_period REFERENCES accounting_periods(id),
    net_profit_cents         BIGINT      NOT NULL,
    operations_reserve_cents BIGINT      NOT NULL,
    cooperative_fund_cents   BIGINT      NOT NULL,
    status                   TEXT        NOT NULL DEFAULT 'INACTIVE_PHASE_1' CONSTRAINT chk_profit_allocation_records_status CHECK (status IN ('INACTIVE_PHASE_1', 'PENDING', 'ALLOCATED')),
    created_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

