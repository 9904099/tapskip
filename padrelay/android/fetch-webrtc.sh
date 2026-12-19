#!/usr/bin/env bash
# 下载并展开 WebRTC SDK（AAR），供手工构建链使用：
#   .webrtc-sdk/x/classes.jar
#   .webrtc-sdk/x/jni/arm64-v8a/libjingle_peerconnection_so.so
# 只解 arm64，其它 ABI 不要（APK 体积从 42MB 降到 ~11MB）。
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(dirname "$HERE")"
VER="${WEBRTC_SDK_VERSION:-125.6422.07}"
URL="https://repo1.maven.org/maven2/io/github/webrtc-sdk/android/${VER}/android-${VER}.aar"
DST="$ROOT/.webrtc-sdk"
AAR="$DST/webrtc-${VER}.aar"
OUT="$DST/x"

if [[ -f "$OUT/classes.jar" && -f "$OUT/jni/arm64-v8a/libjingle_peerconnection_so.so" ]]; then
  echo "==> SDK 已就绪：$OUT"
  exit 0
fi

mkdir -p "$DST" "$OUT"
if [[ ! -f "$AAR" ]]; then
  echo "==> 下载 $URL"
  curl -fL --retry 3 -o "$AAR" "$URL"
fi

echo "==> 解出 classes.jar 与 arm64 运行库"
python3 - "$AAR" "$OUT" <<'PY'
import sys, zipfile, os
aar, out = sys.argv[1], sys.argv[2]
os.makedirs(out, exist_ok=True)
with zipfile.ZipFile(aar) as z:
    z.extract("classes.jar", out)
    for name in z.namelist():
        if name.endswith("arm64-v8a/libjingle_peerconnection_so.so"):
            target = os.path.join(out, name)
            os.makedirs(os.path.dirname(target), exist_ok=True)
            with open(target, "wb") as f:
                f.write(z.read(name))
            print("   ", name, os.path.getsize(target), "bytes")
PY

echo "==> 完成：$(du -sh "$OUT" | cut -f1)"
