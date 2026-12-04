from pathlib import Path

from pydantic import field_validator
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    """Runtime configuration, overridable with ``HAVEN_*`` environment variables."""

    model_config = SettingsConfigDict(
        env_file=".env",
        env_file_encoding="utf-8",
        env_prefix="HAVEN_",
        extra="ignore",
    )

    app_name: str = "Haven"
    environment: str = "production"
    bind_host: str = "0.0.0.0"
    bind_port: int = 8000
    db_path: Path = Path("data/haven.db")
    log_level: str = "INFO"
    log_file: Path | None = None
    timezone: str = "UTC"
    auth_init_token: str | None = None
    session_secret: str | None = None
    bark_url: str | None = None
    bark_key: str | None = None
    check_interval_seconds: int = 60
    session_ttl_hours: int = 24
    cookie_secure: bool = True
    allow_private_targets: bool = False
    totp_encryption_key: str | None = None
    host_metrics_retention_days: int = 30

    @field_validator("log_level")
    @classmethod
    def normalize_log_level(cls, value: str) -> str:
        return value.upper()

    @property
    def database_url(self) -> str:
        return f"sqlite+aiosqlite:///{self.db_path}"


settings = Settings()
