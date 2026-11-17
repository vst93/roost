#!/usr/bin/env bash
# verify-release.sh — download a published release and prove the bytes a person
# gets are the bytes that were built.
#
#   ./scripts/verify-release.sh --tag v0.0.1        # download from GitHub, then check
#   ./scripts/verify-release.sh --dir release        # check a directory as-is (no network)
#
# Flags: --tag <tag>     the release to download (private repo: needs `gh auth login`)
#        --repo <o/r>    repository (default vst93/roost)
#        --dir <dir>     check a directory as-is, no network (default: download to a temp dir)
#        --keep          keep the downloaded directory and print its path
#        -h | --help
#
# Why this exists: scripts/release-assets.sh builds a release and
# scripts/verify-dist.py checks the *build tree*, but neither of them can see
# what a person actually downloads. Between "the file on my disk is right" and
# "the file on the release page is the same file" there is: upload, artifact
# round-trip, `upload --clobber` on a re-run, and a release created by a
# different commit than the one I think I tagged. M88-D10 shipped the release
# job and left its first real run to the next round; this is the judge for it.
#
# What it refuses to accept (each one names itself in a FAIL line):
#   * a platform missing from the release (nine of ten looks complete from outside)
#   * an asset whose sha256 differs from SHA256SUMS — i.e. the download is not the build
#   * a SHA256SUMS/manifest row that disagrees with the file next to it
#   * an archive that opens but does not contain what it claims (a Unix binary
#     with no exec bit, a .app with bad launch metadata, a thin binary called
#     "universal", a zip with no .exe, an apk with no manifest, a web bundle with no wasm)
#   * the incremental-install .idsig / the .aab: not downloads, not shipped
set -euo pipefail

# Everything below parses tool output; a translated "成功" instead of "OK" would
# turn a good download into a FAIL (or worse, hide a real one).
export LC_ALL=C

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
tag=""
repo="vst93/roost"
dir=""
keep=0
download=0
usage() { sed -n '2,28p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }
die() {
	echo "verify-release.sh: $*" >&2
	exit 2
}
have() { command -v "$1" >/dev/null 2>&1; }

while [ $# -gt 0 ]; do
	case "$1" in
	--tag)
		tag=$2
		download=1
		shift 2
		;;
	--repo)
		repo=$2
		shift 2
		;;
	--dir)
		dir=$2
		shift 2
		;;
	--keep)
		keep=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "verify-release.sh: unknown argument $1" >&2
		usage >&2
		exit 2
		;;
	esac
done

# --dir means "the bytes are already here": naming a directory must never quietly
# turn into a 90 MB download.
if [ -n "$dir" ]; then
	download=0
fi

# macOS ships shasum and BSD tar; GNU coreutils are optional.
if have sha256sum; then
	checksum=(sha256sum)
elif have shasum; then
	checksum=(shasum -a 256)
else
	die "need sha256sum or shasum to verify the release assets"
fi
have unzip || die "unzip is not installed (needed to look inside zips and the apk)"
have tar || die "tar is not installed (needed to look inside the bundles)"
have python3 || die "python3 is not installed (needed to verify binary platforms and architectures)"

# The version decides every asset name, so it has to come from the same place
# release-assets.sh read it: app/asuka.json. A --tag that says otherwise is a
# release about a different build than this tree.
version=$(sed -n 's/^ *"version": *"\([^"]*\)".*/\1/p' "$repo_root/app/asuka.json" | head -1)
[ -n "$version" ] || die "no version in app/asuka.json"
if [ -n "$tag" ] && [ "$tag" != "v$version" ]; then
	die "tag $tag does not match app/asuka.json version $version (want v$version)"
fi
[ -n "$tag" ] || tag="v$version"

# The set release-assets.sh is contractually required to ship: 13 assets.
expected=(
	"roost-$version-mac-universal.zip"
	"roost-$version-windows-amd64.zip"
	"roost-$version-windows-arm64.zip"
	"roost-$version-linux-amd64.tar.gz"
	"roost-$version-linux-arm64.tar.gz"
	"roost-$version.apk"
	"roost-$version-web.tar.gz"
	"roostd-$version-linux-amd64.tar.gz"
	"roostd-$version-linux-arm64.tar.gz"
	"roostd-$version-darwin-amd64.tar.gz"
	"roostd-$version-darwin-arm64.tar.gz"
	"roostd-$version-windows-amd64.zip"
	"roostd-$version-windows-arm64.zip"
)
meta=("SHA256SUMS" "release-manifest.txt")

