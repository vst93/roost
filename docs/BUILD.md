# 构建与运行

roost 用 [mygo](https://github.com/egoist/mygo) 的原生 UI 写成：一个 Go 程序，自绘界面，桌面端不需要 webview、不需要前端构建链。

## 前置

| 项 | 要求 | 说明 |
|---|---|---|
| Go | **≥ 1.27.3** | mygo v0.10.0 的 `go.mod` 要求；本机 1.26.3 也能跑，靠 `GOTOOLCHAIN=auto` 自动取 |
| 网络 | 能访问模块代理 | 直连 `golang.org/toolchain` 会超时，用 `goproxy.cn` |
| Linux 桌面 | GTK4 ≥ 4.14（mygo 只用来开窗口，不加载 webview） | 本机 4.22 已验证 |
| Windows | 无额外依赖 | 自绘走 Direct3D 11 |
| macOS | 无额外依赖 | 自绘走 Metal |

## 一条命令

```sh
export GOPROXY=https://goproxy.cn,direct
export GOTOOLCHAIN=auto
export GOSUMDB=sum.golang.google.cn

go build -tags mygo_nowebview -o roost ./cmd/roost && ./roost
```

第一次会下载 Go 1.27.3 工具链和 mygo，之后离线可用。

## 开发

```sh
go tool mygo dev        # 热重载：改 Go 代码自动重建并重启
go tool mygo build      # 出安装包
```

`mygo` 是 go.mod 里 `tool` 指令固定的命令行（`go get -tool
github.com/egoist/mygo/cmd/mygo@v0.10.0`），所以不需要先装什么。

```sh
go build -tags mygo_nowebview ./...   # 编译（不链接 WebView）
go vet ./...            # 静态检查
go test ./...           # 全部测试（无窗口、无网络）
```

界面在没有窗口的情况下也能测：`ui.NewTester` 会真的跑视图、点击、输入、按键。

```sh
# 把窗口渲染成 PNG（宽/窄 × 深/浅 × 中/英），用于评审与视觉回归
ROOST_SHOTS=/tmp/shots go test ./internal/app -run TestShots
```

## 端到端（真窗口）

```sh
go build -tags e2e -o roost-e2e ./cmd/roost
MYGO_AUTOMATION=/tmp/app.sock ./roost-e2e &

# 另一个终端
go build -o /tmp/mygo-automation github.com/egoist/mygo/plugins/automation/cmd/mygo-automation
/tmp/mygo-automation open --socket /tmp/app.sock
/tmp/mygo-automation snapshot          # 读界面
/tmp/mygo-automation click @e12        # 点
/tmp/mygo-automation screenshot /tmp/shot.png
```

无头环境（CI、容器）：

```sh
xvfb-run -a -s "-screen 0 1440x900x24" ./roost-e2e
```

## 纯服务端（roostd）

`cmd/roostd` 是独立的无界面中继（Relay）服务器：不导入 mygo / UI、不依赖 cgo、不需要图形环境或 WebView，
只暴露经过 Bearer Token 认证的 HTTP(S) 与 Unix socket 端点，代理本机的 Hermes、herdr TUI、herdr-core
给远程桌面端。桌面应用自带的「Roost Relay」与它是同一份 `internal/relay` 实现；区别只是目标来源：
应用内只共享本机已启用的来源，`roostd` 由命令行参数显式配置目标。

直接构建：

```sh
CGO_ENABLED=0 GOFLAGS=-mod=mod go build -trimpath \
  -ldflags "-s -w -X main.version=$(python3 -c 'import json;print(json.load(open("mygo.json"))["version"])')" \
  -o roostd ./cmd/roostd
```

这是一个纯静态 Go 程序，可以拷贝到没有 Go、没有 X11/Wayland、没有 GTK 的服务器上运行：

```sh
# 先看版本
./roostd version

# 查看本机中继是否在跑、跑的是哪个版本（探测 /health；退出码 0 表示正常）
./roostd status
./roostd status -listen 127.0.0.1:9443   # 也接受 http(s):// 地址
./roostd status -socket /run/roostd.sock

# 生成随机 token 并启动（token 只打印一次，放进客户端设置里）
./roostd serve -gen-token -listen 127.0.0.1:9443 \
  -hermes http://127.0.0.1:9119 -hermes-token "$HERMES_TOKEN" \
  -herdr-tui "$HOME/.config/herdr/herdr.sock" \
  -herdr-core "$HOME/.config/herdr-core/herdr-core.sock"
```

端口与认证：

| 参数 | 说明 |
|---|---|
| `-listen` | HTTP(S) 监听地址，默认 `127.0.0.1:9443`；传空串可只开 Unix socket |
| `-socket` | 可选的 Unix domain socket 路径（本地 IPC；权限 0600） |
| `-token` / `ROOST_RELAY_TOKEN` | 客户端访问中继用的 Bearer Token；没有 token 拒绝启动 |
| `-gen-token` | 自动生成 256-bit 随机 token 并输出 `ROOST_RELAY_TOKEN=...` |
| `-hermes` / `-hermes-token` | 转发的 Hermes 地址与后端认证 token（也可用 `ROOST_HERMES_TOKEN`）；中继转发前会剥掉客户端的 relay token，再用这里的 token 访问 Hermes |
| `-herdr-tui` / `-herdr-tui-client` | herdr TUI API socket 与可选的终端控制 client socket（默认按 API socket 推导） |
| `-herdr-core` / `-herdr-core-client` | herdr-core 对应配置 |
| `-tls-cert` / `-tls-key` | 直接启用 HTTPS（TLS 1.2+）；两者必须同时给。也可放在反向代理后面终止 TLS；非回环地址明文 HTTP 会打印警告 |
| `-config` | JSON 配置文件（由 `roostd service install` 写入，亦可手写）；文件值作默认值，显式参数覆盖 |
| `-allow-origin` | 允许的浏览器来源（`scheme://host[:port]`，可重复；或用 `*`）。浏览器跨源访问需要它，同时也控制 WebSocket 的 Origin 校验 |

远端客户端经中继访问 Hermes 时，中继用来源自己的 bearer token 或 `-hermes-token` 连接后端；Hermes 的账号密码登录流不经过中继代理（直接连接或 SSH 隧道仍可使用账号登录）。

命令行也接受 `roostd serve ...`（`serve` 可省略）与 `roostd version` / `roostd -version`；`roostd status` 探测运行中的中继并打印其版本（探测 `/health`，默认 `127.0.0.1:9443`，可用 `-listen` / `-socket` 指定，正常退出码 0）。`roostd` 不会自启或安装
既可以直接前台运行，也可以用下面的 `roostd service install` 注册成后台服务。认证走 `Authorization: Bearer`；
浏览器的 WebSocket 不能带请求头，因此先通过带认证的 `POST /v1/ticket` 换取一次性短时票据，再以
`/v1/stream?ticket=...` 升级。中继只连接配置过的 target，不会接受客户端传入任意 socket 路径。

安装脚本也能直接装服务端（不依赖 Go 或桌面环境）：`scripts/install.sh --server` 与
`scripts/install.ps1 -Server` 下载对应平台的 `roostd` 归档、校验 SHA256SUMS 后装到
`/usr/local/bin/roostd`（没有 sudo 时 `~/.local/bin`；Windows 为 `%LOCALAPPDATA%\Programs\roostd` 并加入用户 PATH）。
它们和桌面端共用 `--version` / `--pre-release`、镜像回退与 `--lang zh`；环境变量 `ROOST_BIN_DIR`
可改安装目录。升级就是重跑同一命令再重启 `roostd`（先写同目录临时文件再 rename，运行中的旧进程不挡替换）；
Termux 会自动选 `android-arm64` 归档。

## 后台服务与配置（roostd service / -config）

`roostd service install` 是显式命令（不运行就不会装任何东西）：它把 serve 参数写入 roost 自己的
`~/.config/roost/roostd.json`（0600，含 token），再写平台服务定义并立即启动：

| 平台 | 注册位置 | 管理器 |
|---|---|---|
| Linux（root） | `/etc/systemd/system/roostd.service` | `systemctl`，`Restart=always` |
| Linux（普通用户） | `~/.config/systemd/user/roostd.service` | `systemctl --user`（尽力 `loginctl enable-linger`） |
| macOS（root） | `/Library/LaunchDaemons/dev.roost.roostd.plist` | `launchctl bootstrap system` |
| macOS（普通用户） | `~/Library/LaunchAgents/dev.roost.roostd.plist` | `launchctl bootstrap gui/<uid>`，日志 `~/.config/roost/roostd.log` |
| Windows | 计划任务 `roostd` | 管理员：`ONSTART /RU SYSTEM`；普通用户：`ONLOGON` |

`roostd service install [-no-autostart] [serve flags...]` 接受与 `serve` 相同的参数（`-gen-token` 生成 token 写入配置并打印一次；
`-config <path>` 可指定别的配置文件路径）。其余子命令：`status`（manager / installed / autostart / running）、
`enable` / `disable`（只切换开机自启；macOS 关闭时会 bootout，Windows 关闭是 disable 任务）、`restart`、
`uninstall`（删服务，保留配置文件）。`roostd serve -config <path>` 把该 JSON 当默认值，命令行参数仍可覆盖；
配置文件里显式写 `""` 表示禁用该目标（不会回退到自动发现 socket）。

## 升级（roostd update 与远端触发）

`roostd` 不做定时检查、不做静默自动更新；升级只有显式触发：

- 手动：`roostd update [-version <v>] [-pre-release] [-check] [-mirror <url>] [-skip-github]`。默认从 releases.atom 取最新正式版；
  加 `-pre-release` 才收 GitHub 上标记为预发布的预览版；`-version <v>` 直接指定版本（预览版也可以，如 `0.4.0-preview.1`）。
  下载 `roostd-<ver>-<os>-<arch>.tar.gz`（Windows `.zip`，Termux 自动用 android 归档），按同一份 `SHA256SUMS` 校验 SHA-256，
  解出 `roostd` 写到同目录临时文件再 rename 覆盖自身（Windows 先把运行中的旧文件改名）。已注册服务时随即重启服务，否则提示手动重启。
- 远端：`GET /v1/server/status` 返回 `{version, os, arch, service:{manager,installed,autostart,running}}`；
  `POST /v1/server/update`（可选 body `{"version":"0.3.15"}`，空为最新；当前是预览版时跟随预览通道）同步完成下载/校验/替换后返回 `{ok:true,version,restarting:true}`，
  约 0.8 秒后重启（已注册服务走服务管理器 restart，前台运行则 re-exec 自身）。两者都要求中继 Bearer Token；
  桌面端内置 relay 不提供这两个端点（返回 501）。

打包（默认七个平台：Linux amd64/arm64、macOS amd64/arm64、Windows amd64/arm64 与 Android arm64）：

```sh
./scripts/package-server.sh
# 产物在 dist/roostd/：
#   <os>-<arch>/roostd[.exe] + LICENSE
#   roostd-<version>-<os>-<arch>.tar.gz（Windows 为 .zip）
#   SHA256SUMS
./scripts/package-server.sh --out dist/roostd --version 0.3.0 --targets "linux/amd64 linux/arm64"
```

脚本会先检查 `go list -deps ./cmd/roostd` 不包含 mygo / `internal/app`，再以 `CGO_ENABLED=0` 交叉编译并打归档。
`android/arm64` 是给 Termux / `adb shell` 等可执行环境使用的命令行中继（**不是 APK**），普通 Android 用户应安装主应用 APK。
`./scripts/release.sh` 会同时生成 `roostd` 归档并随桌面端一起发布；完整的多平台发版（含 Android 主应用与全部架构）请使用 GitHub Actions。

## Web 端

同一份界面也能编译成浏览器里跑的 WebAssembly，不需要改代码：

```sh
go tool mygo build -platform web -o dist/web
# 产物：dist/web/{index.html, wasm_exec.js, roost.<hash>.wasm}
```

`dist/web` 是纯静态站点，丢到任何静态托管即可。开发时用 `go tool mygo dev -web`，
改代码会自动重编译并刷新页面。它只是同一份原生 UI 的浏览器编译产物，桌面应用和
桌面终端页面都不经过 WebView；桌面构建和交叉编译统一使用 `-tags mygo_nowebview`。

Web 端与桌面端的差别，来自浏览器本身，不是 roost 的取舍：

| 能力 | 桌面端 | Web 端 |
|---|---|---|
| 界面渲染 | 原生窗口 | 页面里的 WebGL 画布，同一套渲染器 |
| 设置、草稿、队列 | 应用数据目录里的 JSON 文件 | 页面的 `localStorage`（键前缀 `roost/`） |
| Hermes / relay 连接 | 任意地址，可带自定义请求头与隧道 | 浏览器 WebSocket，只能连允许该页面来源的服务 |
| herdr 本地 socket、本地历史、原生终端 | 有 | 无：浏览器没有文件系统和本地进程 |

因为 Hermes 的 CORS 只信任与自身同端口的来源，Web 端最省事的部署是把
`dist/web` 挂到 Hermes 自己的端口下（例如 `StaticFiles` 挂 `/`，API 仍在
`/api`），这样页面和 API 同源，不需要额外放行。跨源部署需要由反向代理补上
允许该页面来源的 CORS 与 WebSocket 来源校验，并自行决定凭证如何下发。

## 交叉编译

```sh
for t in linux/amd64 linux/arm64 windows/amd64 darwin/arm64 darwin/amd64; do
  GOOS=${t%/*} GOARCH=${t#*/} go build -tags mygo_nowebview -o /dev/null ./cmd/roost || echo "FAIL $t"
done
```

五个平台都已验证编译通过。手机端需要各自的工具链（iOS：Mac + Xcode；Android：SDK + NDK），见 mygo 的 `docs/mobile/building.md`。

## 打包

```sh
go tool mygo build            # macOS .app+.dmg / Windows exe+安装器 / Linux tar+deb+rpm+PKGBUILD
go tool mygo build -platform darwin/universal,windows/amd64,linux/amd64
./scripts/release.sh --dry-run   # 三平台构建，列出将要发布的产物
./scripts/release.sh             # 构建并发布 GitHub release（会推 tag）
```

需要 `mygo.json`（应用名、标识符、版本、图标）。见 `mygo.json` 与 mygo 的 `docs/distribution.md`。

## GitHub Actions 发版（完整多平台）

仓库的 `.github/workflows/release.yml` 是完整发版入口，同时构建**主应用 `roost`**（macOS 通用、Windows amd64/arm64、Linux amd64/arm64、Android APK/AAB）和**服务端 `roostd`**（Linux/macOS/Windows amd64/arm64 与 Android arm64 CLI）。

触发方式（版本号手动输入，与 bili-fm 一致）：

```sh
# 1. 手动触发（推荐，版本号自己给）：
gh workflow run release.yml -f version=0.4.0
gh workflow run release.yml -f version=0.4.0-preview.1
# 2. 或者推 tag：
git tag v0.4.0
git push origin v0.4.0
```

版本号以输入（或 tag）为准：`mygo.json` 里的 `version` 只是构建默认值，
workflow 会用 `go tool mygo build -version "$VERSION"` 覆盖它，发版不需要改
`mygo.json`。可选输入：`notes`（更新说明，留空则自动取上个 tag 以来的提交）、
`prerelease`（版本号含 `-preview`/`-rc`/`-beta`/`-alpha` 时自动为 true）。

版本号的单一来源：源码兜底版本在 `internal/version/fallback/fallback.go`（`roostd` 也读它），
`mygo.json` 的 `version` 必须与它一致（`internal/version` 的测试会检查）；发版时 workflow
用 `-version` 覆盖构建版本。设置页与关于页通过 `internal/version` 读取版本号；更新通道按版本号
是否有预发布后缀判断，界面不显示「稳定版/预览版」标记（本地/开发构建与正式版共用兜底版本号，无法据此区分）。
桌面端自更新用 `internal/updater.Source`（实现 mygo `UpdateSource`）走可镜像回落的更新源；
Android 等不能自更新的安装通过同一发布 feed（releases Atom）查询版本，在应用内用同一更新源
下载对应资产（Android 是对应 ABI 的 APK，下完经 FileProvider 拉起系统安装器；桌面手动/包管理器
安装下载对应 DMG/安装程序/归档到下载目录并打开），都带进度与取消。

流程先计算版本号、检查必需密钥，打 `v<version>` tag 并把 release 先建成预览版
（这样 mygo 生成增量包时 `releases/latest` 仍指向上一个稳定版），然后并行构建
各平台，最后在一个发布作业中汇总资产、生成统一的 `SHA256SUMS`、渲染
`.github/release-notes.md` 为 GitHub Release 说明，上传资产并把 release 翻成正式版
（预览版保持 prerelease，不设为 latest）。已发布的正式版不会被覆盖，需先提升
版本号。任一平台失败时不会发布 release；修正后可在 Actions 中重跑失败作业。

必需的仓库 Secret：

| Secret | 说明 |
|---|---|
| `MYGO_UPDATER_PRIVATE_KEY` | 自动更新签名密钥 `mygo-update.key` 的内容；缺失时 workflow 在构建前失败（否则已安装客户端无法更新） |

可选的代码签名 Secrets（不配置也能出包）：

| Secret | 说明 |
|---|---|
| `MACOS_CERTIFICATE` / `MACOS_CERTIFICATE_PASSWORD` | base64 的 `.p12` Developer ID Application 证书与密码；配置后在 macOS 上签名；`MACOS_SIGNING_IDENTITY` 可选，默认取证书里的 Developer ID Application 身份 |
| `APPLE_ID` / `APPLE_TEAM_ID` / `APPLE_APP_PASSWORD` | 配置后对 macOS 应用和 dmg 做 notarization 并 staple；未配置则只签名不公证 |
| `WINDOWS_CERTIFICATE` / `WINDOWS_CERTIFICATE_PASSWORD` | base64 的 `.pfx` 代码签名证书与密码；在 Ubuntu 上用 `osslsigncode` 签名 Windows exe 与安装器 |
| `ANDROID_KEYSTORE_BASE64` / `ANDROID_KEYSTORE_PASSWORD` / `ANDROID_KEY_ALIAS` / `ANDROID_KEY_PASSWORD` | Android 上架签名 keystore（base64 编码的 `.jks`/`.keystore`）、密码与 key alias；`ANDROID_KEY_PASSWORD` 未设时默认同 keystore 密码。未配置时用 debug key 签名，仅供侧载，AAB 不能上 Google Play |

构建产物与用途差异统一写在 `.github/release-notes.md`（每次发版会替换版本号、tag、提交和 workflow 链接）；发版前可在本地预览：

```sh
RELEASE_VERSION=0.3.12 RELEASE_TAG=v0.3.12 RELEASE_COMMIT=deadbeef RELEASE_SHORT_COMMIT=deadbeef \
RELEASE_RUN_URL=https://github.com/vst93/roost/actions RELEASE_BUILD_TIME=2026-01-01T00:00:00Z \
  python3 scripts/render-release-notes.py .github/release-notes.md /tmp/release-notes.md
```

Android 构建由 workflow 安装 Android SDK platform 36、build-tools 36.0.0 与 NDK 28.2（`scripts/setup-android-sdk.sh` 也可在本机复用）；首次会下载 Gradle，workflow 会缓存 `~/.gradle`。Android 主应用使用远程客户端模式，不提供本机 Unix socket、本地历史和桌面辅助终端；`roostd` 的 Android 包是命令行中继，两者用途不同，详见发版说明。

## 排错

| 现象 | 原因 | 处理 |
|---|---|---|
| `requires go >= 1.27.3` | 工具链没切换 | 设 `GOTOOLCHAIN=auto`，并让 `GOPROXY` 指向可用镜像 |
| `golang.org/toolchain ... i/o timeout` | 直连被墙 | `GOPROXY=https://goproxy.cn,direct` |
| `mygo: native UI draws without the GPU` | 无 GPU（容器/llvmpipe） | 正常，CPU 软件渲染，功能不受影响 |
| Linux 起窗失败 | 没有显示服务 | `xvfb-run` 或设 `DISPLAY` |
| `no hermes socket` / 连不上 Hermes | 服务没起 | roost 不启动 agent；自己先起 `hermes serve` 或 `hc serve`，再在设置里点“测试连接” |
