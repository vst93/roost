#!/usr/bin/env bash
# Build the desktop targets and roostd server and publish them as a GitHub release.
# For the full multi-platform release (Android app, arm64 packages, unified
# release notes and checksums), use .github/workflows/release.yml instead.
#
# This is the one step that touches the public repository, so it is a script a
# person runs rather than something the app does: it tags, uploads about 100 MB,
# and the tag is public from then on.
#
#   scripts/release.sh                     # build, then publish v<version>
#   scripts/release.sh --dry-run           # build only, print what would be published
#   scripts/release.sh --version 0.4.0     # use this version instead of mygo.json's
#
# It needs:
#   - `gh` authenticated for the repository (gh auth login)
#   - MYGO_UPDATER_PRIVATE_KEY holding the signing key, or the file at
#     ~/.config/mygo/update-keys/mygo-update.key
#
# The version is --version when given, else mygo.json's; the tag is v<version>.
set -euo pipefail

cd "$(dirname "$0")/.."

# The toolchain and modules this project needs, resolved the way BUILD.md says:
# a direct connection to golang.org times out, so the mirror is not optional.
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
export GOSUMDB="${GOSUMDB:-sum.golang.google.cn}"
export GOFLAGS="${GOFLAGS:--mod=mod}"

DRY=0
VERSION_ARG=""
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) DRY=1; shift ;;
    --version)
      [ $# -ge 2 ] || { echo "--version needs a value" >&2; exit 2; }
      VERSION_ARG="$2"; shift 2 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done

version="${VERSION_ARG:-$(python3 -c 'import json;print(json.load(open("mygo.json"))["version"])')}"
repo=$(python3 -c 'import json;print(json.load(open("mygo.json"))["updates"]["github"])')
tag="v$version"

key="${MYGO_UPDATER_PRIVATE_KEY:-}"
if [ -z "$key" ] && [ -f "$HOME/.config/mygo/update-keys/mygo-update.key" ]; then
  key=$(cat "$HOME/.config/mygo/update-keys/mygo-update.key")
fi
if [ -z "$key" ]; then
  echo "no signing key: set MYGO_UPDATER_PRIVATE_KEY, or run 'mygo keygen'" >&2
  exit 1
fi

echo "== building $tag for three desktops"
MYGO_UPDATER_PRIVATE_KEY="$key" go tool mygo build \
  -version "$version" \
  -platform darwin/amd64,darwin/arm64,windows/amd64,linux/amd64

echo "== packaging headless roostd for servers"
./scripts/package-server.sh --version "$version" --out dist/roostd
cp dist/roostd/SHA256SUMS dist/roostd-SHA256SUMS

# The updater reads update-<platform>.json from the release, so those go up
# beside the installers, and SHA256SUMS so a download can be checked.
mapfile -t assets < <(
  ls dist/linux-amd64/roost_*.deb \
     dist/linux-amd64/roost-*.rpm \
     dist/linux-amd64/roost-*-linux-*.tar.gz \
     dist/linux-amd64/update-*.json \
     dist/windows-amd64/roost.exe \
     dist/windows-amd64/update-*.json \
     dist/darwin-amd64/update-*.json \
     dist/darwin-arm64/update-*.json \
     dist/SHA256SUMS \
     dist/roostd/roostd-*.tar.gz \
     dist/roostd/roostd-*.zip \
     dist/roostd-SHA256SUMS 2>/dev/null
)

echo "== would publish ${#assets[@]} assets for $tag:"
printf '   %s\n' "${assets[@]}"

if [ "$DRY" = "1" ]; then
  echo "== dry run: nothing published"
  exit 0
fi

# The macOS app is a directory; it travels as one archive per architecture.
for arch in amd64 arm64; do
  ditto -c -k --keepParent "dist/darwin-$arch/roost.app" "dist/roost-macos-$arch.zip" 2>/dev/null \
    || (cd "dist/darwin-$arch" && zip -qry "../roost-macos-$arch.zip" roost.app)
  assets+=("dist/roost-macos-$arch.zip")
done

# The tag must name the code being released. `gh release create` makes a tag
# from the *remote* default branch's head, so a release built before the commit
# was pushed points at whatever was there before — which is exactly what
# happened the first time: the tag landed on the pre-rewrite commit while the
# binaries were the new ones.
head=$(git rev-parse HEAD)
if ! git diff --quiet || ! git diff --cached --quiet; then
  echo "the working tree has uncommitted changes; commit them first so the tag names what was built" >&2
  exit 1
fi
if [ "$(git rev-parse "origin/main" 2>/dev/null || echo none)" != "$head" ]; then
  echo "== pushing main so the tag can name this commit"
  git push origin main
fi

echo "== publishing $tag to $repo"
gh release create "$tag" "${assets[@]}" \
  --repo "$repo" \
  --target "$head" \
  --title "roost $version" \
  --notes "Where your agents come home to roost.

- Hermes, herdr (TUI + core), and read-only Codex / Claude / pi history
- Needs you first: approvals and questions in the chat, one tap to answer
- A real terminal beside the transcript
- macOS .app, Windows .exe, Linux deb / rpm / tar.gz
- Headless roostd server archives (Linux, macOS, Windows) for remote relays
- Signed auto-updates from this release"

echo "== done: https://github.com/$repo/releases/tag/$tag"
