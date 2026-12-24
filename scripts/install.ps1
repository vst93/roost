# roost installer for Windows.
#
# Examples (PowerShell):
#   irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1 | iex
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1))) -Version 0.4.0
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1))) -PreRelease
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1))) -Server
#
# -Server installs the headless roostd relay instead of the desktop app.
#
# Behind a restricted network, GitHub failures fall back to mirrors; pass
# -SkipGitHub to use mirrors only, or -Mirror <url> for a custom prefix.
# ROOST_VERSION / ROOST_MIRROR env vars also work.
# Messages are English by default; pass -Lang zh (or ROOST_LANG=zh) for Chinese.

param(
    [Alias('v')][string]$Version = $env:ROOST_VERSION,
    [switch]$PreRelease,
    [switch]$Server,
    [switch]$SkipGitHub,
    [switch]$Silent,
    [Alias('m')][string]$Mirror = $env:ROOST_MIRROR,
    [string]$Lang = $env:ROOST_LANG
)

$UiLang = if ($Lang -like 'zh*') { 'zh' } else { 'en' }
function T([string]$En, [string]$Zh) { if ($UiLang -eq 'zh') { $Zh } else { $En } }

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
# Windows PowerShell 5.1 默认可能还在 TLS 1.0，GitHub 需要 TLS 1.2。
try { [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 } catch {}

$Repo = 'vst93/roost'
$Github = "https://github.com/$Repo"
$Api = "https://api.github.com/repos/$Repo"
if ($Mirror) {
    $Mirrors = @($Mirror)
} else {
    $Mirrors = @(
        'https://ghfast.top',
        'https://mirror.ghproxy.com',
        'https://gh-proxy.com',
        'https://gh-proxy.net'
    )
}

function Write-Info($Message) { Write-Host "  > $Message" }
function Write-Warn2($Message) { Write-Warning $Message }

function Resolve-Tag {
    if ($Version) {
        $tag = $Version.Trim()
        if ($tag -notmatch '^v') { $tag = "v$tag" }
        Write-Info (T "Pinned version: $tag" "指定版本: $tag")
        return $tag
    }

    $headers = @{ 'User-Agent' = 'roost-install' }
    try {
        if ($PreRelease) {
            $releases = Invoke-RestMethod -Uri "$Api/releases?per_page=20" -Headers $headers
            $rel = $releases | Where-Object { -not $_.draft } | Select-Object -First 1
            if ($rel -and $rel.tag_name) {
                Write-Info (T "Latest pre-release: $($rel.tag_name)" "最新预览版: $($rel.tag_name)")
                return $rel.tag_name
            }
        } else {
            $rel = Invoke-RestMethod -Uri "$Api/releases/latest" -Headers $headers
            if ($rel -and $rel.tag_name) {
                Write-Info (T "Latest stable: $($rel.tag_name)" "最新稳定版: $($rel.tag_name)")
                return $rel.tag_name
            }
        }
    } catch {
        Write-Warn2 (T "GitHub API unavailable; trying releases/latest..." "GitHub API 不可用，尝试从 releases/latest 获取版本号...")
    }

    # API 被限流或不可达时，从 releases/latest 的跳转地址取 tag。
    $urls = @()
    if (-not $SkipGitHub) { $urls += "$Github/releases/latest" }
    foreach ($m in $Mirrors) { $urls += "$m/$Github/releases/latest" }
    foreach ($u in $urls) {
        try {
            $out = & curl.exe -sSI --connect-timeout 10 $u 2>$null
            foreach ($line in $out) {
                if ($line -match '(?i)^location:\s*(\S+)') {
                    if ($Matches[1] -match '/releases/tag/([^/?#\s]+)') { return $Matches[1] }
                }
            }
        } catch { }
    }
    throw (T "Could not determine the latest version. Check your connection, or pass -Version." "无法获取最新版本号，请检查网络，或用 -Version 指定版本。")
}

function Get-WithMirrors([string]$Url, [string]$OutFile) {
    $urls = @()
    if (-not $SkipGitHub) { $urls += $Url }
    foreach ($m in $Mirrors) { $urls += "$m/$Url" }
    foreach ($u in $urls) {
        try {
            if ($u -ne $Url) { Write-Info (T "Trying mirror: $u" "尝试镜像: $u") }
            Invoke-WebRequest -Uri $u -OutFile $OutFile -MaximumRedirection 10
            if ((Test-Path $OutFile) -and ((Get-Item $OutFile).Length -gt 0)) { return }
        } catch {
            Write-Warn2 (T "Download failed: $($_.Exception.Message)" "下载失败: $($_.Exception.Message)")
        }
    }
    throw (T "Download failed: $Url (retry later, or pass -Mirror <url>)" "下载失败: $Url（可稍后重试，或用 -Mirror 指定镜像）")
}

function Test-Checksum([string]$File, [string]$Tag) {
    $name = Split-Path $File -Leaf
    $sums = Join-Path $env:TEMP "roost-SHA256SUMS-$PID"
    try {
        Get-WithMirrors "$Github/releases/download/$Tag/SHA256SUMS" $sums
    } catch {
        Write-Warn2 (T "SHA256SUMS unavailable; skipping verification." "未获取到 SHA256SUMS，跳过校验。")
        return
    }
    $pattern = "^[0-9a-fA-F]{64}\s+\*?$([regex]::Escape($name))\s*$"
    $found = Select-String -Path $sums -Pattern $pattern | Select-Object -First 1
    if (-not $found) {
        Write-Warn2 (T "SHA256SUMS has no entry for $name; skipping verification." "SHA256SUMS 中没有 $name，跳过校验。")
        return
    }
    $want = ($found.Line -split '\s+')[0].ToLower()
    $got = (Get-FileHash -Path $File -Algorithm SHA256).Hash.ToLower()
    if ($want -ne $got) { throw (T "$name checksum mismatch; installation aborted." "$name 校验和不匹配，已中止安装。") }
    Write-Info (T "Verified $name" "校验通过: $name")
}

function Get-Arch {
    $raw = $env:PROCESSOR_ARCHITECTURE
    if ($env:PROCESSOR_ARCHITEW6432) { $raw = $env:PROCESSOR_ARCHITEW6432 }
    switch ($raw.ToUpper()) {
        'AMD64' { return 'amd64' }
        'ARM64' { return 'arm64' }
        default { throw (T "Unsupported architecture: $raw" "不支持的架构: $raw") }
    }
}

try {
    $tag = Resolve-Tag
    $appVersion = $tag -replace '^v', ''
    $arch = Get-Arch

    Write-Host ""
    if ($Server) { Write-Host "  roostd installer" } else { Write-Host "  roost installer" }
    Write-Host ""

    if ($Server) {
        $asset = "roostd-$appVersion-windows-$arch.zip"
        $url = "$Github/releases/download/$tag/$asset"
        $file = Join-Path $env:TEMP $asset

        Write-Info (T "Detected Windows ($arch)" "检测到 Windows ($arch)")
        Write-Info (T "Downloading $asset" "下载 $asset")
        Get-WithMirrors $url $file
        Test-Checksum $file $tag

        $stage = Join-Path $env:TEMP "roostd-stage-$PID"
        if (Test-Path $stage) { Remove-Item -Recurse -Force $stage }
        Expand-Archive -Path $file -DestinationPath $stage -Force
        $bin = Get-ChildItem -Path $stage -Filter 'roostd.exe' -Recurse | Select-Object -First 1
        if (-not $bin) { throw (T "Archive does not contain roostd.exe." "归档中没有 roostd.exe。") }

        if ($env:ROOST_BIN_DIR) {
            $dir = $env:ROOST_BIN_DIR
        } else {
            $dir = Join-Path $env:LOCALAPPDATA 'Programs\roostd'
        }
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        $target = Join-Path $dir 'roostd.exe'
        try {
            Copy-Item -Path $bin.FullName -Destination $target -Force
        } catch {
            throw (T "Could not replace $target; stop any running roostd and retry." "无法覆盖 $target；请先停止正在运行的 roostd 后重试。")
        }
        Remove-Item -Recurse -Force $stage

        $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
        if (-not $userPath) { $userPath = '' }
        if (($userPath -split ';') -notcontains $dir) {
            if ($userPath) { $newPath = "$dir;$userPath" } else { $newPath = $dir }
            [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
            Write-Info (T "Added $dir to your user PATH; open a new terminal to run roostd." "已把 $dir 加入用户 PATH，新开终端后可直接运行 roostd。")
        }
        Write-Info (T "Installed roostd $appVersion to $target. Start it with roostd serve, check it with roostd status; re-run this script to upgrade." "已安装 roostd $appVersion 到 $target。用 roostd serve 启动，roostd status 查看状态；重新运行本脚本即可升级。")
        return
    }

    $asset = "roost-setup-$appVersion-$arch.exe"
    $url = "$Github/releases/download/$tag/$asset"
    $file = Join-Path $env:TEMP $asset

    Write-Info (T "Detected Windows ($arch)" "检测到 Windows ($arch)")
    Write-Info (T "Downloading $asset" "下载 $asset")
    Get-WithMirrors $url $file
    Test-Checksum $file $tag

    if ($Silent) {
        Write-Info (T "Installing silently..." "静默安装...")
        $proc = Start-Process -FilePath $file -ArgumentList '/S' -PassThru -Wait
        if ($proc.ExitCode -ne 0) { throw (T "Installer exited with code $($proc.ExitCode)" "安装程序退出码: $($proc.ExitCode)") }
        Write-Info (T "Installed. Open roost from the Start menu." "安装完成，可从开始菜单打开 roost。")
    } else {
        Write-Info (T "Starting the installer (click Run anyway if SmartScreen warns about an unknown publisher)." "即将启动安装程序（SmartScreen 提示“未知发布者”时点“仍要运行”）。")
        Start-Process -FilePath $file -Wait
        Write-Info (T "Install finished. Open roost from the Start menu." "安装结束，可从开始菜单打开 roost。")
    }
} catch {
    Write-Error $_.Exception.Message
    exit 1
}
