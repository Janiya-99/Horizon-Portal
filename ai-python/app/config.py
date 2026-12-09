from functools import lru_cache
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(env_file=".env", extra="ignore")

    APP_ENV: str = "development"
    AI_PORT: int = 8000
    DATABASE_URL: str = "postgres://horizon:horizon_dev_password@localhost:5432/horizon_db?sslmode=disable"

    MINIO_ENDPOINT: str = "localhost:9000"
    MINIO_ACCESS_KEY: str = "horizon_minio"
    MINIO_SECRET_KEY: str = "horizon_minio_secret"
    MINIO_USE_SSL: bool = False
    MINIO_BUCKET_CVS: str = "horizon-cvs"
    MINIO_BUCKET_DOCS: str = "horizon-docs"

    CRAWL4AI_BASE_URL: str = "http://crawl4ai:11235"
    CRAWL4AI_API_TOKEN: str = "change_me_crawl4ai_token"

    INTERNAL_API_KEY: str = "replace_with_strong_internal_shared_api_key"

    OPENAI_API_KEY: str = ""
    OPENAI_CHAT_MODEL: str = "gpt-4o-mini"
    OPENAI_EMBEDDING_MODEL: str = "text-embedding-3-small"


@lru_cache(maxsize=1)
def get_settings() -> Settings:
    return Settings()

