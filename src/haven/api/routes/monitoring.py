import asyncio
import hashlib
import hmac
import ipaddress
import secrets
import time
from urllib.parse import urlparse

import httpx
import pyotp
from cryptography.fernet import Fernet, InvalidToken
from fastapi import APIRouter, Depends, HTTPException, Request, Response, status
from pydantic import BaseModel, Field, HttpUrl
from sqlalchemy import select
from sqlalchemy.orm import selectinload
from sqlalchemy.ext.asyncio import AsyncSession

from haven.config import settings
from haven.db import get_db
from haven.models import AuthSession, AuthState, CheckEvent, MonitoredService, OperationAudit, ServiceState, now_epoch
from haven.services.monitoring import check_service
from haven.services.host import get_host_history, read_host_metrics

router = APIRouter(prefix="/api/v1", tags=["monitoring"])
COOKIE_NAME = "haven_session"


class CodeInput(BaseModel):
    code: str = Field(pattern=r"^\d{6}$")
    init_token: str | None = None


class InitInput(BaseModel):
    init_token: str


class ServiceInput(BaseModel):
    name: str = Field(min_length=1, max_length=120)
    url: HttpUrl
    interval_seconds: int = Field(default=60, ge=30, le=86400)
    failure_threshold: int = Field(default=2, ge=1, le=10)
    expected_status: int = Field(default=200, ge=100, le=599)
    container_name: str | None = Field(default=None, min_length=1, max_length=128)


class ServiceUpdate(ServiceInput):
    enabled: bool = True


def _hash(value: str) -> str:
    return hashlib.sha256(value.encode()).hexdigest()


def _encrypt_secret(value: str) -> str:
    if not settings.totp_encryption_key:
        raise HTTPException(status_code=503, detail="TOTP encryption key is not configured")
    return Fernet(settings.totp_encryption_key.encode()).encrypt(value.encode()).decode()


def _decrypt_secret(value: str) -> str:
    if not settings.totp_encryption_key:
        raise HTTPException(status_code=503, detail="TOTP encryption key is not configured")
    try:
        return Fernet(settings.totp_encryption_key.encode()).decrypt(value.encode()).decode()
    except InvalidToken as exc:
        raise HTTPException(
            status_code=503,
            detail="TOTP data cannot be decrypted; verify HAVEN_TOTP_ENCRYPTION_KEY or reset local authentication",
        ) from exc


async def require_session(request: Request, db: AsyncSession = Depends(get_db)) -> AuthSession:
    token = request.cookies.get(COOKIE_NAME)
    if not token:
        raise HTTPException(status_code=401, detail="authentication required")
    session = await db.scalar(select(AuthSession).where(AuthSession.token_hash == _hash(token)))
    if session is None or session.expires_at <= now_epoch():
        raise HTTPException(status_code=401, detail="session expired")
    return session


@router.get("/auth/setup")
async def setup_info(db: AsyncSession = Depends(get_db)) -> dict[str, bool]:
    state = await db.get(AuthState, 1)
    return {"setup_required": state is None or not state.enabled}


