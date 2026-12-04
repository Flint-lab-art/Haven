import asyncio
import time

import psutil
from sqlalchemy import delete, select
from sqlalchemy.dialects.sqlite import insert

from haven.config import settings
from haven.db import SessionLocal
from haven.models import HostMetricSample


def read_host_metrics() -> dict[str, object]:
    memory = psutil.virtual_memory()
    disk = psutil.disk_usage("/")
    load = psutil.getloadavg() if hasattr(psutil, "getloadavg") else None
    return {
        "sampled_at": int(time.time()),
        "cpu_percent": psutil.cpu_percent(interval=0.1),
        "cpu_count": psutil.cpu_count() or 1,
        "memory": {
            "total_bytes": memory.total,
            "used_bytes": memory.used,
            "available_bytes": memory.available,
            "percent": memory.percent,
        },
        "disk_root": {
            "total_bytes": disk.total,
            "used_bytes": disk.used,
            "free_bytes": disk.free,
            "percent": disk.percent,
        },
        "load_average": list(load) if load is not None else None,
        "uptime_seconds": int(time.time() - psutil.boot_time()),
    }


async def collect_host_metrics() -> None:
    metrics = await asyncio.to_thread(read_host_metrics)
    sampled_at = int(metrics["sampled_at"])
    async with SessionLocal() as db:
        statement = insert(HostMetricSample).values(
            sampled_at=sampled_at,
            cpu_percent=metrics["cpu_percent"],
            memory_percent=metrics["memory"]["percent"],
            disk_percent=metrics["disk_root"]["percent"],
        )
        await db.execute(
            statement.on_conflict_do_update(
                index_elements=[HostMetricSample.sampled_at],
                set_={
                    "cpu_percent": statement.excluded.cpu_percent,
                    "memory_percent": statement.excluded.memory_percent,
                    "disk_percent": statement.excluded.disk_percent,
                },
            )
        )
        cutoff = sampled_at - settings.host_metrics_retention_days * 86400
        await db.execute(delete(HostMetricSample).where(HostMetricSample.sampled_at < cutoff))
        await db.commit()


async def get_host_history(hours: int) -> list[dict[str, int | float]]:
    cutoff = int(time.time()) - hours * 3600
    async with SessionLocal() as db:
        samples = list(
            (
                await db.scalars(
                    select(HostMetricSample)
                    .where(HostMetricSample.sampled_at >= cutoff)
                    .order_by(HostMetricSample.sampled_at)
                    .limit(1440)
                )
            ).all()
        )
    return [
        {
            "sampled_at": sample.sampled_at,
            "cpu_percent": sample.cpu_percent,
            "memory_percent": sample.memory_percent,
            "disk_percent": sample.disk_percent,
        }
        for sample in samples
    ]
