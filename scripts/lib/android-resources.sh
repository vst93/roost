#!/usr/bin/env bash
# Shared by apk.sh and the real-SDK regressions; emits the unsigned base APK.

android_resources() {
	local src=$1 build=$2 androidjar=$3 btools=$4 assets=$5 version=$6 version_code=$7
	local base="$build/base.apk"
	printf 'apk: aapt2 compile res\n'
	rm -rf "$build/res" || return 1
	mkdir -p "$build/res" || return 1
	"$btools/aapt2" compile --dir "$src/res" -o "$build/res.zip" || return 1

	printf 'apk: aapt2 link\n'
	# Without --replace-version, aapt2 keeps the manifest's placeholder values.
	# The build's date code and app/asuka.json version must win on every rebuild.
	"$btools/aapt2" link \
		-o "$base" \
		-I "$androidjar" \
		--manifest "$src/AndroidManifest.xml" \
		"$build/res.zip" \
		-A "$assets" \
		--min-sdk-version 26 \
		--target-sdk-version 35 \
		--version-code "$version_code" \
		--version-name "$version" \
		--replace-version \
		--no-version-vectors || return 1
	if [ ! -f "$base" ]; then
		printf 'apk: aapt2 produced no apk\n' >&2
		return 1
	fi
}
