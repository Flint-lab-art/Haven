from apscheduler.schedulers.asyncio import AsyncIOScheduler

from haven.config import settings

# Jobs for backups, container probes and self-healing are registered here later.
scheduler = AsyncIOScheduler(timezone=settings.timezone)


def start_scheduler() -> None:
    if not scheduler.running:
        scheduler.start()


def shutdown_scheduler() -> None:
    if scheduler.running:
        scheduler.shutdown(wait=False)
