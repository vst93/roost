#!/usr/bin/env bash
# android-cgo-probe.sh — 证明本机 Android 的 cgo 交叉编译真的跑得起来。
#
# 为什么需要它：asuka 的 `build -p android` 第一道墙是「没有 NDK」，第二道是
# 「release 要上传密钥」。两道墙之外还有第三个真问题——NDK 的 clang 到底能不能
# 把 Go 编成 .so（roost 依赖 purego/GTK 之外的 c 侧只有 asuka 的 shell）。
# 这个探针绕开 asuka，直接用和 asuka 完全相同的 cgoEnv
# （GOOS=android / CGO_ENABLED=1 / CC="<ndk>/bin/clang --target=<triple>33"
#  / CGO_LDFLAGS=-Wl,-z,max-page-size=16384）编一个空的 c-shared 库，
# 三个 ABI 各一次。它不出 APK，只回答「工具链通不通」。
#
# 用法：./scripts/android-cgo-probe.sh [android-sdk-dir]
#   默认 ANDROID_HOME，再退 /home/tar/opt/android-sdk。
# 退出码：0 三个 ABI 全过；1 有失败；2 环境不全（没 NDK / 没 go）。
set -u

SDK="${1:-${ANDROID_HOME:-/home/tar/opt/android-sdk}}"
API=33 # asuka 的 androidMinAPI

die() { echo "probe: $*" >&2; exit 2; }
command -v go >/dev/null || die "no go in PATH"
[ -d "$SDK" ] || die "no Android SDK at $SDK"

# NDK 的 bin：asuka 取 prebuilt/<host-tag>/bin，也是唯一带 clang 的那种。
CLANG_BIN=""
for d in $(ls -d "$SDK"/ndk/*/ 2>/dev/null | sort -V -r); do
	if [ -x "${d}toolchains/llvm/prebuilt/linux-x86_64/bin/clang" ]; then
		CLANG_BIN="${d}toolchains/llvm/prebuilt/linux-x86_64/bin"
		break
	fi
done
[ -n "$CLANG_BIN" ] || die "no Android NDK with clang in $SDK/ndk (install one: sdkmanager 'ndk;27.2.12479018')"
echo "probe: NDK $(basename "${CLANG_BIN%/toolchains/llvm/prebuilt/*}") · $("$CLANG_BIN/clang" --version | head -1)"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/src"
cat > "$tmp/src/lib.go" <<'EOF'
package main

// 空的 c-shared：只为让 cgo 走一遍 clang + 链接器 + 目标 ABI。
func main() {}
EOF

printf 'module probe\n\ngo 1.21\n' > "$tmp/src/go.mod"

fail=0
# asuka 的 androidABIs：arm64-v8a / armeabi-v7a / x86_64。
for spec in "arm64-v8a:arm64::aarch64-linux-android" \
            "armeabi-v7a:arm:7:armv7a-linux-androideabi" \
            "x86_64:amd64::x86_64-linux-android"; do
	IFS=: read -r abi goarch goarm triple <<< "$spec"
	env GOOS=android GOARCH="$goarch" ${goarm:+GOARM="$goarm"} CGO_ENABLED=1 \
		CC="$CLANG_BIN/clang --target=$triple$API" \
		CGO_LDFLAGS=-Wl,-z,max-page-size=16384 \
		go build -C "$tmp/src" -buildmode=c-shared -o "$tmp/lib$abi.so" . \
		2>"$tmp/err" || { echo "FAIL  $abi"; sed -n '1,6p' "$tmp/err"; fail=1; continue; }
	echo "ok    $abi → $(stat -c %s "$tmp/lib$abi.so") bytes, $(file -b "$tmp/lib$abi.so" | cut -d, -f1-2)"
done

[ "$fail" = 0 ] && echo "probe: 3/3 ABIs ok" || echo "probe: FAILED"
exit "$fail"
