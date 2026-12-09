import hashlib
import json
import math
import re
from typing import Any

from openai import AsyncOpenAI
from pydantic import BaseModel, Field

from app.config import get_settings
from app.pdf_generator import CVExtractionResult, OccupationCode, redact_pii

EMBEDDING_DIM = 1536

KNOWN_SKILLS = [
    "Go", "Python", "TypeScript", "JavaScript", "React", "Next.js", "PostgreSQL",
    "Docker", "Kubernetes", "AWS", "FastAPI", "SQL", "Tailwind CSS", "Git",
    "Accounting", "Financial Analysis", "Project Management", "Sales", "Marketing",
    "Excel", "Data Analysis", "Java", "Spring Boot", "Node.js", "Flutter", "pgvector",
]


class JobEnrichmentResult(BaseModel):
    required_skills: list[str] = Field(default_factory=list)
    occupation_codes: list[OccupationCode] = Field(default_factory=list)


def _deterministic_embedding(text: str, dim: int = EMBEDDING_DIM) -> list[float]:
    tokens = re.findall(r"[a-z0-9+#.]+", text.lower())
    if not tokens:
        tokens = ["horizon"]
    vec = [0.0] * dim
    for tok in tokens:
        digest = hashlib.sha256(tok.encode("utf-8")).digest()
        idx = int.from_bytes(digest[:4], "big") % dim
        sign = 1.0 if digest[4] % 2 == 0 else -1.0
        vec[idx] += sign
    norm = math.sqrt(sum(v * v for v in vec)) or 1.0
    return [v / norm for v in vec]


def _heuristic_extract_skills(text: str) -> list[str]:
    lower = text.lower()
    found = [s for s in KNOWN_SKILLS if re.search(rf"\b{re.escape(s.lower())}\b", lower)]
    return found or ["Communication", "Problem Solving"]


def _heuristic_occupation_codes(text: str) -> list[OccupationCode]:
    lower = text.lower()
    if any(k in lower for k in ("software", "developer", "engineer", "go", "python", "react")):
        return [OccupationCode(code="2512", title="Software Developers")]
    if any(k in lower for k in ("accountant", "accounting", "finance", "audit")):
        return [OccupationCode(code="2411", title="Accountants")]
    return [OccupationCode(code="2421", title="Management and Organization Analysts")]


def _heuristic_cv_extract(plain_text: str) -> CVExtractionResult:
    sanitized = redact_pii(plain_text)
    skills = _heuristic_extract_skills(sanitized)
    occs = _heuristic_occupation_codes(sanitized)

    exp_match = re.search(r"(\d+(?:\.\d+)?)\s*\+?\s*years?", sanitized, re.IGNORECASE)
    exp_years = float(exp_match.group(1)) if exp_match else 2.0

    lines = [ln.strip(" •-\t") for ln in sanitized.splitlines() if len(ln.strip()) > 12]
    work_summary = lines[:5] if lines else ["Professional experience extracted from uploaded CV."]
    edu_lines = [ln for ln in lines if any(w in ln.lower() for w in ("bsc", "msc", "degree", "diploma", "university", "hnd"))]
    if not edu_lines:
        edu_lines = ["Relevant academic/vocational qualification"]

    topics = [f"{s} Career Coaching" for s in skills[:4]]
    return CVExtractionResult(
        extracted_skills=skills,
        occupation_codes=occs,
        experience_years=exp_years,
        education_summary=edu_lines[:3],
        work_history_summary=work_summary,
        suggested_mentor_topics=topics,
    )


async def generate_embedding(text: str) -> list[float]:
    settings = get_settings()
    if not settings.OPENAI_API_KEY:
        return _deterministic_embedding(text)

    client = AsyncOpenAI(api_key=settings.OPENAI_API_KEY)
    resp = await client.embeddings.create(
        model=settings.OPENAI_EMBEDDING_MODEL,
        input=text[:8000],
    )
    return list(resp.data[0].embedding)


async def extract_cv_structured(plain_text: str) -> CVExtractionResult:
    settings = get_settings()
    sanitized = redact_pii(plain_text)
    if not settings.OPENAI_API_KEY:
        return _heuristic_cv_extract(sanitized)

    client = AsyncOpenAI(api_key=settings.OPENAI_API_KEY)
    prompt = (
        "Extract structured JSON from this CV without including any phone numbers, emails, or home street addresses. "
        "Return JSON with keys: extracted_skills (string[]), occupation_codes ([{code, title}]), "
        "experience_years (number), education_summary (string[]), work_history_summary (string[]), "
        "suggested_mentor_topics (3-5 strings).\n\nCV TEXT:\n" + sanitized[:12000]
    )
    resp = await client.chat.completions.create(
        model=settings.OPENAI_CHAT_MODEL,
        response_format={"type": "json_object"},
        messages=[{"role": "user", "content": prompt}],
        temperature=0.1,
    )
    content = resp.choices[0].message.content or "{}"
    data: dict[str, Any] = json.loads(content)
    return CVExtractionResult.model_validate(data)


async def extract_job_structured(title: str, description_clean: str) -> JobEnrichmentResult:
    settings = get_settings()
    if not settings.OPENAI_API_KEY:
        combined = f"{title}\n{description_clean}"
        return JobEnrichmentResult(
            required_skills=_heuristic_extract_skills(combined),
            occupation_codes=_heuristic_occupation_codes(combined),
        )

    client = AsyncOpenAI(api_key=settings.OPENAI_API_KEY)
    prompt = (
        "Extract normalized required_skills (string[]) and ISCO occupation_codes ([{code, title}]) "
        f"from this job listing.\nTitle: {title}\nDescription: {description_clean[:8000]}"
    )
    resp = await client.chat.completions.create(
        model=settings.OPENAI_CHAT_MODEL,
        response_format={"type": "json_object"},
        messages=[{"role": "user", "content": prompt}],
        temperature=0.1,
    )
    data = json.loads(resp.choices[0].message.content or "{}")
    return JobEnrichmentResult.model_validate(data)

