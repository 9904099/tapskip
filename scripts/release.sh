#!/usr/bin/env bash
# Build every test artifact for one TapSkip release into out/release/.
# Used by .github/workflows/release.yml and runnable locally:
#
#   VERSION=2.0.0-beta.1 bash scripts/release.sh
#   (defaults to PADRELAY_DIR=./padrelay)
#
# Artifacts
#   TapSkip-Desktop-<ver>-windows-x64.exe       Windows PC client (this repo)
#   PadRelay-Android-<prver>-arm64-test.apk     PadRelay Android app, test-signed
#   PadRelay-Server-<prver>-<os>-<arch>.tar.gz  PadRelay relay + web console
#   SHA256SUMS.txt, release-notes.md
set -euo pipefail
cd -- "$(dirname -- "$0")/.."
root=$(pwd)

VERSION=${VERSION:-$(git describe --tags --match 'v[0-9]*' 2>/dev/null | sed 's/^v//' || true)}
VERSION=${VERSION:-2.0.0-dev}
PADRELAY_DIR=$(cd -- "${PADRELAY_DIR:-./padrelay}" && pwd)
OUT=$root/out/release
SKIP_ANDROID=${SKIP_ANDROID:-}

log() { printf '\n==> %s\n' "$*"; }

rm -rf "$OUT"
mkdir -p "$OUT"
padrelay_commit=$(git -C "$PADRELAY_DIR" rev-parse --short HEAD)
padrelay_version=$(sed -n 's/.*android:versionName="\([^"]*\)".*/\1/p' "$PADRELAY_DIR/android/AndroidManifest.xml" | head -1)
padrelay_code=$(sed -n 's/.*android:versionCode="\([^"]*\)".*/\1/p' "$PADRELAY_DIR/android/AndroidManifest.xml" | head -1)
tapskip_commit=$(git rev-parse --short HEAD)

log "TapSkip Desktop $VERSION ($tapskip_commit)"
make desktop VERSION="$VERSION"
cp out/TapSkip-Desktop-x64.exe "$OUT/TapSkip-Desktop-$VERSION-windows-x64.exe"

log "PadRelay server $padrelay_version ($padrelay_commit)"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
for target in linux/amd64 linux/arm64 windows/amd64 darwin/arm64; do
  os=${target%/*}
  arch=${target#*/}
  name=PadRelay-Server-$padrelay_version-$os-$arch
  dir=$stage/$name
  mkdir -p "$dir"
  exe=padrelay
  [[ $os == windows ]] && exe=padrelay.exe
  (cd "$PADRELAY_DIR/server" && CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOTOOLCHAIN=local \
    go build -trimpath -buildvcs=false -ldflags='-s -w' -o "$dir/$exe" .)
  cp -R "$PADRELAY_DIR/server/web" "$dir/web"
  cp "$PADRELAY_DIR/LICENSE" "$dir/LICENSE"
  cat > "$dir/README.txt" <<EOF
PadRelay relay $padrelay_version (commit $padrelay_commit), packaged for TapSkip $VERSION testing.

Run (data files are created in the current directory):
  PADRELAY_ADDR=0.0.0.0:8095 PADRELAY_SECRET=<random-string> ./$exe
Then open http://<host>:8095/ , register an account, and log in from the
TapSkip PC client and the PadRelay Android app with the same account.
Use HTTPS (reverse proxy) for anything beyond a closed test network.
More settings: https://github.com/9904099/padrelay#配置
EOF
  if [[ $os == windows ]]; then
    (cd "$stage" && zip -qr "$OUT/$name.zip" "$name")
  else
    tar -C "$stage" -czf "$OUT/$name.tar.gz" "$name"
  fi
done

if [[ -z $SKIP_ANDROID ]]; then
  log "PadRelay Android $padrelay_version ($padrelay_code), test-signed"
  : "${ANDROID_HOME:?set ANDROID_HOME to an Android SDK with platforms;android-34 and build-tools;34.0.0}"
  (cd "$PADRELAY_DIR/android" && bash fetch-webrtc.sh)
  # Fixed test key so test builds upgrade each other in place. It is NOT the
  # official PadRelay signing key: uninstall an official install first.
  mkdir -p "$PADRELAY_DIR/android/.keystore"
  cp release/android-test-signing/debug.keystore release/android-test-signing/keystore.pass \
    "$PADRELAY_DIR/android/.keystore/"
  apk=PadRelay-Android-$padrelay_version-arm64-test.apk
  (cd "$PADRELAY_DIR/android" && APK_OUT="$apk" bash build-apk.sh)
  mv "$PADRELAY_DIR/android/$apk" "$OUT/$apk"
  chmod 644 "$OUT/$apk"
  rm -rf "$PADRELAY_DIR/android/build" "$PADRELAY_DIR/android/$apk.idsig"
fi

log "Checksums and notes"
(cd "$OUT" && sha256sum -- * > SHA256SUMS.txt)
sed -e "s/{{VERSION}}/$VERSION/g" -e "s/{{TAPSKIP_COMMIT}}/$tapskip_commit/g" \
  -e "s/{{PADRELAY_VERSION}}/$padrelay_version/g" -e "s/{{PADRELAY_CODE}}/$padrelay_code/g" \
  -e "s/{{PADRELAY_COMMIT}}/$padrelay_commit/g" release/notes.md > "$OUT/release-notes.md"
{ printf '\n### SHA-256\n\n```\n'; cat "$OUT/SHA256SUMS.txt"; printf '```\n'; } >> "$OUT/release-notes.md"
ls -la "$OUT"
