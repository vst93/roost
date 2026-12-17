# roost installer for Windows.
#
# Examples (PowerShell):
#   irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1 | iex
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1))) -Version 0.4.0
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1))) -PreRelease
#
# 国内网络：GitHub 直连失败会自动换镜像；也可以加 -SkipGitHub 只用镜像，
# 或用 -Mirror <url> 指定镜像前缀。也可以用环境变量 ROOST_VERSION / ROOST_MIRROR。

param(
    [Alias('v')][string]$Version = $env:ROOST_VERSION,
    [switch]$PreRelease,
    [switch]$SkipGitHub,
    [switch]$Silent,
    [Alias('m')][string]$Mirror = $env:ROOST_MIRROR
)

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

function Write-Info($Message) { Write-Host "==> $Message" }
function Write-Warn2($Message) { Write-Warning $Message }

function Resolve-Tag {
    if ($Version) {
        $tag = $Version.Trim()
        if ($tag -notmatch '^v') { $tag = "v$tag" }
        Write-Info "指定版本: $tag"
        return $tag
    }

    $headers = @{ 'User-Agent' = 'roost-install' }
    try {
        if ($PreRelease) {
            $releases = Invoke-RestMethod -Uri "$Api/releases?per_page=20" -Headers $headers
            $rel = $releases | Where-Object { -not $_.draft } | Select-Object -First 1
            if ($rel -and $rel.tag_name) {
                Write-Info "最新预览版: $($rel.tag_name)"
                return $rel.tag_name
            }
        } else {
            $rel = Invoke-RestMethod -Uri "$Api/releases/latest" -Headers $headers
            if ($rel -and $rel.tag_name) {
                Write-Info "最新稳定版: $($rel.tag_name)"
                return $rel.tag_name
            }
        }
    } catch {
        Write-Warn2 "GitHub API 不可用，尝试从 releases/latest 获取版本号..."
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
    throw "无法获取最新版本号，请检查网络，或用 -Version 指定版本。"
}

function Get-WithMirrors([string]$Url, [string]$OutFile) {
    $urls = @()
    if (-not $SkipGitHub) { $urls += $Url }
    foreach ($m in $Mirrors) { $urls += "$m/$Url" }
    foreach ($u in $urls) {
        try {
            if ($u -ne $Url) { Write-Info "尝试镜像: $u" }
            Invoke-WebRequest -Uri $u -OutFile $OutFile -MaximumRedirection 10
            if ((Test-Path $OutFile) -and ((Get-Item $OutFile).Length -gt 0)) { return }
        } catch {
            Write-Warn2 "下载失败: $($_.Exception.Message)"
        }
    }
    throw "下载失败: $Url（可稍后重试，或用 -Mirror 指定镜像）"
}

function Test-Checksum([string]$File, [string]$Tag) {
    $name = Split-Path $File -Leaf
    $sums = Join-Path $env:TEMP "roost-SHA256SUMS-$PID"
    try {
        Get-WithMirrors "$Github/releases/download/$Tag/SHA256SUMS" $sums
    } catch {
        Write-Warn2 "未获取到 SHA256SUMS，跳过校验。"
        return
    }
    $pattern = "^[0-9a-fA-F]{64}\s+\*?$([regex]::Escape($name))\s*$"
    $found = Select-String -Path $sums -Pattern $pattern | Select-Object -First 1
    if (-not $found) {
        Write-Warn2 "SHA256SUMS 中没有 $name，跳过校验。"
        return
    }
    $want = ($found.Line -split '\s+')[0].ToLower()
    $got = (Get-FileHash -Path $File -Algorithm SHA256).Hash.ToLower()
    if ($want -ne $got) { throw "$name 校验和不匹配，已中止安装。" }
    Write-Info "校验通过: $name"
}

function Get-Arch {
    $raw = $env:PROCESSOR_ARCHITECTURE
    if ($env:PROCESSOR_ARCHITEW6432) { $raw = $env:PROCESSOR_ARCHITEW6432 }
    switch ($raw.ToUpper()) {
        'AMD64' { return 'amd64' }
        'ARM64' { return 'arm64' }
        default { throw "不支持的架构: $raw" }
    }
}

try {
    $tag = Resolve-Tag
    $appVersion = $tag -replace '^v', ''
    $arch = Get-Arch
    $asset = "roost-setup-$appVersion-$arch.exe"
    $url = "$Github/releases/download/$tag/$asset"
    $file = Join-Path $env:TEMP $asset

    Write-Info "roost 安装脚本（$tag / $arch）"
    Write-Info "下载 $asset ..."
    Get-WithMirrors $url $file
    Test-Checksum $file $tag

    if ($Silent) {
        Write-Info "静默安装..."
        $proc = Start-Process -FilePath $file -ArgumentList '/S' -PassThru -Wait
        if ($proc.ExitCode -ne 0) { throw "安装程序退出码: $($proc.ExitCode)" }
        Write-Info "安装完成，可从开始菜单打开 roost。"
    } else {
        Write-Info "即将启动安装程序（SmartScreen 提示“未知发布者”时点“仍要运行”）。"
        Start-Process -FilePath $file -Wait
        Write-Info "安装结束，可从开始菜单打开 roost。"
    }
} catch {
    Write-Error $_.Exception.Message
    exit 1
}
