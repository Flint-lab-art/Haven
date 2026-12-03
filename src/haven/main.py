from fastapi import FastAPI, Request, Depends
from fastapi.responses import HTMLResponse
from fastapi.templating import Jinja2Templates
from haven.config import settings
from haven.db import get_db
from haven.logger import logger

app = FastAPI(title="Haven")
templates = Jinja2Templates(directory="src/haven/templates")

@app.get("/", response_class=HTMLResponse)
async def index(request: Request):
    return templates.TemplateResponse("index.html", {"request": request, "title": "Haven 中控"})

@app.get("/health")
async def health():
    return {"ok": True}

if __name__ == "__main__":
    import uvicorn
    uvicorn.run("haven.main:app", host=settings.bind_host, port=settings.bind_port, reload=True)

