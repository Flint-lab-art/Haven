__version__ = "0.1.0"


def main() -> None:
    """Console entry point (``uv run haven``)."""
    from haven.main import main as run

    run()


__all__ = ["__version__", "main"]
