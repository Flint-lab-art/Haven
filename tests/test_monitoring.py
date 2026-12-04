import asyncio
from pathlib import Path
from tempfile import TemporaryDirectory
import time

import httpx
import pytest
import pyotp
from fastapi.testclient import TestClient
from sqlalchemy import select
from sqlalchemy.ext.asyncio import async_sessionmaker, create_async_engine

from haven.models_base import Base
from haven.db import engine
from haven.models import MonitoredService, ServiceState
from haven.services import monitoring
from haven.main import app
from haven import config


@pytest.fixture(autouse=True)
def fresh_database():
    async def scenario_context():
        temp = TemporaryDirectory()
        test_engine = create_async_engine(f"sqlite+aiosqlite:///{Path(temp.name) / 'test.db'}")
        async with test_engine.begin() as connection:
            await connection.run_sync(Base.metadata.create_all)
        yield async_sessionmaker(test_engine, expire_on_commit=False)
        await test_engine.dispose()
        temp.cleanup()

    generator = scenario_context()
    sessions = asyncio.run(generator.__anext__())
    yield sessions
    with pytest.raises(StopAsyncIteration):
        asyncio.run(generator.__anext__())


def test_failed_checks_only_mark_down_at_threshold(monkeypatch: pytest.MonkeyPatch, fresh_database) -> None:
    async def failing_get(*args: object, **kwargs: object) -> httpx.Response:
        request = httpx.Request("GET", "https://example.org/health")
        raise httpx.ConnectError("offline", request=request)

    monkeypatch.setattr(monitoring, "_validate_target", lambda _url: None)
    monkeypatch.setattr(httpx.AsyncClient, "get", failing_get)

    async def scenario() -> tuple[str, int]:
        async with fresh_database() as db:
            service = MonitoredService(name="example", url="https://example.org/health", failure_threshold=2)
            db.add(service)
            await db.flush()
            db.add(ServiceState(service_id=service.id))
            await db.commit()
            service_id = service.id
        monkeypatch.setattr(monitoring, "SessionLocal", fresh_database)
        await monitoring.check_service(service_id)
        async with fresh_database() as db:
            state = await db.get(ServiceState, service_id)
            assert state is not None
            assert state.status == "unknown"
            await monitoring.check_service(service_id)
        async with fresh_database() as db:
            state = await db.get(ServiceState, service_id)
            events = list((await db.scalars(select(monitoring.CheckEvent).where(monitoring.CheckEvent.service_id == service_id))).all())
            assert state is not None
            return state.status, len(events)

    status, event_count = asyncio.run(scenario())
    assert status == "down"
    assert event_count == 2


def test_totp_setup_and_session_authentication() -> None:
    config.settings.auth_init_token = "test-init-token"
    config.settings.totp_encryption_key = "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA="
    config.settings.cookie_secure = False
    async def clear_auth() -> None:
        async with engine.begin() as connection:
            await connection.run_sync(Base.metadata.drop_all)
            await connection.run_sync(Base.metadata.create_all)
    asyncio.run(clear_auth())
    with TestClient(app) as client:
        enrollment = client.post("/api/v1/auth/enrollment", json={"init_token": "test-init-token"})
        assert enrollment.status_code == 200
        secret = enrollment.json()["secret"]
        setup = client.post("/api/v1/auth/setup", json={"init_token": "test-init-token", "code": pyotp.TOTP(secret).now()})
        assert setup.status_code == 200
        login = client.post("/api/v1/auth/login", json={"code": pyotp.TOTP(secret).at(int(time.time()) + 30)})
        assert login.status_code == 200
        assert client.get("/api/v1/status").status_code == 200
        assert client.post("/api/v1/auth/logout").status_code == 204
        assert client.get("/api/v1/status").status_code == 401
