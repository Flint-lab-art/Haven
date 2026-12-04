import time
from datetime import UTC, datetime

from haven import __version__
from haven.config import settings
from haven.db import ping_db
from haven.logger import logger
from haven.schemas.health import HealthCheck, HealthResponse

_started_at = time.monotonic()


async def check_health() -> tuple[HealthResponse, bool]:
    """Collect dependency checks and build the public health payload."""
    checks: dict[str, HealthCheck] = {}

    started = time.perf_counter()
    try:
        await ping_db()
    except Exception as exc:  # noqa: BLE001 - any database failure means degraded
        logger.opt(exception=exc).error("Database health check failed")
        checks["database"] = HealthCheck(
            status="error",
            latency_ms=round((time.perf_counter() - started) * 1000, 2),
            detail="database check failed",
        )
    else:
        checks["database"] = HealthCheck(
            status="ok",
            latency_ms=round((time.perf_counter() - started) * 1000, 2),
        )

    healthy = all(check.status == "ok" for check in checks.values())
    payload = HealthResponse(
        status="ok" if healthy else "degraded",
        service=settings.app_name,
        version=__version__,
        environment=settings.environment,
        uptime_seconds=round(time.monotonic() - _started_at, 3),
        timestamp=datetime.now(UTC),
        checks=checks,
    )
    return payload, healthy
