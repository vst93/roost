#!/usr/bin/env bash
# Build every desktop target and publish them as a GitHub release.
#
# This is the one step that touches the public repository, so it is a script a
# person runs rather than something the app does: it tags, uploads about 100 MB,
# and the tag is public from then on.
#
#   scripts/release.sh            # build, then publish v<version>
#   scripts/release.sh --dry-run  # build only, print what would be published
#
# It needs:
#   - `gh` authenticated for the repository (gh auth login)
#   - MYGO_UPDATER_PRIVATE_KEY holding the signing key, or the file at
#     ~/.config/mygo/update-keys/mygo-update.key
#
# The version comes from mygo.json; the tag is v<version>.
set -euo pipefail

cd "$(dirname "$0")/.."

# The toolchain and modules this project needs, resolved the way BUILD.md says:
# a direct connection to golang.org times out, so the mirror is not optional.
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
export GOSUMDB="${GOSUMDB:-sum.golang.google.cn}"
export GOFLAGS="${GOFLAGS:--mod=mod}"

DRY=0
[ "${1:-}" = "--dry-run" ] && DRY=1

version=$(python3 -c 'import json;print(json.load(open("mygo.json"))["version"])')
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
MYGO_UPDATER_PRIVATE_KEY="$key" go run github.com/egoist/mygo/cmd/mygo@v0.10.0 build \
  -platform darwin/universal,windows/amd64,linux/amd64

# The updater reads update-<platform>.json from the release, so those go up
# beside the installers, and SHA256SUMS so a download can be checked.
mapfile -t assets < <(
  ls dist/linux-amd64/roost_*.deb \
     dist/linux-amd64/roost-*.rpm \
     dist/linux-amd64/roost-*-linux-*.tar.gz \
     dist/linux-amd64/update-*.json \
     dist/windows-amd64/roost.exe \
     dist/windows-amd64/update-*.json \
     dist/darwin-universal/update-*.json \
     dist/SHA256SUMS 2>/dev/null
)

echo "== would publish ${#assets[@]} assets for $tag:"
printf '   %s\n' "${assets[@]}"

if [ "$DRY" = "1" ]; then
  echo "== dry run: nothing published"
  exit 0
fi

# The macOS app is a directory; it travels as one archive.
ditto -c -k --keepParent dist/darwin-universal/roost.app dist/roost-macos-universal.zip 2>/dev/null \
  || (cd dist/darwin-universal && zip -qry ../roost-macos-universal.zip roost.app)
assets+=("dist/roost-macos-universal.zip")

echo "== publishing $tag to $repo"
gh release create "$tag" "${assets[@]}" \
  --repo "$repo" \
  --title "roost $version" \
  --notes "Where your agents come home to roost.

- Hermes, herdr (TUI + core), and read-only Codex / Claude / pi history
- Needs you first: approvals and questions in the chat, one tap to answer
- A real terminal beside the transcript
- macOS .app, Windows .exe, Linux deb / rpm / tar.gz
- Signed auto-updates from this release"

echo "== done: https://github.com/$repo/releases/tag/$tag"
