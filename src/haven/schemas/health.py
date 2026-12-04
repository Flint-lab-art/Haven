from datetime import datetime
from typing import Literal

from pydantic import BaseModel, Field


class HealthCheck(BaseModel):
    status: Literal["ok", "error"]
    latency_ms: float = Field(ge=0)
    detail: str | None = None


class HealthResponse(BaseModel):
    status: Literal["ok", "degraded"]
    service: str
    version: str
    environment: str
    uptime_seconds: float = Field(ge=0)
    timestamp: datetime
    checks: dict[str, HealthCheck]
