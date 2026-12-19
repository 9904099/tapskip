#!/usr/bin/env bash
# TapSkip 开发环境一键配置（Ubuntu 24.04 x86-64，需 root）。
# 可重复执行：已安装的组件会跳过或原地更新。
#
#   sudo bash scripts/setup-dev.sh            # 全部
#   SKIP_ANDROID=1 sudo bash scripts/setup-dev.sh
#
# 安装内容：
#   - apt: build-essential(make/gcc，Go -race 需要) zip unzip xdotool x11-utils(xev) xvfb openjdk-17
#   - Go 1.24.x -> /usr/local/go
#   - Playwright Chrome for Testing + headless shell（版本跟随 frontend/package-lock.json）
#     并把 /usr/bin/chromium 指向 headless shell（测试默认路径）
#   - Android SDK: cmdline-tools、platforms;android-34、build-tools;34.0.0、platform-tools -> ~/Android/Sdk
#   - 环境变量写入 /etc/profile.d/tapskip-dev.sh
set -euo pipefail
cd -- "$(dirname -- "$0")/.."
project=$(pwd)

GO_SERIES=${GO_SERIES:-1.24}
ANDROID_HOME=${ANDROID_HOME:-$HOME/Android/Sdk}
CMDLINE_TOOLS_ZIP=${CMDLINE_TOOLS_ZIP:-commandlinetools-linux-9862592_latest.zip}

log() { printf '\n==> %s\n' "$*"; }

log "系统软件包"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq build-essential zip unzip xdotool x11-utils xvfb \
  openjdk-17-jdk-headless ca-certificates curl python3 >/dev/null

log "Go ${GO_SERIES}.x"
want=$(curl -fsSL 'https://go.dev/dl/?mode=json&include=all' | python3 -c "
import json, sys
s = '$GO_SERIES.'
print(next(r['version'] for r in json.load(sys.stdin) if r['stable'] and r['version'].startswith('go' + s)))")
have=$(/usr/local/go/bin/go env GOVERSION 2>/dev/null || true)
if [[ $have != "$want" ]]; then
  tmp=$(mktemp -d)
  curl -fsSL "https://go.dev/dl/$want.linux-amd64.tar.gz" -o "$tmp/go.tgz"
  rm -rf /usr/local/go && tar -C /usr/local -xzf "$tmp/go.tgz"
  rm -rf "$tmp"
fi

log "环境变量 /etc/profile.d/tapskip-dev.sh"
cat > /etc/profile.d/tapskip-dev.sh <<EOF
# TapSkip development environment
export PATH=/usr/local/go/bin:\$HOME/go/bin:\$PATH
export ANDROID_HOME=$ANDROID_HOME
export PATH=\$PATH:\$ANDROID_HOME/cmdline-tools/latest/bin:\$ANDROID_HOME/platform-tools
EOF
grep -q tapskip-dev.sh "$HOME/.bashrc" 2>/dev/null ||
  echo '[ -f /etc/profile.d/tapskip-dev.sh ] && . /etc/profile.d/tapskip-dev.sh' >> "$HOME/.bashrc"
# shellcheck disable=SC1091
. /etc/profile.d/tapskip-dev.sh

log "项目依赖 (npm ci + go mod download)"
make deps
go mod verify

log "go-winres（Windows 资源）"
go install github.com/tc-hib/go-winres@v0.3.3

log "浏览器 (Playwright Chrome for Testing + headless shell)"
(cd frontend && npx playwright-core install chromium && npx playwright-core install-deps chromium >/dev/null)
shell=$(ls -d "$HOME"/.cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell | sort -V | tail -1)
ln -sf "$shell" /usr/bin/chromium
/usr/bin/chromium --version || true

if [[ -z ${SKIP_ANDROID:-} ]]; then
  log "Android SDK -> $ANDROID_HOME"
  if [[ ! -x $ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager ]]; then
    tmp=$(mktemp -d)
    curl -fsSL "https://dl.google.com/android/repository/$CMDLINE_TOOLS_ZIP" -o "$tmp/tools.zip"
    unzip -q "$tmp/tools.zip" -d "$tmp"
    mkdir -p "$ANDROID_HOME/cmdline-tools"
    rm -rf "$ANDROID_HOME/cmdline-tools/latest"
    mv "$tmp/cmdline-tools" "$ANDROID_HOME/cmdline-tools/latest"
    rm -rf "$tmp"
  fi
  # 接受 Android SDK 许可（运行本脚本即表示同意 Google Android SDK 许可条款）。
  yes | sdkmanager --sdk_root="$ANDROID_HOME" --licenses >/dev/null 2>&1 || true
  sdkmanager --sdk_root="$ANDROID_HOME" "platforms;android-34" "build-tools;34.0.0" "platform-tools" >/dev/null
fi

log "完成。新开终端或执行: . /etc/profile.d/tapskip-dev.sh"
echo "  go: $(go version)"
echo "  node: $(node -v)  npm: $(npm -v)"
echo "  java: $(java -version 2>&1 | head -1)"
echo "  chromium: $(readlink -f /usr/bin/chromium)"
echo "下一步: make check-live   (以及 make android / make check)"
