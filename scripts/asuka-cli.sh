#!/usr/bin/env bash
# asuka-cli.sh — install the asuka CLI locally, working around an upstream
# Linux build break in v0.1.1.
#
# The break (upstream, not ours):
#   asuka@v0.1.1/internal/devtunnel/listen_unix.go has `//go:build unix`
#   and calls syscall.SetsockoptInt(..., syscall.SO_REUSEPORT, 1).
#   Go's `syscall` defines SO_REUSEPORT on aix/darwin/dragonfly/freebsd/
#   netbsd/openbsd/solaris — NOT on linux (it lives in x/sys/unix there).
#   So `go install github.com/egoist/asuka/cmd/asuka@v0.1.1` fails on Linux:
#     internal/devtunnel/listen_unix.go:19:70: undefined: syscall.SO_REUSEPORT
#   The library packages roost imports (app/ui/ops/signal/uitest/host/fake/
#   colors/fonts) do not include internal/devtunnel, so `go build ./...` in
#   this repo is unaffected; only the CLI binary is.
#
# What this script does: copies the module out of the module cache into a
# temp dir, splits listen_unix.go by GOOS (linux: x/sys/unix, which asuka
# already requires), builds cmd/asuka from that copy into $GOBIN.
# Nothing is written outside the temp dir and $GOBIN; no proxy is set here
# (D0 rule 2 — set http_proxy/https_proxy per command when the module cache
# is cold, e.g. `http_proxy=… ./scripts/asuka-cli.sh`).
#
#   ./scripts/asuka-cli.sh            # v0.1.1 into $HOME/go/bin
#   ./scripts/asuka-cli.sh v0.1.0     # any version already in the cache
#   GOBIN=/tmp/bin ./scripts/asuka-cli.sh
set -euo pipefail

VER="${1:-v0.1.1}"
GOBIN="${GOBIN:-$HOME/go/bin}"
GOOS_TARGET="$(go env GOOS)"

src="$(go env GOMODCACHE)/github.com/egoist/asuka@${VER}"
if [ ! -d "$src" ]; then
	echo "asuka-cli: $src not in the module cache" >&2
	echo "asuka-cli: run \`go get github.com/egoist/asuka@${VER}\` first (or with a proxy prefix)" >&2
	exit 2
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp -R "$src" "$work/asuka"
chmod -R u+w "$work/asuka"
cd "$work/asuka"

if [ "$GOOS_TARGET" = "linux" ]; then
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
# pick up whatever proxy the developer has in the environment (D0 rule 2).
# The price is that asuka's own build deps (x/tools, x/sys) have to be in the
# module cache already — locally they are, because someone ran `asuka build`
# once. On a clean machine (CI) they are not, and `go install` then fails with
# "module lookup disabled by GOPROXY=off". CI therefore passes the runner's own
# proxy through this one variable; nothing else changes:
#
#   ASUKA_CLI_GOPROXY="$(go env GOPROXY)" ./scripts/asuka-cli.sh
mkdir -p "$GOBIN"
GOPROXY="${ASUKA_CLI_GOPROXY:-off}" GOFLAGS=-mod=mod GOBIN="$GOBIN" go install ./cmd/asuka
# The CLI has no --version (it prints its usage instead), so say what we asked for.
echo "asuka-cli: installed asuka $VER -> $GOBIN/asuka"
