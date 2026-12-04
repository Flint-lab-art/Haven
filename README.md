# Haven

面向个人自托管服务的轻量监控台。Haven 推荐以宿主机 systemd 服务运行，可读取真实主机资源并通过 Docker Engine 检查容器；另提供 HTTP(S) 探活、状态查询和 Bark 状态变化通知。

## 功能

- 单用户 TOTP 首次绑定和登录，初始化令牌保护绑定流程，数据库中的 TOTP 秘钥使用 Fernet 加密。
- Web 页面添加/删除 HTTP(S) 监控目标、查看状态并手动触发检查。
- 展示宿主机 CPU、内存、根分区磁盘空间、系统负载和运行时间。
- 可选配置 Docker 容器名，检查容器运行状态及内置 healthcheck。
- 后台按目标间隔探测，连续失败达到阈值后标记异常，恢复时更新状态。
- 可选 Bark 通知，服务进入异常或恢复状态时发送。
- 受 TOTP 会话保护的状态与服务 API。
- SQLite 保存监控配置、当前状态、检查事件、会话和审计记录。

## 本地开发

需要 Python 3.12+、uv、Node.js 22+ 和 pnpm 12：

```bash
uv sync --group dev
pnpm --dir frontend install --frozen-lockfile
pnpm --dir frontend dev
```

另开终端运行 `uv run haven`。访问 Vite 显示的地址（默认 `http://127.0.0.1:5173`）；Vite 将 API 请求代理到 `127.0.0.1:8000`。生产资源通过 `pnpm --dir frontend build` 编译，并由 FastAPI 提供。生产环境经 HTTPS 反向代理访问；本地开发若使用 HTTP，可设置 `HAVEN_COOKIE_SECURE=false`。

上面的 `--dir frontend` 命令从仓库根目录运行。如果终端已经在 `frontend/` 目录内，改用 `pnpm install --frozen-lockfile` 和 `pnpm dev`，不要再附加 `frontend` 路径。

## Linux systemd 部署

准备一台 Linux 主机，安装 Python 3.12、uv、Node.js 22、pnpm 12、Git 和 Caddy。给域名设置指向服务器的 A/AAAA 记录，并允许公网访问 TCP 80/443；Caddy 用域名自动申请和续期 HTTPS 证书。

生成初始化令牌和 Fernet 加密密钥：

```bash
openssl rand -hex 32
python3 -c 'import base64,secrets; print(base64.urlsafe_b64encode(secrets.token_bytes(32)).decode())'
```

创建服务用户并检出 `dev`：

```bash
sudo useradd --system --home-dir /var/lib/haven --shell /usr/sbin/nologin haven
sudo install -d -o haven -g haven -m 0750 /opt/haven
sudo -u haven git clone --branch dev https://github.com/Flint-lab-art/Haven.git /opt/haven
```

创建 `/etc/haven/haven.env`：

```bash
sudo install -d -o root -g haven -m 0750 /etc/haven
sudo install -o root -g haven -m 0640 /dev/null /etc/haven/haven.env
sudoedit /etc/haven/haven.env
```

填入刚才生成的两项，并设置：

```dotenv
HAVEN_ENVIRONMENT=production
HAVEN_AUTH_INIT_TOKEN=填入第一条命令生成的令牌
HAVEN_TOTP_ENCRYPTION_KEY=填入第二条命令生成的密钥
HAVEN_COOKIE_SECURE=true
HAVEN_ALLOW_PRIVATE_TARGETS=true
HAVEN_BARK_URL=https://你的Bark服务地址
HAVEN_BARK_KEY=你的设备Key
```

`HAVEN_BARK_URL` 和 `HAVEN_BARK_KEY` 没有配置时可留空。`HAVEN_ALLOW_PRIVATE_TARGETS=true` 允许监控本机及私网地址；只添加你信任的目标，不要将 Haven 当作任意 URL 代理。Secret 文件属主应为 `root:haven`，权限 `0640`。

构建前端、安装 Python 依赖并安装 systemd unit：

```bash
cd /opt/haven/frontend
sudo -u haven pnpm install --frozen-lockfile
sudo -u haven pnpm build
cd /opt/haven
sudo -u haven uv sync --locked --no-dev
sudo install -m 0644 systemd/haven.service /etc/systemd/system/haven.service
sudo systemctl daemon-reload
sudo systemctl enable --now haven
```

systemd unit 以 `haven` 用户运行，监听 `127.0.0.1:8000`，数据库写入 `/var/lib/haven`。Haven 不直接暴露公网端口。

在 `/etc/caddy/Caddyfile` 中加入站点配置，将域名替换成自己的域名：

```caddyfile
haven.example.com {
    reverse_proxy 127.0.0.1:8000
}
```

检查并重载 Caddy：

```bash
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl reload caddy
sudo systemctl status haven
curl -i http://127.0.0.1:8000/health
```

Caddy 收到有效域名后会自动启用 HTTPS；确保 DNS 已指向这台主机且公网 TCP 80/443 可达。[Caddy 反代配置文档](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy)

打开 `https://haven.example.com/`，首次输入 `HAVEN_AUTH_INIT_TOKEN` 生成绑定密钥，再用认证器当前的 6 位验证码完成 TOTP 绑定。绑定后登录只需动态验证码；有效登录会话默认持续 24 小时。排查服务日志使用 `sudo journalctl -u haven -f`。

要读取 Docker 容器状态，`haven` 用户必须能访问 `/var/run/docker.sock`。可通过将 `haven` 加入 `docker` 组实现，但 Docker 组成员通常拥有等同 root 的主机权限。仅在你接受该信任边界时执行：

```bash
sudo usermod -aG docker haven
sudo systemctl restart haven
```

若不授予 Docker 组权限，CPU、内存、磁盘、负载和 HTTP 探活仍可使用，只是容器状态检查不可用。

初始化令牌与 Fernet 密钥需妥善保存；数据库泄露时 TOTP 秘钥仍受 Fernet 加密，但 Fernet 密钥丢失后只能通过宿主机恢复流程重新绑定。绑定完成后初始化令牌不会提供认证重置能力。

## API

会话 Cookie 用于浏览器与管理 API。首次绑定接口只在未完成绑定时开放：

- `GET /api/v1/auth/setup`
- `POST /api/v1/auth/enrollment`，JSON：`{"init_token":"..."}`
- `POST /api/v1/auth/setup`，JSON：`{"init_token":"...","code":"123456"}`
- `POST /api/v1/auth/login`，JSON：`{"code":"123456"}`
- `POST /api/v1/auth/logout`
- `GET /api/v1/status`
- `GET /api/v1/host`：CPU、内存、根分区磁盘、负载和 uptime。
- `GET /api/v1/host/history?hours=24`：主机资源历史采样，范围 1-24 小时。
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
  "expected_status": 200,
  "container_name": "my-service"
}
```

`container_name` 可省略；填写后 Haven 会从本机 Docker Engine 查询容器运行状态及内置 healthcheck。访问 Docker Socket 失败会将此目标标记为检查异常。CPU 与容器状态通过宿主机 systemd 部署提供。

## 当前限制

- 只支持 GET、单一预期状态码及无重定向检查。
- 当前私网保护通过 `HAVEN_ALLOW_PRIVATE_TARGETS` 全局开关；开启时需仅允许可信网络中的已配置目标。
- 尚无自动容器重启、定时备份、API Token、事件分页和数据清理页面。
- 当前 schema 由 SQLAlchemy `create_all` 加少量兼容迁移维护；尚未引入正式迁移系统。升级前请备份 `/var/lib/haven`。

## 验证

```bash
uv run --group dev pytest
```
