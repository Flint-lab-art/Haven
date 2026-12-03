FROM python:3.12-slim

WORKDIR /app

RUN pip install --no-cache-dir uv

# Manifests + any files referenced by pyproject.toml (readme, license, ...)
COPY pyproject.toml uv.lock README.md ./

# Install third-party dependencies only (project not built yet)
RUN uv sync --frozen --no-cache --no-install-project

# Now copy source and install the project itself
COPY src ./src
RUN uv sync --frozen --no-cache

EXPOSE 8000

# --no-sync: don't re-resolve/re-install at container start
CMD ["uv", "run", "--no-sync", "uvicorn", "haven.main:app", "--host", "0.0.0.0", "--port", "8000"]
