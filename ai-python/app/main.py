import json
from contextlib import asynccontextmanager
from uuid import UUID

from fastapi import Depends, FastAPI, HTTPException, status
from pgvector import Vector
from pydantic import BaseModel

from app.ai_client import extract_cv_structured, extract_job_structured, generate_embedding
from app.config import get_settings
from app.db import create_pool
from app.pdf_generator import extract_plain_text, generate_standardized_cv_pdf
from app.scraper import (
    CrawlBatchRequest,
    CrawlBatchResponse,
    VerifyListingRequest,
    VerifyListingResponse,
    crawl_and_upsert_batch,
    verify_listing_url,
)
from app.security import require_internal_api_key
from app.storage import check_buckets, compute_sha256, download_bytes, upload_bytes


@asynccontextmanager
async def lifespan(app: FastAPI):
    pool = create_pool()
    await pool.open()
    app.state.pool = pool
    try:
        yield
    finally:
        await pool.close()


app = FastAPI(title="Horizon AI & Scraper Service", version="0.1.0", lifespan=lifespan)


class ParseCVRequest(BaseModel):
    candidate_profile_id: UUID
    raw_cv_s3_key: str


class ParseCVResponse(BaseModel):
    candidate_profile_id: UUID
    standardized_cv_s3_key: str
    standardized_cv_sha256: str
    extracted_skills: list[str]
    suggested_mentor_topics: list[str]
    cv_review_status: str


class EnrichJobRequest(BaseModel):
    job_listing_id: UUID


class EnrichJobResponse(BaseModel):
    job_listing_id: UUID
    required_skills: list[str]
    status: str


@app.get("/health")
async def health():
    settings = get_settings()
    try:
        async with app.state.pool.connection() as conn:
            await conn.execute("SELECT 1")
        check_buckets(settings.MINIO_BUCKET_CVS, settings.MINIO_BUCKET_DOCS)
    except Exception as exc:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail={"status": "degraded", "error": str(exc)},
        ) from exc
    return {"status": "ok", "db": "ok", "storage": "ok"}


@app.post(
    "/internal/ai/parse-cv",
    response_model=ParseCVResponse,
    dependencies=[Depends(require_internal_api_key)],
)
async def parse_cv(req: ParseCVRequest):
    settings = get_settings()
    raw_bytes = download_bytes(settings.MINIO_BUCKET_CVS, req.raw_cv_s3_key)
    raw_sha256 = compute_sha256(raw_bytes)
    plain_text = extract_plain_text(raw_bytes, req.raw_cv_s3_key)

    extracted = await extract_cv_structured(plain_text)
    pdf_bytes = generate_standardized_cv_pdf(req.candidate_profile_id, extracted)
    std_key = f"standardized/{req.candidate_profile_id}.pdf"
    std_sha256 = upload_bytes(settings.MINIO_BUCKET_CVS, std_key, pdf_bytes, "application/pdf")

    embedding_input = (
        f"Skills: {', '.join(extracted.extracted_skills)}\n"
        f"Experience: {extracted.experience_years} years\n"
        + "\n".join(extracted.work_history_summary)
    )
    emb = await generate_embedding(embedding_input)

    skills_json = json.dumps(extracted.extracted_skills)
    occ_json = json.dumps([o.model_dump() for o in extracted.occupation_codes])

    async with app.state.pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(
                """
                UPDATE candidate_profiles
                SET raw_cv_sha256          = %s,
                    standardized_cv_s3_key = %s,
                    standardized_cv_sha256 = %s,
                    extracted_skills       = %s::jsonb,
                    occupation_codes       = %s::jsonb,
                    experience_years       = %s,
                    profile_embedding      = %s,
                    cv_review_status       = 'PENDING_REVIEW',
                    updated_at             = NOW()
                WHERE id = %s
                  AND deleted_at IS NULL
                RETURNING id
                """,
                (
                    raw_sha256,
                    std_key,
                    std_sha256,
                    skills_json,
                    occ_json,
                    extracted.experience_years,
                    Vector(emb),
                    req.candidate_profile_id,
                ),
            )
            row = await cur.fetchone()
            if not row:
                raise HTTPException(
                    status_code=status.HTTP_404_NOT_FOUND,
                    detail={"error": {"code": "CANDIDATE_NOT_FOUND", "message": "candidate profile not found"}},
                )
        await conn.commit()

    return ParseCVResponse(
        candidate_profile_id=req.candidate_profile_id,
        standardized_cv_s3_key=std_key,
        standardized_cv_sha256=std_sha256,
        extracted_skills=extracted.extracted_skills,
        suggested_mentor_topics=extracted.suggested_mentor_topics,
        cv_review_status="PENDING_REVIEW",
    )


@app.post(
    "/internal/ai/enrich-job",
    response_model=EnrichJobResponse,
    dependencies=[Depends(require_internal_api_key)],
)
async def enrich_job(req: EnrichJobRequest):
    async with app.state.pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(
                """
                SELECT title, description_clean
                FROM job_listings
                WHERE id = %s AND deleted_at IS NULL
                """,
                (req.job_listing_id,),
            )
            row = await cur.fetchone()
            if not row:
                raise HTTPException(
                    status_code=status.HTTP_404_NOT_FOUND,
                    detail={"error": {"code": "JOB_NOT_FOUND", "message": "job listing not found"}},
                )
            title, description_clean = row

            enrichment = await extract_job_structured(title, description_clean)
            emb = await generate_embedding(
                f"{title}\n{' '.join(enrichment.required_skills)}\n{description_clean}"
            )
            skills_json = json.dumps(enrichment.required_skills)
            occ_json = json.dumps([o.model_dump() for o in enrichment.occupation_codes])

            await cur.execute(
                """
                UPDATE job_listings
                SET required_skills  = %s::jsonb,
                    occupation_codes = %s::jsonb,
                    job_embedding    = %s,
                    updated_at       = NOW()
                WHERE id = %s
                """,
                (skills_json, occ_json, Vector(emb), req.job_listing_id),
            )
        await conn.commit()

    return EnrichJobResponse(
        job_listing_id=req.job_listing_id,
        required_skills=enrichment.required_skills,
        status="enriched",
    )


@app.post(
    "/internal/scraper/crawl-batch",
    response_model=CrawlBatchResponse,
    dependencies=[Depends(require_internal_api_key)],
)
async def crawl_batch(req: CrawlBatchRequest):
    return await crawl_and_upsert_batch(app.state.pool, req)


@app.post(
    "/internal/scraper/verify-listing",
    response_model=VerifyListingResponse,
    dependencies=[Depends(require_internal_api_key)],
)
async def verify_listing(req: VerifyListingRequest):
    return await verify_listing_url(req.source_url)

