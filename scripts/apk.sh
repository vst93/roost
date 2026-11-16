#!/usr/bin/env bash
# apk.sh — an installable roost APK, without Gradle, without the NDK, without
# androidx (docs/M9-D2.md).
#
#   ./scripts/apk.sh            # build dist/android/roost-<version>.apk
#   ./scripts/apk.sh test       # run the JVM test for the asset server
#   ./scripts/apk.sh check      # print the toolchain it found, then stop
#   ./scripts/apk.sh --debug    # also keep the intermediate classes/dex
#
# What it does: builds the web bundle (asuka build -p web, the same output
# ./scripts/dist.sh web produces), compiles two Java files against android.jar,
# dexes them with d8, packs the bundle into assets/www with aapt2, aligns and
# signs with a throwaway key. No native code, so one APK serves every ABI.
#
# Nothing here installs anything or writes outside the repo: the signing key is
# generated into the build directory on first use and is never published as
# anything but a debug key.
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
src="$repo/mobile/android"
build="$repo/build/apk"
out="$repo/dist/android"

say() { printf 'apk: %s\n' "$*"; }
die() {
	printf 'apk: %s\n' "$*" >&2
	exit 1
}
have() { command -v "$1" >/dev/null 2>&1; }
# asuka may be installed by scripts/asuka-cli.sh into GOBIN, which is not always
# on PATH (dist.sh has the same line); this only fixes PATH for this script's own
# subprocesses, and only makes apk.sh work from a checkout that never exported it.
command -v asuka >/dev/null 2>&1 || export PATH="${GOBIN:-$HOME/go/bin}:$PATH"

sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
[ -n "$sdk" ] || die "no Android SDK: export ANDROID_HOME (e.g. ~/opt/android-sdk, see docs/DIST.md)"
[ -d "$sdk" ] || die "ANDROID_HOME=$sdk is not a directory"

newest() { # newest <dir> <glob-prefix>
	# Preview platform packages sort above the stable ones (the GitHub runner
	# image carries android-37.2-beta3, and `sort -V` puts it first), which made
	# the shipping APK depend on which beta the image happened to ship. A beta
	# jar compiles fine against --target-sdk-version 35, but "the APK was built
	# with a beta of a platform we do not target" is not a reproducible story.
	find "$1" -maxdepth 1 -mindepth 1 -type d -name "${2}*" 2>/dev/null |
		grep -vE -- '-(beta|alpha|preview|rc)[0-9]*$' |
		sort -V | tail -1
}

platform=$(newest "$sdk/platforms" android-)
btools=$(newest "$sdk/build-tools" "")
[ -n "$platform" ] || die "no platform under $sdk/platforms (sdkmanager 'platforms;android-35')"
[ -n "$btools" ] || die "no build-tools under $sdk/build-tools (sdkmanager 'build-tools;35.0.1')"

androidjar="$platform/android.jar"
aapt2="$btools/aapt2"
d8="$btools/d8"
zipalign="$btools/zipalign"
apksigner="$btools/apksigner"
for tool in "$androidjar" "$aapt2" "$d8" "$zipalign" "$apksigner"; do
	[ -e "$tool" ] || die "missing ${tool#$sdk/} in the SDK"
done
have javac || die "no javac: a JDK 17 is enough (JAVA_HOME=$JAVA_HOME)"
have keytool || die "no keytool: it ships with a JDK"
have unzip || die "no unzip"
have zip || die "no zip"

version=$(sed -n 's/.*"version"[ \t]*:[ \t]*"\([0-9A-Za-z.+-]*\)".*/\1/p' "$repo/app/asuka.json" 2>/dev/null | head -1)
version=${version:-0.0.1}
debug=0

for arg in "$@"; do
	case "$arg" in
	--debug) debug=1 ;;
	esac
done

check() {
	say "SDK       $sdk"
	say "platform  ${platform#$sdk/}/android.jar"
	say "tools     ${btools#$sdk/} (aapt2, d8, zipalign, apksigner)"
	say "java      $(javac -version 2>&1)  ($(command -v javac))"
	say "version   $version"
}

# --- test: the asset server, on this JVM, against the real web build ---------

run_test() {
	local web="${1:-$repo/dist/web}"
	[ -d "$web" ] || die "no web build at $web: run ./scripts/dist.sh web first"
	local classes="$build/test-classes"
	rm -rf "$classes" && mkdir -p "$classes"
	javac -d "$classes" "$src/java/dev/vst93/roost/AssetServer.java" "$src/test/AssetServerTest.java"
	java -cp "$classes" AssetServerTest "$web"
}

case "${1:-}" in
check)
	check
	exit 0
	;;
test)
	run_test "${2:-}"
	exit 0
	;;
esac

check

# --- 1. the web bundle, exactly what dist/web serves -------------------------

stage="$build/web"
say "building the web bundle (asuka build -p web)"
rm -rf "$stage"
(cd "$repo/app" && asuka build -p web -o "$stage" >/dev/null)
web="$stage/web"
[ -d "$web" ] || die "asuka did not produce $web"
[ -f "$web/index.html" ] || die "the web bundle has no index.html"

