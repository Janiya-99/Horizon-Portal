import io
import re
from uuid import UUID

from docx import Document
from pydantic import BaseModel, Field
from pypdf import PdfReader
from reportlab.lib import colors
from reportlab.lib.pagesizes import A4
from reportlab.lib.styles import ParagraphStyle, getSampleStyleSheet
from reportlab.platypus import Paragraph, SimpleDocTemplate, Spacer

EMAIL_REGEX = re.compile(r"[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}")
PHONE_REGEX = re.compile(r"(?:\+?\d[\d\s\-().]{7,}\d)")
ADDRESS_LINE_REGEX = re.compile(
    r"(?im)^(?:address|home\s*address|residence|street)\s*[:\-].*$"
)
STREET_PHRASE_REGEX = re.compile(
    r"\b(?:No\.?\s*\d+[A-Za-z0-9/\-]*,\s*[^,\n]{2,40}\b(?:Road|Rd|Street|St|Lane|Ln|Avenue|Ave|Mawatha|Drive|Dr)\b[^\n]*)",
    re.IGNORECASE,
)


class OccupationCode(BaseModel):
    code: str
    title: str


class CVExtractionResult(BaseModel):
    extracted_skills: list[str] = Field(default_factory=list)
    occupation_codes: list[OccupationCode] = Field(default_factory=list)
    experience_years: float = 0.0
    education_summary: list[str] = Field(default_factory=list)
    work_history_summary: list[str] = Field(default_factory=list)
    suggested_mentor_topics: list[str] = Field(default_factory=list)


def extract_plain_text(raw_bytes: bytes, s3_key: str) -> str:
    lower = s3_key.lower()
    if lower.endswith(".docx"):
        doc = Document(io.BytesIO(raw_bytes))
        return "\n".join(p.text for p in doc.paragraphs if p.text.strip())
    reader = PdfReader(io.BytesIO(raw_bytes))
    pages = []
    for page in reader.pages:
        txt = page.extract_text() or ""
        if txt.strip():
            pages.append(txt)
    return "\n".join(pages)


def redact_pii(text: str) -> str:
    cleaned = EMAIL_REGEX.sub("[REDACTED_EMAIL]", text)
    cleaned = PHONE_REGEX.sub("[REDACTED_PHONE]", cleaned)
    cleaned = ADDRESS_LINE_REGEX.sub("[REDACTED_ADDRESS]", cleaned)
    cleaned = STREET_PHRASE_REGEX.sub("[REDACTED_ADDRESS]", cleaned)
    return cleaned


def generate_standardized_cv_pdf(candidate_profile_id: UUID, extracted: CVExtractionResult) -> bytes:
    buf = io.BytesIO()
    doc = SimpleDocTemplate(
        buf,
        pagesize=A4,
        leftMargin=44,
        rightMargin=44,
        topMargin=44,
        bottomMargin=44,
        title="Horizon Standardized Candidate Profile",
    )

    styles = getSampleStyleSheet()
    title_style = ParagraphStyle(
        "HorizonTitle",
        parent=styles["Heading1"],
        fontSize=16,
        textColor=colors.HexColor("#0F172A"),
        spaceAfter=4,
    )
    subtitle_style = ParagraphStyle(
        "HorizonSubtitle",
        parent=styles["Normal"],
        fontSize=9,
        textColor=colors.HexColor("#64748B"),
        spaceAfter=14,
    )
    section_style = ParagraphStyle(
        "HorizonSection",
        parent=styles["Heading2"],
        fontSize=11,
        textColor=colors.HexColor("#0F172A"),
        spaceBefore=10,
        spaceAfter=4,
    )
    body_style = ParagraphStyle(
        "HorizonBody",
        parent=styles["Normal"],
        fontSize=9.5,
        leading=13,
        textColor=colors.HexColor("#1E293B"),
    )

    ref_id = f"CND-{str(candidate_profile_id).replace('-', '')[:8].upper()}"

    story = [
        Paragraph("HORIZON BUSINESS SCHOOL — STANDARDIZED CANDIDATE CV", title_style),
        Paragraph(
            f"Candidate Reference ID: <b>{ref_id}</b> &nbsp;|&nbsp; "
            f"Experience: <b>{extracted.experience_years:.1f} years</b> &nbsp;|&nbsp; "
            "Employer contact mediated exclusively via Horizon Portal",
            subtitle_style,
        ),
    ]

    story.append(Paragraph("Normalized Skills", section_style))
    skills_text = ", ".join(redact_pii(s) for s in extracted.extracted_skills) or "Pending review"
    story.append(Paragraph(skills_text, body_style))

    story.append(Paragraph("Occupational Classifications", section_style))
    if extracted.occupation_codes:
        for occ in extracted.occupation_codes:
            story.append(Paragraph(f"• {redact_pii(occ.code)} — {redact_pii(occ.title)}", body_style))
    else:
        story.append(Paragraph("• General Professional", body_style))

    story.append(Paragraph("Work History Summary", section_style))
    if extracted.work_history_summary:
        for item in extracted.work_history_summary:
            story.append(Paragraph(f"• {redact_pii(item)}", body_style))
    else:
        story.append(Paragraph("• Experience summary pending candidate confirmation.", body_style))

    story.append(Paragraph("Education & Qualifications", section_style))
    if extracted.education_summary:
        for edu in extracted.education_summary:
            story.append(Paragraph(f"• {redact_pii(edu)}", body_style))
    else:
        story.append(Paragraph("• Academic qualifications pending candidate confirmation.", body_style))

    story.append(Spacer(1, 16))
    story.append(
        Paragraph(
            "Privacy Notice: Personal phone numbers, email addresses, and street addresses have been "
            "redacted by Horizon Business School under candidate-consented referral governance.",
            subtitle_style,
        )
    )

    doc.build(story)
    return buf.getvalue()

