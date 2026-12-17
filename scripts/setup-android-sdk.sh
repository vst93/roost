#!/usr/bin/env bash
# Install the Android SDK packages and NDK the mygo Android build needs.
# Works on a fresh ubuntu-latest runner, and can be run locally for a manual APK build.
set -euo pipefail

sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
if [ -z "$sdk" ] || [ ! -d "$sdk" ]; then
  for candidate in /usr/local/lib/android/sdk "$HOME/Android/Sdk" "$HOME/Library/Android/sdk"; do
    if [ -d "$candidate" ]; then
      sdk="$candidate"
      break
    fi
  done
fi
if [ -z "$sdk" ]; then
  sdk="${RUNNER_TOOL_CACHE:-$HOME/.cache}/android-sdk"
fi
mkdir -p "$sdk"

if ! command -v java >/dev/null 2>&1; then
  echo "setup-android-sdk: Java 17+ is required (set JAVA_HOME or install a JDK)" >&2
  exit 1
fi

sm=""
if [ -d "$sdk/cmdline-tools" ]; then
  sm=$(find "$sdk/cmdline-tools" -type f -name sdkmanager 2>/dev/null | sort -V | tail -1 || true)
fi
if [ -z "$sm" ]; then
  on_path=$(command -v sdkmanager 2>/dev/null || true)
  if [ -n "$on_path" ]; then
    sm="$on_path"
  fi
fi

if [ -z "$sm" ]; then
  echo "== downloading Android command-line tools into $sdk"
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  curl -fsSL https://dl.google.com/android/repository/commandlinetools-linux-11076708_latest.zip -o "$tmp/cmdline-tools.zip"
  unzip -q "$tmp/cmdline-tools.zip" -d "$tmp/unpacked"
  mkdir -p "$sdk/cmdline-tools"
  rm -rf "$sdk/cmdline-tools/latest"
  mv "$tmp/unpacked/cmdline-tools" "$sdk/cmdline-tools/latest"
  sm="$sdk/cmdline-tools/latest/bin/sdkmanager"
fi

export ANDROID_HOME="$sdk"
export ANDROID_SDK_ROOT="$sdk"
export PATH="$(dirname "$sm"):$sdk/platform-tools:$PATH"

sm_install() {
  # sdkmanager may still ask to accept a license after --licenses; keep it non-interactive.
  yes | "$sm" --sdk_root="$sdk" "$@" >/dev/null || true
}

echo "== accepting Android SDK licenses"
sm_install --licenses

echo "== installing Android SDK packages (platform 36, build-tools 36.0.0, NDK 28.2)"
"$sm" --sdk_root="$sdk" --install "platform-tools" "platforms;android-36" "build-tools;36.0.0" "ndk;28.2.13676358"

ndk="${ANDROID_NDK_HOME:-}"
if [ -z "$ndk" ] || [ ! -d "$ndk" ]; then
  ndk="$sdk/ndk/28.2.13676358"
  if [ ! -d "$ndk" ]; then
    ndk=$(find "$sdk/ndk" -mindepth 1 -maxdepth 1 -type d 2>/dev/null | sort -V | tail -1 || true)
  fi
fi
if [ -z "$ndk" ] || [ ! -d "$ndk" ]; then
  echo "setup-android-sdk: no Android NDK installed under $sdk/ndk" >&2
  exit 1
fi
export ANDROID_NDK_HOME="$ndk"

if [ -n "${GITHUB_ENV:-}" ]; then
  {
    echo "ANDROID_HOME=$sdk"
    echo "ANDROID_SDK_ROOT=$sdk"
    echo "ANDROID_NDK_HOME=$ndk"
  } >> "$GITHUB_ENV"
fi
if [ -n "${GITHUB_PATH:-}" ]; then
  echo "$(dirname "$sm")" >> "$GITHUB_PATH"
  echo "$sdk/platform-tools" >> "$GITHUB_PATH"
fi

echo "ANDROID_HOME=$sdk"
echo "ANDROID_NDK_HOME=$ndk"
ls -1 "$sdk/platforms" | tail -5
ls -1 "$sdk/build-tools" | tail -5
ls -1 "$sdk/ndk" | tail -5