failures=0
say() { printf '%s\n' "$*"; }
ok() { printf 'ok   %s\n' "$*"; }
bad() {
	printf 'FAIL %s\n' "$*"
	failures=$((failures + 1))
}

tmp=""
if [ -z "$dir" ]; then
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/roost-release.XXXXXX")
	dir=$tmp
	keep=0
fi
mkdir -p "$dir"

if [ "$download" -eq 1 ]; then
	have gh || die "gh is not installed (needed to download the release)"
	say "release $tag of $repo → $dir"
	# The API is the only view of "what is on the release page". A download of a
	# file whose name we invented would pass every byte check below.
	if ! gh release view "$tag" --repo "$repo" --json assets,url --jq '.assets[].name' >"$dir/.published"; then
		die "cannot read release $tag in $repo (gh auth? does the release exist?)"
	fi
	release_url=$(gh release view "$tag" --repo "$repo" --json url --jq .url)
	say "  $release_url"
	published=$(sort "$dir/.published")
	want=$(printf '%s\n' "${expected[@]}" "${meta[@]}" | sort)
	if [ "$published" = "$want" ]; then
		ok "the release page lists exactly the $(( ${#expected[@]} + ${#meta[@]} )) expected files"
	else
		bad "the release page does not list the expected file set"
		while IFS= read -r n; do
			[ -n "$n" ] && ! printf '%s\n' "$want" | grep -qxF -- "$n" && bad "unexpected asset on the release page: $n"
		done <<<"$published"
		while IFS= read -r n; do
			! printf '%s\n' "$published" | grep -qxF -- "$n" && bad "missing from the release page: $n"
		done <<<"$want"
	fi
	# ~90 MB for all 13: a download that looks hung for a few minutes is normal,
	# and a FAIL below has to name the page it came from.
	say "  downloading $(printf '%s\n' "${expected[@]}" "${meta[@]}" | wc -l | tr -d ' ') files (~90 MB)…"
	gh release download "$tag" --repo "$repo" --dir "$dir" --clobber >/dev/null ||
		die "gh release download $tag failed"
	rm -f "$dir/.published"
else
	say "local release directory: $dir (roost $version)"
fi

