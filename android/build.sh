#!/usr/bin/env bash
set -euo pipefail
set +x
umask 077
here=$(cd -- "$(dirname -- "$0")" && pwd)
project=$(dirname "$here")
root="$project/build/android"
apk="$project/out/v2/TapSkip-Android-debug.apk"
# Override these for your local Android SDK/Build Tools.
tools=${ANDROID_BUILD_TOOLS:-$HOME/Android/Sdk/build-tools/34.0.0}
platform=${ANDROID_JAR:-$HOME/Android/Sdk/platforms/android-34/android.jar}
mkdir -p "$root" "$(dirname "$apk")"
work=$(mktemp -d "$root/work-XXXXXXXX")
mkdir "$work/classes" "$work/tests"
javac --release 8 -encoding UTF-8 -d "$work/tests" "$here/src/Origin.java" \
    "$here/src/AvcPacket.java" "$here/src/FrameGate.java" "$here/src/InputLease.java" "$here/src/WheelGesture.java" "$here/src/TextEdit.java" "$here/test/OriginTest.java" "$here/test/AvcTest.java" "$here/test/InputLeaseTest.java" "$here/test/WheelGestureTest.java" "$here/test/TextEditTest.java"
java -ea -cp "$work/tests" app.tapskip.demo.OriginTest
java -ea -cp "$work/tests" app.tapskip.demo.AvcTest
java -ea -cp "$work/tests" app.tapskip.demo.InputLeaseTest
java -ea -cp "$work/tests" app.tapskip.demo.WheelGestureTest
java -ea -cp "$work/tests" app.tapskip.demo.TextEditTest
node --check "$here/assets/bridge.js"
javac --release 8 -classpath "$platform" -encoding UTF-8 -d "$work/classes" "$here"/src/*.java
jar cf "$work/app.jar" -C "$work/classes" .
"$tools/d8" --min-api 29 --lib "$platform" --output "$work" "$work/app.jar"
"$tools/aapt2" compile --dir "$here/res" -o "$work/res.zip"
"$tools/aapt2" link -I "$platform" --manifest "$here/AndroidManifest.xml" \
    "$work/res.zip" -A "$here/assets" -o "$work/app.apk"
zip -q -j "$work/app.apk" "$work/classes.dex"
"$tools/zipalign" -f 4 "$work/app.apk" "$work/aligned.apk"

# Per-project local debug signing only. Pass the random password by file, never argv.
key="$root/tapskip-debug.p12"
pass="$root/tapskip-debug.pass"
if [[ ! -e "$key" && ! -e "$pass" ]]; then
    openssl rand -hex 32 > "$pass"
    keytool -genkeypair -keystore "$key" -storetype PKCS12 -storepass:file "$pass" \
        -alias tapskip-debug -keyalg RSA -keysize 2048 -validity 365 -dname 'CN=TapSkip Local Debug'
fi
"$tools/apksigner" sign --ks "$key" --ks-pass "file:$pass" --ks-key-alias tapskip-debug \
    --v4-signing-enabled false --out "$work/signed.apk" "$work/aligned.apk"
"$tools/apksigner" verify --verbose "$work/signed.apk"
"$tools/zipalign" -c 4 "$work/signed.apk"
"$tools/aapt2" dump badging "$work/signed.apk"
mv -f "$work/signed.apk" "$apk"
sha256sum "$apk"
