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
| `-allow-origin` | 允许的浏览器来源（`scheme://host[:port]`，可重复；或用 `*`）。浏览器跨源访问需要它，同时也控制 WebSocket 的 Origin 校验 |

远端客户端经中继访问 Hermes 时，中继用来源自己的 bearer token 或 `-hermes-token` 连接后端；Hermes 的账号密码登录流不经过中继代理（直接连接或 SSH 隧道仍可使用账号登录）。

命令行也接受 `roostd serve ...`（`serve` 可省略）与 `roostd version` / `roostd -version`。`roostd` 不会自启或安装
systemd/launchd 服务：按 D0 原则由你自己启动（需要常驻就交给你的进程管理器）。认证走 `Authorization: Bearer`；
浏览器的 WebSocket 不能带请求头，因此先通过带认证的 `POST /v1/ticket` 换取一次性短时票据，再以
`/v1/stream?ticket=...` 升级。中继只连接配置过的 target，不会接受客户端传入任意 socket 路径。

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
```

正式发版请走 GitHub Actions 的 `.github/workflows/release.yml`（见下节）：推送版本 tag 即可，不需要在本机手工构建上传。`scripts/release.sh` 只是本地三平台快速验证的辅助脚本，它发布的 tag 带 `v` 前缀，不符合现在的版本号规范。

需要 `mygo.json`（应用名、标识符、版本、图标）。见 `mygo.json` 与 mygo 的 `docs/distribution.md`。

## GitHub Actions 发版（完整多平台）

仓库的 `.github/workflows/release.yml` 是唯一发版入口，同时构建**主应用 `roost`**（macOS 通用、Windows amd64/arm64、Linux amd64/arm64、Android APK/AAB）和**服务端 `roostd`**（Linux/macOS/Windows amd64/arm64 与 Android arm64 CLI）。

### 版本号与 Tag 规则

- 版本号统一是 `Major.Minor.Patch` 三段纯数字，例如 `0.4.0`：**不带 `v` 前缀，也没有 Alpha / Beta / RC 等后缀**。
- Tag 就是版本号本身（`0.4.0`），必须与 `mygo.json` 的 `version` 完全一致；`prepare` 作业会校验这一点，不一致直接失败。
- 发布以 Tag 对应的 Commit 与版本号作为唯一构建依据：所有构建作业 checkout 该 tag 的 commit，并用 `go tool mygo build -version <version>` 构建，应用内版本（`mygo.App.Version()`）、安装包版本（dmg / NSIS / deb / rpm / APK versionCode）与 Tag 一致。

### 触发方式

```sh
# 1. 把 mygo.json 的 version 改成新版本（例如 0.4.0）并提交
git commit -am "Release 0.4.0"
git push origin main
# 2. 打 tag 并推送，自动触发发版
git tag 0.4.0
git push origin 0.4.0
```

也可以手动触发：Actions → Release → Run workflow，填写已存在的 tag，并选择发布类型（`stable` / `prerelease` / `auto`）。

### 流程

1. `prepare` 校验 tag 格式、tag 与 `mygo.json` 版本一致、tag 存在且指向本次 checkout 的 commit；若该 tag 已有**已发布**的 Release 则直接失败（不覆盖已发布版本），若只是**草稿**则复用。同时检查必需的更新签名密钥，并按上一个发布版本到当前版本的提交生成 Release Notes。
2. `build-macos` / `build-windows` / `build-linux` / `build-android` / `build-server` 并行构建并上传各自的产物。
3. `verify` 汇总所有产物：把 mygo 按 `v` 前缀生成的更新清单/安装脚本 URL 改成本仓库的无前缀 tag（`scripts/fix-release-urls.py`），校验每类产物齐全、更新清单版本/签名/归档链接正确，生成统一的 `SHA256SUMS` 并自检。
4. `publish` 渲染 Release 说明（`.github/release-notes.md` 模板 + 自动生成的变更段落），先创建/更新**草稿** Release 并上传全部产物与 `SHA256SUMS`，确认草稿里的资产名与大小和校验过的完全一致后，才正式发布。

任一构建或校验失败都不会发布 Release。修正后重跑失败作业即可：草稿会被复用，已上传资产按名覆盖，不会移动 tag 或改写已发布版本。

### Release Notes

- 自动生成：`scripts/generate-release-notes.py` 取上一个发布 tag 到当前 tag 的提交，按类型归入「新增功能 / 问题修复 / 体验改进 / 破坏性变更」四节，过滤掉只涉及 CI、测试、文档、依赖升级和发版自身的提交，`BREAKING CHANGE:` 会归入破坏性变更，`(#123)` 变成 PR 链接。
- 模板：`.github/release-notes.md` 保留产物用途说明，`{{CHANGES}}` 处插入上面生成的变更段落。
- 本地预览：

```sh
python3 scripts/generate-release-notes.py --tag 0.4.0 --out /tmp/changes.md
RELEASE_VERSION=0.4.0 RELEASE_TAG=0.4.0 RELEASE_COMMIT=deadbeef RELEASE_SHORT_COMMIT=deadbeef \
RELEASE_RUN_URL=https://github.com/vst93/roost/actions RELEASE_BUILD_TIME=2026-01-01T00:00:00Z \
RELEASE_CHANGES_FILE=/tmp/changes.md \
  python3 scripts/render-release-notes.py .github/release-notes.md /tmp/release-notes.md
```

### 测试版本与正式版本

正式版本与测试版本使用**相同的版本号规范、相同的构建流程**，区别只在 GitHub Release 的 **Pre-release** 属性：

- 手动触发 Release 时选择 `prerelease`，发布出来的是 Pre-release（不会被 `releases/latest` 指向，已安装客户端默认不自动升级）。
- 要转成正式版本：Actions → **Promote release** → Run workflow，填同一个 tag。`.github/workflows/promote.yml` 只改 Release 的 Pre-release 标志并设为 Latest，**不改 Tag、不重新构建、不重传产物**。

### 必需的仓库 Secret

| Secret | 说明 |
|---|---|
| `MYGO_UPDATER_PRIVATE_KEY` | 自动更新签名密钥 `mygo-update.key` 的内容；缺失时 workflow 在构建前失败（否则已安装客户端无法更新） |

### 可选的代码签名 Secrets（不配置也能出包）

| Secret | 说明 |
|---|---|
| `MACOS_CERTIFICATE` / `MACOS_CERTIFICATE_PASSWORD` | base64 的 `.p12` Developer ID Application 证书与密码；配置后在 macOS 上签名；`MACOS_SIGNING_IDENTITY` 可选，默认取证书里的 Developer ID Application 身份 |
| `APPLE_ID` / `APPLE_TEAM_ID` / `APPLE_APP_PASSWORD` | 配置后对 macOS 应用和 dmg 做 notarization 并 staple；未配置则只签名不公证 |
| `WINDOWS_CERTIFICATE` / `WINDOWS_CERTIFICATE_PASSWORD` | base64 的 `.pfx` 代码签名证书与密码；在 Ubuntu 上用 `osslsigncode` 签名 Windows exe 与安装器 |
| `ANDROID_KEYSTORE_BASE64` / `ANDROID_KEYSTORE_PASSWORD` / `ANDROID_KEY_ALIAS` / `ANDROID_KEY_PASSWORD` | Android 上架签名 keystore（base64 编码的 `.jks`/`.keystore`）、密码与 key alias；`ANDROID_KEY_PASSWORD` 未设时默认同 keystore 密码。未配置时用 debug key 签名，仅供侧载，AAB 不能上 Google Play |

Android 构建由 workflow 安装 Android SDK platform 36、build-tools 36.0.0 与 NDK 28.2（`scripts/setup-android-sdk.sh` 也可在本机复用）；首次会下载 Gradle，workflow 会缓存 `~/.gradle`。Android 主应用使用远程客户端模式，不提供本机 Unix socket、本地历史和桌面辅助终端；`roostd` 的 Android 包是命令行中继，两者用途不同，详见发版说明。

## 排错

| 现象 | 原因 | 处理 |
|---|---|---|
| `requires go >= 1.27.3` | 工具链没切换 | 设 `GOTOOLCHAIN=auto`，并让 `GOPROXY` 指向可用镜像 |
| `golang.org/toolchain ... i/o timeout` | 直连被墙 | `GOPROXY=https://goproxy.cn,direct` |
| `mygo: native UI draws without the GPU` | 无 GPU（容器/llvmpipe） | 正常，CPU 软件渲染，功能不受影响 |
| Linux 起窗失败 | 没有显示服务 | `xvfb-run` 或设 `DISPLAY` |
| `no hermes socket` / 连不上 Hermes | 服务没起 | roost 不启动 agent；自己先起 `hermes serve` 或 `hc serve`，再在设置里点“测试连接” |
