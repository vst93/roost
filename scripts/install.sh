#!/usr/bin/env bash
#
# roost installer for macOS and Linux.
#
# Examples:
#   curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash
#   curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --pre-release
#   curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --version 0.4.0
#
# 国内网络：GitHub 直连失败时会自动改用镜像；也可以加 --skip-github 只用镜像，
# 或用 --mirror <url> 指定镜像前缀。curl 会读取 HTTPS_PROXY / ALL_PROXY 环境变量。
# Windows 使用 scripts/install.ps1。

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
OPT_YES=false
SKIP_GITHUB="${SKIP_GITHUB:-0}"
OPT_MIRROR="${ROOST_MIRROR:-}"
TEMP_DIR=""

if [[ -t 2 ]]; then
  BLUE='\033[1;34m'
  YELLOW='\033[1;33m'
  RED='\033[1;31m'
  RESET='\033[0m'
else
  BLUE=''
  YELLOW=''
  RED=''
  RESET=''
fi

info()  { printf "%b==>%b %s\n" "$BLUE" "$RESET" "$*" >&2; }
warn()  { printf "%b!!%b %s\n" "$YELLOW" "$RESET" "$*" >&2; }
error() { printf "%b!!%b %s\n" "$RED" "$RESET" "$*" >&2; exit 1; }

need() {
  command -v "$1" >/dev/null 2>&1 || error "需要 '$1'，请先安装后重试。"
}

cleanup() {
  if [[ -n "$TEMP_DIR" && -d "$TEMP_DIR" ]]; then
    rm -rf "$TEMP_DIR"
  fi
}
trap cleanup EXIT

usage() {
  cat <<'EOF'
roost 安装脚本

用法:
  install.sh [选项]

选项:
  -v, --version <版本>      安装指定版本 (如 0.4.0)
  -p, --pre-release         安装最新预览版
  -y, --yes                 不询问确认，适用于自动化环境
      --skip-github         只使用 GitHub 镜像下载
      --mirror <url>        指定镜像前缀，如 https://ghfast.top
  -h, --help                显示帮助
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -v|--version)
      [[ $# -ge 2 && -n "$2" && "$2" != -* ]] || error "$1 需要一个版本号。"
      OPT_VERSION="$2"
      shift 2
      ;;
    -p|--pre-release)
      OPT_PRE_RELEASE=true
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
      [[ $# -ge 2 && -n "$2" ]] || error "--mirror 需要一个地址。"
      OPT_MIRROR="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *) error "未知参数: $1 (使用 --help 查看帮助)" ;;
  esac
done

if [[ -n "$OPT_VERSION" && "$OPT_PRE_RELEASE" == "true" ]]; then
  error "--version 和 --pre-release 不能同时使用。"
fi
[[ -n "$OPT_MIRROR" ]] && GITHUB_MIRRORS=("$OPT_MIRROR")

detect_os() {
  case "$(uname -s)" in
    Darwin) echo "macos" ;;
    Linux) echo "linux" ;;
    *) error "不支持的操作系统: $(uname -s)" ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    arm64|aarch64) echo "arm64" ;;
    *) error "不支持的架构: $(uname -m)" ;;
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
    info "指定版本: ${tag}"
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

  [[ -n "$tag" ]] || error "无法获取最新版本号，请检查网络，或用 --version 指定版本。"
  if [[ "$OPT_PRE_RELEASE" == "true" ]]; then
    info "最新预览版: ${tag}"
  else
    info "最新稳定版: ${tag}"
  fi
  printf '%s\n' "$tag"
}

make_temp_dir() {
  TEMP_DIR="$(mktemp -d)"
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

  info "下载 $(basename "$destination") ..."
  for u in "${urls[@]}"; do
    if [[ "$u" != "$url" ]]; then
      info "尝试镜像: ${u%%/https://*}"
    fi
    if curl -fL --retry 3 --retry-delay 2 --connect-timeout 15 --show-error --progress-bar \
      -o "$destination" "$u"; then
      return
    fi
  done
  error "下载失败: ${url}
请检查网络，或稍后重试；也可以用 --mirror 指定镜像。"
}

# 有 SHA256SUMS 就校验，校验不过直接中止。
verify_checksum() {
  local file="$1" tag="$2" sums name expected actual
  sums="${TEMP_DIR}/SHA256SUMS"
  fetch_first "${GITHUB}/releases/download/${tag}/SHA256SUMS" > "$sums" 2>/dev/null || {
    warn "未获取到 SHA256SUMS，跳过校验。"
    return
  }
  name="$(basename "$file")"
  expected="$(awk -v n="$name" '$2 == n || $2 == "*"n { print $1; exit }' "$sums")"
  if [[ -z "$expected" ]]; then
    warn "SHA256SUMS 中没有 ${name}，跳过校验。"
    return
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file" | awk '{print $1}')"
  else
    actual="$(shasum -a 256 "$file" | awk '{print $1}')"
  fi
  if [[ "$actual" != "$expected" ]]; then
    error "${name} 校验和不匹配，已中止安装。"
  fi
  info "校验通过: ${name}"
}

