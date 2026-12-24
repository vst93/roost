#!/usr/bin/env bash
#
# roost installer for macOS and Linux.
#
# Examples:
#   curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash
#   curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --pre-release
#   curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --version 0.4.0
#   curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --server
#
# --server installs the headless roostd relay binary instead of the desktop app.
#
# Behind a restricted network, GitHub failures fall back to mirrors; pass
# --skip-github to use mirrors only, or --mirror <url> for a custom prefix.
# curl honors HTTPS_PROXY / ALL_PROXY.
# Messages are English by default; pass --lang zh (or ROOST_LANG=zh) for Chinese.
# Windows: use scripts/install.ps1.

set -euo pipefail

REPO="vst93/roost"
GITHUB="https://github.com/${REPO}"
API="https://api.github.com/repos/${REPO}"
GITHUB_MIRRORS=(
  "https://ghfast.top"
  "https://mirror.ghproxy.com"
  "https://gh-proxy.com"
  "https://gh-proxy.net"
)
OPT_VERSION="${ROOST_VERSION:-}"
OPT_PRE_RELEASE=false
OPT_SERVER=false
OPT_YES=false
SKIP_GITHUB="${SKIP_GITHUB:-0}"
OPT_MIRROR="${ROOST_MIRROR:-}"
UI_LANG="${ROOST_LANG:-en}"
TEMP_DIR=""
MOUNTED_VOLUME=""
CURL_PID=""

[[ "$UI_LANG" == zh* ]] && UI_LANG=zh || UI_LANG=en

if [[ -t 2 ]]; then
  TTY=1
  ACCENT='\033[38;5;81m'
  BOLD='\033[1m'
  DIM='\033[38;5;244m'
  GREEN='\033[38;5;114m'
  YELLOW='\033[38;5;221m'
  RED='\033[38;5;203m'
  RESET='\033[0m'
else
  TTY=0
  ACCENT='' BOLD='' DIM='' GREEN='' YELLOW='' RED='' RESET=''
fi