# The packaging step is assets/www, so keep a copy of the tested tree and run
# the JVM test against it before anything is signed.
assets="$build/assets"
rm -rf "$assets"
mkdir -p "$assets"
cp -r "$web" "$assets/www"
# The .gz twins and _headers are for a static host: this server does no
# content-encoding negotiation, so they would only make the APK bigger.
find "$assets/www" -name '*.gz' -delete
rm -f "$assets/www/_headers"
say "assets/www: $(find "$assets/www" -type f | wc -l) files, $(du -sh "$assets/www" | cut -f1)"
say "asset server test:"
run_test "$assets/www" | tail -n 3 | sed 's/^/  /'

# --- 2. Java -> class -> dex ------------------------------------------------

classes="$build/classes"
mkdir -p "$classes" "$build/dex"
say "javac"
# core-lambda-stubs.jar is what makes lambdas work when compiling against
# android.jar: the platform has java.lang.invoke, but LambdaMetafactory is
# desugared by d8, so the stub file stands in at compile time.
log="$build/javac.log"
if ! javac -source 8 -target 8 -bootclasspath "$androidjar:$btools/core-lambda-stubs.jar" \
	-d "$classes" \
	"$src/java/dev/vst93/roost/AssetServer.java" \
	"$src/java/dev/vst93/roost/MainActivity.java" >"$log" 2>&1; then
	sed 's/^/  /' "$log"
	die "javac failed"
fi
grep -v 'bootstrap class path\|^警告\|warning: \[options\]\|个警告\|1 warning\|deprecat' "$log" | sed 's/^/  /' || true
[ -f "$classes/dev/vst93/roost/MainActivity.class" ] || die "javac produced no MainActivity.class"

say "d8"
mapfile -t classfiles < <(find "$classes" -name '*.class')
"$d8" --lib "$androidjar" --min-api 26 --output "$build/dex" "${classfiles[@]}" 2>&1 | sed 's/^/  /' || true
[ -f "$build/dex/classes.dex" ] || die "d8 produced no classes.dex"
say "classes.dex: $(stat -c %s "$build/dex/classes.dex") bytes"

# --- 3. resources + dex + assets -> apk -------------------------------------

base="$build/base.apk"
say "aapt2 compile res"
rm -rf "$build/res"
mkdir -p "$build/res"
"$aapt2" compile --dir "$src/res" -o "$build/res.zip"

say "aapt2 link"
"$aapt2" link \
	-o "$base" \
	-I "$androidjar" \
	--manifest "$src/AndroidManifest.xml" \
	"$build/res.zip" \
	-A "$assets" \
	--min-sdk-version 26 \
	--target-sdk-version 35 \
	--version-code "$(date +%Y%m%d)" \
	--version-name "$version" \
	--no-version-vectors
[ -f "$base" ] || die "aapt2 produced no apk"

pad="$build/padded.apk"
cp "$base" "$pad"
(cd "$build/dex" && zip -q "$pad" classes.dex)
say "packed: $(stat -c %s "$pad") bytes before alignment"

aligned="$build/aligned.apk"
"$zipalign" -f -p 4 "$pad" "$aligned"

# --- 4. sign with a throwaway key ------------------------------------------

ks="$build/roost-debug.keystore"
if [ ! -f "$ks" ]; then
	say "generating a throwaway signing key (build/roost-debug.keystore)"
	keytool -genkeypair -keystore "$ks" -storepass roostandroid -keypass roostandroid \
		-alias roost -keyalg RSA -keysize 2048 -validity 10000 \
		-dname "CN=roost debug, O=roost, C=IT" >/dev/null 2>&1
	built_key=1
fi

mkdir -p "$out"
apk="$out/roost-$version.apk"
rm -f "$apk"
"$apksigner" sign \
	--ks "$ks" --ks-pass pass:roostandroid --key-pass pass:roostandroid --ks-key-alias roost \
	--min-sdk-version 26 --max-sdk-version 35 \
	--out "$apk" "$aligned"

# --- 5. say what it actually is --------------------------------------------

say "verifying"
"$apksigner" verify --verbose --print-certs "$apk" 2>&1 | sed -n '1,6p' | sed 's/^/  /'
say "package:"
"$aapt2" dump badging "$apk" 2>/dev/null | sed -n '1,6p' | sed 's/^/  /'
say "contents:"
unzip -l "$apk" | grep -E 'classes.dex|index.html|\.wasm$|AndroidManifest' | sed 's/^/  /'
say "apk: $apk ($(du -h "$apk" | cut -f1), $(stat -c %s "$apk") bytes)"
say "install (USB debugging on, phone plugged in):"
say "  adb install -r $apk"
say "then point the app's Hub panel at a hub this phone can reach, e.g. on the desk machine:"
say "  roostd serve --listen 0.0.0.0:7799 --allow-non-loopback \\"
say "    --allow-origin http://127.0.0.1:47810"

if [ "$debug" != 1 ]; then
	rm -rf "$build/classes" "$build/dex" "$build/base.apk" "$build/padded.apk" "$build/aligned.apk" "$build/res.zip"
fi