confirm_action() {
  local prompt="$1" reply
  [[ "$OPT_YES" == "true" ]] && return

  printf "%b==>%b %s [Y/n] " "$BLUE" "$RESET" "$prompt" >/dev/tty 2>/dev/null \
    || error "当前环境无法交互确认；自动化安装请添加 --yes。"
  if ! IFS= read -r reply </dev/tty; then
    error "无法读取确认；自动化安装请添加 --yes。"
  fi
  case "$reply" in
    ''|y|Y|yes|YES) ;;
    *) error "已取消安装。" ;;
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
  local arch="$1" tag="$2" version="${2#v}" dmg_url dmg mountpoint app
  info "检测到 macOS (${arch})"
  need hdiutil
  make_temp_dir

  # Releases ship the macOS app per architecture since 0.3: the DMG name
  # carries the architecture next to the version.
  dmg_url="${GITHUB}/releases/download/${tag}/roost-${version}-${arch}.dmg"
  dmg="${TEMP_DIR}/roost-${version}-${arch}.dmg"
  download_asset "$dmg_url" "$dmg"
  verify_checksum "$dmg" "$tag"

  mountpoint="$(hdiutil attach "$dmg" -nobrowse -quiet | sed -n 's#^.*\(/Volumes/.*\)$#\1#p' | tail -1)"
  app="${mountpoint}/roost.app"
  [[ -n "$mountpoint" && -d "$app" ]] || error "无法挂载安装镜像。"
  confirm_action "将 roost 安装到 /Applications？"
  as_root ditto "$app" /Applications/roost.app
  hdiutil detach "$mountpoint" -quiet
  as_root xattr -dr com.apple.quarantine /Applications/roost.app 2>/dev/null || true
  info "安装完成，可从启动台打开 roost。"
}

install_linux_deb() {
  local arch="$1" tag="$2" version="${2#v}" deb_arch package_name package_url package
  case "$arch" in
    amd64) deb_arch="amd64" ;;
    arm64) deb_arch="arm64" ;;
  esac
  package_name="roost_${version}_${deb_arch}.deb"
  package_url="${GITHUB}/releases/download/${tag}/${package_name}"
  info "检测到 Debian / Ubuntu"
  need apt-get
  make_temp_dir
  package="${TEMP_DIR}/${package_name}"
  download_asset "$package_url" "$package"
  verify_checksum "$package" "$tag"
  confirm_action "使用 apt 安装 ${package_name} 及所需依赖？"
  as_root apt-get install -y "$package"
  info "安装完成。以后重新运行本脚本即可升级。"
}

install_linux_rpm() {
  local arch="$1" tag="$2" manager="$3" version="${2#v}" rpm_arch package_name package_url package
  case "$arch" in
    amd64) rpm_arch="x86_64" ;;
    arm64) rpm_arch="aarch64" ;;
  esac
  package_name="roost-${version}-1.${rpm_arch}.rpm"
  package_url="${GITHUB}/releases/download/${tag}/${package_name}"
  info "检测到 RPM 系发行版 (${manager})"
  make_temp_dir
  package="${TEMP_DIR}/${package_name}"
  download_asset "$package_url" "$package"
  verify_checksum "$package" "$tag"
  confirm_action "使用 ${manager} 安装 ${package_name} 及所需依赖？"
  case "$manager" in
    dnf) as_root dnf install -y "$package" ;;
    yum) as_root yum install -y "$package" ;;
    zypper) as_root zypper --non-interactive install "$package" ;;
  esac
  info "安装完成。以后重新运行本脚本即可升级。"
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
  confirm_action "安装 roost 到 ${app_dir}？"

  staging="${TEMP_DIR}/stage"
  work="${TEMP_DIR}/check"
  mkdir -p "$staging" "$work"
  tar -tzf "$archive" >"$work/names" 2>/dev/null || error "${archive_name} 不是 .tar.gz 归档。"
  if grep -Eq '^/|(^|/)\.\.(/|$)' "$work/names"; then
    error "归档中包含越界路径，已中止。"
  fi
  tar -xzf "$archive" -C "$staging"
  [[ -x "$staging/roost" ]] || error "归档中没有 roost 可执行文件。"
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

  info "安装完成。可从应用菜单或运行 ${bin_dir}/roost 打开。"
  info "需要 GTK 4.14+（以及可用的显示环境）。以后重新运行本脚本即可升级。"
}

install_linux() {
  local arch="$1" tag="$2"
  info "检测到 Linux (${arch})"

  if command -v pacman >/dev/null 2>&1; then
    # 发版产物里没有 pacman 包，装到用户目录。
    warn "没有 pacman 专用包，改用归档安装到 ~/.local/roost.app。"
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
    warn "未检测到常见包管理器，改用归档安装到 ~/.local/roost.app。"
    install_linux_tar "$arch" "$tag"
  fi
}

main() {
  local os arch tag
  need curl
  os="$(detect_os)"
  arch="$(detect_arch)"
  tag="$(resolve_tag)"
  info "roost 安装脚本"

  case "$os" in
    macos) install_macos "$arch" "$tag" ;;
    linux) install_linux "$arch" "$tag" ;;
  esac
}

main
