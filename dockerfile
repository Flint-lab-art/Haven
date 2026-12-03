FROM python:3.12-slim

WORKDIR /app

# 安装 uv
RUN pip install uv

COPY pyproject.toml .
COPY src ./src

RUN uv sync --frozen --no-cache

EXPOSE 8000

CMD ["uv", "run", "uvicorn", "haven.main:app", "--host", "0.0.0.0", "--port", "8000"]
