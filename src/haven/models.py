from datetime import UTC, datetime
from uuid import uuid4

from sqlalchemy import Boolean, ForeignKey, Integer, String, Text
from sqlalchemy.orm import Mapped, mapped_column, relationship

from haven.models_base import Base


def now_epoch() -> int:
    return int(datetime.now(UTC).timestamp())


class AuthState(Base):
    __tablename__ = "auth_state"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, default=1)
    totp_secret: Mapped[str | None] = mapped_column(String(128))
    enabled: Mapped[bool] = mapped_column(Boolean, default=False, nullable=False)
    last_accepted_step: Mapped[int] = mapped_column(Integer, default=0, nullable=False)
    pending_secret: Mapped[str | None] = mapped_column(String(128))
    failed_attempts: Mapped[int] = mapped_column(Integer, default=0, nullable=False)
    locked_until: Mapped[int] = mapped_column(Integer, default=0, nullable=False)


class AuthSession(Base):
    __tablename__ = "auth_sessions"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    token_hash: Mapped[str] = mapped_column(String(64), unique=True, index=True)
    expires_at: Mapped[int] = mapped_column(Integer, index=True)
    created_at: Mapped[int] = mapped_column(Integer, default=now_epoch, nullable=False)


class MonitoredService(Base):
    __tablename__ = "monitored_services"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    name: Mapped[str] = mapped_column(String(120), unique=True, nullable=False)
    url: Mapped[str] = mapped_column(String(2048), nullable=False)
    interval_seconds: Mapped[int] = mapped_column(Integer, default=60, nullable=False)
    failure_threshold: Mapped[int] = mapped_column(Integer, default=2, nullable=False)
    expected_status: Mapped[int] = mapped_column(Integer, default=200, nullable=False)
    container_name: Mapped[str | None] = mapped_column(String(128))
    enabled: Mapped[bool] = mapped_column(Boolean, default=True, nullable=False)
    created_at: Mapped[int] = mapped_column(Integer, default=now_epoch, nullable=False)
    state: Mapped["ServiceState | None"] = relationship(back_populates="service", cascade="all, delete-orphan", uselist=False)


class ServiceState(Base):
    __tablename__ = "service_states"

    service_id: Mapped[str] = mapped_column(ForeignKey("monitored_services.id", ondelete="CASCADE"), primary_key=True)
    status: Mapped[str] = mapped_column(String(16), default="unknown", nullable=False)
    container_status: Mapped[str | None] = mapped_column(String(32))
    last_checked_at: Mapped[int | None] = mapped_column(Integer)
    last_success_at: Mapped[int | None] = mapped_column(Integer)
    consecutive_failures: Mapped[int] = mapped_column(Integer, default=0, nullable=False)
    last_http_status: Mapped[int | None] = mapped_column(Integer)
    last_latency_ms: Mapped[int | None] = mapped_column(Integer)
    error: Mapped[str | None] = mapped_column(Text)
    service: Mapped[MonitoredService] = relationship(back_populates="state")


class CheckEvent(Base):
    __tablename__ = "check_events"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    service_id: Mapped[str] = mapped_column(ForeignKey("monitored_services.id", ondelete="CASCADE"), index=True)
    checked_at: Mapped[int] = mapped_column(Integer, default=now_epoch, index=True)
    status: Mapped[str] = mapped_column(String(16), nullable=False)
    http_status: Mapped[int | None] = mapped_column(Integer)
    latency_ms: Mapped[int | None] = mapped_column(Integer)
    error: Mapped[str | None] = mapped_column(Text)


class OperationAudit(Base):
    __tablename__ = "operation_audit"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    action: Mapped[str] = mapped_column(String(80), nullable=False)
    target_id: Mapped[str | None] = mapped_column(String(36))
    outcome: Mapped[str] = mapped_column(String(24), nullable=False)
    created_at: Mapped[int] = mapped_column(Integer, default=now_epoch, index=True)
    details: Mapped[str | None] = mapped_column(Text)


class NotificationEvent(Base):
    __tablename__ = "notification_events"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    service_id: Mapped[str] = mapped_column(String(36), nullable=False, index=True)
    status: Mapped[str] = mapped_column(String(16), nullable=False)
    message: Mapped[str] = mapped_column(Text, nullable=False)
    created_at: Mapped[int] = mapped_column(Integer, default=now_epoch, nullable=False)


class HostMetricSample(Base):
    __tablename__ = "host_metric_samples"

    sampled_at: Mapped[int] = mapped_column(Integer, primary_key=True)
    cpu_percent: Mapped[float] = mapped_column(nullable=False)
    memory_percent: Mapped[float] = mapped_column(nullable=False)
    disk_percent: Mapped[float] = mapped_column(nullable=False)
