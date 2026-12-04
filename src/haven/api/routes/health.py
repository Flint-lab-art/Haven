from fastapi import APIRouter, Response, status

from haven.schemas.health import HealthResponse
from haven.services.health import check_health

router = APIRouter(tags=["health"])


@router.get(
    "/health",
    response_model=HealthResponse,
    summary="服务健康检查",
    description="检查 Haven 自身及数据库依赖是否正常。依赖异常时返回 503。",
    responses={
        status.HTTP_503_SERVICE_UNAVAILABLE: {
            "model": HealthResponse,
            "description": "存在异常依赖",
        }
    },
)
async def health(response: Response) -> HealthResponse:
    result, healthy = await check_health()
    if not healthy:
        response.status_code = status.HTTP_503_SERVICE_UNAVAILABLE
    return result
