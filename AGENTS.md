# Horizon Business School — Engineering & UI Architecture Rules

## 1. Phased Scope & Modular Monolith Architecture
- **Phase 1 Active Scope (Pathway A Only):**
  - Implement ONLY Pathway A (Candidate Acquisition, Hybrid Matching & Referral Services).
  - Keep Phase 2 (SME Advisory & Data Rooms) and Phase 3 (50/50 Profit Split & Cooperative Credit) inactive in UI and billing flows while preserving schema and module boundaries for future activation.
- **Monorepo Layout:**
  - `backend-go/`: Go 1.23+, Fiber v2, `pgx/v5`, `sqlc`, River (`riverqueue/river`) transactional job queue.
  - `ai-python/`: Python 3.12, FastAPI, Pydantic v2, `psycopg3`, `boto3`, WeasyPrint/ReportLab, `Crawl4AI` client.
  - `frontend-next/`: Next.js 16 (App Router), React 19, TypeScript (strict), Tailwind CSS v4, `shadcn/ui`.
  - `deploy/`: Docker Compose local cloud stack (`postgres` with `pgvector`, `minio`, `crawl4ai`).
- **Modular Monolith (`backend-go/internal/modules/`):**
  - Structure `backend-go` as a modular monolith with isolated domain packages: `identity`, `candidates`, `employers`, `jobs`, `matching`, `consent`, `referrals`, `agents`, `mentors`, `subscriptions`, `billing`, `accounting`, `settings`.
  - Cross-module communication must pass through explicit Go interfaces; modules must not reach across and mutate another module's private internals.
- **Private Object Storage:**
  - Store raw CVs, standardized CVs, BR certificates, and agent qualifications in private S3/MinIO buckets (`horizon-cvs`, `horizon-docs`) with zero public access.
  - Persist object keys, SHA-256 hashes (`CHAR(64)`), upload timestamps, and processing statuses in PostgreSQL, serving files exclusively via short-lived pre-signed URLs.

## 2. Database & Financial Invariants
- **Schema Standards:**
  - Primary keys must use `UUID` (`DEFAULT gen_random_uuid()`).
  - Monetary values must use `BIGINT` minor units suffixed with `_cents` (e.g., `intro_fee_cents`, `recurring_fee_cents`, `session_fee_cents`, `agreed_fee_cents`). Floating-point types are prohibited for money.
  - Mutable business tables must include soft-delete audit columns: `deleted_at TIMESTAMPTZ`, `deleted_by UUID`, `deletion_reason TEXT`.
  - `consent_audit_logs` is strictly append-only (no `UPDATE` or `DELETE` queries permitted).
- **Employer- & Vacancy-Scoped Consent Gate:**
  - Authorizing CV submission to one employer/vacancy never authorizes another.
  - Every CV dispatch must occur inside an atomic `pgx.Tx` after verifying an `ACTIVE` `consent_audit_logs` record matching `(candidate_profile_id, job_listing_id, hiring_company_id)` (via `user_id`, `job_listing_id`, `hiring_company_id`, `consent_status = 'ACTIVE'`) AND confirmed `PAID` payment status.
- **Separated Fee Streams & Optional Recruitment Agents:**
  - Platform referral fees (`referral_payments`) and optional Recruitment Agent services (`agent_service_pricing`, `agent_service_orders`, `agent_payments`) must maintain separate pricing configurations, orders, payment records, and financial reports.
  - Never auto-assign a Recruitment Agent or Mentor upon referral approval or CV dispatch.
- **Mandatory Candidate CV Review Gate:**
  - AI-extracted CV skills and qualifications remain in `PENDING_REVIEW` (`cv_review_status = 'PENDING_REVIEW'`) until reviewed and confirmed by the candidate (`CONFIRMED_BY_CANDIDATE`) before entering the matching pool.
- **CV-to-Mentor Flow:**
  - Any user with an uploaded CV (`raw_cv_s3_key IS NOT NULL`) may apply to become a verified Mentor (`mentor_profiles`), inheriting confirmed skills.
  - Self-booking (`mentor.user_id == mentee_user_id`) is strictly blocked.
- **3-Phase Subscription Lifecycle:**
  - Month 1 (`TRIAL_FREE`, 0 fee) -> Month 2 (`INTRODUCTORY`, intro fee) -> Month 3+ (`RECURRING_PAID`, recurring monthly fee).

