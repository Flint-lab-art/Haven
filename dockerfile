FROM python:3.12-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    UV_COMPILE_BYTECODE=1 \
    UV_LINK_MODE=copy \
    HAVEN_ENVIRONMENT=production \
    HAVEN_DB_PATH=/app/data/haven.db

WORKDIR /app

RUN pip install --no-cache-dir uv

# Install third-party dependencies first so this layer is cached.
COPY pyproject.toml uv.lock README.md ./
RUN uv sync --frozen --no-cache --no-install-project

# Install the project itself (includes templates and package metadata).
COPY src ./src
RUN uv sync --frozen --no-cache \
    && mkdir -p /app/data

EXPOSE 8000

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD python -c "import sys, urllib.request; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8000/health', timeout=3).status == 200 else 1)"

CMD ["uv", "run", "--no-sync", "haven"]
