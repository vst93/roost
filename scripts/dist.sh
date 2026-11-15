#!/usr/bin/env bash
# dist.sh — the release artifacts, one platform at a time.
#
#   ./scripts/dist.sh precheck     # cross-compile every target (no packaging)
#   ./scripts/dist.sh roostd       # roostd (the hub + CLI) for every desktop, and SHA256SUMS
#   ./scripts/dist.sh windows      # a folder with roost.exe (+ .zip)
#   ./scripts/dist.sh mac          # a universal .app (arm64 + x86_64)
#   ./scripts/dist.sh linux        # the .tar.gz and the Flatpak manifest
#   ./scripts/dist.sh web          # a static site in app/dist/web
#   ./scripts/dist.sh android      # an .apk — needs the Android SDK (no NDK: see apk.sh)
#
# Flags: --out <dir>   where artifacts land (default: dist/)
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
out="$repo/dist"
platform=""
arch=""
unsigned=0
shimdir=""
unsigned_built=0

usage() { sed -n '2,12p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }

while [ $# -gt 0 ]; do
	case "$1" in
	-o | --out)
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
	hit=$(find "$1" -name "$2" -print -quit)
	[ -n "$hit" ] || die "expected $2 under $1 after the build"
	printf '%s' "$hit"
}

artifacts() { # artifacts <dir> → prints every file, with sizes
	find "$1" -maxdepth 3 -type f \( -name 'roost*' -o -name '*.tar.gz' -o -name '*.zip' \) -printf '  %-58p %8s bytes\n' | sort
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
	say "zip: $zip ($(stat -c %s "$zip") bytes)"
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
	build web
	local dst="$out/web"
	rm -rf "$dst"
	mkdir -p "$dst"
	cp -r "$stage/web"/. "$dst"/
	say "web:"
	find "$dst" -maxdepth 1 -type f -printf '  %-58p %8s bytes\n' | sort
	rm -rf "$stage"
}

build_android() {
	if [ -z "${ANDROID_HOME:-}${ANDROID_SDK_ROOT:-}" ]; then
		die "no Android SDK: install Android Studio, or export ANDROID_HOME (see docs/DIST.md)"
	fi
	# asuka's android target is a Play .aab through gomobile, which needs the
	# NDK. Without one (the common case for a Linux box with just the SDK),
	# fall through to the WebView APK: it is the mobile client either way, and
	# it is the one that can be installed (docs/M9-D2.md).
	if [ ! -d "${ANDROID_HOME:-$ANDROID_SDK_ROOT}/ndk" ]; then
		say "no NDK under the SDK: building the WebView APK (scripts/apk.sh)"
		say "the Play .aab needs the NDK: sdkmanager 'ndk;27.0.12077973'"
		exec "$repo/scripts/apk.sh"
	fi
	build android
	say "android:"
	find "$stage" -maxdepth 2 -type f -printf '  %-58p %8s bytes\n' | sort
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
	(cd "$dst" && sha256sum -- */*.{tar.gz,zip} >"$sums")
	say "roostd $ver:"
	find "$dst" -type f -printf '  %-64p %9s bytes\n' | sort
	if have file; then
		file "$dst"/*/roostd* | sed 's/^/  /'
	fi
}

mkdir -p "$out"
case "$platform" in
"" | precheck) precheck ;;
windows) precheck && build_windows ;;
mac) precheck && build_mac ;;
linux) precheck && build_linux ;;
web) build_web ;;
android) precheck && build_android ;;
roostd) precheck && build_roostd ;;
*)
	echo "dist.sh: unknown platform $platform" >&2
	usage >&2
	exit 2
	;;
esac
