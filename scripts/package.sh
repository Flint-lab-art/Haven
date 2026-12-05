#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
FRONTEND_DIR="$ROOT_DIR/frontend"
BACKEND_DIR="$ROOT_DIR/backend"
DIST_DIR="$BACKEND_DIR/dist"
VERSION="${1:-$(git -C "$ROOT_DIR" describe --tags --always --dirty 2>/dev/null || printf 'local')}"
VERSION="${VERSION//\//-}"
VERSION="${VERSION// /-}"

echo "清空历史版本"
rm -rf "$DIST_DIR"
echo "清空完成"

for command in pnpm go tar; do
  if ! command -v "$command" >/dev/null 2>&1; then
    printf 'Required command not found: %s\n' "$command" >&2
    exit 1
  fi
done

printf 'Building Haven %s frontend...\n' "$VERSION"
pnpm --dir "$FRONTEND_DIR" install --frozen-lockfile
pnpm --dir "$FRONTEND_DIR" build

mkdir -p "$DIST_DIR"
for arch in amd64 arm64; do
  package_dir="$DIST_DIR/haven-$VERSION-linux-$arch"
  archive="$DIST_DIR/haven-$VERSION-linux-$arch.tar.gz"
  rm -rf "$package_dir"
  mkdir -p "$package_dir"

  printf 'Building Linux %s binary...\n' "$arch"
  (
    cd "$BACKEND_DIR"
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
      go build -trimpath -ldflags="-s -w -X github.com/Flint-lab-art/Haven/backend/internal/app.Version=$VERSION" -o "$package_dir/haven" ./cmd/haven
  )
  install -m 0644 "$ROOT_DIR/systemd/haven.service" "$package_dir/haven.service"
  install -m 0755 "$ROOT_DIR/scripts/haven-backup-helper" "$package_dir/haven-backup-helper"
  install -m 0440 "$ROOT_DIR/systemd/haven-backup.sudoers" "$package_dir/haven-backup.sudoers"
  cat > "$package_dir/README.txt" <<'EOF'
Haven systemd package

Install haven as /usr/local/bin/haven, haven.service as
/etc/systemd/system/haven.service, and the backup helper/sudoers files to the
paths documented in the project README. Install age on the server and configure
/etc/haven/backup-recipient before running a backup.

Configure /etc/haven/haven.env, then run:

  sudo systemctl daemon-reload
  sudo systemctl enable --now haven

See the project README for required environment variables and Caddy setup.
EOF
  tar -C "$DIST_DIR" -czf "$archive" "$(basename "$package_dir")"
  printf 'Created %s\n' "$archive"
done

printf 'Packages are in %s\n' "$DIST_DIR"