# t <key> [printf args...]: localized one-line message.
t() {
  local key="$1"
  shift
  local fmt=""
  if [[ "$UI_LANG" == "zh" ]]; then
    case "$key" in
      usage_header) fmt='roost 安装脚本' ;;
      usage_usage) fmt='用法:' ;;
      usage_cmd) fmt='  install.sh [选项]' ;;
      usage_options) fmt='选项:' ;;
      usage_help) fmt='  -v, --version <版本>      安装指定版本 (如 0.4.0)
  -p, --pre-release         安装最新预览版
      --server              只安装无界面服务端 roostd
  -y, --yes                 不询问确认，适用于自动化环境
      --skip-github         只使用 GitHub 镜像下载
      --mirror <url>        指定镜像前缀，如 https://ghfast.top
      --lang <en|zh>        输出语言（默认英文）
  -h, --help                显示帮助' ;;
      need) fmt="需要 '%s'，请先安装后重试。" ;;
      err_missing_version) fmt="%s 需要一个版本号。" ;;
      err_missing_mirror) fmt="--mirror 需要一个地址。" ;;
      err_unknown_arg) fmt="未知参数: %s (使用 --help 查看帮助)" ;;
      err_conflict) fmt="--version 和 --pre-release 不能同时使用。" ;;
      err_os) fmt="不支持的操作系统: %s" ;;
      err_arch) fmt="不支持的架构: %s" ;;
      pinned) fmt="指定版本: %s" ;;
      err_no_version) fmt="无法获取最新版本号，请检查网络，或用 --version 指定版本。" ;;
      latest_stable) fmt="最新稳定版: %s" ;;
      latest_pre) fmt="最新预览版: %s" ;;
      downloading) fmt="下载 %s" ;;
      mirror) fmt="尝试镜像: %s" ;;
      err_download) fmt="下载失败: %s\n请检查网络，或稍后重试；也可以用 --mirror 指定镜像。" ;;
      warn_no_sums) fmt="未获取到 SHA256SUMS，跳过校验。" ;;
      warn_no_entry) fmt="SHA256SUMS 中没有 %s，跳过校验。" ;;
      err_checksum) fmt="%s 校验和不匹配，已中止安装。" ;;
      verified) fmt="校验通过: %s" ;;
      confirm_mac) fmt="将 roost 安装到 /Applications？" ;;
      confirm_apt) fmt="使用 apt 安装 %s 及所需依赖？" ;;
      confirm_rpm) fmt="使用 %s 安装 %s 及所需依赖？" ;;
      confirm_tar) fmt="安装 roost 到 %s？" ;;
      err_no_tty) fmt="当前环境无法交互确认；自动化安装请添加 --yes。" ;;
      err_read) fmt="无法读取确认；自动化安装请添加 --yes。" ;;
      err_cancel) fmt="已取消安装。" ;;
      detected_macos) fmt="检测到 macOS (%s)" ;;
      detected_linux) fmt="检测到 Linux (%s)" ;;
      detected_debian) fmt="检测到 Debian / Ubuntu" ;;
      detected_rpm) fmt="检测到 RPM 系发行版 (%s)" ;;
      err_mount) fmt="无法挂载安装镜像: %s" ;;
      mac_done) fmt="安装完成，可从启动台打开 roost。" ;;
      mac_cleanup) fmt="清理挂载的镜像失败: %s" ;;
      linux_no_pacman) fmt="没有 pacman 专用包，改用归档安装到 %s。" ;;
      linux_no_pm) fmt="未检测到常见包管理器，改用归档安装到 %s。" ;;
      linux_done) fmt="安装完成。以后重新运行本脚本即可升级。" ;;
      linux_tar_done) fmt="安装完成。可从应用菜单或运行 %s 打开。" ;;
      linux_tar_gtk) fmt="需要 GTK 4.14+（以及可用的显示环境）。以后重新运行本脚本即可升级。" ;;
      err_tar_format) fmt="%s 不是 .tar.gz 归档。" ;;
      err_tar_traversal) fmt="归档中包含越界路径，已中止。" ;;
      err_tar_missing) fmt="归档中没有 roost 可执行文件。" ;;
      confirm_server) fmt="安装 roostd 服务端到 %s？" ;;
      server_done) fmt="已安装 roostd %s：%s。用 roostd serve 启动，roostd status 查看状态；重新运行本脚本即可升级。" ;;
      server_path_hint) fmt="%s 不在 PATH 中；请加入 PATH 或用完整路径运行 roostd。" ;;
      err_tar_missing_server) fmt="归档中没有 roostd 可执行文件。" ;;
    esac
  else
    case "$key" in
      usage_header) fmt='roost installer' ;;
      usage_usage) fmt='Usage:' ;;
      usage_cmd) fmt='  install.sh [options]' ;;
      usage_options) fmt='Options:' ;;
      usage_help) fmt='  -v, --version <ver>       Install a specific version (e.g. 0.4.0)
  -p, --pre-release         Install the latest pre-release
      --server              Install only the headless roostd server
  -y, --yes                 Skip confirmation prompts (unattended)
      --skip-github         Download through GitHub mirrors only
      --mirror <url>        Use a custom mirror prefix, e.g. https://ghfast.top
      --lang <en|zh>        Message language (default: en)
  -h, --help                Show this help' ;;
      need) fmt="'%s' is required; install it and retry." ;;
      err_missing_version) fmt="%s needs a version." ;;
      err_missing_mirror) fmt="--mirror needs a URL." ;;
      err_unknown_arg) fmt="Unknown option: %s (try --help)" ;;
      err_conflict) fmt="--version and --pre-release cannot be combined." ;;
      err_os) fmt="Unsupported operating system: %s" ;;
      err_arch) fmt="Unsupported architecture: %s" ;;
      pinned) fmt="Pinned version: %s" ;;
      err_no_version) fmt="Could not determine the latest version. Check your connection, or pass --version." ;;
      latest_stable) fmt="Latest stable: %s" ;;
      latest_pre) fmt="Latest pre-release: %s" ;;
      downloading) fmt="Downloading %s" ;;
      mirror) fmt="Trying mirror: %s" ;;
      err_download) fmt="Download failed: %s\nCheck your connection and retry, or pass --mirror <url>." ;;
      warn_no_sums) fmt="SHA256SUMS unavailable; skipping verification." ;;
      warn_no_entry) fmt="SHA256SUMS has no entry for %s; skipping verification." ;;
      err_checksum) fmt="%s checksum mismatch; installation aborted." ;;
      verified) fmt="Verified %s" ;;
      confirm_mac) fmt="Install roost into /Applications?" ;;
      confirm_apt) fmt="Install %s with apt (and its dependencies)?" ;;
      confirm_rpm) fmt="Install %s with %s (and its dependencies)?" ;;
      confirm_tar) fmt="Install roost into %s?" ;;
      err_no_tty) fmt="Cannot confirm in a non-interactive shell; pass --yes for unattended installs." ;;
      err_read) fmt="Could not read confirmation; pass --yes for unattended installs." ;;
      err_cancel) fmt="Installation cancelled." ;;
      detected_macos) fmt="Detected macOS (%s)" ;;
      detected_linux) fmt="Detected Linux (%s)" ;;
      detected_debian) fmt="Detected Debian / Ubuntu" ;;
      detected_rpm) fmt="Detected RPM-based distro (%s)" ;;
      err_mount) fmt="Could not mount the disk image: %s" ;;
      mac_done) fmt="Installed. Open roost from Launchpad." ;;
      mac_cleanup) fmt="Could not detach the mounted image: %s" ;;
      linux_no_pacman) fmt="No native pacman package; installing the archive into %s instead." ;;
      linux_no_pm) fmt="No supported package manager found; installing the archive into %s instead." ;;
      linux_done) fmt="Installed. Re-run this script to upgrade later." ;;
      linux_tar_done) fmt="Installed. Launch it from your app menu or run %s." ;;
      linux_tar_gtk) fmt="Requires GTK 4.14+ (and a display). Re-run this script to upgrade later." ;;
      err_tar_format) fmt="%s is not a .tar.gz archive." ;;
      err_tar_traversal) fmt="Archive contains unsafe paths; aborted." ;;
      err_tar_missing) fmt="Archive does not contain a roost executable." ;;
      confirm_server) fmt="Install roostd into %s?" ;;
      server_done) fmt="Installed roostd %s: %s. Start it with roostd serve, check it with roostd status, and re-run this script to upgrade." ;;
      server_path_hint) fmt="%s is not on your PATH; add it or run roostd by its full path." ;;
      err_tar_missing_server) fmt="Archive does not contain a roostd executable." ;;
    esac
  fi
  # shellcheck disable=SC2059
  printf "$fmt" "$@"
}

