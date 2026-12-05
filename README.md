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

在 Linux/macOS 构建机安装好 Go、Node.js 和 pnpm 后，从仓库根目录运行：

```bash
bash scripts/package.sh
```

脚本会构建前端并生成 Linux amd64、arm64 两个完整压缩包，放在 `backend/dist/`；每个包包含 `haven` 二进制、`haven.service` 和简短安装说明。可传入版本标记作为第一个参数：

```bash
bash scripts/package.sh v1.2.0
```

目标机无需安装语言运行时或前端包管理器。压缩包文件名包含版本和架构，按服务器架构选对应包。

## systemd 部署

先把构建好的二进制和 unit 文件复制到服务器，例如从构建机执行：

```bash
scp backend/dist/haven-*-linux-amd64.tar.gz user@haven.example.com:/tmp/haven.tar.gz
```

然后在服务器上安装并启用：

```bash
mkdir -p /tmp/haven-package
tar -xzf /tmp/haven.tar.gz -C /tmp/haven-package --strip-components=1
sudo useradd --system --home-dir /var/lib/haven --shell /usr/sbin/nologin haven
sudo install -o root -g root -m 0755 /tmp/haven-package/haven /usr/local/bin/haven
sudo install -d -o root -g haven -m 0750 /etc/haven
sudo install -o root -g haven -m 0640 /dev/null /etc/haven/haven.env
sudoedit /etc/haven/haven.env
sudo install -m 0644 /tmp/haven-package/haven.service /etc/systemd/system/haven.service
sudo install -d -o root -g root -m 0755 /usr/local/libexec
sudo install -o root -g root -m 0755 /tmp/haven-package/haven-backup-helper /usr/local/libexec/haven-backup
sudo install -o root -g root -m 0440 /tmp/haven-package/haven-backup.sudoers /etc/sudoers.d/haven-backup
sudo visudo -cf /etc/sudoers.d/haven-backup
sudo install -d -o root -g haven -m 0750 /var/backups/haven
sudo install -o root -g root -m 0644 /dev/null /etc/haven/backup-recipient
sudo systemctl daemon-reload
sudo systemctl enable --now haven
```

在可信设备安装 `age` 后运行 `age-keygen -o haven-backup-key.txt`。私钥保存在这个文件中，终端显示的是公钥；之后可运行 `age-keygen -y haven-backup-key.txt` 重新显示公钥。离线保管私钥，并将公钥写入服务器 `/etc/haven/backup-recipient`（该文件只含公钥，权限为 root 可写、Haven 可读），同时安装 `age` 命令行工具。Haven 的 helper 会用 `age` 实际验证公钥，因此兼容标准和 post-quantum recipient 格式。`haven.service` 使用 `ProtectHome=tmpfs` 隐藏主目录，再只读绑定 `/home/ops/apps` 供固定 helper 访问；备份操作通过 sudoers 精确授权的 root 辅助脚本执行，只允许四个固定服务名和手动/定时动作。Haven 进程不加入 Docker 组，也不接触 Docker socket。为允许精确授权的 `sudo` 启动该脚本，unit 不设置 `NoNewPrivileges` 和 `RestrictSUIDSGID`；其余文件系统、内核和控制组隔离仍然启用。

备份目录为 `/var/backups/haven/<服务名>/`，例如 `/var/backups/haven/vaultwarden/`。Vaultwarden、思源和 Beecount 每天 03:30（`HAVEN_BACKUP_TIMEZONE`，默认 `Asia/Shanghai`）依次备份；Bark 在每季度首日 03:30 备份。服务在计划时间后启动时会补做当天尚未执行的备份；失败任务在 15 分钟冷却后重试，中断后遗留的执行中任务在 30 分钟后可重试。每日目标保留最近 7 份和之后每周 1 份、最多 4 份；Bark 保留最近 4 份。备份包含服务 `data/`、`docker-compose.yml`，以及存在时的 `.env`、`custom/` 和 `icon/`，归档先 gzip 压缩再用 age 加密。运行期间只停止被备份的容器，并在正常退出或失败时恢复原运行状态。旧版放在 `/var/backups/haven/` 根目录的归档，会在对应服务下次备份时迁移到服务子目录。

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
# 可选：设置为部署后的 HTTPS 图标地址，例如 https://haven.example.com/favicon.svg
HAVEN_BARK_ICON_URL=https://你的Haven域名/favicon.svg
# 可选：腾讯 COS 异地备份。仅上传已经 age 加密的归档
HAVEN_COS_ENABLED=false
HAVEN_COS_REGION=ap-guangzhou
HAVEN_COS_BUCKET=你的存储桶名称
HAVEN_COS_SECRET_ID=腾讯云SecretId
HAVEN_COS_SECRET_KEY=腾讯云SecretKey
HAVEN_COS_PREFIX=haven
# HAVEN_COS_RCLONE_BIN=/usr/bin/rclone
```

Bark 暂不使用时可省略对应两项。SQLite 数据保存在 `/var/lib/haven/haven.db`。首次绑定时需要输入 `HAVEN_AUTH_INIT_TOKEN` 并用认证器确认 TOTP；后续登录使用 6 位动态验证码，会话默认持续 24 小时。

COS 配置启用后，本地加密归档完成后会立即上传到 `COS_PREFIX/<服务名>/`。服务器需安装 `rclone`、`sha256sum` 和 `stat`；上传后 helper 会从 COS 下载临时副本并核对大小与 SHA-256。备份记录分别保存本地结果、COS 状态和错误信息；COS 上传/校验失败不会删除本地归档，但会单独告警。每日服务每天上传一次，Bark 每季度上传一次；云端归档建议在 COS 配置生命周期规则，按每日 7 份、每周 4 份和 Bark 4 个季度的策略过期删除。历史归档不包含新校验字段，会显示为旧记录/未知状态。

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
