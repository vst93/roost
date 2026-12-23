# roost {{VERSION}}（{{TAG}}）

roost 是 MyGo 原生应用：桌面端与手机端都是同一个 Go 程序自绘界面，桌面端不使用 WebView；
`roostd` 是同一份协议实现的无界面中继服务。这个 release 同时发布**主应用 `roost`**和
**服务端 `roostd`**，请按下面的用途选择文件。

- 构建提交：`{{COMMIT}}`（`{{SHORT_COMMIT}}`）
- 构建时间：{{BUILD_TIME}}
- Workflow 运行记录：{{RUN_URL}}

## 一、主应用 roost（带界面）

| 你的系统 / 设备 | 推荐下载 | 其他文件与说明 |
|---|---|---|
| **macOS（Apple Silicon）** | `roost-{{VERSION}}-arm64.dmg` | 拖入“应用程序”安装。`roost-{{VERSION}}-macos-arm64.zip` 是同一个 `.app` 的压缩包（适合脚本/手动分发）。原生窗口 + 原生终端，不需要 WebView。 |
| **macOS（Intel）** | `roost-{{VERSION}}-amd64.dmg` | 同上，Intel 机型使用；压缩包为 `roost-{{VERSION}}-macos-amd64.zip`。 |
| **Windows x64** | `roost-setup-{{VERSION}}-amd64.exe` | 安装程序（NSIS，按用户安装）。`roost-{{VERSION}}-windows-amd64.tar.gz` 是自动更新/便携解包使用的归档。 |
| **Windows ARM64** | `roost-setup-{{VERSION}}-arm64.exe` | 面向 ARM64 Windows 的原生版本；更新归档为 `roost-{{VERSION}}-windows-arm64.tar.gz`。 |
| **Linux x64** | `roost_*_amd64.deb`（Debian/Ubuntu）或 `roost-{{VERSION}}-1.x86_64.rpm` | 也提供通用归档 `roost-{{VERSION}}-linux-amd64.tar.gz`（内含可执行文件、`.desktop`、图标与原生库；需要 GTK 4.14+）。 |
| **Linux ARM64** | `roost_*_arm64.deb` 或 `roost-{{VERSION}}-1.aarch64.rpm` | 也提供 `roost-{{VERSION}}-linux-arm64.tar.gz`。 |
| **Android**（8.0 / API 26 及以上） | 按机型选 `roost-{{VERSION}}-arm64-v8a.apk`（绝大多数现代手机）、`roost-{{VERSION}}-armeabi-v7a.apk`（较老的 32 位设备）或 `roost-{{VERSION}}-x86_64.apk`（模拟器） | `roost-{{VERSION}}.aab` 是包含全部架构的 Android App Bundle，给 Google Play 上传使用（商店按设备只下发对应架构）。Android 版是**远程客户端**：没有本机 Unix socket、本地历史文件和桌面辅助终端，手机上的 `127.0.0.1` 指的是手机自己；请连接手机上可达的 Hermes / Relay 服务。Android 版目前按维护态发布，以竖屏布局为主，横屏/冷启动/输入法全场景真机验收不完整。 |

桌面版的**应用内自动更新**使用 `update-darwin-arm64.json`、`update-darwin-amd64.json`、`update-windows-amd64.json`、
`update-windows-arm64.json`、`update-linux-amd64.json`、`update-linux-arm64.json`，以及各自平台对应的
`roost-{{VERSION}}-<target>.tar.gz` 归档。这些文件由自动更新程序读取，普通用户不需要手动下载；
不要删除它们。Android 不使用桌面端的更新清单，但应用内「检查更新」会读取发布版本并下载对应架构的 APK；也可以手动安装新的 APK 或通过应用商店升级。

`install.sh` 是 Linux/macOS 的安装脚本（从本 release 下载匹配版本并安装到用户目录），
`install.ps1` 是 Windows 的 PowerShell 安装脚本（下载安装程序并按 `SHA256SUMS` 校验）。

## 二、服务端 roostd（无界面中继，可选）

