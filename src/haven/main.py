from contextlib import asynccontextmanager
from pathlib import Path
from typing import AsyncIterator

from fastapi import FastAPI, Request
from fastapi.responses import HTMLResponse
from fastapi.templating import Jinja2Templates

from haven import __version__
from haven.api.router import api_router
from haven.config import settings
from haven.db import close_db, init_db
from haven.logger import logger
from haven.scheduler import shutdown_scheduler, start_scheduler

TEMPLATES_DIR = Path(__file__).parent / "templates"
templates = Jinja2Templates(directory=TEMPLATES_DIR)


@asynccontextmanager
async def lifespan(_: FastAPI) -> AsyncIterator[None]:
    logger.info(
        "Starting {} v{} ({})",
        settings.app_name,
        __version__,
        settings.environment,
    )
    await init_db()
    start_scheduler()

    try:
        yield
    finally:
        shutdown_scheduler()
        await close_db()
        logger.info("{} stopped", settings.app_name)


def create_app() -> FastAPI:
    application = FastAPI(
        title=settings.app_name,
        version=__version__,
        description="个人自托管服务监控与运维中控。",
        lifespan=lifespan,
    )
    application.include_router(api_router)

    @application.get("/", response_class=HTMLResponse, include_in_schema=False)
    async def index(request: Request) -> HTMLResponse:
        return templates.TemplateResponse(
            request=request,
            name="index.html",
            context={
                "title": f"{settings.app_name} 中控",
                "version": __version__,
                "environment": settings.environment,
            },
        )

    return application


app = create_app()


def main() -> None:
    import uvicorn

    uvicorn.run(
        "haven.main:app",
        host=settings.bind_host,
        port=settings.bind_port,
    )


if __name__ == "__main__":
    main()
