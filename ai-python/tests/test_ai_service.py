import io
from uuid import UUID

from fastapi import HTTPException
from pypdf import PdfReader

from app.pdf_generator import (
    CVExtractionResult,
    OccupationCode,
    generate_standardized_cv_pdf,
    redact_pii,
)
from app.scraper import check_html_for_expired_markers, compute_dedup_hash
from app.security import require_internal_api_key


def test_require_internal_api_key_rejects_invalid():
    try:
        require_internal_api_key("wrong-key")
        assert False, "expected HTTPException"
    except HTTPException as exc:
        assert exc.status_code == 401


def test_pii_redaction_and_standardized_pdf():
    raw_bullet = (
        "Address: No. 42, Galle Road, Colombo 03\n"
        "Led Go backend services. Contact amaya@example.com or +94771234567."
    )
    redacted = redact_pii(raw_bullet)
    assert "amaya@example.com" not in redacted
    assert "+94771234567" not in redacted
    assert "Galle Road" not in redacted

    cand_id = UUID("12345678-1234-5678-9abc-1234567890ab")
    extracted = CVExtractionResult(
        extracted_skills=["Go", "PostgreSQL"],
        occupation_codes=[OccupationCode(code="2512", title="Software Developers")],
        experience_years=4.5,
        education_summary=["BSc Computer Science"],
        work_history_summary=[raw_bullet],
        suggested_mentor_topics=["Go Microservices"],
    )
    pdf_bytes = generate_standardized_cv_pdf(cand_id, extracted)
    assert pdf_bytes.startswith(b"%PDF")

    reader = PdfReader(io.BytesIO(pdf_bytes))
    pdf_text = "\n".join(page.extract_text() or "" for page in reader.pages)
    assert "CND-12345678" in pdf_text
    assert "amaya@example.com" not in pdf_text
    assert "+94771234567" not in pdf_text
    assert "Galle Road" not in pdf_text


def test_dedup_hash_normalization():
    h1 = compute_dedup_hash("  Senior Go Engineer ", "Horizon FinTech", " Colombo ")
    h2 = compute_dedup_hash("senior go engineer", "horizon fintech", "colombo")
    assert h1 == h2
    assert len(h1) == 64


def test_verify_listing_expired_markers():
    res_active = check_html_for_expired_markers(200, "<html><body>Apply now!</body></html>")
    assert res_active.is_active is True

    res_closed = check_html_for_expired_markers(
        200, "<html><body>Sorry, this position filled yesterday.</body></html>"
    )
    assert res_closed.is_active is False

    res_404 = check_html_for_expired_markers(404, "Not Found")
    assert res_404.is_active is False