# --- the downloads that are not downloads -------------------------------
for junk in "$dir"/*.idsig "$dir"/*.aab; do
	[ -e "$junk" ] || continue
	bad "shipped something that is not a download: $(basename "$junk")"
done

# --- every asset is present and non-empty ------------------------------
missing=0
for n in "${expected[@]}" "${meta[@]}"; do
	[ -s "$dir/$n" ] || {
		bad "missing or empty: $n"
		missing=$((missing + 1))
	}
done
[ "$missing" -eq 0 ] && ok "all $(( ${#expected[@]} + ${#meta[@]} )) expected files are present and non-empty"

# --- SHA256SUMS is the contract with a downloader ----------------------
sums_status=0
sums_output=$(cd "$dir" && "${checksum[@]}" -c SHA256SUMS 2>&1) || sums_status=$?
sums_ok=$(printf '%s\n' "$sums_output" | grep -c ': OK$' || true)
sums_bad=$(printf '%s\n' "$sums_output" | grep -cE ': (FAILED|FAILED open or read)$' || true)
listed=$(grep -c '^[0-9a-f]\{64\}  ' "$dir/SHA256SUMS" || true)
if [ "$sums_status" -eq 0 ] && [ "$sums_ok" -eq "${#expected[@]}" ] && [ "$sums_bad" -eq 0 ] && [ "$listed" -eq "${#expected[@]}" ]; then
	ok "${checksum[*]} -c SHA256SUMS: $sums_ok/$listed lines match the downloaded bytes"
else
	bad "${checksum[*]} -c SHA256SUMS: $sums_ok ok, $sums_bad failed, $listed listed (exit $sums_status; want ${#expected[@]})"
fi

# --- the manifest is a second, independent record ----------------------
manifest_rows=0
manifest_bad=0
while read -r name bytes sha rest; do
	case "$sha" in
	*[!0-9a-f]*) continue ;;
	esac
	[ "${#sha}" -eq 64 ] || continue
	manifest_rows=$((manifest_rows + 1))
	[ -f "$dir/$name" ] || {
		bad "manifest names a file that is not here: $name"
		manifest_bad=$((manifest_bad + 1))
		continue
	}
	actual_bytes=$(wc -c <"$dir/$name" | tr -d ' ')
	actual_sha=$("${checksum[@]}" -- "$dir/$name" | awk '{print $1}')
	[ "$actual_bytes" = "$bytes" ] || {
		bad "manifest bytes for $name: $bytes, file has $actual_bytes"
		manifest_bad=$((manifest_bad + 1))
	}
	[ "$actual_sha" = "$sha" ] || {
		bad "manifest sha256 for $name is not the file's"
		manifest_bad=$((manifest_bad + 1))
	}
done <"$dir/release-manifest.txt"
[ "$manifest_rows" -eq "${#expected[@]}" ] || manifest_bad=$((manifest_bad + 1))
if [ "$manifest_bad" -eq 0 ] && [ "$manifest_rows" -eq "${#expected[@]}" ]; then
	ok "release-manifest.txt: $manifest_rows rows, bytes and sha256 all agree with the files"
else
	bad "release-manifest.txt: $manifest_rows rows, $manifest_bad disagreement(s) (want ${#expected[@]} rows)"
fi

[ "$(head -1 "$dir/release-manifest.txt")" = "roost $version" ] ||
	bad "release-manifest.txt declares '$(head -1 "$dir/release-manifest.txt")', want 'roost $version'"

# --- what is inside each archive --------------------------------------
work="$dir/.work"
rm -rf "$work"
mkdir -p "$work"
check_native() {
	local target=$1 binary=$2 detail
	# Valid ELF/Mach-O headers cannot make a 0644 download runnable. Check the
	# extracted mode before accepting any Unix app or CLI; PE uses no exec bit.
	if [ "${target%%/*}" != windows ] && [ ! -x "$binary" ]; then
		bad "$target binary is not executable: $(basename "$binary")"
		return 1
	fi
	if detail=$(python3 "$repo_root/scripts/verify-native.py" "$target" "$binary" 2>&1); then
		return 0
	fi
	bad "$(basename "$binary"): $detail"
	return 1
}

# mac: launch metadata must match the release, the executable bit must have
# survived the upload round-trip, and the binary must hold both architectures.
mac="$dir/roost-$version-mac-universal.zip"
if [ -s "$mac" ]; then
if unzip -q "$mac" -d "$work/mac" 2>/dev/null; then
	if detail=$(python3 "$repo_root/scripts/verify-macos-bundle.py" "$work/mac/roost.app" 2>&1); then
		ok "$detail"
	else
		bad "$detail"
	fi
	bin="$work/mac/roost.app/Contents/MacOS/roost"
	if [ ! -f "$bin" ]; then
		bad "the mac zip has no roost.app/Contents/MacOS/roost"
	elif [ ! -x "$bin" ]; then
		bad "the mac executable lost its exec bit in the upload (chmod 0644 nobody can start)"
	else
		ok "the mac .app unpacks and its executable is executable"
		if check_native darwin/universal "$bin"; then
			ok "the mac binary carries distinct arm64 + x86_64 Mach-O slices (headers and bounds agree)"
		fi
	fi
else
	bad "the mac zip does not open"
fi
fi

# windows: a PE file, not a text placeholder.
for arch in amd64 arm64; do
	zipf="$dir/roost-$version-windows-$arch.zip"
	[ -s "$zipf" ] || continue
	if unzip -q "$zipf" -d "$work/win-$arch" 2>/dev/null; then
		exe=$(find "$work/win-$arch" -name '*.exe' -type f | head -1)
		if [ -z "$exe" ]; then
			bad "the windows/$arch zip has no .exe"
		elif check_native "windows/$arch" "$exe"; then
			ok "windows/$arch carries a matching PE32+ executable ($(basename "$exe"), $(wc -c <"$exe" | tr -d ' ') bytes)"
		fi
	else
		bad "the windows/$arch zip does not open"
	fi
done

# linux: an ELF binary inside the app layout.
for arch in amd64 arm64; do
	tarf="$dir/roost-$version-linux-$arch.tar.gz"
	[ -s "$tarf" ] || continue
	mkdir -p "$work/linux-$arch"
	if tar -xzf "$tarf" -C "$work/linux-$arch" 2>/dev/null; then
		bin=$(find "$work/linux-$arch" -path '*/bin/roost' -type f | head -1)
		if [ -z "$bin" ]; then
			bad "the linux/$arch bundle has no bin/roost"
		elif check_native "linux/$arch" "$bin"; then
			ok "linux/$arch carries a matching ELF64 bin/roost"
		fi
	else
		bad "the linux/$arch tar does not open"
	fi
