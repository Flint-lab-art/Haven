from apscheduler.schedulers.asyncio import AsyncIOScheduler

from haven.config import settings
from haven.services.host import collect_host_metrics
from haven.services.monitoring import check_due_services

# Jobs for backups, container probes and self-healing are registered here later.
scheduler = AsyncIOScheduler(timezone=settings.timezone)


def start_scheduler() -> None:
    if not scheduler.running:
        scheduler.add_job(check_due_services, "interval", seconds=15, id="service-health-checks", max_instances=1, coalesce=True)
        scheduler.add_job(collect_host_metrics, "interval", seconds=60, id="host-metrics", max_instances=1, coalesce=True)
        scheduler.start()


def shutdown_scheduler() -> None:
    if scheduler.running:
        scheduler.shutdown(wait=False)
