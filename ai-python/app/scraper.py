import asyncio
import hashlib
import json
from datetime import datetime, timedelta, timezone
from typing import Literal

import httpx
from pgvector import Vector
from pydantic import BaseModel, Field

from app.ai_client import extract_job_structured, generate_embedding
from app.config import get_settings

EXPIRED_MARKERS = (
    "position filled",
    "no longer accepting",
    "job expired",
)

SOURCE_PRIORITY_RANK = {
    "DIRECT_EMPLOYER": 4,
    "OFFICIAL_API": 3,
    "AUTHORIZED_FEED": 2,
    "SCRAPED": 1,
}


class CrawlBatchRequest(BaseModel):
    urls: list[str] = Field(min_length=1)
    source_priority: Literal["SCRAPED", "AUTHORIZED_FEED"] = "SCRAPED"


class CrawlBatchResponse(BaseModel):
    processed_urls: int
    upserted_jobs: int
    errors: list[str] = Field(default_factory=list)


class VerifyListingRequest(BaseModel):
    source_url: str


class VerifyListingResponse(BaseModel):
    is_active: bool
    reason: str


def compute_dedup_hash(title: str, company_name: str, location: str) -> str:
    raw = f"{title.strip()}|{company_name.strip()}|{location.strip()}".lower()
    return hashlib.sha256(raw.encode("utf-8")).hexdigest()


def check_html_for_expired_markers(status_code: int, body: str) -> VerifyListingResponse:
    if status_code != 200:
        return VerifyListingResponse(
            is_active=False,
            reason=f"listing returned HTTP {status_code}",
        )
    lower = body.lower()
    for marker in EXPIRED_MARKERS:
        if marker in lower:
            return VerifyListingResponse(
                is_active=False,
                reason=f"listing contains expired marker: '{marker}'",
            )
    return VerifyListingResponse(is_active=True, reason="active")


async def verify_listing_url(source_url: str) -> VerifyListingResponse:
    try:
        async with httpx.AsyncClient(timeout=10.0, follow_redirects=True) as client:
            resp = await client.get(source_url)
            return check_html_for_expired_markers(resp.status_code, resp.text)
    except httpx.HTTPError as exc:
        return VerifyListingResponse(is_active=False, reason=f"request failed: {exc}")


async def _fetch_via_crawl4ai(
    client: httpx.AsyncClient,
    sem: asyncio.Semaphore,
    url: str,
    token: str,
) -> dict:
    async with sem:
        resp = await client.post(
            "/crawl",
            headers={"Authorization": f"Bearer {token}"},
            json={"urls": [url], "priority": 5},
        )
        resp.raise_for_status()
        return resp.json()


def _extract_vacancy_from_crawl(url: str, crawl_payload: dict) -> dict:
    results = crawl_payload.get("results") or []
    first = results[0] if results and isinstance(results, list) else crawl_payload
    metadata = first.get("metadata") or {}
    markdown = (
        first.get("markdown")
        or first.get("extracted_content")
        or first.get("cleaned_html")
        or ""
    )
    if isinstance(markdown, dict):
        markdown = markdown.get("raw_markdown") or json.dumps(markdown)

    title = (metadata.get("title") or first.get("title") or "Open Position").strip()[:180]
    company_name = (metadata.get("company") or metadata.get("author") or "External Employer").strip()[:120]
    location = (metadata.get("location") or "Sri Lanka").strip()[:120]
    employment_type = (metadata.get("employment_type") or "FULL_TIME").strip().upper()
    description_clean = str(markdown).strip()[:12000] or f"Vacancy sourced from {url}"

    return {
        "title": title,
        "company_name": company_name,
        "location": location,
        "employment_type": employment_type,
        "description_clean": description_clean,
        "source_url": url,
    }


async def crawl_and_upsert_batch(pool, req: CrawlBatchRequest) -> CrawlBatchResponse:
    settings = get_settings()
    sem = asyncio.Semaphore(4)
    upserted = 0
    errors: list[str] = []

    async with httpx.AsyncClient(base_url=settings.CRAWL4AI_BASE_URL, timeout=45.0) as client:
        tasks = [
            _fetch_via_crawl4ai(client, sem, url, settings.CRAWL4AI_API_TOKEN)
            for url in req.urls
        ]
        results = await asyncio.gather(*tasks, return_exceptions=True)

    now = datetime.now(timezone.utc)
    default_expiry = now + timedelta(days=30)

    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            for url, result in zip(req.urls, results):
                if isinstance(result, Exception):
                    errors.append(f"{url}: {result}")
                    continue

                vacancy = _extract_vacancy_from_crawl(url, result)
                enrichment = await extract_job_structured(
                    vacancy["title"], vacancy["description_clean"]
                )
                emb = await generate_embedding(
                    f"{vacancy['title']}\n{' '.join(enrichment.required_skills)}\n{vacancy['description_clean']}"
                )
                dedup_hash = compute_dedup_hash(
                    vacancy["title"], vacancy["company_name"], vacancy["location"]
                )

                await cur.execute(
                    """
                    SELECT id FROM hiring_companies
                    WHERE lower(company_name) = lower(%s) AND deleted_at IS NULL
                    LIMIT 1
                    """,
                    (vacancy["company_name"],),
                )
                row = await cur.fetchone()
                if row:
                    company_id = row[0]
                else:
                    await cur.execute(
                        """
                        INSERT INTO hiring_companies (company_name, hr_contact_email, verification_status)
                        VALUES (%s, %s, 'UNVERIFIED')
                        RETURNING id
                        """,
                        (vacancy["company_name"], "unverified@external.horizon.local"),
                    )
                    company_id = (await cur.fetchone())[0]

                skills_json = json.dumps(enrichment.required_skills)
                occ_json = json.dumps([o.model_dump() for o in enrichment.occupation_codes])

                await cur.execute(
                    """
                    INSERT INTO job_listings (
                        hiring_company_id, source_type, source_priority, source_url,
                        dedup_hash, title, description_clean, required_skills, occupation_codes,
                        location, employment_type, job_embedding, status, scraped_at,
                        last_verified_at, expires_at
                    ) VALUES (
                        %s, %s, %s, %s,
                        %s, %s, %s, %s::jsonb, %s::jsonb,
                        %s, %s, %s, 'ACTIVE', %s,
                        %s, %s
                    )
                    ON CONFLICT (dedup_hash) DO UPDATE
                    SET last_verified_at = NOW(),
                        updated_at = NOW(),
                        source_priority = CASE
                            WHEN job_listings.source_priority = 'DIRECT_EMPLOYER' THEN 'DIRECT_EMPLOYER'
                            WHEN job_listings.source_priority = 'OFFICIAL_API' THEN 'OFFICIAL_API'
                            WHEN job_listings.source_priority = 'AUTHORIZED_FEED' AND EXCLUDED.source_priority = 'SCRAPED' THEN 'AUTHORIZED_FEED'
                            ELSE EXCLUDED.source_priority
                        END
                    """,
                    (
                        company_id,
                        req.source_priority,
                        req.source_priority,
                        vacancy["source_url"],
                        dedup_hash,
                        vacancy["title"],
                        vacancy["description_clean"],
                        skills_json,
                        occ_json,
                        vacancy["location"],
                        vacancy["employment_type"],
                        Vector(emb),
                        now,
                        now,
                        default_expiry,
                    ),
                )
                upserted += 1

        await conn.commit()

    return CrawlBatchResponse(
        processed_urls=len(req.urls),
        upserted_jobs=upserted,
        errors=errors,
    )

