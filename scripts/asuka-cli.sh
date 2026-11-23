#!/usr/bin/env bash
# asuka-cli.sh — install the asuka CLI that builds this repository's app.
#
# The app in app/ is an Asuka-language app, so the CLI is a build tool, not a Go
# dependency: nothing in go.mod names asuka any more (v0.2 moved the whole UI out
# of Go). This script is how a machine — a laptop or a CI runner — gets the exact
# CLI the app was written for, without touching the asuka line that may already be
# on PATH (v0.1.x is a different, incompatible tool).
#
#   ./scripts/asuka-cli.sh                 # v0.2.12 into $HOME/go/bin/asuka
#   ./scripts/asuka-cli.sh v0.2.10         # any version
#   GOBIN=/tmp/asuka-v0212 ./scripts/asuka-cli.sh
#   ASUKA_CLI_GOPROXY="$(go env GOPROXY)" ./scripts/asuka-cli.sh   # cold cache (CI)
#
# Two CLIs coexist on purpose (docs/M185-A7.md): the web build needs v0.2.10,
# because v0.2.12 mishandles a list of structs in the wasm backend and
# every second row of the hub's session list reads as blank. `--as NAME` installs
# under a second name so one GOBIN can hold both:
#
#   ./scripts/asuka-cli.sh                  # v0.2.12 → $GOBIN/asuka        (desktop)
#   ./scripts/asuka-cli.sh v0.2.10 --as asuka-web   # → $GOBIN/asuka-web   (web/apk)
#
# dist.sh and apk.sh resolve both from this file's own constants; nothing on PATH
# has to be the pinned one.
#
# Two paths, and the order matters:
#
#   1. the module is already in the module cache → copy it out, make it writable
#      and `go install ./cmd/asuka` with GOPROXY=off. No network: this is the
#      path a developer's machine takes, and it cannot silently install a
#      different build than the one that is cached.
#   2. it is not → `go mod download <module>@<version>` (which fills the cache
#      without editing go.mod) and then path 1.
#
# v0.1.x needed a source patch on Linux (internal/devtunnel called
# syscall.SO_REUSEPORT, which Go's syscall does not define on linux). v0.2 has no
# internal/devtunnel, so the patch is applied only when the file is there — it is
# kept so `./scripts/asuka-cli.sh v0.1.1` still works for the old line.
#
# Nothing is written outside the temp dir and $GOBIN. No proxy is exported: D0
# rule 2 says a proxy is a prefix on one command, and ASUKA_CLI_GOPROXY is how a
# caller passes its own.
set -euo pipefail

VER="v0.2.12"
AS="asuka"
while [ $# -gt 0 ]; do
	case "$1" in
	--as)
		[ $# -ge 2 ] || { echo "asuka-cli: --as needs a name" >&2; exit 2; }
		AS=$2
		shift 2
		;;
	--as=*)
		AS=${1#--as=}
		shift
		;;
	-*)
		echo "asuka-cli: unknown flag $1" >&2
		exit 2
		;;
	*)
		VER=$1
		shift
		;;
	esac
done
case $AS in
'' | */* | . | ..) echo "asuka-cli: --as must be a bare file name, got '$AS'" >&2; exit 2 ;;
esac
MODULE="github.com/egoist/asuka"
GOBIN="${GOBIN:-$HOME/go/bin}"
GOOS_TARGET="$(go env GOOS)"
GOPROXY_FOR_FETCH="${ASUKA_CLI_GOPROXY:-off}"

src="$(go env GOMODCACHE)/${MODULE}@${VER}"

if [ ! -d "$src" ]; then
	echo "asuka-cli: ${MODULE}@${VER} not in the module cache; fetching it" >&2
	if ! GOPROXY="$GOPROXY_FOR_FETCH" GOFLAGS=-mod=mod go mod download "${MODULE}@${VER}" 2>/dev/null; then
		echo "asuka-cli: could not fetch ${MODULE}@${VER}" >&2
		echo "asuka-cli: run it with a proxy, e.g." >&2
		echo "asuka-cli:   ASUKA_CLI_GOPROXY=\"\$(go env GOPROXY)\" $0 $VER" >&2
		exit 2
	fi
fi

if [ ! -d "$src" ]; then
	echo "asuka-cli: ${src} still missing after the fetch" >&2
	exit 2
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp -R "$src" "$work/asuka"
chmod -R u+w "$work/asuka"
cd "$work/asuka"

# v0.1.x only: listen_unix.go has `//go:build unix` and calls
# syscall.SetsockoptInt(..., syscall.SO_REUSEPORT, 1), which does not exist in
# Go's syscall on linux. v0.2 has no such file, and the test below keeps this
# from being a silent no-op that hides a future rename.
if [ -f internal/devtunnel/listen_unix.go ] && [ "$GOOS_TARGET" = "linux" ]; then
	# listen_unix.go: everything unix except linux (linux gets x/sys/unix).
	sed -i 's|^//go:build unix$|//go:build unix \&\& !linux|' internal/devtunnel/listen_unix.go
	cat >internal/devtunnel/listen_linux.go <<'GO'
//go:build linux

package devtunnel

import (
	"context"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// listenShared listens on addr with SO_REUSEPORT (see listen_unix.go);
// syscall has no SO_REUSEPORT on linux, x/sys/unix does.
func listenShared(addr string) (net.Listener, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
		})
		if err != nil {
			return err
		}
		return serr
	}}
	return lc.Listen(context.Background(), "tcp", addr)
}
GO
fi

# GOPROXY=off by default: this build must not need the network, and it must not
# pick up whatever proxy the developer has in the environment (D0 rule 2). The
# price is that asuka's own build deps (x/sys, x/tools) have to be in the module
# cache already — the `go mod download` above brings the module, not its deps, so
# a cold machine passes ASUKA_CLI_GOPROXY and lets this step resolve them.
# Build in isolation: go install always names its output `asuka`. Installing
# there first and then renaming it to asuka-web would destroy the desktop CLI.
# A failed build must also leave either installed version intact.
GOPROXY="$GOPROXY_FOR_FETCH" GOFLAGS=-mod=mod GOBIN="$work/bin" go install ./cmd/asuka
mkdir -p "$GOBIN"
mv -f "$work/bin/asuka" "$GOBIN/$AS"
# The CLI has no --version (it prints its usage instead), so say what we asked for.
echo "asuka-cli: installed asuka $VER -> $GOBIN/$AS"
