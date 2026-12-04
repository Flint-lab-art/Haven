from collections.abc import AsyncIterator

from sqlalchemy import text
from sqlalchemy.ext.asyncio import AsyncSession, async_sessionmaker, create_async_engine

from haven.config import settings
from haven.models_base import Base
from haven import models as _models  # noqa: F401


engine = create_async_engine(settings.database_url, pool_pre_ping=True)
SessionLocal = async_sessionmaker(engine, class_=AsyncSession, expire_on_commit=False)


async def get_db() -> AsyncIterator[AsyncSession]:
    """FastAPI dependency that yields a database session."""
    async with SessionLocal() as session:
        yield session


async def init_db() -> None:
    """Create the SQLite directory and any tables registered on ``Base``."""
    settings.db_path.parent.mkdir(parents=True, exist_ok=True)
    async with engine.begin() as conn:
        await conn.execute(text("PRAGMA foreign_keys=ON"))
        await conn.run_sync(Base.metadata.create_all)
        service_columns = await conn.execute(text("PRAGMA table_info(monitored_services)"))
        if "container_name" not in {row[1] for row in service_columns}:
            await conn.execute(text("ALTER TABLE monitored_services ADD COLUMN container_name VARCHAR(128)"))
        state_columns = await conn.execute(text("PRAGMA table_info(service_states)"))
        if "container_status" not in {row[1] for row in state_columns}:
            await conn.execute(text("ALTER TABLE service_states ADD COLUMN container_status VARCHAR(32)"))


async def ping_db() -> None:
    """Raise if the database cannot execute a trivial query."""
    async with engine.connect() as conn:
        await conn.execute(text("SELECT 1"))


async def close_db() -> None:
    await engine.dispose()