info()  { printf "  %b▸%b %s\n" "$ACCENT" "$RESET" "$*" >&2; }
ok()    { printf "  %b✓%b %s\n" "$GREEN" "$RESET" "$*" >&2; }
warn()  { printf "  %b!%b %s\n" "$YELLOW" "$RESET" "$*" >&2; }
error() { printf "  %b✗%b %s\n" "$RED" "$RESET" "$*" >&2; exit 1; }

need() {
  command -v "$1" >/dev/null 2>&1 || error "$(t need "$1")"
}

cleanup() {
  local rc=$?
  if [[ -n "$CURL_PID" ]]; then
    kill "$CURL_PID" 2>/dev/null || true
  fi
  if [[ -n "$MOUNTED_VOLUME" && -d "$MOUNTED_VOLUME" ]]; then
    hdiutil detach "$MOUNTED_VOLUME" -quiet -force >/dev/null 2>&1 || true
    MOUNTED_VOLUME=""
  fi
  if [[ -n "$TEMP_DIR" && -d "$TEMP_DIR" ]]; then
    rm -rf "$TEMP_DIR"
  fi
  exit $rc
}
trap cleanup EXIT

usage() {
  printf '%s\n\n%s\n%s\n\n%s\n%s\n' \
    "$(t usage_header)" \
    "$(t usage_usage)" \
    "$(t usage_cmd)" \
    "$(t usage_options)" \
    "$(t usage_help)"
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -v|--version)
      [[ $# -ge 2 && -n "$2" && "$2" != -* ]] || error "$(t err_missing_version "$1")"
      OPT_VERSION="$2"
      shift 2
      ;;
    -p|--pre-release)
      OPT_PRE_RELEASE=true
      shift
      ;;
    --server)
      OPT_SERVER=true
      shift
      ;;
    -y|--yes)
      OPT_YES=true
      shift
      ;;
    --skip-github)
      SKIP_GITHUB=1
      shift
      ;;
    --mirror)
      [[ $# -ge 2 && -n "$2" ]] || error "$(t err_missing_mirror)"
      OPT_MIRROR="$2"
      shift 2
      ;;
    --lang)
      [[ $# -ge 2 && -n "$2" ]] || error "$(t err_unknown_arg "--lang")"
      if [[ "$2" == zh* ]]; then UI_LANG=zh; else UI_LANG=en; fi
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *) error "$(t err_unknown_arg "$1")" ;;
  esac
done

if [[ -n "$OPT_VERSION" && "$OPT_PRE_RELEASE" == "true" ]]; then
  error "$(t err_conflict)"
fi
[[ -n "$OPT_MIRROR" ]] && GITHUB_MIRRORS=("$OPT_MIRROR")

detect_os() {
  case "$(uname -s)" in
    Darwin) echo "macos" ;;
    Linux) echo "linux" ;;
    *) error "$(t err_os "$(uname -s)")" ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    arm64|aarch64) echo "arm64" ;;
    *) error "$(t err_arch "$(uname -m)")" ;;
  esac
}

