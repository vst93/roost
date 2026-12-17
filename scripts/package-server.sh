#!/usr/bin/env bash
# Build and package the headless roostd relay for standalone servers.
#
# roostd is pure Go (no mygo UI, no cgo): this produces static binaries and
# per-platform archives plus SHA256SUMS. Run it yourself or let release.sh call it.
#
#   scripts/package-server.sh
#   scripts/package-server.sh --out dist/roostd --targets "linux/amd64 linux/arm64"
# The default set is Linux/macOS/Windows amd64+arm64 and Android arm64 (the
# last is a CLI binary for Termux / adb shell, not an APK).
#   scripts/package-server.sh --version 0.3.0
set -euo pipefail

cd "$(dirname "$0")/.."

export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
export GOSUMDB="${GOSUMDB:-sum.golang.google.cn}"
export GOFLAGS="${GOFLAGS:--mod=mod}"

OUT="dist/roostd"
TARGETS="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64 android/arm64"
VERSION=""

while [ $# -gt 0 ]; do
  case "$1" in
    --out)
      [ $# -ge 2 ] || { echo "--out needs a directory" >&2; exit 2; }
      OUT="$2"; shift 2 ;;
    --targets)
      [ $# -ge 2 ] || { echo "--targets needs a space-separated os/arch list" >&2; exit 2; }
      TARGETS="$2"; shift 2 ;;
    --version)
      [ $# -ge 2 ] || { echo "--version needs a value" >&2; exit 2; }
      VERSION="$2"; shift 2 ;;
    -h|--help)
      sed -n '2,10p' "$0" | sed 's/^# \{0,1\}//'
      exit 0 ;;
    *)
      echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done

if [ -z "$VERSION" ]; then
  VERSION=$(python3 -c 'import json;print(json.load(open("mygo.json"))["version"])')
fi
case "$VERSION" in
  *[!0-9A-Za-z._-]*|"") echo "invalid version: $VERSION" >&2; exit 2 ;;
esac

# A pure server build must not drag in the desktop UI or mygo.
if go list -deps ./cmd/roostd | grep -Eq '(^|/)github\.com/egoist/mygo($|/)|/internal/app$'; then
  echo "package-server: cmd/roostd unexpectedly depends on the UI/mygo; refusing to package" >&2
  exit 1
fi

mkdir -p "$OUT"
abs_out=$(cd "$OUT" && pwd)
generated=()

hash_sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  else
    shasum -a 256 "$@"
  fi
}

for target in $TARGETS; do
  os=${target%/*}
  arch=${target#*/}
  if [ "$os" = "$target" ] || [ -z "$os" ] || [ -z "$arch" ]; then
    echo "invalid target: $target (want os/arch)" >&2
    exit 2
  fi
  ext=""
  [ "$os" = "windows" ] && ext=".exe"
  dir="$OUT/$os-$arch"
  rm -rf "$dir"
  mkdir -p "$dir"
  bin="roostd$ext"
  echo "== roostd $VERSION $os/$arch"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
    -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" \
    -o "$dir/$bin" ./cmd/roostd
  cp LICENSE "$dir/LICENSE"

  archive_base="roostd-${VERSION}-${os}-${arch}"
  if [ "$os" = "windows" ]; then
    archive="$archive_base.zip"
    rm -f "$abs_out/$archive"
    (cd "$dir" && zip -qry "$abs_out/$archive" .)
  else
    archive="$archive_base.tar.gz"
    rm -f "$abs_out/$archive"
    tar -C "$dir" -czf "$abs_out/$archive" .
  fi
  generated+=("$os-$arch/$bin" "$os-$arch/LICENSE" "$archive")
done

(
  cd "$OUT"
  printf '%s\n' "${generated[@]}" | sort | while IFS= read -r f; do
    hash_sha256 "$f"
  done > SHA256SUMS
)

echo "== wrote $OUT (${#generated[@]} files + SHA256SUMS)"
