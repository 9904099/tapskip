#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "$0")/.."

dist=frontend/dist2
if [[ ! -s $dist/index.html || ! -d $dist/assets ]]; then
  echo '缺少 frontend/dist2/index.html 或 assets，请先构建 2.0 前端。' >&2
  exit 1
fi

staged=()
cleanup() {
  for dir in "${staged[@]}"; do rm -rf -- "$dir"; done
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP
for dir in cmd/hub2/webdist cmd/desk2/webdist; do
  mkdir -- "$dir"  # Never replace or remove an existing staging directory.
  staged+=("$dir")
  cp -R -- "$dist/index.html" "$dist/assets" "$dir/"
done

mkdir -p out/v2
export CGO_ENABLED=0 GOARCH=amd64
flags=(-mod=readonly -trimpath -buildvcs=false)
GOOS=linux go build "${flags[@]}" -tags tapskipweb -ldflags='-s -w' \
  -o out/v2/TapSkip-Hub-linux-x64 ./cmd/hub2
GOOS=windows go build "${flags[@]}" -tags tapskipweb -ldflags='-s -w' \
  -o out/v2/TapSkip-Hub-windows-x64.exe ./cmd/hub2
GOOS=windows go build "${flags[@]}" -tags tapskipweb,desktop,production -ldflags='-s -w -H windowsgui' \
  -o out/v2/TapSkip-Desktop-x64.exe ./cmd/desk2
