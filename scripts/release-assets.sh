#!/usr/bin/env bash
# release-assets.sh — the files a person actually downloads, in one flat directory.
#
#   ./scripts/release-assets.sh                          # dist/ → release/
#   ./scripts/release-assets.sh --tag v0.0.1             # also prove the tag matches the version
#
# Flags: --out <dir>    where the build tree is (default: dist/)
#        --dest <dir>   where the flat release files go (default: release/)
#        --tag <tag>    the release this is for; must be "v" + app/asuka.json's version
#
# Why this exists: dist/ is a *build* tree, not a download. The mac app is a
# directory, roostd ships six binaries inside per-target subdirectories, the web
# site is a directory of hashed wasm, and the apk has an .idsig next to it that
# only adb's incremental install wants. A GitHub release takes flat files with
# flat names, so something has to pack and name them.
#
# The one rule that matters: **a missing platform is an error**. M68-D6's lesson
# was that a package which describes itself perfectly can still be nine rounds
# old; the same shape of lie is a release with eight of nine platforms, because
# from the outside it looks exactly like a complete one. Nothing is skipped:
# every class below either lands or the script exits non-zero naming it.
# Packing happens in a sibling staging directory; failures keep the previous
# release and never expose a partial replacement at --dest.
#
# What is deliberately not shipped: `roost-<v>.apk.idsig` (adb incremental-install
# signature, regenerated at install time), the `.aab` (a Play upload bundle, not
# something a person installs; DIST.md §4.1), the codex/hermes probe scripts.
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
out="$repo/dist"
dest="$repo/release"
tag=""

usage() { sed -n '2,16p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }
die() {
	echo "release-assets.sh: $*" >&2
	exit 1
}
say() { printf '%s\n' "$*"; }
have() { command -v "$1" >/dev/null 2>&1; }

while [ $# -gt 0 ]; do
	case "$1" in
	-o | --out)
		out=$2
		shift 2
		;;
	--dest)
		dest=$2
		shift 2
		;;
	--tag)
		tag=$2
		shift 2
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "release-assets.sh: unknown argument $1" >&2
		usage >&2
		exit 2
		;;
	esac
done

version=$(sed -n 's/^ *"version": *"\([^"]*\)".*/\1/p' "$repo/app/asuka.json" | head -1)
[ -n "$version" ] || die "no version in app/asuka.json"
[ -d "$out" ] || die "no build tree at $out — run scripts/dist.sh first (see docs/DIST.md)"

# Both paths are made absolute before anything uses them: zip_dir changes
# directory into the bundle it packs, so a relative `--dest release` would be
# resolved against dist/mac instead of the working directory and fail with
# `zip I/O error: No such file or directory` (the first real CI release run,
# M89-D11). `--out dist --dest release` is exactly what the workflow passes.
out=$(cd "$out" && pwd -P)

# The tag and the version stamped into the binaries must be the same number: a
# release called v0.0.2 whose assets say 0.0.1 is a download that lies about
# itself, and nothing downstream would notice.
if [ -n "$tag" ]; then
	[ "$tag" = "v$version" ] ||
		die "tag $tag does not match app/asuka.json version $version (want v$version)"
fi

have zip || die "zip is not installed (needed for the .app)"
have tar || die "tar is not installed (needed for the web bundle)"
# macOS provides shasum without GNU coreutils. Both commands emit the same
# SHA256SUMS format; choose once and propagate any hashing failure unchanged.
if have sha256sum; then
	checksum=(sha256sum)
elif have shasum; then
	checksum=(shasum -a 256)
else
	die "need sha256sum or shasum to checksum the release assets"
fi

# Resolve aliases before checking overlap, without removing either input or
# output. In particular, --dest dist used to erase the entire build tree.
[ -n "$dest" ] || die "--dest must name a directory"
while [ "$dest" != / ] && [ "${dest%/}" != "$dest" ]; do dest=${dest%/}; done
[ ! -L "$dest" ] || die "--dest must not be a symbolic link: $dest"
if [ -e "$dest" ]; then
	[ -d "$dest" ] || die "--dest is not a directory: $dest"
	final_dest=$(cd "$dest" && pwd -P)
else
	mkdir -p "$(dirname "$dest")"
	final_dest="$(cd "$(dirname "$dest")" && pwd -P)/$(basename "$dest")"
fi
[ "$final_dest" != / ] || die "--dest must not be the filesystem root"
case "$repo/" in "$final_dest/"*) die "--dest must not contain the repository" ;; esac
case "$out/" in "$final_dest/"*) die "--dest must not contain the build tree" ;; esac
case "$final_dest/" in "$out/"*) die "--dest must not be inside the build tree" ;; esac

