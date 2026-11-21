#!/usr/bin/env bash
# dist.sh — the release artifacts, one platform at a time.
#
#   ./scripts/dist.sh precheck     # cross-compile every target (no packaging)
#   ./scripts/dist.sh roostd       # roostd (the hub + CLI) for every desktop, and SHA256SUMS
#   ./scripts/dist.sh windows      # a folder with roost.exe (+ .zip)
#   ./scripts/dist.sh mac          # a universal .app (arm64 + x86_64)
#   ./scripts/dist.sh linux        # the .tar.gz and the Flatpak manifest
#   ./scripts/dist.sh web          # a static site in dist/web
#   ./scripts/dist.sh android      # the installable .apk — needs the Android SDK (see apk.sh)
#   ./scripts/dist.sh aab          # a Play upload bundle — needs the NDK *and* an upload key
#   ./scripts/dist.sh verify       # read what is in dist/ and say what it really is
#
# Flags: --out <dir>   relative to caller's directory (default: repo's dist/)
#        --arch <arch> amd64 or arm64, for windows and linux
#        --unsigned    mac: build the .app without codesign (sign it on a Mac)
#
# Everything lands in dist/<platform> at the repo root unless -o is given.
# Nothing here touches the user's machine: no install, no ~/.config writes,
# and the one PATH tweak below lives for a single command (see build_mac).
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# asuka may be installed by scripts/asuka-cli.sh into GOBIN, which is not
# always on PATH; this only fixes PATH for this script's own subprocesses.
command -v asuka >/dev/null 2>&1 || export PATH="${GOBIN:-$HOME/go/bin}:$PATH"

# Two asuka CLIs, on purpose (docs/M185-A7.md). The desktop and the .app are
# built with v0.2.12, whose native backends are correct. The *wasm* backend of
# v0.2.11 and later mishandles a list of structs: every second row of a
# json.decode<SessionPage> reads as blank, so the window's own guard rejects a
# hub that answered 200 with 100 good sessions. v0.2.10 does not. The web bundle
# (and the APK, which embeds it) is therefore built with the older CLI, resolved
# from ASUKA_WEB_VERSION — one constant, checked by
# scripts/smoke/asuka-wasm-json.py, so it cannot drift silently.
ASUKA_WEB_VERSION=v0.2.10
asuka_web_cli() {
	if [ -n "${ASUKA_WEB_BIN:-}" ]; then
		printf '%s' "$ASUKA_WEB_BIN"
		return
	fi
	if [ -x "${GOBIN:-$HOME/go/bin}/asuka-web" ]; then
		printf '%s' "${GOBIN:-$HOME/go/bin}/asuka-web"
		return
	fi
	printf '%s' asuka-web
}

# asuka_web_build <out-dir> [flags...] — asuka build -p web with the pinned CLI.
asuka_web_build() {
	local dst=$1
	shift
	local cli
	cli=$(asuka_web_cli)
	if ! command -v "$cli" >/dev/null 2>&1; then
		die "the web build needs asuka $ASUKA_WEB_VERSION at '$cli'
  ./scripts/asuka-cli.sh $ASUKA_WEB_VERSION --as asuka-web
(the desktop build uses v0.2.12; see docs/M185-A7.md for why the web one differs)"
	fi
	(cd "$repo/app" && "$cli" build -p web -o "$dst" "$@")
}
out="$repo/dist"
platform=""
arch=""
unsigned=0
shimdir=""
unsigned_built=0

usage() { sed -n '2,13p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }

while [ $# -gt 0 ]; do
	case "$1" in
	-o | --out)
		if [ $# -lt 2 ] || [ -z "$2" ] || [[ "$2" == -* ]]; then
			printf 'dist.sh: %s requires a directory\n' "$1" >&2
			exit 2
		fi
		out=$2
		shift 2
		;;
	--arch)
		arch=$2
		shift 2
		;;
	--unsigned)
		unsigned=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	-*)
		echo "dist.sh: unknown flag $1" >&2
		usage >&2
		exit 2
		;;
	*)
		platform=$1
		shift
		;;
	esac
done

have() { command -v "$1" >/dev/null 2>&1; }
say() { printf 'dist: %s\n' "$*"; }
die() {
	printf 'dist: %s\n' "$*" >&2
	exit 1
}

