import asyncio
import re
from pathlib import Path
from tempfile import TemporaryDirectory
import time
from types import SimpleNamespace

import httpx
import pytest
import pyotp
from fastapi.testclient import TestClient
from sqlalchemy import select
from sqlalchemy.ext.asyncio import async_sessionmaker, create_async_engine

from haven.models_base import Base
from haven.db import get_db
from haven.models import MonitoredService, ServiceState
from haven.main import STATIC_DIR
from haven.services import monitoring
from haven.services import host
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


def test_successful_probe_updates_state(monkeypatch: pytest.MonkeyPatch, fresh_database) -> None:
    async def successful_get(*args: object, **kwargs: object) -> httpx.Response:
        request = httpx.Request("GET", "https://example.org/health")
        return httpx.Response(200, request=request)

    monkeypatch.setattr(monitoring, "_validate_target", lambda _url: None)
    monkeypatch.setattr(httpx.AsyncClient, "get", successful_get)
    monkeypatch.setattr(monitoring, "SessionLocal", fresh_database)

    async def scenario() -> str:
        async with fresh_database() as db:
            service = MonitoredService(name="healthy", url="https://example.org/health")
            db.add(service)
            await db.flush()
            db.add(ServiceState(service_id=service.id))
            await db.commit()
            service_id = service.id
        await monitoring.check_service(service_id)
        async with fresh_database() as db:
            state = await db.get(ServiceState, service_id)
            assert state is not None
            assert state.last_success_at is not None
            return state.status

    assert asyncio.run(scenario()) == "up"


def test_dns_failure_is_recorded_without_aborting_check(monkeypatch: pytest.MonkeyPatch, fresh_database) -> None:
    def fail_dns(_url: str) -> None:
        raise OSError("DNS lookup failed")

    monkeypatch.setattr(monitoring, "_validate_target", fail_dns)
    monkeypatch.setattr(monitoring, "SessionLocal", fresh_database)

    async def scenario() -> tuple[str, str | None]:
        async with fresh_database() as db:
            service = MonitoredService(name="dns-failure", url="https://unresolvable.invalid/health", failure_threshold=1)
            db.add(service)
            await db.flush()
            db.add(ServiceState(service_id=service.id))
            await db.commit()
            service_id = service.id
        await monitoring.check_service(service_id)
        async with fresh_database() as db:
            state = await db.get(ServiceState, service_id)
            assert state is not None
            return state.status, state.error

    assert asyncio.run(scenario()) == ("down", "OSError")


def test_host_metrics_include_cpu_memory_disk_and_load() -> None:
    metrics = host.read_host_metrics()
    assert 0 <= metrics["cpu_percent"] <= 100
    assert metrics["memory"]["total_bytes"] > 0
    assert metrics["disk_root"]["total_bytes"] > 0
    assert metrics["uptime_seconds"] > 0


def test_host_metric_history_is_persisted_and_bounded(fresh_database, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(host, "SessionLocal", fresh_database)

    async def scenario() -> list[dict[str, int | float]]:
        await host.collect_host_metrics()
        return await host.get_host_history(hours=24)

    samples = asyncio.run(scenario())
    assert len(samples) == 1
    assert 0 <= samples[0]["cpu_percent"] <= 100
    assert 0 <= samples[0]["memory_percent"] <= 100
    assert 0 <= samples[0]["disk_percent"] <= 100


def test_docker_container_health_status(monkeypatch: pytest.MonkeyPatch) -> None:
    container = SimpleNamespace(
        status="running",
        attrs={"State": {"Health": {"Status": "unhealthy"}}},
        reload=lambda: None,
    )
    client = SimpleNamespace(
        containers=SimpleNamespace(get=lambda _name: container),
        close=lambda: None,
    )
    monkeypatch.setattr(monitoring.docker, "from_env", lambda **_kwargs: client)
    assert monitoring._read_container_status("unhealthy-service") == "unhealthy"


def test_frontend_bundle_is_served_when_built() -> None:
    if not (STATIC_DIR / "index.html").exists():
        pytest.skip("build frontend before testing static asset serving")
    client = TestClient(app)
    page = client.get("/")
    assert page.status_code == 200
    script_path = re.search(r'src="(/assets/[^\"]+\.js)"', page.text)
    stylesheet_path = re.search(r'href="(/assets/[^\"]+\.css)"', page.text)
    assert script_path is not None
    assert stylesheet_path is not None
    assert client.get(script_path.group(1)).status_code == 200
    assert client.get(stylesheet_path.group(1)).status_code == 200
    assert client.get("/api/not-a-route").status_code == 404


def test_totp_setup_and_session_authentication() -> None:
    config.settings.auth_init_token = "test-init-token"
    config.settings.totp_encryption_key = "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA="
    config.settings.cookie_secure = False
    async def isolated_db():
        with TemporaryDirectory() as temp_dir:
            test_engine = create_async_engine(f"sqlite+aiosqlite:///{Path(temp_dir) / 'auth-test.db'}")
            async with test_engine.begin() as connection:
                await connection.run_sync(Base.metadata.create_all)
            test_sessions = async_sessionmaker(test_engine, expire_on_commit=False)

            async def override_get_db():
                async with test_sessions() as session:
                    yield session

            app.dependency_overrides[get_db] = override_get_db
            client = TestClient(app)
            try:
                yield client
            finally:
                app.dependency_overrides.pop(get_db, None)
                await test_engine.dispose()

    async def run_auth_flow() -> None:
        async for client in isolated_db():
            enrollment = client.post("/api/v1/auth/enrollment", json={"init_token": "test-init-token"})
            assert enrollment.status_code == 200
            secret = enrollment.json()["secret"]
            setup = client.post("/api/v1/auth/setup", json={"init_token": "test-init-token", "code": pyotp.TOTP(secret).now()})
            assert setup.status_code == 200
            login = client.post("/api/v1/auth/login", json={"code": pyotp.TOTP(secret).at(int(time.time()) + 30)})
            assert login.status_code == 200
            assert client.get("/api/v1/status").status_code == 200
            host = client.get("/api/v1/host")
            assert host.status_code == 200
            assert host.json()["memory"]["total_bytes"] > 0
            assert client.post("/api/v1/auth/logout").status_code == 204
            assert client.get("/api/v1/status").status_code == 401

    asyncio.run(run_auth_flow())