# 依次尝试 GitHub 直连和镜像，打印第一个成功的响应地址。
fetch_first() {
  local url="$1" urls=() u
  if [[ "$SKIP_GITHUB" != "1" ]]; then
    urls+=("$url")
  fi
  for u in "${GITHUB_MIRRORS[@]}"; do
    urls+=("${u}/${url}")
  done
  for u in "${urls[@]}"; do
    local body
    if body="$(curl -fsSL --retry 2 --connect-timeout 15 "$u" 2>/dev/null)"; then
      printf '%s' "$body"
      return 0
    fi
  done
  return 1
}

resolve_tag() {
  if [[ -n "$OPT_VERSION" ]]; then
    local tag="$OPT_VERSION"
    [[ "$tag" == v* ]] || tag="v$tag"
    info "$(t pinned "${tag}")"
    printf '%s\n' "$tag"
    return
  fi

  local response tag="" api_url path
  if [[ "$OPT_PRE_RELEASE" == "true" ]]; then
    api_url="${API}/releases?per_page=20"
    path="releases?per_page=20"
  else
    api_url="${API}/releases/latest"
    path="releases/latest"
  fi

  response="$(curl -fsSL --retry 2 --connect-timeout 15 "$api_url" 2>/dev/null || true)"
  if [[ -n "$response" ]]; then
    if [[ "$OPT_PRE_RELEASE" == "true" ]]; then
      tag="$(printf '%s' "$response" | sed -nE 's/.*"tag_name"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' | sed -n '1p')"
    else
      tag="$(printf '%s' "$response" | sed -nE 's/.*"tag_name"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' | sed -n '1p')"
    fi
  fi

  # API 被限流或不可达时，从 releases/latest 的跳转地址取 tag。
  if [[ -z "$tag" && "$OPT_PRE_RELEASE" != "true" ]]; then
    local bases=() base loc
    [[ "$SKIP_GITHUB" != "1" ]] && bases+=("${GITHUB}/${path}")
    for base in "${GITHUB_MIRRORS[@]}"; do
      bases+=("${base}/${GITHUB}/${path}")
    done
    for base in "${bases[@]}"; do
      loc="$(curl -sSI --connect-timeout 10 "$base" 2>/dev/null | tr -d '\r' | awk 'tolower($1)=="location:"{print $2; exit}' || true)"
      tag="$(printf '%s' "$loc" | sed -nE 's#.*/releases/tag/([^?/#]+).*#\1#p')"
      [[ -n "$tag" ]] && break
    done
  fi

  [[ -n "$tag" ]] || error "$(t err_no_version)"
  if [[ "$OPT_PRE_RELEASE" == "true" ]]; then
    info "$(t latest_pre "${tag}")"
  else
    info "$(t latest_stable "${tag}")"
  fi
  printf '%s\n' "$tag"
}