# precheck builds every target from source, so a platform is only packaged once
# the code is known to compile for it. No artifacts, no cgo.
precheck() {
	local failed=0 target os arch
	for target in darwin/arm64 darwin/amd64 windows/amd64 windows/arm64 linux/amd64 linux/arm64 android/arm64; do
		os=${target%/*}
		arch=${target#*/}
		if msg=$(cd "$repo" && CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build ./... 2>&1); then
			say "precheck $os/$arch ok"
		else
			say "precheck $os/$arch FAILED"
			printf '%s\n' "$msg" | sed -n '1,6p' | sed 's/^/    /'
			failed=1
		fi
	done
	[ $failed -eq 0 ] || die "cross-compile failed; fix portability before packaging"
}

# build <asuka platform> [asuka flags...] — runs asuka build into a staging
# directory and prints it. asuka's layout differs by platform (roost.exe at
# <out>/roost, linux at <out>/linux/roost, mac at <out>/roost.app), so every
# caller locates its artifact instead of assuming a path.
stage=""
build() {
	local p=$1
	shift
	stage="$out/.stage-$p"
	rm -rf "$stage"
	(cd "$repo/app" && asuka build -p "$p" -o "$stage" "$@")
}

# find_one <dir> <name> — the single path matching name, or die.
find_one() {
	local hit
	hit=$(find "$1" -name "$2" -print | sed -n '1p')
	[ -n "$hit" ] || die "expected $2 under $1 after the build"
	printf '%s' "$hit"
}

# BSD find (macOS) has neither GNU -printf nor -quit. Pass paths as arguments
# so spaces remain intact; wc reads the file itself on both BSD and GNU hosts.
file_sizes() {
	find "$@" -exec sh -c '
		for path do
			printf "  %-58s %8d bytes\n" "$path" "$(wc -c < "$path")"
		done
	' sh {} + | sort
}

artifacts() { # artifacts <dir> → prints every file, with sizes
	file_sizes "$1" -maxdepth 3 -type f \( -name 'roost*' -o -name '*.tar.gz' -o -name '*.zip' \)
}

sha256_manifest() {
	if have sha256sum; then
		sha256sum -- "$@"
	elif have shasum; then
		shasum -a 256 -- "$@"
	else
		die "need sha256sum or shasum to checksum the roostd archives"
	fi
}

build_windows() {
	local a=${arch:-amd64}
	have zip || die "zip is not installed (needed to bundle the folder)"
	build windows --arch "$a"
	local exe
	exe=$(find_one "$stage" roost.exe)
	local src="$(dirname "$exe")"
	local dst="$out/windows-$a"
	rm -rf "$dst"
	mkdir -p "$dst"
	cp -r "$src"/. "$dst"/
	# The folder is the app; a zip is what people actually download.
	local zip="$out/roost-windows-$a.zip"
	rm -f "$zip"
	(cd "$dst" && zip -qr "$zip" .)
	say "windows/$a:"
	artifacts "$dst"
	say "zip: $zip ($(wc -c < "$zip" | tr -d '[:space:]') bytes)"
	file "$dst/roost.exe" | sed 's/^/  /'
	rm -rf "$stage"
}

