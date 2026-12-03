from pydantic_settings import BaseSettings, SettingsConfigDict

class Settings(BaseSettings):
    bind_host: str = "0.0.0.0"
    bind_port: int = 8000
    db_path: str = "haven.db"

    model_config = SettingsConfigDict(env_file=".env")

settings = Settings()