`roostd` 不启动 agent、不包含界面、终端页面或本地历史；它只把本机已经运行的 Hermes / herdr TUI /
herdr-core 通过带 Bearer Token 认证的 HTTP(S) 与 Unix socket 端点安全地共享给远程的 roost 客户端。
它不会自装 systemd/launchd 服务，需要你在服务器上显式启动（见 `docs/BUILD.md`）。单机直连 Hermes/herdr
时不需要它；需要跨机器访问，或手机/远程桌面连接你机器上的运行时时才使用。

| 服务端平台 | 文件 | 说明 |
|---|---|---|
| Linux x64 / ARM64 | `roostd-{{VERSION}}-linux-amd64.tar.gz` / `roostd-{{VERSION}}-linux-arm64.tar.gz` | 静态 Go 二进制（`CGO_ENABLED=0`，无 mygo/UI 依赖），解压后运行 `./roostd serve`。 |
| macOS Intel / Apple Silicon | `roostd-{{VERSION}}-darwin-amd64.tar.gz` / `roostd-{{VERSION}}-darwin-arm64.tar.gz` | 无界面命令行中继，不依赖桌面环境。 |
| Windows x64 / ARM64 | `roostd-{{VERSION}}-windows-amd64.zip` / `roostd-{{VERSION}}-windows-arm64.zip` | ZIP 内为 `roostd.exe` 与 `LICENSE`。 |
| Android ARM64 | `roostd-{{VERSION}}-android-arm64.tar.gz` | **不是 APK**：这是 Android 命令行中继程序，供 Termux 或 `adb shell` 等可执行环境使用；普通手机用户请安装上面的主应用 APK。 |

服务端启动示例（具体参数、TLS、允许的浏览器来源见 `docs/BUILD.md`）：

```sh
./roostd serve -listen 0.0.0.0:9443 \
  -tls-cert cert.pem -tls-key key.pem \
  -hermes http://127.0.0.1:9119 -hermes-token "$HERMES_TOKEN" \
  -allow-origin https://your-web-client.example
```

`roostd` 不参与自动更新清单；升级时替换二进制即可（建议先停止旧进程，再用同版本/新版本重新启动）。

## 三、校验与签名

每个 release 根目录提供统一的 `SHA256SUMS`，覆盖本 release 的全部下载文件；下载后可在同一目录执行：

```sh
sha256sum -c --ignore-missing SHA256SUMS
```

- 自动更新清单与归档由仓库的 mygo 更新签名密钥签名（本 workflow 要求配置 `MYGO_UPDATER_PRIVATE_KEY`），
  已安装的桌面版会验证签名后才更新。
- **代码签名状态**取决于仓库 Secrets：配置了 `MACOS_CERTIFICATE` 时 macOS 应用使用 Developer ID 签名，
  并可在配置 Apple 公证凭据后通过 Gatekeeper；未配置时为 ad-hoc 签名，首次打开可能需要右键“打开”。
  Windows 配置了 `WINDOWS_CERTIFICATE` 时由 `osslsigncode` 签名，否则未签名（SmartScreen 会提示）。
  Android 配置了 `ANDROID_KEYSTORE_BASE64` / `ANDROID_KEYSTORE_PASSWORD` / `ANDROID_KEY_ALIAS` 时使用正式
  keystore 签名，否则使用 debug key 签名：debug 签名的 APK 仅供侧载测试，debug 签名的 AAB 不能上传 Google Play。
- Android 主应用和 `roostd` 的签名互不相关；`roostd` 是普通命令行二进制，不需要应用商店签名。

## 四、怎么选择

- **桌面日常使用**：macOS 选 `.dmg`；Windows 选对应架构的 `roost-setup-*.exe`；Linux 选 `.deb` / `.rpm`
  或 `.tar.gz`。
- **手机使用**：安装 Android `.apk`（或从商店安装 `.aab`），然后在“设置 → 来源”里连接远端
  Hermes / Relay；需要服务端时在可达的机器上运行 `roostd`。
- **要共享机器上的 agent 给别的设备**：在运行 agent 的机器上下载对应系统的 `roostd` 包，按
  `docs/BUILD.md` 配置 token、TLS 和可访问来源后启动。
- **自动更新/离线安装**：桌面端升级由应用自动读取 `update-*.json`；需要脚本安装时可使用
  `install.sh` / `install.ps1`，手册安装直接使用 `.dmg` / installer / 包管理器文件。