## 3. Frontend UI/UX System (`shadcn/ui` + BoardUI + dqnamo Lab)
- **Mandatory 85% Browser Viewport Shell:**
  - All authenticated workspace portals (`/candidate/*`, `/employer/*`, `/ops/*`, `/settings/*`) must render inside a centered 85%-width workspace container on desktop (`lg:w-[85vw] max-w-[1680px] min-h-[88vh] mx-auto my-[5vh] rounded-2xl border border-slate-200 bg-white shadow-[0_1px_3px_rgba(15,23,42,0.06)]`) over a clean `#F3F4F6` outer canvas.
  - Below `1024px`, adapt smoothly to `w-[95vw]` (tablet) and `w-full min-h-screen rounded-none` (mobile).
- **BoardUI Component Hierarchy:**
  - **Left Sidebar (`240px` fixed on desktop, collapsible via header toggle & mobile `Sheet`):** Brand logo mark at top, grouped uppercase section labels (`MAIN MENU`, `OPERATIONS`, `SUPPORT`), icon + text nav items with active pill highlight (`bg-white border border-slate-200/80 shadow-2xs font-medium text-slate-900`), and bottom user profile/mode switcher dropdown (`Avatar` + Name + Role + `ChevronsUpDown`) for switching between `Candidate Mode` and `Mentor Mode`.
  - **Page Header:** Left-aligned bold page title (`text-xl font-semibold text-slate-900`) + single-line subtitle (`text-sm text-slate-500`), paired on the right with a primary action button (`+ Upload CV` / `+ New Job`) and notifications popover bell.
  - **4-Column Unified KPI Strip:** Single rounded card (`rounded-xl border border-slate-200 bg-white grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 divide-y sm:divide-y-0 sm:divide-x divide-slate-200`) showing uppercase metric label, large tabular figure (`tabular-nums text-2xl font-semibold`), and compact trend/status subtext.
  - **Pipeline Underline Tabs + Filter Toolbar:** Horizontal tab bar with live item counts (`Matched (24)`, `Consented (3)`, `Dispatched (5)`, `Interviewing (12)`, `Placed (7)`), followed by a search input with `⌘K` shortcut badge, quick toggle filter pills, and a working `Filter` popover.
  - **Data Table & Pagination Footer:** Structured table with row selection checkboxes, avatar/badge + primary title + monospace sub-ID (`APP-1017`), pastel status/category pills (`rounded-full px-2.5 py-0.5 text-xs font-medium`), explicit right-aligned outline row action button (`Review & Approve >`), and working pagination bar (`< 1 2 3 >` + `Page [01 v] out of 03`).
  - **Slide-Over Detail Drawer (`Sheet`):** Clicking any row or `Review & Approve >` opens a right-side drawer (`w-full sm:max-w-[560px] bg-white border-l border-slate-200`) with candidate/job header, contact/meta strip, underline sub-tabs, structured cards, and a sticky bottom bar with a high-contrast primary CTA (`bg-slate-900 text-white hover:bg-slate-800`).
- **Tactile Micro-Interactions (dqnamo Lab Patterns):**
  - Apply subtle tactile press physics to primary and secondary buttons (`active:translate-y-[1px] active:scale-[0.99] transition-all duration-150`) with crisp 1px borders.
  - Use a compact SVG stroke-trace loader for brand/CV-processing transitions and `Skeleton` placeholders (`animate-pulse bg-slate-100 rounded-md`) for table rows and KPI cards during async fetches.
- **Working Interactive Controls:**
  - Every `Select`, `DropdownMenu`, `Popover`, `Dialog`, `Sheet`, `Tabs`, `Checkbox`, and `Command` (`⌘K`) component must be built with controlled Radix UI / `shadcn/ui` primitives, explicit `z-50` portal poppers, keyboard escape/navigation support, and live state updates. Zero static or non-functional dropdowns.

## 4. Documentation Maintenance Rule
- **Keep System Documentation Synchronized:**
  - Whenever a feature, schema migration, API endpoint, background worker, or infrastructure service is completed or modified, update `README.md` and `docs/architecture.md` (and `docs/psql-cheatsheet.md` if database workflows change) before finishing the task.
