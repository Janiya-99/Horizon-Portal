# Horizon Business School — System Architecture & API Reference

## 1. High-Level Architecture

```mermaid
flowchart LR
    Client["Next.js / API Client"] -->|JWT Bearer| GoAPI["backend-go (Fiber v2)"]
    GoAPI -->|pgx/v5 + sqlc| PG[("PostgreSQL 16 + pgvector + River")]
    GoAPI -->|Presigned PUT/GET| MinIO[("MinIO Private Buckets")]
    GoAPI -->|X-Internal-API-Key| PyAI["ai-python (FastAPI)"]
    PyAI -->|psycopg3 + pgvector| PG
    PyAI -->|boto3| MinIO
    PyAI -->|Semaphore 4| Crawl4AI["Crawl4AI Headless Browser"]
```

---

## 2. Core Engineering & Financial Invariants

1. **Modular Monolith (`backend-go/internal/modules/`):**
   Isolated domain packages (`identity`, `candidates`, `employers`, `jobs`, `matching`, `consent`, `referrals`, `agents`, `mentors`, `subscriptions`, `billing`, `accounting`, `settings`, `storage`, `ops`) communicate via explicit Go interfaces.
2. **Database Standards:**
   - All primary keys are `UUID` (`DEFAULT gen_random_uuid()`).
   - All monetary values use `BIGINT` minor units suffixed with `_cents` (no floating-point money).
   - Mutable business tables include soft-delete audit columns (`deleted_at`, `deleted_by`, `deletion_reason`).
   - `consent_audit_logs` is strictly append-only (enforced by trigger `trg_consent_audit_logs_append_only` blocking `UPDATE`/`DELETE`).
3. **Employer- & Vacancy-Scoped Consent Gate:**
   CV dispatch requires an `ACTIVE` `consent_audit_logs` row matching `(user_id, hiring_company_id, job_listing_id)` AND `payment_status = 'PAID'` inside an atomic `pgx.Tx` (also enforced by `chk_referral_applications_consent_gate`).
4. **Mandatory Candidate CV Review Gate:**
   AI-extracted skills/occupations remain in `cv_review_status = 'PENDING_REVIEW'` until the candidate explicitly confirms via `PUT /api/v1/candidate/profile/confirm-review` (`CONFIRMED_BY_CANDIDATE`). The matching engine strictly excludes `PENDING_REVIEW` profiles.
5. **Private Object Storage & PII Redaction:**
   Raw CVs (`horizon-cvs/raw/...`), standardized CVs (`horizon-cvs/standardized/...`), BR certificates (`horizon-docs/br/...`), and agent qualifications (`horizon-docs/qualifications/...`) are stored in private MinIO buckets with zero public access and served only via 15-minute pre-signed URLs. Standardized PDFs strip emails, phone numbers, and street addresses and identify candidates by `CND-<8-hex>`.
6. **Separated Fee Streams:**
   Platform referral payments (`referral_payments`) and optional Recruitment Agent orders/payments (`agent_service_orders`, `agent_payments`) are isolated across separate tables and accounting entries.
7. **3-Phase Subscription Lifecycle:**
   Registration atomically initializes `user_subscriptions` in `TRIAL_FREE` (Month 1, 30 days) → `INTRODUCTORY` (Month 2, 30 days) → `RECURRING_PAID` (Month 3+).

---

## 3. Database Schema Overview (`backend-go/migrations/`)

- `001_pathway_a_init.sql`:
  - **Identity & Settings:** `users`, `user_settings`
  - **Employers & Vacancies:** `hiring_companies`, `job_listings` (HNSW cosine index)
  - **Consent Governance:** `consent_audit_logs` (append-only)
  - **Subscriptions:** `subscription_plans` (`STARTER`, `GROWTH`, `PRO_MENTOR`), `user_subscriptions`
  - **Candidates & Mentors:** `candidate_profiles` (HNSW cosine index), `mentor_profiles`, `mentor_bookings`
  - **Referrals & Platform Payments:** `referral_applications`, `referral_payments`
  - **Optional Recruitment Agents (8 tables):** `agent_profiles`, `agent_qualifications`, `agent_service_catalog`, `agent_service_pricing`, `agent_service_orders`, `agent_payments`, `agent_assignments`, `agent_work_logs`
  - **Phase 1 Double-Entry Accounting:** `chart_of_accounts`, `accounting_periods`, `journal_entries`, `journal_entry_lines`, `expense_vouchers`, `bank_reconciliations`, `profit_allocation_records`
