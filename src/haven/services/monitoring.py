import asyncio
import ipaddress
import socket
import time
from urllib.parse import urlparse

import httpx
import docker
from sqlalchemy import select

from haven.config import settings
from haven.db import SessionLocal
from haven.logger import logger
from haven.models import CheckEvent, MonitoredService, NotificationEvent, ServiceState, now_epoch


async def check_service(service_id: str) -> None:
    async with SessionLocal() as db:
        service = await db.get(MonitoredService, service_id)
        if service is None or not service.enabled:
            return
        state = await db.get(ServiceState, service.id)
        if state is None:
            state = ServiceState(service_id=service.id)
            db.add(state)
        started = time.perf_counter()
        http_status: int | None = None
        error: str | None = None
        container_status: str | None = None
        try:
            if service.container_name:
                container_status = await asyncio.to_thread(_read_container_status, service.container_name)
                if container_status != "running":
                    error = f"container_{container_status}"
            if error is None:
                await asyncio.to_thread(_validate_target, service.url)
                async with httpx.AsyncClient(timeout=5, follow_redirects=False) as client:
                    response = await client.get(service.url)
                    http_status = response.status_code
                    if response.status_code != service.expected_status:
                        error = f"unexpected HTTP status {response.status_code}"
        except (httpx.HTTPError, OSError, ValueError, docker.errors.DockerException) as exc:
            error = type(exc).__name__
        latency = int((time.perf_counter() - started) * 1000)
        previous_status = state.status
        state.last_checked_at = now_epoch()
        state.container_status = container_status
        state.last_http_status = http_status
        state.last_latency_ms = latency
        if error is None:
            state.consecutive_failures = 0
            state.last_success_at = state.last_checked_at
            state.status = "up"
            state.error = None
        else:
            state.consecutive_failures += 1
            state.error = error
            if state.consecutive_failures >= service.failure_threshold:
                state.status = "down"
        db.add(CheckEvent(service_id=service.id, status=state.status, http_status=http_status, latency_ms=latency, error=error))
        transitioned = state.status != previous_status
        if transitioned and state.status in {"down", "up"} and settings.bark_url and settings.bark_key:
            title = f"Haven: {service.name} {'恢复' if state.status == 'up' else '异常'}"
            body = f"{service.name}: {error or '服务已恢复'}"
            db.add(NotificationEvent(service_id=service.id, status=state.status, message=body, created_at=now_epoch()))
            await db.commit()
            await send_bark(title, body)
        else:
            await db.commit()


async def check_due_services() -> None:
    async with SessionLocal() as db:
        services = list((await db.scalars(select(MonitoredService).where(MonitoredService.enabled.is_(True)))).all())
        states = {state.service_id: state for state in (await db.scalars(select(ServiceState))).all()}
        now = now_epoch()
        due = [service.id for service in services if states.get(service.id) is None or states[service.id].last_checked_at is None or now - states[service.id].last_checked_at >= service.interval_seconds]
    semaphore = asyncio.Semaphore(5)

    async def bounded_check(service_id: str) -> None:
        async with semaphore:
            await check_service(service_id)

    results = await asyncio.gather(
        *(bounded_check(service_id) for service_id in due), return_exceptions=True
    )
    for service_id, result in zip(due, results, strict=True):
        if isinstance(result, Exception):
            logger.exception("Scheduled check failed for service {}", service_id)


async def send_bark(title: str, body: str) -> None:
    url = settings.bark_url.rstrip("/") + "/" + settings.bark_key
    try:
        async with httpx.AsyncClient(timeout=4) as client:
            await client.post(url, json={"title": title, "body": body, "group": "Haven"})
    except httpx.HTTPError as exc:
        logger.warning("Bark notification failed: {}", type(exc).__name__)


def _validate_target(url: str) -> None:
    hostname = urlparse(url).hostname
    if not hostname:
        raise ValueError("invalid target hostname")
    addresses = {item[4][0] for item in socket.getaddrinfo(hostname, None, type=socket.SOCK_STREAM)}
    if not settings.allow_private_targets and any(not ipaddress.ip_address(address).is_global for address in addresses):
        raise ValueError("target resolves to a non-public address")


def _read_container_status(container_name: str) -> str:
    client = docker.from_env(timeout=3)
    try:
        container = client.containers.get(container_name)
        container.reload()
        status = container.status
        health = container.attrs.get("State", {}).get("Health", {}).get("Status")
        return "unhealthy" if health == "unhealthy" else status
    except docker.errors.NotFound:
        return "missing"
    finally:
        client.close()
