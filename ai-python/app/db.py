from psycopg_pool import AsyncConnectionPool
from pgvector.psycopg import register_vector_async

from app.config import get_settings


async def _configure_connection(conn) -> None:
    await register_vector_async(conn)


def create_pool() -> AsyncConnectionPool:
    settings = get_settings()
    return AsyncConnectionPool(
        conninfo=settings.DATABASE_URL,
        min_size=1,
        max_size=10,
        open=False,
        configure=_configure_connection,
    )

