#!/usr/bin/env bash
# apk.sh — an installable roost APK, without Gradle, without the NDK, without
# androidx (docs/M9-D2.md).
#
#   ./scripts/apk.sh            # build dist/android/roost-<version>.apk
#   ./scripts/apk.sh test       # run the JVM test for the asset server
#   ./scripts/apk.sh check      # print the toolchain it found, then stop
#   ./scripts/apk.sh --debug    # also keep the intermediate classes/dex
#   ./scripts/apk.sh --out DIR  # put the APK in DIR (-o also works)
#                              relative to the caller's working directory
#
# What it does: builds the web bundle (asuka build -p web, the same output
# ./scripts/dist.sh web produces), compiles two Java files against android.jar,
# dexes them with d8, packs the bundle into assets/www with aapt2, aligns and
# signs with a throwaway key. No native code, so one APK serves every ABI.
#
# Nothing here installs anything. Build intermediates and the signing key stay
# in the repo; --out only chooses where the final APK lands. The key is generated
# on first use and is never published as anything but a debug key.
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

# Parse output options before looking for a toolchain. Preserve the existing
# `check` and `test [web-directory]` positional commands.
debug=0
args=()
while [ $# -gt 0 ]; do
	case "$1" in
	-o | --out)
		if [ $# -lt 2 ] || [ -z "$2" ] || [[ "$2" == -* ]]; then
			printf 'apk.sh: %s requires a directory\n' "$1" >&2
			exit 2
		fi
		out=$2
		shift 2
		;;
	--debug) debug=1; shift ;;
	-h | --help)
		sed -n '2,10p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*) args+=("$1"); shift ;;
	esac
done
set -- "${args[@]}"
case "${1:-}" in
"" | check | test) ;;
*) printf 'apk.sh: unknown argument %s\n' "$1" >&2; exit 2 ;;
esac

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

# Asuka v0.2 moved the app's metadata from asuka.json to asuka.toml (M170-R1
# deleted the JSON). Read the TOML first and fall back to the old JSON so a
# checkout from before the rewrite still names its APK the same way.
version=$(sed -n 's/^[ \t]*version[ \t]*=[ \t]*"\([0-9A-Za-z.+-]*\)".*/\1/p' "$repo/app/asuka.toml" 2>/dev/null | head -1)
if [ -z "$version" ]; then
	version=$(sed -n 's/.*"version"[ \t]*:[ \t]*"\([0-9A-Za-z.+-]*\)".*/\1/p' "$repo/app/asuka.json" 2>/dev/null | head -1)
fi
version=${version:-0.0.1}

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

# The APK embeds the web bundle, so it must be built with the same pinned CLI as
# dist.sh web: v0.2.11+ mishandles a list of structs in the wasm backend, so the
# session list reads as half-empty (docs/M185-A7.md). One constant, read here.
ASUKA_WEB_VERSION=v0.2.10
webcli="${ASUKA_WEB_BIN:-}"
if [ -z "$webcli" ]; then
	if [ -x "${GOBIN:-$HOME/go/bin}/asuka-web" ]; then
		webcli="${GOBIN:-$HOME/go/bin}/asuka-web"
	else
		webcli=asuka-web
	fi
fi
if ! command -v "$webcli" >/dev/null 2>&1; then
	die "the web bundle needs asuka $ASUKA_WEB_VERSION at '$webcli'
  ./scripts/asuka-cli.sh $ASUKA_WEB_VERSION --as asuka-web
(the desktop build uses v0.2.12; see docs/M185-A7.md for why the web one differs)"
fi
(cd "$repo/app" && "$webcli" build -p web -o "$stage" >/dev/null)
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

source "$repo/scripts/lib/android-bytecode.sh"
android_classes "$src/java" "$build" "$androidjar" "$btools"
android_dex "$build" "$androidjar" "$btools"
say "classes.dex: $(stat -c %s "$build/dex/classes.dex") bytes"

# --- 3. resources + dex + assets -> apk -------------------------------------

base="$build/base.apk"
source "$repo/scripts/lib/android-resources.sh"
android_resources "$src" "$build" "$androidjar" "$btools" "$assets" "$version" "$(date +%Y%m%d)"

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
[ ! -d "$apk" ] || die "APK output is a directory: $apk"
# Keep the previous release until the new one has passed every check. Staging
# beside the destination keeps the final rename on the same filesystem.
apk_stage=$(mktemp -d "$out/.roost-apk-XXXXXX")
trap 'rm -rf "$apk_stage"' EXIT
staged_apk="$apk_stage/roost-$version.apk"
"$apksigner" sign \
	--ks "$ks" --ks-pass pass:roostandroid --key-pass pass:roostandroid --ks-key-alias roost \
	--min-sdk-version 26 --max-sdk-version 35 \
	--v4-signing-enabled false \
	--out "$staged_apk" "$aligned"

# --- 5. check before publishing -------------------------------------------

say "verifying"
"$apksigner" verify --verbose --print-certs "$staged_apk" 2>&1 | sed -n '1,6p' | sed 's/^/  /'
say "package:"
"$aapt2" dump badging "$staged_apk" 2>/dev/null | sed -n '1,6p' | sed 's/^/  /'
say "contents:"
unzip -l "$staged_apk" | grep -E 'classes.dex|index.html|\.wasm$|AndroidManifest' | sed 's/^/  /'
mv -f "$staged_apk" "$apk"
# v4 is only for incremental installs, not the distributed APK. Remove an old
# sidecar after success so it cannot claim to describe the replacement APK.
rm -f "$apk.idsig"
rm -rf "$apk_stage"
trap - EXIT
say "apk: $apk ($(du -h "$apk" | cut -f1), $(stat -c %s "$apk") bytes)"
say "install (USB debugging on, phone plugged in):"
say "  adb install -r $(printf '%q' "$apk")"
say "then point the app's Hub panel at a hub this phone can reach, e.g. on the desk machine:"
say "  roostd serve --listen 0.0.0.0:7799 --allow-non-loopback \\"
say "    --allow-origin http://127.0.0.1:47810"

if [ "$debug" != 1 ]; then
	rm -rf "$build/classes" "$build/dex" "$build/base.apk" "$build/padded.apk" "$build/aligned.apk" "$build/res.zip"
fi
