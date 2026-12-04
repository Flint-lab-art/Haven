# Haven

个人自托管服务器监控台。Vue 3 前端由 Go 后端单个可执行文件嵌入提供；服务可由 systemd 管理，Caddy 负责 HTTPS 反向代理。Go 使用纯 Go SQLite driver，服务器部署不需要 Python、Node.js、pnpm 或 CGO。

当前包含单用户 TOTP 登录、CPU/内存/磁盘/负载监控及趋势、HTTP(S) 探活、可选 Docker 容器健康检查和 Bark 状态告警。

## 本地开发

需要 Go 1.26+、Node.js 22+ 和 pnpm 12。前端资源构建后嵌入 Go 二进制：

```bash
pnpm --dir frontend install --frozen-lockfile
pnpm --dir frontend build
```

终端 A 启动 API：

```bash
cd backend
go run ./cmd/haven
```

终端 B 启动 Vite：

```bash
pnpm --dir frontend dev
```

打开 `http://127.0.0.1:5173`。Vite 将 API 请求代理到 `127.0.0.1:8000`。本地 `.env` 放在仓库根目录即可被 Go 程序读取。

## 编译部署二进制

在构建机执行：

```bash
pnpm --dir frontend install --frozen-lockfile
pnpm --dir frontend build
cd backend
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o dist/haven ./cmd/haven
```

`backend/dist/haven` 是完整服务，包含前端、HTTP API 和 SQLite driver。将这个文件以及仓库中的 `systemd/haven.service` 复制到目标 Linux 主机；目标机无需安装语言运行时或前端包管理器。CI 的 `haven-linux-binaries` artifact 提供 amd64 和 arm64 两种 Linux 二进制。

## systemd 部署

先把构建好的二进制和 unit 文件复制到服务器，例如从构建机执行：

```bash
scp backend/dist/haven-linux-amd64 user@haven.example.com:/tmp/haven
scp systemd/haven.service user@haven.example.com:/tmp/haven.service
```

然后在服务器上安装并启用：

```bash
sudo useradd --system --home-dir /var/lib/haven --shell /usr/sbin/nologin haven
sudo install -o root -g root -m 0755 /tmp/haven /usr/local/bin/haven
sudo install -d -o root -g haven -m 0750 /etc/haven
sudo install -o root -g haven -m 0640 /dev/null /etc/haven/haven.env
sudoedit /etc/haven/haven.env
sudo install -m 0644 /tmp/haven.service /etc/systemd/system/haven.service
sudo systemctl daemon-reload
sudo systemctl enable --now haven
```

`/etc/haven/haven.env` 至少设置 TOTP 初始化令牌和 Fernet 密钥。先生成两项：

```bash
openssl rand -hex 32
openssl rand -base64 32 | tr '/+' '_-'
```

配置文件示例：

```dotenv
HAVEN_AUTH_INIT_TOKEN=第一条命令生成的令牌
HAVEN_TOTP_ENCRYPTION_KEY=第二条命令生成的密钥
HAVEN_COOKIE_SECURE=true
HAVEN_ALLOW_PRIVATE_TARGETS=true
HAVEN_BARK_URL=https://你的Bark服务地址
HAVEN_BARK_KEY=你的设备Key
```

Bark 暂不使用时可省略对应两项。SQLite 数据保存在 `/var/lib/haven/haven.db`。首次绑定时需要输入 `HAVEN_AUTH_INIT_TOKEN` 并用认证器确认 TOTP；后续登录使用 6 位动态验证码，会话默认持续 24 小时。

要监控 Docker 容器，需要允许 `haven` 用户访问 `/var/run/docker.sock`。可将其加入 `docker` 组后重启 Haven，但 Docker 组权限通常等同于宿主机 root；未授予该权限时，主机和 HTTP 监控仍可用。

## Caddy 反向代理

确保域名 DNS 指向服务器，公网 TCP 80/443 可到达 Caddy。在 Caddyfile 添加：

```caddyfile
haven.example.com {
    reverse_proxy 127.0.0.1:8000
}
```

Caddy 会为有效域名自动启用 HTTPS。验证并重载：

```bash
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl reload caddy
sudo systemctl status haven
sudo journalctl -u haven -f
```

然后访问 `https://haven.example.com`。Haven 只监听 loopback 的 8000 端口，不应在防火墙上单独开放该端口。

## 数据兼容

Go 版继续使用现有 SQLite 表结构和 Fernet TOTP 密文格式，可沿用 `/var/lib/haven/haven.db` 及原 `HAVEN_TOTP_ENCRYPTION_KEY`。升级前建议备份数据库；切换时先停止旧 Python systemd 服务，再安装 Go 二进制，避免两个进程同时写同一数据库。