# Staging and backup share the destination's filesystem so promotion uses
# renames. EXIT also restores the old directory if the final rename fails.
transaction=$(mktemp -d "$(dirname "$final_dest")/.roost-release.XXXXXX")
cleanup() {
	local status=$?
	trap - EXIT
	if [ -d "$transaction/previous" ] && [ ! -e "$final_dest" ] && [ ! -L "$final_dest" ]; then
		if ! mv "$transaction/previous" "$final_dest"; then
			echo "release-assets.sh: restore failed; previous release kept at $transaction/previous" >&2
			exit 1
		fi
	fi
	rm -rf "$transaction"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
dest="$transaction/assets"
mkdir "$dest"
missing=0
note_missing() {
	say "missing: $*"
	missing=$((missing + 1))
}

# copy_asset <label> <path> <asset name> — a file that is already flat.
copy_asset() {
	local label=$1 path=$2 name=$3
	[ -s "$path" ] || {
		note_missing "$label — $path"
		return 0
	}
	cp "$path" "$dest/$name"
}

# zip_dir <label> <dir> <asset name> — pack a directory *with* its own name as
# the top level, the way people expect when they unzip a mac app.
zip_dir() {
	local label=$1 dir=$2 name=$3
	[ -d "$dir" ] || {
		note_missing "$label — $dir"
		return 0
	}
	(cd "$(dirname "$dir")" && zip -qr -X "$dest/$name" "$(basename "$dir")") ||
		die "zip $dir failed"
}

# tar_dir <label> <dir> <asset name> — the same for a site that gets extracted.
tar_dir() {
	local label=$1 dir=$2 name=$3
	[ -d "$dir" ] || {
		note_missing "$label — $dir"
		return 0
	}
	tar -czf "$dest/$name" -C "$(dirname "$dir")" "$(basename "$dir")" ||
		die "tar $dir failed"
}

# The mac app is signed on a Mac afterwards (DIST.md §9), so the zip is of the
# unsigned .app CI built — unpacking it and running `codesign` is the last step
# of the release notes, and it has to happen after unzipping anyway.
#
# The mode is set here on purpose. In CI this directory comes back from
# actions/download-artifact, which round-trips a directory as a zip and does not
# carry Unix modes: the main binary can arrive as 0644. A .app bundle whose
# executable is not executable does not start, and the Mac's complaint
# ("the application cannot be opened") names nothing. So: it must exist, and it
# is made 0755 before it is packed.
mac_bin="$out/mac/roost.app/Contents/MacOS/roost"
[ -f "$mac_bin" ] && chmod 0755 "$mac_bin"
zip_dir "macOS .app (universal)" "$out/mac/roost.app" "roost-$version-mac-universal.zip"

copy_asset "Windows amd64" "$out/roost-windows-amd64.zip" "roost-$version-windows-amd64.zip"
copy_asset "Windows arm64" "$out/roost-windows-arm64.zip" "roost-$version-windows-arm64.zip"
copy_asset "Linux amd64" "$out/linux/roost-$version-linux-amd64.tar.gz" "roost-$version-linux-amd64.tar.gz"
copy_asset "Linux arm64" "$out/linux-arm64/roost-$version-linux-arm64.tar.gz" "roost-$version-linux-arm64.tar.gz"
copy_asset "Android APK" "$out/android/roost-$version.apk" "roost-$version.apk"
tar_dir "Web site" "$out/web" "roost-$version-web.tar.gz"

# roostd: the hub and CLI, six desktops. `dist/roostd` already carries a
# SHA256SUMS of its own, so the flat names are compared against it rather than
# re-derived — the release's manifest is then a second, independent record.
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
	os=${target%/*}
	arch=${target#*/}
	ext=tar.gz
	[ "$os" = windows ] && ext=zip
	copy_asset "roostd $os/$arch" "$out/roostd/$os-$arch/roostd-$version-$os-$arch.$ext" \
		"roostd-$version-$os-$arch.$ext"
done

if [ "$missing" -gt 0 ]; then
	echo "release-assets.sh: $missing artifact(s) missing — a release with a platform silently absent is not a release (see docs/DIST.md §10)" >&2
	exit 1
fi

# The manifest is what the release page links to and what a person can check a
# download against without trusting this machine: name, bytes, sha256.
sums="$dest/SHA256SUMS"
manifest="$dest/release-manifest.txt"

# The asset set is decided by the copy loop, not by re-globbing the directory:
# whatever landed there is the release, including nothing else.
assets=()
while IFS= read -r name; do assets+=("$name"); done < <(cd "$dest" && ls -1 | grep -v -e '^SHA256SUMS$' -e '^release-manifest.txt$' | sort)
[ "${#assets[@]}" -gt 0 ] || die "nothing was copied into $dest"

size() { wc -c <"$1" | tr -d ' '; }
(
	cd "$dest"
	"${checksum[@]}" -- "${assets[@]}"
) >"$sums"

sha_of() { awk -v n="$1" '$2 == n {print $1}' "$sums"; }

{
	printf 'roost %s\n' "$version"
	printf '%-40s %12s  %s\n' asset bytes sha256
	for name in "${assets[@]}"; do
		printf '%-40s %12s  %s\n' "$name" "$(size "$dest/$name")" "$(sha_of "$name")"
	done
} >"$manifest"

if [ -d "$final_dest" ]; then
	mv "$final_dest" "$transaction/previous"
fi
mv "$dest" "$final_dest"
dest=$final_dest
sums="$dest/SHA256SUMS"

say "release assets for roost $version (from $out):"
for name in "${assets[@]}"; do
	printf '  %-40s %12s bytes  %s\n' "$name" "$(size "$dest/$name")" "$(sha_of "$name")"
done
say "  ${#assets[@]} assets + SHA256SUMS + release-manifest.txt in $dest"