make_temp_dir() {
  TEMP_DIR="$(mktemp -d)"
}

size_of() {
  local n
  n="$(stat -c%s "$1" 2>/dev/null || true)"
  if [[ -z "$n" ]]; then
    n="$(stat -f%z "$1" 2>/dev/null || true)"
  fi
  printf '%s' "${n:-0}"
}

format_size() {
  awk -v b="$1" 'BEGIN {
    if (b >= 1073741824) printf "%.1fGB", b / 1073741824;
    else if (b >= 1048576) printf "%.1fMB", b / 1048576;
    else if (b >= 1024) printf "%.0fKB", b / 1024;
    else printf "%dB", b;
  }'
}

# draw_progress <current> <total>: one compact in-place progress line.
draw_progress() {
  local cur="$1" total="$2" width=22 pct filled i bar=""
  pct=$(( cur * 100 / total ))
  (( pct > 100 )) && pct=100
  filled=$(( pct * width / 100 ))
  for ((i = 0; i < filled; i++)); do bar="${bar}█"; done
  local rest=""
  for ((i = filled; i < width; i++)); do rest="${rest}░"; done
  printf '\r\033[K  %b%s%b%s%b  %b%3d%%%b  %s / %s' \
    "$ACCENT" "$bar" "$DIM" "$rest" "$RESET" \
    "$BOLD" "$pct" "$RESET" \
    "$(format_size "$cur")" "$(format_size "$total")" >&2
}

# download_with_progress <url> <dest>: live compact bar, quiet when piped.
download_with_progress() {
  local url="$1" dest="$2" total=0 rc=0 err="${TEMP_DIR}/curl.err"
  if [[ "$TTY" == "1" ]]; then
    total="$(curl -fsIL --connect-timeout 15 "$url" 2>/dev/null | tr -d '\r' \
      | awk 'tolower($1)=="content-length:"{v=$2} END{print v+0}' || true)"
    total="${total:-0}"
  fi

  curl -fsSL --retry 3 --retry-delay 2 --connect-timeout 15 --show-error \
    -o "$dest" "$url" 2>"$err" &
  CURL_PID=$!

  if [[ "$TTY" == "1" && "$total" -gt 0 ]]; then
    while kill -0 "$CURL_PID" 2>/dev/null; do
      draw_progress "$(size_of "$dest")" "$total"
      sleep 0.1
    done
  fi
  if wait "$CURL_PID"; then rc=0; else rc=$?; fi
  CURL_PID=""

  if [[ "$rc" -ne 0 ]]; then
    [[ "$TTY" == "1" ]] && printf '\r\033[K' >&2
    return "$rc"
  fi
  if [[ "$TTY" == "1" ]]; then
    if [[ "$total" -le 0 ]]; then
      total="$(size_of "$dest")"
    fi
    if [[ "$total" -gt 0 ]]; then
      draw_progress "$total" "$total"
      printf '\n' >&2
    fi
  fi
  return 0
}

