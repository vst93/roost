#!/usr/bin/env bash
# Local sanity build of the desktop targets and the roostd server.
#
# Publishing happens in GitHub Actions (.github/workflows/release.yml): push a
# `Major.Minor.Patch` version tag and the workflow builds every platform,
# verifies the artifacts and publishes the release. This script only builds
# locally to check the tree before tagging, and prints what the workflow would
# attach; it never creates a tag or uploads anything.
#
#   scripts/release.sh            # build and list the artifacts
#   scripts/release.sh --dry-run  # same (kept for compatibility)
#
# It needs MYGO_UPDATER_PRIVATE_KEY holding the signing key, or the file at
# ~/.config/mygo/update-keys/mygo-update.key. The version comes from mygo.json.
set -euo pipefail

cd "$(dirname "$0")/.."

# The toolchain and modules this project needs, resolved the way BUILD.md says:
# a direct connection to golang.org times out, so the mirror is not optional.
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
export GOSUMDB="${GOSUMDB:-sum.golang.google.cn}"
export GOFLAGS="${GOFLAGS:--mod=mod}"

version=$(python3 -c 'import json;print(json.load(open("mygo.json"))["version"])')
if ! printf '%s' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
  echo "mygo.json version '$version' is not Major.Minor.Patch" >&2
  exit 1
fi

key="${MYGO_UPDATER_PRIVATE_KEY:-}"
if [ -z "$key" ] && [ -f "$HOME/.config/mygo/update-keys/mygo-update.key" ]; then
  key=$(cat "$HOME/.config/mygo/update-keys/mygo-update.key")
fi
if [ -z "$key" ]; then
  echo "no signing key: set MYGO_UPDATER_PRIVATE_KEY, or run 'mygo keygen'" >&2
  exit 1
fi

echo "== building $version for three desktops"
MYGO_UPDATER_PRIVATE_KEY="$key" go tool mygo build -version "$version" \
  -platform darwin/universal,windows/amd64,linux/amd64

echo "== packaging headless roostd for servers"
./scripts/package-server.sh --version "$version" --out dist/roostd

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
     dist/roostd/roostd-*.tar.gz \
     dist/roostd/roostd-*.zip 2>/dev/null
)

echo "== the workflow would attach ${#assets[@]} assets for tag $version:"
printf '   %s\n' "${assets[@]}"
echo "== local build only: nothing was tagged or published."
echo "   Push the tag to publish: git tag $version && git push origin $version"