- `002_job_source_priority.sql`:
  - Adds `job_listings.source_priority` (`DIRECT_EMPLOYER` > `OFFICIAL_API` > `AUTHORIZED_FEED` > `SCRAPED`).

---

## 4. API Endpoints

### Operational Health
- `GET /health/live` — Process liveness (`200 OK`)
- `GET /health/ready` — PostgreSQL ping + MinIO `HeadBucket` (`horizon-cvs`, `horizon-docs`)

### Identity & Auth (`/api/v1/auth`)
- `POST /api/v1/auth/register` — Atomic user + settings + 30-day `TRIAL_FREE` subscription + candidate profile (`PENDING_REVIEW`)
- `POST /api/v1/auth/login` — Email or `phone_e164` + Argon2id password authentication
- `GET /api/v1/auth/me` — Authenticated user, settings, subscription phase/remaining days, role profile status

### Private Storage (`/api/v1/storage`)
- `POST /api/v1/storage/presign-upload` — Validates purpose, `<= 5 MB`, PDF/DOCX MIME, 64-char SHA-256; returns 15-min pre-signed `PUT` URL

### Candidate Portal (`/api/v1/candidate`, `CANDIDATE` role)
- `POST /api/v1/candidate/cv/confirm-upload` — Saves `raw_cv_s3_key` & `raw_cv_sha256`, enqueues `parse_cv` River job
- `GET /api/v1/candidate/profile` — Profile, mentor summary, and 15-min pre-signed `standardized_cv_url`
- `PUT /api/v1/candidate/profile/confirm-review` — Confirms skills/codes/preferences (`CONFIRMED_BY_CANDIDATE`), enqueues `match_candidate`
- `GET /api/v1/candidate/opportunities` — Lists `MATCHED` jobs with `match_explanation`, `source_priority`, and `referral_fee_cents`
- `POST /api/v1/candidate/opportunities/:id/verify-active` — Checks status/deadline and re-verifies stale `SCRAPED` URLs (`> 6h`), returning `410 Gone` if expired

### Employer Portal (`/api/v1/employer`, `EMPLOYER` role)
- `POST /api/v1/employer/register` — Registers `hiring_companies` (`PENDING`)
- `POST /api/v1/employer/jobs` — Requires `VERIFIED` company (`403` otherwise); computes `dedup_hash`, inserts `DIRECT_EMPLOYER` job, enqueues `generate_job_embedding`
- `GET /api/v1/employer/applications` — Returns only `DISPATCHED`, `INTERVIEWING`, `PLACED` applications with 15-min pre-signed `standardized_cv_url`

### Admin Operations (`/api/v1/admin`, `ADMIN` role)
- `GET /api/v1/admin/employers` — Lists companies filterable by `verification_status` with 15-min `br_certificate_url`
- `PATCH /api/v1/admin/employers/:id/verify` — Updates status to `VERIFIED` or `SUSPENDED`
- `POST /api/v1/admin/accounting/periods` — Opens an accounting period
- `GET /api/v1/admin/accounting/trial-balance` — Aggregates `chart_of_accounts` + `journal_entry_lines` (`is_balanced`)

### Internal Python AI & Scraper (`/internal/*`, `X-Internal-API-Key`)
- `GET /health` — PostgreSQL + MinIO check
- `POST /internal/ai/parse-cv` — Extracts CV fields, redacts PII, uploads standardized PDF, computes 1536-dim embedding
- `POST /internal/ai/enrich-job` — Extracts job skills/occupations and computes 1536-dim embedding
- `POST /internal/scraper/crawl-batch` — Crawls URLs via Crawl4AI (`Semaphore(4)`) and upserts `job_listings` preserving higher `source_priority`
- `POST /internal/scraper/verify-listing` — Checks external URL HTTP `200` and closed/expired markers

---

## 5. River Background Jobs

| Kind | Worker | Trigger |
| :--- | :--- | :--- |
| `parse_cv` | `candidates.ParseCVWorker` | `POST /api/v1/candidate/cv/confirm-upload` |
| `generate_job_embedding` | `jobs.GenerateJobEmbeddingWorker` | `POST /api/v1/employer/jobs` |
| `match_candidate` | `matching.MatchCandidateWorker` | `PUT /api/v1/candidate/profile/confirm-review` |
| `vacancy_maintenance` | `jobs.VacancyMaintenanceWorker` | Periodic River cron every 4 hours |
