# Haven

面向个人自托管服务的轻量监控台。第一版提供 TOTP 登录、HTTP(S) 健康探测、状态查询 API 和 Bark 状态变化通知。当前不挂载 Docker Socket，不提供容器状态读取、自愈和备份。

## 功能

- 单用户 TOTP 首次绑定和登录，初始化令牌保护绑定流程，数据库中的 TOTP 秘钥使用 Fernet 加密。
- Web 页面添加/删除 HTTP(S) 监控目标、查看状态并手动触发检查。
- 后台按目标间隔探测，连续失败达到阈值后标记异常，恢复时更新状态。
- 可选 Bark 通知，服务进入异常或恢复状态时发送。
- 受 TOTP 会话保护的状态与服务 API。
- SQLite 保存监控配置、当前状态、检查事件、会话和审计记录。

## 本地开发

需要 Python 3.12+ 和 uv：

```bash
uv sync --group dev
uv run haven
```

打开 `http://localhost:8000/`。生产环境请经 HTTPS 反向代理访问；本地开发若使用 HTTP，可设置 `HAVEN_COOKIE_SECURE=false`。

## Docker Compose 部署

生成初始化令牌和 Fernet 密钥：

```bash
openssl rand -hex 32
uv run python -c 'from cryptography.fernet import Fernet; print(Fernet.generate_key().decode())'
```

将第一条输出作为 `HAVEN_AUTH_INIT_TOKEN`，第二条输出作为 `HAVEN_TOTP_ENCRYPTION_KEY`，写入未跟踪的 `.env` 文件：

```dotenv
HAVEN_AUTH_INIT_TOKEN=替换为随机初始化令牌
HAVEN_TOTP_ENCRYPTION_KEY=替换为Fernet密钥
HAVEN_BARK_URL=https://你的Bark服务地址
HAVEN_BARK_KEY=你的设备Key
HAVEN_ALLOW_PRIVATE_TARGETS=true
```

`HAVEN_ALLOW_PRIVATE_TARGETS=true` 允许监控本机及 Compose 私网服务。只将 Haven 接入你信任的服务网络；不得将该服务作为任意公网 URL 代理使用。将 `.env` 权限限制为当前用户可读。

启动：

```bash
docker compose up -d --build
```

当前 Compose 将 Haven 绑定到宿主机 `127.0.0.1:8000`，适合宿主机 Caddy 反代。若 Caddy 也在 Docker 中，需让两者加入专用内部网络，并移除端口发布，改为 Caddy 通过服务名访问 `haven:8000`。公网访问必须经 Caddy HTTPS；确认 Cookie Secure 保持默认开启。

首次访问页面后输入 `HAVEN_AUTH_INIT_TOKEN`，生成并登记 TOTP 秘钥，再输入认证器当前验证码完成绑定。初始化令牌与 Fernet 密钥需妥善保存；数据库泄露时 TOTP 密钥仍受 Fernet 加密，但 Fernet 密钥丢失后只能通过宿主机恢复流程重新绑定。绑定完成后初始化令牌不会提供认证重置能力。

## API

会话 Cookie 用于浏览器与管理 API。首次绑定接口只在未完成绑定时开放：

- `GET /api/v1/auth/setup`
- `POST /api/v1/auth/enrollment`，JSON：`{"init_token":"..."}`
- `POST /api/v1/auth/setup`，JSON：`{"init_token":"...","code":"123456"}`
- `POST /api/v1/auth/login`，JSON：`{"code":"123456"}`
- `POST /api/v1/auth/logout`
- `GET /api/v1/status`
- `GET /api/v1/services`
- `POST /api/v1/services`
- `POST /api/v1/services/{id}/check`
- `DELETE /api/v1/services/{id}`
- `GET /health`：仅检查 Haven 和数据库本身，不代表被监控服务状态。

创建服务示例：

```json
{
  "name": "My service",
  "url": "http://service:8080/health",
  "interval_seconds": 60,
  "failure_threshold": 2,
  "expected_status": 200
}
```

## 当前限制

- 第一版只支持 GET、单一预期状态码及无重定向检查。
- 当前私网保护通过 `HAVEN_ALLOW_PRIVATE_TARGETS` 全局开关；开启时需仅允许可信网络中的已配置目标。
- 尚无服务编辑、Docker 状态读取/重启、定时备份、API Token、事件分页和数据清理页面。
- 现阶段 schema 由 SQLAlchemy `create_all` 创建；尚未引入正式数据库迁移系统。升级前请备份 `/app/data`。

## 验证

```bash
uv run --group dev pytest
```