done

# android: a real APK has a manifest and code, not just assets.
apk="$dir/roost-$version.apk"
entries=$(unzip -l "$apk" 2>/dev/null || true)
if [ ! -s "$apk" ]; then
	:
elif [ -z "$entries" ]; then
	bad "the apk does not open"
else
	apk_missing=0
	for want in AndroidManifest.xml classes.dex assets/; do
		printf '%s\n' "$entries" | grep -q " $want" || {
			bad "the apk has no $want"
			apk_missing=$((apk_missing + 1))
		}
	done
	[ "$apk_missing" -eq 0 ] && ok "the apk carries AndroidManifest.xml, classes.dex and assets/"
fi

# web: the site ships with a hashed wasm build, not an empty directory.
webtar="$dir/roost-$version-web.tar.gz"
if [ ! -s "$webtar" ]; then
	:
elif tar -tzf "$webtar" >"$work/web.list" 2>/dev/null; then
	wasm=$(grep -c '\.wasm$' "$work/web.list" || true)
	entry=$(grep -c 'web/asuka/.*/.*\.js$' "$work/web.list" || true)
	if [ "$wasm" -gt 0 ] && [ "$entry" -gt 0 ]; then
		ok "the web bundle holds a real wasm build ($wasm .wasm, $entry asuka js)"
	else
		bad "the web bundle has no wasm build (wasm=$wasm asuka-js=$entry)"
	fi
else
	bad "the web tar does not open"
fi

# roostd: six desktops, the hub every other client needs.
roostd_bad=0
roostd_ok=0
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
	os=${target%/*}
	arch=${target#*/}
	ext=tar.gz
	[ "$os" = windows ] && ext=zip
	f="$dir/roostd-$version-$os-$arch.$ext"
	if [ ! -s "$f" ]; then
		roostd_bad=$((roostd_bad + 1))
		continue
	fi
	bin=""
	if [ "$os" = windows ]; then
		unzip -q "$f" -d "$work/roostd-$os-$arch" 2>/dev/null &&
			bin=$(find "$work/roostd-$os-$arch" -name 'roostd*' -type f | head -1)
	else
		mkdir -p "$work/roostd-$os-$arch"
		tar -xzf "$f" -C "$work/roostd-$os-$arch" 2>/dev/null &&
			bin=$(find "$work/roostd-$os-$arch" -name 'roostd' -type f | head -1)
	fi
	if [ -z "${bin:-}" ]; then
		bad "roostd $os/$arch archive has no binary"
		roostd_bad=$((roostd_bad + 1))
	elif ! check_native "$os/$arch" "$bin"; then
		roostd_bad=$((roostd_bad + 1))
	else
		roostd_ok=$((roostd_ok + 1))
	fi
	bin=""
done
[ "$roostd_bad" -eq 0 ] && ok "roostd: $roostd_ok/6 desktops match their OS and architecture"

rm -rf "$work"

say ""
if [ "$failures" -eq 0 ]; then
	say "RELEASE_VERIFY=PASS (${#expected[@]} assets, $tag)"
else
	# A failing download is a fact about the release page, not about this
	# directory: point at the page and at the run that built it.
	say "RELEASE_VERIFY=FAIL ($failures)"
	if [ -n "${release_url:-}" ]; then
		say "  the release page: $release_url"
		say "  the job that built it: gh run list --workflow dist.yml --limit 1"
	fi
fi
if [ -n "$tmp" ] && [ "$keep" -eq 1 ]; then
	say "kept: $tmp"
elif [ -n "$tmp" ]; then
	rm -rf "$tmp"
fi
[ "$failures" -eq 0 ] || exit 1