# build_mac needs lipo (fat binary) and codesign (ad-hoc signature). Both are
# macOS tools; on Linux apt's llvm-lipo does the same job under another name,
# so the script lends it the name for the duration of this one build. That is a
# build-time convenience, not something roost installs for the user.
build_mac() {
	cleanup_shim() { if [ -n "$shimdir" ]; then rm -rf "$shimdir"; fi; }
	trap cleanup_shim EXIT
	if ! have lipo && have llvm-lipo; then
		shimdir=$(mktemp -d)
		ln -sf "$(command -v llvm-lipo)" "$shimdir/lipo"
		say "no lipo in PATH; lending $(command -v llvm-lipo) the name for this build"
	fi
	# iconutil is macOS's too: app/asuka.json names an icon now, and turning
	# that PNG into the .app's AppIcon.icns is one `iconutil -c icns` call.
	# Without it a Linux build dies at "iconutil: executable file not found",
	# so lend it scripts/icns.py: same .icns layout (PNG entries), same
	# arguments (docs/M35-D4.md).
	if ! have iconutil && have python3; then
		if [ -z "$shimdir" ]; then shimdir=$(mktemp -d); fi
		cat >"$shimdir/iconutil" <<EOF
#!/bin/sh
exec python3 "$repo/scripts/icns.py" "\$@"
EOF
		chmod +x "$shimdir/iconutil"
		say "no iconutil in PATH; using scripts/icns.py as one for this build"
	fi
	if ! have codesign; then
		if [ "$unsigned" != 1 ]; then
			die "no codesign here (it is a macOS tool), so the .app would be unsigned and macOS would refuse it.
     Build on a Mac, or pass --unsigned to get the bundle anyway and sign it there:
       codesign --force --deep -s - dist/mac/roost.app"
		fi
		# A no-op codesign, for --unsigned only: asuka assembles the bundle and
		# then signs it, so nothing comes out unless that step reports success.
		# The result is explicitly unsigned and the warning below says so.
		if [ -z "$shimdir" ]; then shimdir=$(mktemp -d); fi
		printf '#!/bin/sh\nexit 0\n' >"$shimdir/codesign"
		chmod +x "$shimdir/codesign"
		say "--unsigned: skipping the ad-hoc signature (codesign is not here)"
	fi
	if [ -n "$shimdir" ]; then
		PATH="$shimdir:$PATH" build mac "$@"
		cleanup_shim
		trap - EXIT
	else
		build mac "$@"
	fi
	find_one "$stage" roost.app >/dev/null
	local dst="$out/mac"
	rm -rf "$dst"
	mkdir -p "$dst"
	cp -r "$stage"/. "$dst"/
	say "mac:"
	local lipo_bin
	lipo_bin=$(command -v lipo || command -v llvm-lipo || true)
	if [ -n "$lipo_bin" ]; then
		"$lipo_bin" -info "$dst/roost.app/Contents/MacOS/roost" 2>&1 | sed 's/^/  /' || true
	fi
	say "app: $dst/roost.app ($(du -sh "$dst/roost.app" | cut -f1))"
	if ! have codesign; then
		say "WARNING: the .app is UNSIGNED (built with --unsigned)."
		say "         macOS will refuse it until it is signed on a Mac:"
		say "         codesign --force --deep -s - $dst/roost.app"
		unsigned_built=1
	fi
	rm -rf "$stage"
}

build_linux() {
	local a=${arch:-}
	build linux ${a:+--arch "$a"}
	local dst="$out/linux${a:+-$a}"
	rm -rf "$dst"
	mkdir -p "$dst"
	# asuka lays linux out as <out>/linux/<app>; keep the inner level.
	cp -r "$stage/linux"/. "$dst"/
	say "linux:"
	artifacts "$dst"
	rm -rf "$stage"
}

build_web() {
	stage="$out/.stage-web"
	rm -rf "$stage"
	asuka_web_build "$stage"
	local dst="$out/web"
	rm -rf "$dst"
	mkdir -p "$dst"
	cp -r "$stage/web"/. "$dst"/
	say "web:"
	file_sizes "$dst" -maxdepth 1 -type f
	rm -rf "$stage"
}

# Two Android artifacts, and they are not interchangeable:
#
#   .apk  the WebView shell (scripts/apk.sh) — a file you can hand someone and
#         they can install. No NDK, no keystore, no Gradle.
#   .aab  `asuka build -p android`, a Play upload bundle: gomobile + NDK, and
#         it must be signed with an upload key, so nobody can install it from a
#         directory listing. Play-only.
#
# `android` used to fall through to the APK only when the SDK had no NDK, so
# installing an NDK (which v0.1.1's Android support wants) silently turned
# "one command gives me something installable" into "one command dies asking
# for a keystore" (docs/M35-D4.md). Now each artifact has its own verb and
# `android` is always the one that installs.
# verify reads the artifacts and checks the claims docs/DIST.md makes about
# them: a fat Mach-O that really carries both architectures, a PE whose COFF
# machine matches its directory, an APK whose assets hold the web build, six
# roostd archives that match SHA256SUMS. It also answers the question the
# others cannot — is this the *current* build? — by comparing each artifact
# against the newest source that goes into it (docs/DIST.md §8.1). It builds
# nothing, so it is cheap enough to run after every build — and it is why the
# doc no longer drifts.
verify() {
	exec python3 "$repo/scripts/verify-dist.py" --out "$out"
}

