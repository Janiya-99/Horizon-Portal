import hmac
from fastapi import Header, HTTPException, status

from app.config import get_settings


def require_internal_api_key(
    x_internal_api_key: str | None = Header(default=None, alias="X-Internal-API-Key"),
) -> str:
    settings = get_settings()
    if not x_internal_api_key or not hmac.compare_digest(
        x_internal_api_key.strip(), settings.INTERNAL_API_KEY
    ):
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail={"error": {"code": "UNAUTHORIZED", "message": "invalid or missing X-Internal-API-Key"}},
        )
    return x_internal_api_key

