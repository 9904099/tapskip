#!/usr/bin/env bash
# 手工构建被控/控制一体 APK：aapt2 -> javac -> d8 -> zipalign -> apksigner
# 不依赖 Gradle / Maven，也不需要 Android Studio。
#
# APK_OUT 可覆盖输出文件名，例如 APK_OUT=PadRelay-local.apk bash build-apk.sh
set -euo pipefail
umask 077

HERE="$(cd "$(dirname "$0")" && pwd)"
SDK_ROOT="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
JAVA_HOME_DIR="${JAVA_HOME:-}"
EXE=""
CLASSPATH_SEP=":"
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) EXE=".exe"; CLASSPATH_SEP=";" ;;
esac

if [[ -n "${ANDROID_BUILD_HOME:-}" ]]; then
  # 保留已有的离线工具目录布局。
  JAVA_HOME_DIR="${JAVA_HOME_DIR:-$(find "$ANDROID_BUILD_HOME/x-jdk" -maxdepth 1 -type d -name 'jdk-*' -print -quit)}"
  BT="$(find "$ANDROID_BUILD_HOME/x-bt" -maxdepth 1 -type d -name 'android-*' -print -quit)"
  ANDROID_JAR="$(find "$ANDROID_BUILD_HOME/x-platform" -type f -name android.jar -print -quit)"
else
  : "${SDK_ROOT:?请设置 ANDROID_HOME，指向已安装的 Android SDK}"
  BT="$SDK_ROOT/build-tools/${ANDROID_BUILD_TOOLS_VERSION:-34.0.0}"
  ANDROID_JAR="$SDK_ROOT/platforms/android-34/android.jar"
fi

JAVA_BIN="${JAVA_HOME_DIR:+$JAVA_HOME_DIR/bin/}"
JAVAC="${JAVA_BIN}javac$EXE"
KEYTOOL="${JAVA_BIN}keytool$EXE"
JAVA="${JAVA_BIN}java$EXE"
AAPT2="$BT/aapt2$EXE"
ZIPALIGN="$BT/zipalign$EXE"
D8_JAR="$BT/lib/d8.jar"
APKSIGNER_JAR="$BT/lib/apksigner.jar"
[[ -f "$D8_JAR" ]] || D8_JAR="$BT/lib/r8.jar"

for p in "$JAVAC" "$KEYTOOL" "$JAVA"; do
  command -v "$p" >/dev/null || { echo "缺少工具: $p" >&2; exit 1; }
done
for p in "$AAPT2" "$ZIPALIGN" "$ANDROID_JAR" "$D8_JAR" "$APKSIGNER_JAR"; do
  [[ -f "$p" ]] || { echo "缺少工具: $p" >&2; exit 1; }
done

# 版本号唯一来源：AndroidManifest.xml（避免脚本里的硬编码和清单不同步）
VER=$(sed -n 's/.*android:versionName="\([^"]*\)".*/\1/p' "$HERE/AndroidManifest.xml" | head -1)
CODE=$(sed -n 's/.*android:versionCode="\([^"]*\)".*/\1/p' "$HERE/AndroidManifest.xml" | head -1)
[[ -n "$VER" && -n "$CODE" ]] || { echo "无法从 AndroidManifest.xml 读取版本" >&2; exit 1; }
APK_OUT="${APK_OUT:-PadRelay.apk}"
MIN_SDK="${MIN_SDK:-23}"
echo "==> building PadRelay v$VER (code $CODE) minSdk=$MIN_SDK -> $APK_OUT"

OUT="$HERE/build"
# 签名密钥放在 build/ 之外，避免每次重建都换签名导致 install -r 失败
KSDIR="$HERE/.keystore"
mkdir -p "$KSDIR"
KS="${PADRELAY_KEYSTORE:-$KSDIR/debug.keystore}"
KS_PASS_FILE="${PADRELAY_KEYSTORE_PASS_FILE:-$KSDIR/keystore.pass}"
rm -rf "$OUT"
mkdir -p "$OUT/classes" "$OUT/dex" "$OUT/gen"

echo "[1/7] aapt2 compile"
"$AAPT2" compile --dir "$HERE/res" -o "$OUT/compiled.flata"

