from contextlib import asynccontextmanager
from pathlib import Path
from typing import AsyncIterator

from fastapi import FastAPI, HTTPException
from fastapi.responses import FileResponse, HTMLResponse, Response
from fastapi.staticfiles import StaticFiles

from haven import __version__
from haven.api.router import api_router
from haven.config import settings
from haven.db import close_db, init_db
from haven.logger import logger
from haven.scheduler import shutdown_scheduler, start_scheduler
from haven.services.host import collect_host_metrics

STATIC_DIR = Path(__file__).parent / "static"


@asynccontextmanager
async def lifespan(_: FastAPI) -> AsyncIterator[None]:
    logger.info(
        "Starting {} v{} ({})",
        settings.app_name,
        __version__,
        settings.environment,
    )
    await init_db()
    await collect_host_metrics()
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
    assets_dir = STATIC_DIR / "assets"
    if assets_dir.exists():
        application.mount("/assets", StaticFiles(directory=assets_dir), name="assets")

    @application.get("/{path:path}", response_class=HTMLResponse, include_in_schema=False)
    async def index(path: str) -> Response:
        if path == "api" or path.startswith("api/"):
            raise HTTPException(status_code=404, detail="not found")
        index_file = STATIC_DIR / "index.html"
        if not index_file.exists():
            return HTMLResponse("Frontend is not built. Run `npm --prefix frontend run build`.", status_code=503)
        return FileResponse(index_file)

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
