#!/bin/sh
# 首次启动生成并持久化会话密钥：否则每次重启都会让已登录的控制端掉线。
set -e

SECRET_FILE=/data/secret
if [ -z "${PADRELAY_SECRET:-}" ]; then
  if [ ! -s "$SECRET_FILE" ]; then
    head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$SECRET_FILE"
    chmod 600 "$SECRET_FILE"
  fi
  PADRELAY_SECRET="$(cat "$SECRET_FILE")"
  export PADRELAY_SECRET
fi

exec /app/padrelay