echo "[2/7] aapt2 link"
"$AAPT2" link -o "$OUT/base.apk" \
  -I "$ANDROID_JAR" \
  --manifest "$HERE/AndroidManifest.xml" \
  -R "$OUT/compiled.flata" \
  --auto-add-overlay \
  --java "$OUT/gen" \
  --min-sdk-version "$MIN_SDK" --target-sdk-version 34 \
  --version-code "$CODE" --version-name "$VER"

echo "[3/7] javac"
# WebRTC SDK（org.webrtc）：classes.jar 参与编译，arm64 的 .so 打包进 APK
SDK="$HERE/../.webrtc-sdk/x"
SDK_JAR="$SDK/classes.jar"
SDK_SO="$SDK/jni/arm64-v8a/libjingle_peerconnection_so.so"
for p in "$SDK_JAR" "$SDK_SO"; do
  [[ -f "$p" ]] || { echo "缺少 WebRTC SDK: $p（请先运行 android/fetch-webrtc.sh）" >&2; exit 1; }
done
mapfile -d '' -t SRCS < <(find "$HERE/src" "$OUT/gen" -name '*.java' -print0)
tool_path() {
  if [[ "$EXE" == .exe ]]; then cygpath -w "$1"; else printf '%s' "$1"; fi
}
CP="$(tool_path "$ANDROID_JAR")$CLASSPATH_SEP$(tool_path "$SDK_JAR")"
if ! JAVA_TOOL_OPTIONS="-Dfile.encoding=UTF-8" "$JAVAC" -nowarn -source 11 -target 11 \
    -classpath "$CP" -d "$OUT/classes" "${SRCS[@]}" > "$OUT/javac.log" 2>&1; then
  cat "$OUT/javac.log"
  exit 1
fi

echo "[4/7] d8 (class -> dex)"
mapfile -d '' -t CLASSES < <(find "$OUT/classes" -name '*.class' -print0)
"$JAVA" -cp "$D8_JAR" com.android.tools.r8.D8 \
  --lib "$ANDROID_JAR" --min-api "$MIN_SDK" --output "$OUT/dex" "${CLASSES[@]}" "$SDK_JAR"

echo "[5/7] 合并 dex 与 so 到 APK"
python3 - "$OUT/base.apk" "$OUT/dex/classes.dex" "$SDK_SO" <<'PY'
import sys, zipfile, shutil
apk, dex, so = sys.argv[1], sys.argv[2], sys.argv[3]
tmp = apk + ".tmp"
with zipfile.ZipFile(apk, "r") as zin, zipfile.ZipFile(tmp, "w") as zout:
    for item in zin.infolist():
        zout.writestr(item, zin.read(item.filename))
    zout.write(dex, "classes.dex", compress_type=zipfile.ZIP_DEFLATED)
    # 原生库必须不压缩且 4K 对齐（zipalign -p 会处理对齐）
    with open(so, "rb") as f:
        zout.writestr("lib/arm64-v8a/libjingle_peerconnection_so.so", f.read(),
                      compress_type=zipfile.ZIP_STORED)
shutil.move(tmp, apk)
PY

echo "[6/7] zipalign"
"$ZIPALIGN" -f -p 4 "$OUT/base.apk" "$OUT/aligned.apk"

echo "[7/7] 签名"
if [[ ! -f "$KS" ]]; then
  python3 -c 'import secrets; print(secrets.token_hex(16))' > "$KS_PASS_FILE"
  "$KEYTOOL" -genkeypair -keystore "$KS" -alias padrelay \
    -keyalg RSA -keysize 2048 -validity 10000 \
    -storepass:file "$KS_PASS_FILE" -keypass:file "$KS_PASS_FILE" \
    -dname "CN=PadRelay Local Build"
fi
# Android 6.0 需要 APK v1 签名。
"$JAVA" -jar "$APKSIGNER_JAR" sign \
  --ks "$KS" \
  --ks-pass "file:$(tool_path "$KS_PASS_FILE")" \
  --min-sdk-version "$MIN_SDK" \
  --out "$HERE/$APK_OUT" "$OUT/aligned.apk"
"$JAVA" -jar "$APKSIGNER_JAR" verify "$HERE/$APK_OUT" >/dev/null
echo "OK -> $HERE/$APK_OUT"
