# Horizon Business School — Portal (Pathway A)

Modular Monolith platform for **Pathway A: Candidate Acquisition, Hybrid Explainable Matching, and Consented Referral Services**.

> **Active Scope:** Phase 1 implements Pathway A only. Phase 2 (SME Advisory & Data Rooms) and Phase 3 (50/50 Profit Split & Cooperative Credit) remain inactive in UI and billing flows while preserving database schema and module boundaries.

---

## 1. Monorepo Architecture

| Directory | Stack | Purpose |
| :--- | :--- | :--- |
| `backend-go/` | Go 1.26, Fiber v2, `pgx/v5`, `sqlc`, River, AWS SDK v2 | Modular Monolith core API, RBAC, private S3 presigning, River workers, hybrid matcher, Phase 1 accounting |
| `ai-python/` | Python 3.12, FastAPI, Pydantic v2, `psycopg3`, `pgvector`, `boto3`, `reportlab`, `httpx` | Internal AI & scraper service: CV extraction, PII redaction, standardized PDF generation, job enrichment, Crawl4AI batch ingestion |
| `frontend-next/` | Next.js 16, React 19, TypeScript, Tailwind CSS v4, `shadcn/ui` | Candidate, Employer, and Ops portals *(scaffolded)* |
| `deploy/` | Docker Compose | Local cloud stack: PostgreSQL 16 + `pgvector`, MinIO (`horizon-cvs`, `horizon-docs`), Crawl4AI, pgAdmin, `ai-python` |
| `docs/` | Markdown | System architecture, database/psql quick reference |

See [docs/architecture.md](docs/architecture.md) for full architecture diagrams, invariants, and endpoint reference, and [docs/psql-cheatsheet.md](docs/psql-cheatsheet.md) for PostgreSQL & pgAdmin usage.

---

## 2. Local Infrastructure Quick Start

### 2.1 Configure Environment
```bash
cp .env.example .env
```
*(In `.env`, `GO_PORT=8081` avoids conflicting with port `8080` if another service is bound there; adjust as needed.)*

### 2.2 Start Docker Stack
```bash
docker compose --env-file .env -f deploy/docker-compose.yml up -d
docker compose --env-file .env -f deploy/docker-compose.yml ps
```

Services started:
- **PostgreSQL 16 + `pgvector` (`horizon-postgres`):** `localhost:5432` (`horizon_db`)
- **MinIO (`horizon-minio`):** API `localhost:9000`, Console `localhost:9001` (private buckets `horizon-cvs`, `horizon-docs` initialized by `horizon-minio-init`)
- **Crawl4AI (`horizon-crawl4ai`):** `http://localhost:11235/health`
- **Python AI Service (`horizon-ai-python`):** `http://localhost:8000/health`
- **Common pgAdmin (`common-pgadmin`):** `http://localhost:5050` (`admin@horizon.com` / `admin123`)

---

## 3. Running Database Migrations & `sqlc`

```bash
cd backend-go
set -a; source ../.env; set +a

# Apply Pathway A PostgreSQL schema + River queue migrations
go run ./cmd/migrate

# Regenerate type-safe Go repository code from SQL queries
sqlc generate
```

---

## 4. Running Services & Verification

### 4.1 Go Core API
```bash
cd backend-go
set -a; source ../.env; set +a
go run ./cmd/api/main.go
```
Health checks:
- `GET http://localhost:8081/health/live`
- `GET http://localhost:8081/health/ready` (verifies PostgreSQL + MinIO buckets `horizon-cvs` & `horizon-docs`)

### 4.2 Automated Tests
```bash
# Go unit + integration tests (requires PostgreSQL & MinIO running)
cd backend-go
set -a; source ../.env; set +a
go build ./...
go vet ./...
go test -v ./...

# Python AI & scraper unit tests inside Docker
docker run --rm -e PYTHONPATH=/app -v "$PWD/../ai-python/tests:/app/tests" deploy-ai-python pytest -v /app/tests/test_ai_service.py
```