@router.post("/auth/setup")
async def setup_totp(payload: CodeInput, db: AsyncSession = Depends(get_db)) -> dict[str, str]:
    if not settings.auth_init_token or not payload.init_token or not hmac.compare_digest(settings.auth_init_token, payload.init_token):
        raise HTTPException(status_code=403, detail="valid initialization token required")
    state = await db.get(AuthState, 1)
    if state is not None and state.enabled:
        raise HTTPException(status_code=409, detail="authentication already configured")
    if state is None or not state.pending_secret:
        raise HTTPException(status_code=409, detail="generate an enrollment secret first")
    secret = _decrypt_secret(state.pending_secret)
    totp = pyotp.TOTP(secret)
    if not totp.verify(payload.code, valid_window=1):
        raise HTTPException(status_code=400, detail="invalid TOTP code")
    if state is None:
        state = AuthState(id=1)
        db.add(state)
    state.totp_secret = _encrypt_secret(secret)
    state.pending_secret = None
    state.enabled = True
    state.last_accepted_step = int(time.time() // totp.interval)
    db.add(OperationAudit(action="auth.setup", outcome="succeeded"))
    await db.commit()
    return {"status": "configured"}


@router.post("/auth/enrollment")
async def enrollment(payload: InitInput, db: AsyncSession = Depends(get_db)) -> dict[str, str]:
    if not settings.auth_init_token or not hmac.compare_digest(settings.auth_init_token, payload.init_token):
        raise HTTPException(status_code=403, detail="invalid initialization token")
    state = await db.get(AuthState, 1)
    if state is not None and state.enabled:
        raise HTTPException(status_code=409, detail="authentication already configured")
    secret = _decrypt_secret(state.pending_secret) if state is not None and state.pending_secret else pyotp.random_base32()
    if state is None:
        state = AuthState(id=1)
        db.add(state)
    state.pending_secret = _encrypt_secret(secret)
    await db.commit()
    return {"secret": secret, "otpauth_uri": pyotp.TOTP(secret).provisioning_uri(name="owner", issuer_name="Haven")}


@router.post("/auth/login")
async def login(payload: CodeInput, response: Response, db: AsyncSession = Depends(get_db)) -> dict[str, str]:
    state = await db.get(AuthState, 1)
    if state is None or not state.enabled or not state.totp_secret:
        raise HTTPException(status_code=409, detail="TOTP setup required")
    if state.locked_until > now_epoch():
        raise HTTPException(status_code=429, detail="too many attempts; try again later")
    totp = pyotp.TOTP(_decrypt_secret(state.totp_secret))
    current_step = int(time.time() // totp.interval)
    matched = next((step for step in (current_step - 1, current_step, current_step + 1) if step > state.last_accepted_step and totp.verify(payload.code, for_time=step * totp.interval)), None)
    if matched is None:
        state.failed_attempts += 1
        if state.failed_attempts >= 5:
            state.failed_attempts = 0
            state.locked_until = now_epoch() + 300
        await db.commit()
        raise HTTPException(status_code=401, detail="invalid code")
    state.last_accepted_step = matched
    state.failed_attempts = 0
    state.locked_until = 0
    raw_token = secrets.token_urlsafe(32)
    db.add(AuthSession(token_hash=_hash(raw_token), expires_at=now_epoch() + settings.session_ttl_hours * 3600))
    await db.commit()
    response.set_cookie(COOKIE_NAME, raw_token, httponly=True, secure=settings.cookie_secure, samesite="strict", max_age=settings.session_ttl_hours * 3600, path="/")
    return {"status": "authenticated"}


@router.post("/auth/logout", status_code=204)
async def logout(response: Response, session: AuthSession = Depends(require_session), db: AsyncSession = Depends(get_db)) -> Response:
    await db.delete(session)
    await db.commit()
    response.delete_cookie(COOKIE_NAME, path="/")
    return Response(status_code=status.HTTP_204_NO_CONTENT, headers={"set-cookie": response.headers.get("set-cookie", "")})


@router.get("/status", dependencies=[Depends(require_session)])
async def overall_status(db: AsyncSession = Depends(get_db)) -> dict[str, object]:
    services = list((await db.scalars(select(MonitoredService).options(selectinload(MonitoredService.state)))).all())
    states = list((await db.scalars(select(ServiceState))).all())
    down = sum(state.status == "down" for state in states)
    return {"status": "degraded" if down else "ok", "services_total": len(services), "services_down": down, "services": [{"id": service.id, "name": service.name, "url": _safe_url(service.url), "enabled": service.enabled, "state": _state_dict(service.state)} for service in services]}


@router.get("/host", dependencies=[Depends(require_session)])
async def host_metrics() -> dict[str, object]:
    return await asyncio.to_thread(read_host_metrics)


@router.get("/host/history", dependencies=[Depends(require_session)])
async def host_history(hours: int = 24) -> dict[str, object]:
    if not 1 <= hours <= 24:
        raise HTTPException(status_code=422, detail="hours must be between 1 and 24")
    return {"hours": hours, "interval_seconds": 60, "samples": await get_host_history(hours)}


@router.get("/services", dependencies=[Depends(require_session)])
async def list_services(db: AsyncSession = Depends(get_db)) -> list[dict[str, object]]:
    services = list((await db.scalars(select(MonitoredService).options(selectinload(MonitoredService.state)).order_by(MonitoredService.name))).all())
    return [{"id": service.id, "name": service.name, "url": _safe_url(service.url), "interval_seconds": service.interval_seconds, "failure_threshold": service.failure_threshold, "expected_status": service.expected_status, "container_name": service.container_name, "enabled": service.enabled, "state": _state_dict(service.state)} for service in services]


@router.post("/services", status_code=201, dependencies=[Depends(require_session)])
async def create_service(payload: ServiceInput, db: AsyncSession = Depends(get_db)) -> dict[str, str]:
    _validate_url(str(payload.url))
    service = MonitoredService(name=payload.name, url=str(payload.url), interval_seconds=payload.interval_seconds, failure_threshold=payload.failure_threshold, expected_status=payload.expected_status, container_name=payload.container_name)
    db.add(service)
    await db.flush()
    db.add(ServiceState(service_id=service.id))
    db.add(OperationAudit(action="service.create", target_id=service.id, outcome="succeeded"))
    await db.commit()
    return {"id": service.id, "name": service.name}


@router.put("/services/{service_id}", dependencies=[Depends(require_session)])
async def update_service(
    service_id: str, payload: ServiceUpdate, db: AsyncSession = Depends(get_db)
) -> dict[str, str]:
    service = await db.get(MonitoredService, service_id)
    if service is None:
        raise HTTPException(status_code=404, detail="service not found")
    _validate_url(str(payload.url))
    service.name = payload.name
    service.url = str(payload.url)
    service.interval_seconds = payload.interval_seconds
    service.failure_threshold = payload.failure_threshold
    service.expected_status = payload.expected_status
    service.container_name = payload.container_name
    service.enabled = payload.enabled
    db.add(OperationAudit(action="service.update", target_id=service.id, outcome="succeeded"))
    await db.commit()
    return {"id": service.id, "name": service.name}


@router.delete("/services/{service_id}", status_code=204, dependencies=[Depends(require_session)])
async def delete_service(service_id: str, db: AsyncSession = Depends(get_db)) -> Response:
    service = await db.get(MonitoredService, service_id)
    if service is None:
        raise HTTPException(status_code=404, detail="service not found")
    db.add(OperationAudit(action="service.delete", target_id=service.id, outcome="succeeded"))
    await db.delete(service)
    await db.commit()
    return Response(status_code=204)


@router.post("/services/{service_id}/check", dependencies=[Depends(require_session)])
async def check_now(service_id: str, db: AsyncSession = Depends(get_db)) -> dict[str, object]:
    service = await db.get(MonitoredService, service_id)
    if service is None:
        raise HTTPException(status_code=404, detail="service not found")
    await check_service(service.id)
    await db.refresh(service)
    return {"id": service.id, "state": _state_dict(service.state)}


def _validate_url(value: str) -> None:
    parsed = urlparse(value)
    if parsed.scheme not in {"http", "https"} or not parsed.hostname:
        raise HTTPException(status_code=422, detail="only http and https URLs are supported")
    hostname = parsed.hostname.lower()
    try:
        address = ipaddress.ip_address(hostname)
    except ValueError:
        address = None
    if hostname.endswith(".local") and not settings.allow_private_targets:
        raise HTTPException(status_code=422, detail="private targets require HAVEN_ALLOW_PRIVATE_TARGETS=true")
    if address is not None and not address.is_global and not settings.allow_private_targets:
        raise HTTPException(status_code=422, detail="private targets require HAVEN_ALLOW_PRIVATE_TARGETS=true")


def _safe_url(value: str) -> str:
    parsed = urlparse(value)
    return f"{parsed.scheme}://{parsed.hostname}{':' + str(parsed.port) if parsed.port else ''}{parsed.path}"


def _state_dict(state: ServiceState | None) -> dict[str, object]:
    if state is None:
        return {"status": "unknown"}
    return {"status": state.status, "container_status": state.container_status, "last_checked_at": state.last_checked_at, "last_success_at": state.last_success_at, "consecutive_failures": state.consecutive_failures, "http_status": state.last_http_status, "latency_ms": state.last_latency_ms, "error": state.error}