build_android() {
	if [ -z "${ANDROID_HOME:-}${ANDROID_SDK_ROOT:-}" ]; then
		die "no Android SDK: install Android Studio, or export ANDROID_HOME (see docs/DIST.md)"
	fi
	say "android: the WebView APK (scripts/apk.sh) — installable, no keystore"
	say "the Play .aab is a separate build: ./scripts/dist.sh aab"
	exec "$repo/scripts/apk.sh" --out "$out/android"
}

build_aab() {
	local sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
	if [ -z "$sdk" ]; then
		die "no Android SDK: install Android Studio, or export ANDROID_HOME (see docs/DIST.md)"
	fi
	[ -d "$sdk/ndk" ] || die "the Play .aab needs the NDK: sdkmanager 'ndk;27.0.12077973' (then ANDROID_HOME=$sdk)"
	if ! grep -q '"keystore"' "$repo/app/asuka.json" 2>/dev/null; then
		die "the Play .aab must be signed: make an upload key once, then name it in app/asuka.json
  keytool -genkeypair -v -keystore upload.jks -alias upload -keyalg RSA -keysize 2048 -validity 10000
  app/asuka.json: \"android\": {\"keystore\": \"upload.jks\", \"keyAlias\": \"upload\"}
  ASUKA_KEYSTORE_PASSWORD=... ./scripts/dist.sh aab
(the installable .apk needs none of this: ./scripts/dist.sh android)"
	fi
	build android
	say "android (Play bundle):"
	file_sizes "$stage" -maxdepth 2 -type f
	rm -rf "$stage"
}

build_roostd() {
	# roostd is the hub and the CLI: the Web build and the phone app are useless
	# without it, and neither can be produced on a phone. Ship it as a plain Go
	# binary for every desktop, with the version stamped in (see `roostd version`).
	local target os arch bin ver sums dst
	ver=$(sed -n 's/^ *"version": *"\([^"]*\)".*/\1/p' "$repo/app/asuka.json" | head -1)
	[ -n "$ver" ] || die "no version in app/asuka.json"
	dst="$out/roostd"
	rm -rf "$dst"
	mkdir -p "$dst"
	for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
		os=${target%/*}
		arch=${target#*/}
		bin=roostd
		[ "$os" = windows ] && bin=roostd.exe
		mkdir -p "$dst/$os-$arch"
		# -trimpath: the binary must not carry this machine's paths.
		# -s -w: no symbol table or DWARF in something people download.
		(cd "$repo" && CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
			-ldflags "-s -w -X main.version=$ver" -o "$dst/$os-$arch/$bin" ./cmd/roostd) \
			|| die "roostd $os/$arch failed to build"
		if [ "$os" = windows ]; then
			have zip || die "zip is not installed (needed for the windows archive)"
			(cd "$dst/$os-$arch" && zip -q "roostd-$ver-$os-$arch.zip" "$bin")
		else
			(cd "$dst/$os-$arch" && tar -czf "roostd-$ver-$os-$arch.tar.gz" "$bin")
		fi
	done
	sums="$dst/SHA256SUMS"
	(cd "$dst" && sha256_manifest */*.{tar.gz,zip} >"$sums")
	say "roostd $ver:"
	file_sizes "$dst" -type f
	if have file; then
		file "$dst"/*/roostd* | sed 's/^/  /'
	fi
}

mkdir -p "$out"
# Builders change directory into app/, the repository, or an archive's input
# folder. Resolve the caller's output root once so every step uses that root.
out=$(cd "$out" && pwd -P)
case "$platform" in
"" | precheck) precheck ;;
windows) precheck && build_windows ;;
mac) precheck && build_mac ;;
linux) precheck && build_linux ;;
web) build_web ;;
android) precheck && build_android ;;
verify) verify ;;
aab) precheck && build_aab ;;
roostd) precheck && build_roostd ;;
*)
	echo "dist.sh: unknown platform $platform" >&2
	usage >&2
	exit 2
	;;
esac