# 下载到 $2，直连失败自动换镜像。
download_asset() {
  local url="$1" destination="$2" urls=() u
  if [[ "$SKIP_GITHUB" != "1" ]]; then
    urls+=("$url")
  fi
  for u in "${GITHUB_MIRRORS[@]}"; do
    urls+=("${u}/${url}")
  done

  info "$(t downloading "$(basename "$destination")")"
  for u in "${urls[@]}"; do
    if [[ "$u" != "$url" ]]; then
      info "$(t mirror "${u%%/https://*}")"
    fi
    if download_with_progress "$u" "$destination"; then
      return
    fi
  done
  error "$(t err_download "$url")"
}

# 有 SHA256SUMS 就校验，校验不过直接中止。
verify_checksum() {
  local file="$1" tag="$2" sums name expected actual
  sums="${TEMP_DIR}/SHA256SUMS"
  fetch_first "${GITHUB}/releases/download/${tag}/SHA256SUMS" > "$sums" 2>/dev/null || {
    warn "$(t warn_no_sums)"
    return
  }
  name="$(basename "$file")"
  expected="$(awk -v n="$name" '$2 == n || $2 == "*"n { print $1; exit }' "$sums")"
  if [[ -z "$expected" ]]; then
    warn "$(t warn_no_entry "$name")"
    return
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file" | awk '{print $1}')"
  else
    actual="$(shasum -a 256 "$file" | awk '{print $1}')"
  fi
  if [[ "$actual" != "$expected" ]]; then
    error "$(t err_checksum "$name")"
  fi
  ok "$(t verified "$name")"
}

confirm_action() {
  local prompt="$1" reply
  [[ "$OPT_YES" == "true" ]] && return

  printf "  %b▸%b %s [Y/n] " "$ACCENT" "$RESET" "$prompt" >/dev/tty 2>/dev/null \
    || error "$(t err_no_tty)"
  if ! IFS= read -r reply </dev/tty; then
    error "$(t err_read)"
  fi
  case "$reply" in
    ''|y|Y|yes|YES) ;;
    *) error "$(t err_cancel)" ;;
  esac
}

as_root() {
  if [[ ${EUID:-$(id -u)} -eq 0 ]]; then
    "$@"
  else
    need sudo
    sudo "$@"
  fi
}

