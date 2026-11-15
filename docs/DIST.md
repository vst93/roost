# 分发包 · 构建与安装（M8-D1）

> 一条命令出包：`./scripts/dist.sh <platform>`。全部产物落在仓库根的 `dist/`（已 gitignore）。
> 脚本只做构建：不装东西、不写 `~/.config/roost`、不碰任何 agent 的配置（D0）。

## 0. 预检（每次改代码后先跑这个）

```bash
./scripts/dist.sh precheck
```

对 `darwin/arm64 darwin/amd64 windows/amd64 windows/arm64 linux/amd64 linux/arm64 android/arm64`
逐个 `CGO_ENABLED=0 go build ./...`。**2026-11-15 实测全 OK**（这是本里程碑的前置条件）。

`android/arm64` 只是编译目标，不是 APK：Asuka 的 Android 包要走 SDK/NDK 与 `gomobile`。

## 1. Windows `.exe`

```bash
./scripts/dist.sh windows              # amd64（Windows on Arm 也能跑）
./scripts/dist.sh windows --arch arm64 # 原生 arm64
```

产物：

```
dist/windows-amd64/roost.exe            13,347,328 bytes  PE32+ GUI x86-64
dist/roost-windows-amd64.zip             5,415,470 bytes
```

安装：解压到任意目录，双击 `roost.exe`。**不需要安装器**（Asuka 的 Windows 应用是「一个文件夹就是应用」）。

已知坑：

1. **SmartScreen**：未签名的 `.exe` 首次运行会弹「Windows 已保护你的电脑」。签名要在 Windows 上做
   （`signtool` + 代码签名证书），把证书给 `asuka build` 的两个环境变量即可：
   `ASUKA_WINDOWS_CERT` / `ASUKA_WINDOWS_CERT_PASSWORD`。本机（Linux）无证书，产物**未签名**。
2. **WebView2**：Asuka 的 Windows 后端用 WebView2 运行时。Win11 自带；Win10 需装
   「Microsoft Edge WebView2 Runtime」（Evergreen）。没装时窗口起不来，也不会有 roost 的报错。
3. **进程组**：Windows 没有 `kill(-pid)`，`taskkill /T /F /PID` 收子进程树（`internal/agent/codex/proc_windows.go`）。

## 2. macOS `.app`（universal arm64 + x86_64）

在 Mac 上（推荐，能签名）：

```bash
./scripts/dist.sh mac
# 或带签名与公证：
./scripts/dist.sh mac -p mac --sign "Developer ID Application: …" --notarize env
```

在 Linux 上（只能出**未签名**包）：

```bash
./scripts/dist.sh mac --unsigned
```

产物：`dist/mac/roost.app`（21 MB，`lipo -info` 实测 `x86_64 arm64`）。

安装：`cp -r dist/mac/roost.app /Applications/`。

已知坑：

1. **`lipo` 与 `codesign` 都是 macOS 工具。** Linux 上 Asuka 会在 `lipo` 这一步直接失败（`exec: "lipo": not found`）。
   本仓库脚本发现 `llvm-lipo` 时，**只在这一条构建命令**借它一个临时 `lipo` 名字（`mktemp -d` + symlink，
   跑完就删）—— 这是构建期便利，不进用户环境，也不改 PATH 的持久设置。
2. **`codesign` 没有替代品。** 没有它，`.app` 会停在签名前那一步（bundle 已组装好，但没有可用的 signature）。
   因此 `mac` 默认**直接报错退出**并给出提示，只有显式 `--unsigned` 才用一次性 no-op `codesign` 产出
   bundle，并打印「UNSIGNED、去 Mac 上签名」。
   注意 Asuka 自己会打印 `signed ad hoc` —— 在 `--unsigned` 下那句话是假的，以脚本的 WARNING 为准。
3. 未签名的 `.app` 一旦带上 `com.apple.quarantine` 属性，Gatekeeper 会拒绝启动。本机拷进去的没有该属性，
   从浏览器下载的会有。给用户的命令：`xattr -dr com.apple.quarantine /Applications/roost.app`
   （或用 `codesign --force --deep -s - /Applications/roost.app`）。
4. **本里程碑未在真 Mac 上跑过**，只在此 Linux 上产出了 bundle 并用 `lipo -info` 证明了双架构。

## 3. Android（`.aab` / 模拟器）

```bash
export ANDROID_HOME=$HOME/Android/Sdk   # 或 ANDROID_SDK_ROOT
./scripts/dist.sh android
```

**本轮卡住**：本机没有 Android SDK（`asuka: no Android SDK: install Android Studio or set ANDROID_HOME`）。
`android/arm64` 的 Go 编译是通过的，缺的是 SDK/NDK 与签名 keystore。脚本在这种情况下**直接退出 2**，
不编造产物。

要出包需要（未实测，按官方文档列出）：Android Studio（→ SDK + NDK）→ `sdkmanager "platforms;android-35" "build-tools;35.0.0" "ndk;27.0.12077973"`
→ 一个 keystore → `asuka build -p android`。签名的 `.aab` 才能上 Google Play。

## 4. Linux / Web（顺带验证）

```bash
./scripts/dist.sh linux   # dist/linux/roost-0.0.1-linux-amd64.tar.gz + Flatpak manifest
./scripts/dist.sh web     # dist/web（wasm 14 MB / gz 3.6 MB + index.html + sw.js）
```

Linux 安装：`tar -xzf roost-0.0.1-linux-amd64.tar.gz --strip-components=1 -C ~/.local`
（需 GTK 4.14 / libadwaita 1.5+）。

Web：把 `dist/web` 交给任何静态服务器（需要 COOP/COEP 头，`_headers` 已带）。

## 5. 本轮为此改的代码

| 文件 | 原因 |
|---|---|
| `internal/agent/codex/proc_{unix,windows,js}.go`（新） | 原 `exec.go` 里写死 `SysProcAttr{Setpgid}` + `syscall.Kill`，**Windows 编译不过**。拆成三个实现 |
| `internal/agent/codex/exec.go` / `exec_test.go` | 改调 `setProcGroup` / `killProcGroup` / `procAlive`；测试不再直接用 `syscall` |
| `internal/hermes/wsopts_{other,js}.go`（新）+ `ws.go` | `websocket.DialOptions` 的 `HTTPHeader`/`CompressionMode` 在浏览器实现里不存在，**Web 编译不过** |
| `app/source_hermes{,_js}.go` + `main.go` | Web 端不能开直连 Hermes 的 WS（浏览器 WS 不能设头 → 带不了 token）；改为编译期拒绝并提示走 hub |
