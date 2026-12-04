# Haven

面向个人自托管服务的监控与运维中控。当前版本完成了可部署的基础框架，只暴露一个业务 API：健康检查。

## 当前能力

- FastAPI 应用工厂 + lifespan 生命周期管理
- `/health` 健康检查：检查 Haven 自身、数据库连接，返回版本、运行时长与依赖耗时
- SQLite 异步访问（SQLAlchemy + aiosqlite），启动时自动创建数据目录和表结构
- APScheduler 调度器已接入生命周期，为后续定时备份、容器探活和自愈任务预留入口
- Loguru 日志输出到 stderr，可选轮转文件日志
- Dockerfile / Compose 编排，内置容器健康检查

数据库异常时 `/health` 返回 `503`，正常时返回 `200`。

## 目录结构

```text
src/haven/
├── __init__.py          # 版本号与命令行入口
├── main.py              # FastAPI 应用工厂、lifespan、首页
├── config.py            # HAVEN_* 环境变量配置
├── logger.py            # Loguru 日志配置
├── db.py                # SQLAlchemy 异步引擎与会话
├── scheduler.py         # APScheduler 调度器（暂未注册任务）
├── api/
│   ├── router.py        # API 路由汇总
│   └── routes/
│       └── health.py    # GET /health
├── schemas/
│   └── health.py        # 健康检查响应模型
├── services/
│   └── health.py        # 健康检查业务逻辑
└── templates/
    └── index.html       # 极简落地页
```

## 本地运行

需要 Python 3.12 和 [uv](https://docs.astral.sh/uv/)。

```bash
uv sync
cp .env.example .env   # 可选
uv run haven
```

也可以直接用 uvicorn 启动：

```bash
uv run uvicorn haven.main:app --reload
```

打开：

- 首页：<http://localhost:8000/>
- 健康检查：<http://localhost:8000/health>
- Swagger 文档：<http://localhost:8000/docs>

## 健康检查

```bash
curl -i http://localhost:8000/health
```

正常响应示例：

```json
{
  "status": "ok",
  "service": "Haven",
  "version": "0.1.0",
  "environment": "production",
  "uptime_seconds": 12.345,
  "timestamp": "2026-12-04T08:00:00Z",
  "checks": {
    "database": {
      "status": "ok",
      "latency_ms": 0.42,
      "detail": null
    }
  }
}
```

当数据库检查失败时：

- HTTP 状态码为 `503`
- `status` 为 `degraded`
- `checks.database.status` 为 `error`

## 配置

所有配置都可以通过 `HAVEN_` 前缀的环境变量或 `.env` 文件覆盖。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `HAVEN_ENVIRONMENT` | `production` | 运行环境标识 |
| `HAVEN_BIND_HOST` | `0.0.0.0` | 监听地址 |
| `HAVEN_BIND_PORT` | `8000` | 监听端口 |
| `HAVEN_DB_PATH` | `data/haven.db` | SQLite 文件路径 |
| `HAVEN_LOG_LEVEL` | `INFO` | 日志级别 |
| `HAVEN_LOG_FILE` | 空 | 可选，设置后写入轮转文件 |
| `HAVEN_TIMEZONE` | `UTC` | 调度器时区 |

## Docker 部署

```bash
docker compose up -d --build
```

或只构建镜像：

```bash
docker build -f dockerfile -t haven:latest .
docker run -d --name haven -p 8000:8000 -v haven-data:/app/data haven:latest
```

数据保存在 `/app/data/haven.db`，Compose 使用 `haven-data` 卷持久化。容器健康检查会每 30 秒请求一次 `/health`。

## 后续扩展方向

当前依赖已经为后续功能留好位置：

- 容器状态探活：`docker` SDK + APScheduler 周期任务
- 定时备份：APScheduler + 备份记录表
- 状态查询接口：沿用 `api/routes` + `schemas` + `services` 分层
- 告警与自愈：在服务层实现通知渠道与恢复策略，由调度器触发