install_macos() {
  local arch="$1" tag="$2" version="${2#v}" dmg_url dmg mountpoint app log candidate
  info "$(t detected_macos "$arch")"
  need hdiutil
  make_temp_dir

  # Releases ship the macOS app per architecture since 0.3: the DMG name
  # carries the architecture next to the version.
  dmg_url="${GITHUB}/releases/download/${tag}/roost-${version}-${arch}.dmg"
  dmg="${TEMP_DIR}/roost-${version}-${arch}.dmg"
  download_asset "$dmg_url" "$dmg"
  verify_checksum "$dmg" "$tag"

  mountpoint="${TEMP_DIR}/mnt"
  log="${TEMP_DIR}/hdiutil.log"
  mkdir -p "$mountpoint"
  if ! hdiutil attach "$dmg" -nobrowse -readonly -mountpoint "$mountpoint" >"$log" 2>&1; then
    error "$(t err_mount "$(tail -n 3 "$log" 2>/dev/null | tr '\n' ' ')")"
  fi
  MOUNTED_VOLUME="$mountpoint"

  app="${mountpoint}/roost.app"
  if [[ ! -d "$app" ]]; then
    for candidate in "${mountpoint}"/*.app; do
      [[ -d "$candidate" ]] && app="$candidate"
      break
    done
  fi
  [[ -d "$app" ]] || error "$(t err_mount "roost.app not found in image")"

  confirm_action "$(t confirm_mac)"
  as_root ditto "$app" /Applications/roost.app
  if ! hdiutil detach "$mountpoint" -quiet; then
    warn "$(t mac_cleanup "$mountpoint")"
  fi
  MOUNTED_VOLUME=""
  as_root xattr -dr com.apple.quarantine /Applications/roost.app 2>/dev/null || true
  ok "$(t mac_done)"
}

install_linux_deb() {
  local arch="$1" tag="$2" version="${2#v}" deb_arch package_name package_url package
  case "$arch" in
    amd64) deb_arch="amd64" ;;
    arm64) deb_arch="arm64" ;;
  esac
  package_name="roost_${version}_${deb_arch}.deb"
  package_url="${GITHUB}/releases/download/${tag}/${package_name}"
  info "$(t detected_debian)"
  need apt-get
  make_temp_dir
  package="${TEMP_DIR}/${package_name}"
  download_asset "$package_url" "$package"
  verify_checksum "$package" "$tag"
  confirm_action "$(t confirm_apt "${package_name}")"
  as_root apt-get install -y "$package"
  ok "$(t linux_done)"
}

install_linux_rpm() {
  local arch="$1" tag="$2" manager="$3" version="${2#v}" rpm_arch package_name package_url package
  case "$arch" in
    amd64) rpm_arch="x86_64" ;;
    arm64) rpm_arch="aarch64" ;;
  esac
  package_name="roost-${version}-1.${rpm_arch}.rpm"
  package_url="${GITHUB}/releases/download/${tag}/${package_name}"
  info "$(t detected_rpm "$manager")"
  make_temp_dir
  package="${TEMP_DIR}/${package_name}"
  download_asset "$package_url" "$package"
  verify_checksum "$package" "$tag"
  confirm_action "$(t confirm_rpm "$manager" "${package_name}")"
  case "$manager" in
    dnf) as_root dnf install -y "$package" ;;
    yum) as_root yum install -y "$package" ;;
    zypper) as_root zypper --non-interactive install "$package" ;;
  esac
  ok "$(t linux_done)"
}

# 没有对应发行版的安装包（比如 Arch）时，把归档装到用户目录。
install_linux_tar() {
  local arch="$1" tag="$2" version="${2#v}" archive_name archive_url archive
  local app_dir="$HOME/.local/roost.app" bin_dir="$HOME/.local/bin"
  local data_home="${XDG_DATA_HOME:-$HOME/.local/share}"
  local desktop_file="${data_home}/applications/roost.desktop"
  local staging work line

  archive_name="roost-${version}-linux-${arch}.tar.gz"
  archive_url="${GITHUB}/releases/download/${tag}/${archive_name}"
  make_temp_dir
  archive="${TEMP_DIR}/${archive_name}"
  download_asset "$archive_url" "$archive"
  verify_checksum "$archive" "$tag"
  confirm_action "$(t confirm_tar "${app_dir}")"

  staging="${TEMP_DIR}/stage"
  work="${TEMP_DIR}/check"
  mkdir -p "$staging" "$work"
  tar -tzf "$archive" >"$work/names" 2>/dev/null || error "$(t err_tar_format "${archive_name}")"
  if grep -Eq '^/|(^|/)\.\.(/|$)' "$work/names"; then
    error "$(t err_tar_traversal)"
  fi
  tar -xzf "$archive" -C "$staging"
  [[ -x "$staging/roost" ]] || error "$(t err_tar_missing)"
  rm -rf "$app_dir"
  mkdir -p "$HOME/.local"
  mv "$staging" "$app_dir"

  mkdir -p "$bin_dir"
  ln -sf "$app_dir/roost" "$bin_dir/roost"

  if [[ -f "$app_dir/roost.desktop" ]]; then
    mkdir -p "${data_home}/applications"
    while IFS= read -r line || [[ -n "$line" ]]; do
      case "$line" in
        "Exec=roost"|"Exec=roost "*) line="Exec=\"${app_dir}/roost\"${line#Exec=roost}" ;;
        "Icon=roost") [[ -f "$app_dir/roost.png" ]] && line="Icon=${app_dir}/roost.png" ;;
      esac
      printf '%s\n' "$line"
    done <"$app_dir/roost.desktop" >"$desktop_file"
  fi
  update-desktop-database "$data_home/applications" >/dev/null 2>&1 || true

  ok "$(t linux_tar_done "${bin_dir}/roost")"
  info "$(t linux_tar_gtk)"
}

install_linux() {
  local arch="$1" tag="$2"

  if command -v pacman >/dev/null 2>&1; then
    # 发版产物里没有 pacman 包，装到用户目录。
    info "$(t detected_linux "$arch")"
    warn "$(t linux_no_pacman "$HOME/.local/roost.app")"
    install_linux_tar "$arch" "$tag"
  elif command -v apt-get >/dev/null 2>&1 && command -v dpkg >/dev/null 2>&1; then
    install_linux_deb "$arch" "$tag"
  elif command -v dnf >/dev/null 2>&1; then
    install_linux_rpm "$arch" "$tag" dnf
  elif command -v yum >/dev/null 2>&1; then
    install_linux_rpm "$arch" "$tag" yum
  elif command -v zypper >/dev/null 2>&1; then
    install_linux_rpm "$arch" "$tag" zypper
  else
    info "$(t detected_linux "$arch")"
    warn "$(t linux_no_pm "$HOME/.local/roost.app")"
    install_linux_tar "$arch" "$tag"
  fi
}

# Termux 没有可用的 Linux 桌面包，发的服务端归档是 android 构建。
server_platform_os() {
  if [[ "${PREFIX:-}" == *com.termux* ]]; then
    echo android
  else
    detect_os
  fi
}

# 纯服务端 roostd：下载对应平台归档，校验后把静态二进制装进 bin 目录。
install_server() {
  local arch="$1" tag="$2" version="${2#v}" os archive_name archive_url archive
  local staging names binary bin_dir staged

  os="$(server_platform_os)"
  archive_name="roostd-${version}-${os}-${arch}.tar.gz"
  archive_url="${GITHUB}/releases/download/${tag}/${archive_name}"
  make_temp_dir
  archive="${TEMP_DIR}/${archive_name}"
  download_asset "$archive_url" "$archive"
  verify_checksum "$archive" "$tag"

  staging="${TEMP_DIR}/stage"
  names="${TEMP_DIR}/names"
  mkdir -p "$staging"
  tar -tzf "$archive" >"$names" 2>/dev/null || error "$(t err_tar_format "${archive_name}")"
  if grep -Eq '^/|(^|/)\.\.(/|$)' "$names"; then
    error "$(t err_tar_traversal)"
  fi
  tar -xzf "$archive" -C "$staging"
  binary="${staging}/roostd"
  [[ -x "$binary" ]] || error "$(t err_tar_missing_server)"

  bin_dir="${ROOST_BIN_DIR:-}"
  if [[ -z "$bin_dir" ]]; then
    if [[ ${EUID:-$(id -u)} -eq 0 ]] || command -v sudo >/dev/null 2>&1; then
      bin_dir="/usr/local/bin"
    elif [[ -n "${PREFIX:-}" && -w "${PREFIX}/bin" ]]; then
      bin_dir="${PREFIX}/bin"
    else
      bin_dir="${HOME}/.local/bin"
    fi
  fi

  confirm_action "$(t confirm_server "${bin_dir}/roostd")"
  # 先写同目录临时文件再 rename：正在运行的旧 roostd 不会挡住替换。
  staged="${bin_dir}/.roostd.$$"
  if [[ "$bin_dir" == "/usr/local/bin" && ${EUID:-$(id -u)} -ne 0 ]]; then
    as_root install -d -m 0755 "$bin_dir"
    as_root install -m 0755 "$binary" "$staged"
    as_root mv -f "$staged" "${bin_dir}/roostd"
  else
    mkdir -p "$bin_dir"
    install -m 0755 "$binary" "$staged"
    mv -f "$staged" "${bin_dir}/roostd"
  fi
  ok "$(t server_done "$version" "${bin_dir}/roostd")"
  if [[ ":${PATH}:" != *":${bin_dir}:"* ]]; then
    warn "$(t server_path_hint "$bin_dir")"
  fi
}

main() {
  local os arch tag
  need curl
  if [[ "$OPT_SERVER" == "true" ]]; then
    printf '\n  %broostd%b %b·%b %binstaller%b\n\n' "$BOLD" "$RESET" "$DIM" "$RESET" "$DIM" "$RESET" >&2
  else
    printf '\n  %broost%b %b·%b %binstaller%b\n\n' "$BOLD" "$RESET" "$DIM" "$RESET" "$DIM" "$RESET" >&2
  fi
  os="$(detect_os)"
  arch="$(detect_arch)"
  tag="$(resolve_tag)"

  if [[ "$OPT_SERVER" == "true" ]]; then
    install_server "$arch" "$tag"
    return
  fi

  case "$os" in
    macos) install_macos "$arch" "$tag" ;;
    linux) install_linux "$arch" "$tag" ;;
  esac
}

main
