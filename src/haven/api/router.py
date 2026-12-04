from fastapi import APIRouter

from haven.api.routes import health, monitoring

api_router = APIRouter()
api_router.include_router(health.router)
api_router.include_router(monitoring.router)
