# 分发包 · 构建与安装（M8-D1）

> 一条命令出包：`./scripts/dist.sh <platform>`。全部产物落在仓库根的 `dist/`（已 gitignore）。
> 脚本只做构建：不装东西、不写 `~/.config/roost`、不碰任何 agent 的配置（D0）。

自定义输出根目录：`./scripts/dist.sh windows --out 'release output'`。
`--out` 的相对路径统一基于调用者的工作目录，支持空格；省略时仍使用仓库根的 `dist/`。
例如解压 `release output/roost-windows-amd64.zip` 后运行 `roost.exe`。

## 0. 先装 asuka CLI（v0.1.1）

```bash
./scripts/asuka-cli.sh                 # 默认 v0.1.1，装到 $GOBIN（默认 ~/go/bin）
GOBIN=/tmp/bin ./scripts/asuka-cli.sh v0.1.1
```

**为什么不是一个 `go install`**：asuka v0.1.1 的 `internal/devtunnel/listen_unix.go` 挂了
`//go:build unix` 却用 `syscall.SO_REUSEPORT`，而 Go 的 `syscall` 在 **linux 上没有这个常量**，于是

```
$ go install github.com/egoist/asuka/cmd/asuka@v0.1.1
../../go/pkg/mod/github.com/egoist/asuka@v0.1.1/internal/devtunnel/listen_unix.go:19:70: undefined: syscall.SO_REUSEPORT
```

脚本把模块从 `GOMODCACHE` 拷到临时目录、按 GOOS 拆文件（linux 走 `x/sys/unix`，asuka 本就依赖它），
再 `go install ./cmd/asuka`。**不改本仓库 `go.mod`、不 vendor、不 replace**，只是让本地有个能跑 `build` 的 CLI。
库包不受影响：`internal/devtunnel` 只有 CLI 用，`go build ./...` 从来不过这一步。

两个小坑：

1. `asuka --version` **不存在**——它打印 usage 就返回。别写脚本去解析版本。
2. 模块缓存是冷的时候脚本不设代理（D0 规则 2），按单条命令前缀用一次即可：
   `http_proxy=http://127.0.0.1:7890 https_proxy=http://127.0.0.1:7890 ./scripts/asuka-cli.sh`。
   只给小写 `http_proxy` 没用：Go 的 https 请求读的是 `HTTPS_PROXY`/`https_proxy`。

## 1. 预检（每次改代码后先跑这个）

```bash
./scripts/dist.sh precheck
```

对 `darwin/arm64 darwin/amd64 windows/amd64 windows/arm64 linux/amd64 linux/arm64 android/arm64`
逐个 `CGO_ENABLED=0 go build ./...`。**2026-11-15 实测全 OK**（这是本里程碑的前置条件）。

`android/arm64` 只是编译目标，不是 APK：Asuka 的 Android 包要走 SDK/NDK 与 `gomobile`。

## 2. Windows `.exe`

```bash
./scripts/dist.sh windows              # amd64（Windows on Arm 也能跑）
./scripts/dist.sh windows --arch arm64 # 原生 arm64
```

产物（**2026-11-16 06:13 在 HEAD 上重出**，见 §8 —— 旧文档写的 13,347,328 是 11-15 13:40 那次的数字）：

```
dist/windows-amd64/roost.exe            14,608,896 bytes  PE32+ GUI x86-64
dist/roost-windows-amd64.zip             5,843,084 bytes
dist/windows-arm64/roost.exe            13,211,648 bytes  PE32+ GUI ARM64
dist/roost-windows-arm64.zip             5,189,506 bytes

**两个 arch 是两次调用**（`--arch` 只影响 windows/linux，不给就是 amd64）：只跑
`./scripts/dist.sh windows` 会让上一次的 arm64 zip 留在 `dist/` 里继续发 —— 它是**旧代码**。
`verify` 现在会把这种「旧包」判 FAIL（§8.1）。
```

安装：解压到任意目录，双击 `roost.exe`。**不需要安装器**（Asuka 的 Windows 应用是「一个文件夹就是应用」）。

已知坑：

1. **SmartScreen**：未签名的 `.exe` 首次运行会弹「Windows 已保护你的电脑」。签名要在 Windows 上做
   （`signtool` + 代码签名证书），把证书给 `asuka build` 的两个环境变量即可：
   `ASUKA_WINDOWS_CERT` / `ASUKA_WINDOWS_CERT_PASSWORD`。本机（Linux）无证书，产物**未签名**。
2. **WebView2**：Asuka 的 Windows 后端用 WebView2 运行时。Win11 自带；Win10 需装
   「Microsoft Edge WebView2 Runtime」（Evergreen）。没装时窗口起不来，也不会有 roost 的报错。
3. **进程组**：Windows 没有 `kill(-pid)`，`taskkill /T /F /PID` 收子进程树（`internal/agent/codex/proc_windows.go`）。

## 3. macOS `.app`（universal arm64 + x86_64）

在 Mac 上（推荐，能签名）：

`dist.sh` 使用通用的 `find` / `wc` 读取产物与字节数；`roostd` 归档校验在没有
`sha256sum` 时使用 `shasum -a 256`，无需为这些步骤另装 GNU coreutils。
`python3 scripts/test_dist_portability.py` 在受限 PATH 下验证这部分脚本兼容性；
这不替代真 Mac 构建、签名和启动验收（见 [M136-D20](M136-D20.md)）。

```bash
./scripts/dist.sh mac
# 或带签名与公证：
./scripts/dist.sh mac -p mac --sign "Developer ID Application: …" --notarize env
```

在 Linux 上（只能出**未签名**包）：

```bash
./scripts/dist.sh mac --unsigned
```

产物：`dist/mac/roost.app`（23 MB；可执行文件 23,651,682 bytes，`lipo -info` 实测
`x86_64 arm64`，`./scripts/dist.sh verify` 会再读一次 fat 头确认这两个架构都在）。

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
4. **`iconutil` 也是 macOS 的，但图标不能被它卡住。** `app/asuka.json` 现在写了 `"icon": "icon.png"`
   （Android 那条路要），Asuka 把它转成 `.app` 的 `AppIcon.icns` 靠一次 `iconutil -c icns`；
   在 Linux 上这会让 mac 构建死在 `exec: "iconutil": not found`。脚本同 `lipo` 的办法：
   缺 `iconutil` 时把 `scripts/icns.py` 借给它用（同名参数、同样的 PNG-entry .icns 格式）。
   实测产物：`AppIcon.icns` 54,543 B，7 个条目（`icp4/icp5/icp6/ic07…ic10`，逐个 PNG 负载），
   `file` 认成 `Mac OS X icon`。
5. **本里程碑未在真 Mac 上跑过**，只在此 Linux 上产出了 bundle 并用 `lipo -info` 证明了双架构。

## 4. Android（`.apk`，可直接 adb install）

```bash
export ANDROID_HOME=$HOME/opt/android-sdk   # 或 ANDROID_SDK_ROOT；需要 platforms/android-35 + build-tools/35.0.1
./scripts/dist.sh android                   # 总是 WebView APK（可安装；不需要 NDK/keystore/Gradle）
./scripts/apk.sh                            # 等价，单独跑
./scripts/dist.sh android --out '/tmp/roost release' # APK 在 /tmp/roost release/android/
./scripts/apk.sh -o '/tmp/roost apk'         # 直接调用时，此目录就是 APK 目录
./scripts/apk.sh test                       # 只跑资产服务器的 JVM 测试（对着 dist/web）
python3 scripts/test_android_bytecode.py    # 真 SDK 回归：字节码失败处理 + APK 版本码/版本名更新
python3 scripts/test_android_output.py      # 真 SDK 回归：自定义目录、签名、默认产物不变
./scripts/dist.sh aab                       # 另一件事：Play 的 .aab（要 NDK + upload key，见 §4.1）
adb install -r dist/android/roost-0.0.1.apk
```

产物：`dist/android/roost-0.0.1.apk`（4.0 MB / 4,143,547 bytes，无原生代码 → **一个 APK 通吃所有 ABI**），
v2/v3 签名（**用 `build/apk/roost-debug.keystore` 的临时 key，不是上架用的**）。

两个入口的 `--out` / `-o` 都接受绝对路径或相对于调用者工作目录的路径（含空格）；
`dist.sh` 在该目录下添加 `android/`，`apk.sh` 直接使用该目录。中间文件与签名 key
仍在仓库 `build/apk/`；省略参数时沿用 `dist/android/`。见 [M135-D19](M135-D19.md)。

APK 的 `versionName` 取自 `app/asuka.json`，`versionCode` 取构建机当天日期（`YYYYMMDD`）；
资源打包使用 `aapt2 --replace-version` 覆盖 manifest 中的默认值。同一天重建沿用同一版本码，
没有另设发布序号。构建末尾的 `aapt2 dump badging` 会显示 APK 实际写入的版本，见 [M134-D18](M134-D18.md)。

每次编译会清空 `build/apk/classes` 和 `build/apk/dex`；`javac` 或 `d8` 失败立即停止，
不会沿用旧 bytecode 继续打包。签名、验签和包信息检查在输出目录内的临时目录完成，
全部通过后才原子替换最终 APK；这些步骤失败会清理临时目录，保留上次成功 APK 的内容和
修改时间。失败后不要把旧包当成本次产物。正常安装使用 APK 内的 v2/v3 签名；不再生成
仅用于增量安装的 v4 `.idsig`，成功替换时删除旧 sidecar，避免与新 APK 不匹配。
`python3 scripts/test_android_output.py` 使用真 SDK 覆盖成功替换和三个末段失败路径。
原有 bytecode/版本回归在 dist CI 的 APK 构建前运行，输出保留回归目前需手动运行。

平台 jar 取的是 `$ANDROID_HOME/platforms` 里**最高的稳定版**（`android-*-beta3`/`-preview1` 这类
被 `scripts/apk.sh` 的新 `newest` 过滤掉 —— GitHub runner 镜像里那个 `android-37.2-beta3`
就是被这条规则挡下的，见 [`M76-T1`](M76-T1.md)）；目标 SDK 始终是 35。

**升级要 `adb install -r` 失败的话先 `adb uninstall dev.vst93.roost`**：每次 CI 构建都在干净的
工作区里重新生成一张临时签名 key（`build/` 不入库也不入缓存），同一个包名换 key 后
`install -r` 会报 `INSTALL_FAILED_UPDATE_INCOMPATIBLE`。这是“不上架”的代价，不是缺陷。

它是**一个 WebView 套壳 + 自带资产服务器**（`docs/M9-D2.md`）：APK 里装的就是 `dist/web` 那套
wasm，由一个纯 Java 的 `127.0.0.1:47810` 静态服务器喂给 WebView。原因：浏览器的直连路径不存在
（`app/source_hermes_js.go`），而 `shouldInterceptRequest` 托管不了 service worker、也没有
`application/wasm` 这类可控响应头。所以手机端和 Web 端一样**必须经 hub**。

手机上看不到桌面的 `127.0.0.1`，所以要：

```bash
# 桌面机（显式开非 loopback —— D6：这是遥控端口，必须手开）
roostd serve --listen 0.0.0.0:7799 --allow-non-loopback \
  --allow-origin http://127.0.0.1:47810
```

然后在 App 右上角的 Hub 面板填 `http://<桌面机 LAN IP>:7799` + token。
`--allow-origin` 必须写 `http://127.0.0.1:47810`，因为**手机侧的 origin 是手机自己的
loopback**：WebView 从 `127.0.0.1:47810` 加载页面，端口是写死的（被占用才退到随机端口，
那时 origin 变了，`--allow-origin` 要跟着改 —— 日志里 `Log.i("roost", "serving …")` 会打印实际地址）。

已知坑（都写进了代码注释）：

| 坑 | 处理 |
|---|---|
| `ERR_CLEARTEXT_NOT_PERMITTED` —— targetSdk ≥ 28 默认禁明文 http，而 LAN hub 就是 http | manifest `android:usesCleartextTraffic="true"` |
| targetSdk 35 强制 edge-to-edge，内容钻到状态栏/导航栏下面 | `setOnApplyWindowInsetsListener` 把 system bars 变成 padding |
| WebView 没有 `application/wasm` MIME 就拒绝编译 wasm | 资产的 `Content-Type` 由 `AssetServer` 按扩展名给 |
| 静态站那套 `.gz` / `_headers` 在 APK 里纯属浪费 | 打包前删掉，APK 7.4 MB → 3.7 MB |
| `javac -source 8` 对着 `android.jar` 编不过 lambda（`LambdaMetafactory` 不在里面） | bootclasspath 加 `build-tools/*/core-lambda-stubs.jar` |
| 没有 launcher icon 的 APK 能装但很难看 | `res/mipmap-anydpi-v26/ic_launcher.xml` 自适应图标（琥珀底 + 栖木线条） |

### 4.1 `asuka build -p android` 的 `.aab`（2026-11-15 起真的出得来，见 [`M8-3`](M8-3.md)）

```bash
# 前置：NDK 27.2.12479018（scripts/android-cgo-probe.sh 先自检 3 个 ABI）、JDK 17、ANDROID_HOME
keytool -genkeypair -keystore /tmp/roost-dev.jks -storepass <pw> -keypass <pw> \
  -alias upload -keyalg RSA -keysize 2048 -validity 3650 -dname "CN=roost dev"
cd app && ANDROID_HOME=$HOME/opt/android-sdk JAVA_HOME=$HOME/opt/jdk17 \
  ASUKA_KEYSTORE=/tmp/roost-dev.jks ASUKA_KEY_ALIAS=upload \
  ASUKA_KEYSTORE_PASSWORD=<pw> ASUKA_KEY_PASSWORD=<pw> \
  asuka build -p android
```

- 冷缓存要 ~28 分钟（`built in 1681s`）：Gradle wrapper + AGP + Kotlin + R8 一共几百 MB，
  **Gradle 的 JVM 不认 `http_proxy` 环境变量**，要代理时加
  `GRADLE_OPTS='-Dhttp.proxyHost=127.0.0.1 -Dhttp.proxyPort=7890 -Dhttps.proxyHost=127.0.0.1 -Dhttps.proxyPort=7890'`。
- 产物：`app/dist/roost.aab`（28.9 MB，`arm64-v8a`/`armeabi-v7a`/`x86_64` 三个 `libasuka.so`）+ `roost-mapping.txt`（44.9 MB）。
  `jarsigner -verify` 过（自签证书 → 一条预期内的 PKIX 警告）。
- ⚠️ **这个包现在连不上 hub**：`bundleRelease` 的 merged manifest 里没有 `usesCleartextTraffic`
  （asuka 只在 `src/debug` 开），而 roost 的通道是明文 `http://`。详见 [`M8-3`](M8-3.md) §4。
- 要装到设备上还得先 `bundletool build-apks --bundle=roost.aab --output=…apks`（AAB 不能直接 `adb install`）。

**本轮没在真机上跑过**（无设备、无模拟器），只验到：`apksigner verify` 通过（v2/v3）、
`aapt2 dump badging` 的包名/版本/权限/图标正确、资产服务器 31 条 JVM 测试全绿。

### 4.2 在模拟器里验（有 `/dev/kvm` 就能跑，2026-11-15 实测，见 [`M35-D4`](M35-D4.md)）

```bash
sdkmanager --install emulator "system-images;android-35;default;x86_64"
avdmanager create avd -n roost35 -k "system-images;android-35;default;x86_64" -d pixel_5
# AVD 落在 $ANDROID_AVD_HOME（这台机器是 ~/.config/.android/avd），emulator 要同一个值
ANDROID_AVD_HOME=~/.config/.android/avd emulator/emulator -avd roost35 \
  -no-window -no-audio -no-boot-anim -gpu swiftshader_indirect -no-snapshot &
until [ "$(adb shell getprop sys.boot_completed | tr -d '\r')" = 1 ]; do sleep 2; done
adb install -r dist/android/roost-0.0.1.apk && adb shell am start -n dev.vst93.roost/.MainActivity
adb logcat -d -s roost:* | tail -2          # I roost: serving the bundled web build at http://127.0.0.1:47810/
adb forward tcp:47999 tcp:47810             # 从宿主机读回 APK 里那套资产
curl -sS -D- -o /dev/null http://127.0.0.1:47999/            # 200 text/html, COOP/COEP 在
adb emu kill
```

手机 → 桌面 hub 的那段（真 LAN IP、真 CORS）用设备自带 toybox `nc` 验，注意
`printf … | nc` 会在 stdin EOF 时半关连接，hub 会老实回 `504 client canceled the request`：
把请求夹在 `{ printf …; sleep 4; } | nc -w 6 <LAN IP> 7799` 里再读响应。
详见 §4 上面的 hub 命令与 `docs/M35-D4.md` §3.3。

### 4.3 「装上去能连 hub」的判据（`scripts/android-smoke.mjs`，2026-11-16 起）

上面那些命令证明的是**壳**：页面加载了、资产服务器回 200。它们不回答「App 里填上 hub 地址和
token，会话真的会出来吗」—— 那条路上有 CORS、有 localStorage、有 wasm 里的 fetch，
在模拟器里全都不同。一条命令把这段跑完：

```bash
./scripts/apk.sh                     # 重出 APK（会顺带重出 dist/web）
node scripts/android-smoke.mjs       # 需要一台已启动的模拟器/真机 + adb
```

它自己起一台 `roostd serve --agent codex`（**绑宿主机 loopback**、显式 `--token`、`--allow-origin`
取 WebView 的真实 origin），装 APK、清一次 App 数据、启动、再用 adb 转发 WebView 的 devtools
socket，直接问页面：设置面板填地址+token → 会话数 → 点一行 → transcript。判据是页面里的
`Network.responseReceived`（`/api/v1/sessions` 200、`/api/v1/events` 200、`/transcript` 200），
不是屏幕长什么样。`10.0.2.2` 是模拟器对宿主机 loopback 的别名，所以**不需要** `--allow-non-loopback`，
也不用把端口开到 LAN。

- 前提：系统镜像是 `userdebug`（模拟器都是）。`MainActivity` 只在 `Build.TYPE != "user"` 时打开
  `setWebContentsDebuggingEnabled` —— 零售机的 `user` 构建上这扇门是关的（`M77-D9`）。
- Playwright 挂不上 WebView（`connectOverCDP` 要 browser 级 context 管理），所以脚本自己说 CDP，
  只用 Node 自带的 `fetch`/`WebSocket`，无依赖。
- 判据有牙：删掉 hub 的 `--allow-origin`，预检仍 204、真请求被浏览器挡下，`sessions arrived` /
  `fetched /api/v1/sessions` / `transcript` 三条变红；加回来全绿（`M77-D9` §4）。

## 5. Linux / Web（顺带验证）

```bash
./scripts/dist.sh linux   # dist/linux/roost-0.0.1-linux-amd64.tar.gz + Flatpak manifest
./scripts/dist.sh web     # dist/web（wasm 15,331,023 bytes + index.html + sw.js）
./scripts/dist.sh --arch arm64 linux   # 第二个 arch 要再跑一次（§2 同一个原因）
```

Linux 安装：`tar -xzf roost-0.0.1-linux-amd64.tar.gz --strip-components=1 -C ~/.local`
（需 GTK 4.14 / libadwaita 1.5+）。

Web：把 `dist/web` 交给任何静态服务器。`_headers` 带 COOP/COEP；实测产物里
`SharedArrayBuffer` 0 处，**不带这两个头也能跑**（M27-B1 §5 的静态服务器就没带）。

### 5.1 真浏览器 smoke（出包之后唯一能证明它跑得起来的一步）

```bash
./scripts/dist.sh web
NODE_PATH=/usr/lib/node_modules node scripts/web-smoke.mjs
# 等价：node scripts/web-smoke.mjs   （脚本自己会去 /usr/lib/node_modules 找 playwright）

# 多 agent + 搜索（M31-B2）：hub 会以 `--agent codex --agent claude` 起来，
# 然后点侧栏的 Agent 行、开它自己的 transcript、在搜索框里敲一个查不到索引的词。
NODE_PATH=/usr/lib/node_modules node scripts/web-smoke.mjs --agents codex,claude
```

它起一个静态服务器 + 一个真 `roostd serve --agent codex --token … --allow-origin …`，
用 headless Chromium 点 Settings → 填 Hub URL/Token → Save → 点会话，断言：
wasm 首帧、会话列表（200 条真 codex 会话）、`/api/v1/events` 200、transcript 200、
零 pageerror、零意外 4xx/5xx（501 = 能力答复，允许）。最后一行是 `WEB_SMOKE=PASS`/`FAIL`。

`--agents a,b` 时再跑一段（单 agent 时整段跳过）：侧栏列出第二个适配器、切换后走
`/api/v1/agents/<name>/{sessions,events,transcript}`、计数换成那个 agent 的、搜索框 501 时
出现 `This channel has no search index.` 且输入框变灰、切回主 agent 列表复原。
注意 adapters 必须本机可读且只读（D0 规则 5），例如 `codex,claude`。

依赖：`npm i -g playwright` + `npx playwright install chromium`（本机已有）。
它**不写任何持久状态**（显式 `--token`、临时浏览器 profile），后端只读 jsonl，符合 D0。

### 5.2 审批 / clarify / Stop（`--fake-hub`，M32-B3）

```bash
NODE_PATH=/usr/lib/node_modules node scripts/web-smoke.mjs --fake-hub
```

这三处（`M21-A1` 审批面板、`M24-A2` clarify 表单、`M25-I1` Stop）此前只有 uitest 的假 host
证据，因为浏览器里按到它们需要一个**真的卡住 / 真的在跑**的 agent，而待审批就是一个站着不动的
turn——没有真 agent 会按需这样。`scripts/fakehub` 把「agent 说什么」脚本化，其它全是真的：

- 真的 `internal/hub`：路由、Bearer、CORS、SSE 帧、400/404/501 都是出厂实现；
- 脚本 backend：一个 `working` 会话、`once/session/always/deny` 的审批、两个问题的 clarify、
  一个没有 choices 的 sudo、答过的 id 回 404、服务没给的 choice 回 400；
- `GET /__fake/state` 吐「收到了什么」，断言落在**线上**（POST 的 body）而不是像素上；
- `POST /__fake/emit` 让 agent 先说话（推一帧 status / 一条待批），`POST /__fake/drop`
  让它的 watch 断掉（模拟 hermes socket 掉了、herdr pane 关了），于是**浏览器自己的重连**
  与 hub 的 `meta`/`resubscribed` 帧也能被断言（M33-B4、M36-B5）。

`--fake-hub` 是 fixture：**出厂 `roostd` 里没有这个 adapter，也没有任何 flag 能开**——
D0 规则 5 不允许「假数据看起来像真数据」的任何一条路径。它与 `--agents` 同时给时 fixture 赢
（未做互斥校验，见 `docs/M32-B3.md` 盲区 4）。

## 6. 本轮为此改的代码

| 文件 | 原因 |
|---|---|
| `internal/agent/codex/proc_{unix,windows,js}.go`（新） | 原 `exec.go` 里写死 `SysProcAttr{Setpgid}` + `syscall.Kill`，**Windows 编译不过**。拆成三个实现 |
| `internal/agent/codex/exec.go` / `exec_test.go` | 改调 `setProcGroup` / `killProcGroup` / `procAlive`；测试不再直接用 `syscall` |
| `internal/hermes/wsopts_{other,js}.go`（新）+ `ws.go` | `websocket.DialOptions` 的 `HTTPHeader`/`CompressionMode` 在浏览器实现里不存在，**Web 编译不过** |
| `app/source_hermes{,_js}.go` + `main.go` | Web 端不能开直连 Hermes 的 WS（浏览器 WS 不能设头 → 带不了 token）；改为编译期拒绝并提示走 hub |

## 7. `roostd`（hub 与 CLI）—— 手机和 Web 的窗口没有它就没有数据

Web 构建和 `dist/android` 的 APK 都只是壳：它们的唯一数据来源是 `roostd serve`
（浏览器里连不了 agent 的 unix socket，见 §6 最后一行）。所以 `roostd` 本身也是一个分发物。

```bash
./scripts/dist.sh roostd        # dist/roostd/{linux,darwin,windows}-{amd64,arm64}/
```

| 产物 | 大小 | 说明 |
|---|---|---|
| `linux-amd64/roostd` + `.tar.gz` | 7.8 MB / 3.2 MB | ELF x86-64，静态链接、已 strip |
| `linux-arm64/…` | 7.1 MB / 2.9 MB | ELF aarch64 |
| `darwin-amd64/…` `darwin-arm64/…` | 7.9 / 7.3 MB | Mach-O（Intel / Apple Silicon），**未签名** |
| `windows-amd64/roostd.exe` + `.zip` | 8.0 MB / 3.3 MB | PE32+ console |
| `windows-arm64/…` | 7.2 MB / 2.9 MB | PE32+ ARM64 |
| `SHA256SUMS` | — | `sha256sum -c` 直接可用 |

安装（装到哪由你决定，脚本不碰 `~/.local` 之外的任何东西）：

```bash
# Linux / macOS：解到用户目录，然后按需放进 PATH
tar -xzf roostd-0.0.1-linux-amd64.tar.gz -C ~/.local/bin
roostd version                       # roostd 0.0.1

# 校验
(cd dist/roostd && sha256sum -c SHA256SUMS)

# Windows（PowerShell）
Expand-Archive roostd-0.0.1-windows-amd64.zip -DestinationPath "$env:LOCALAPPDATA\roost"
& "$env:LOCALAPPDATA\roost\roostd.exe" version
```

版本号来自 `app/asuka.json`，构建时用 `-X main.version=` 打进去；`/healthz` 的 `version`、
`serve` 横幅、`roostd version` 三处是同一个值。`-trimpath` 保证二进制里没有构建机的路径。

## 8. 产物自检 —— 别再信手抄的数字

文档里的字节数是某一次构建后手抄的，而下一次构建没人回头改它：`M42-D5` 重建时就发现
Windows 那段比实际小了 1 MB。所以现在的判据是**读文件**，不是读文档：

```bash
./scripts/dist.sh verify          # 等价 python3 scripts/verify-dist.py
```

它只读、不构建、不写任何文件，检查的都是「这个产物到底是不是我们说的那个东西」：

| 产物 | 检查 |
|---|---|
| `mac/roost.app` | `Info.plist` 的 `CFBundleIdentifier`/`CFBundleExecutable`/图标；可执行文件是 fat Mach-O 且**同时**含 `arm64` 与 `x86_64`；`AppIcon.icns` 的魔数、头部声明长度与实际字节一致、条目数 > 0 |
| `windows-{amd64,arm64}/roost.exe` | `MZ` + `PE\0\0`、PE32+ 可选头、**COFF machine 与该目录的架构一致**、subsystem = GUI(2)；zip 里确有 `roost.exe` |
| `android/roost-<ver>.apk` | `AndroidManifest.xml`、`classes.dex`、`assets/www/index.html` 在包内，且那个 `.wasm` > 1 MB（真的 web 构建，不是占位） |
| `web/index.html` + `*.wasm` | wasm 在、且 > 1 MB |
| `roostd/*` | 六个目标各自：ELF machine / Mach-O arch / PE machine 与目录相符，`roostd.exe` 是 console(3)；六个压缩包存在；`SHA256SUMS` 逐个重算 |

退出码即结论：`74/74 checks passed` 是退出 0，任何一条 FAIL 退出 1。**缺产物也算 FAIL** ——
它是发布闸门，不是「有就看看」：先 `./scripts/dist.sh roostd mac --unsigned windows` 之类跑齐，再 verify。
### 8.1 新鲜度：这是**当前代码**的包吗？

上面每一条都在问「这个文件是什么」，没有一条在问「它是不是这次的构建」。于是 `M68-D6` 之前
`dist/` 里同时躺着**正确描述自己**的旧包：Windows `.exe`、`.app`、APK 都停在 11-15 22:4x，
而窗口在 11-16 凌晨又改了九次 —— 身份检查 58/58 全绿，用户装到的却是三轮前的界面。

现在 `verify`（同一脚本，`--no-freshness` 可关）先算一次「最新源码」再逐个产物对比：

- **什么算源码**：会被编译进二进制的文件 —— `app/`、`internal/`、`cmd/` 下的 `.go`（`_test.go` **不算**）、
  `go.mod`、`go.sum`、`app/asuka.json`（版本/包名/图标/keystore）。构建脚本不算：改一句
  `scripts/apk.sh` 的注释不会改变 APK。
- **产物什么时候算建好**：文件本身；目录（`.app`、`web/`、`roostd/<target>/`）取里面**最新**的那个文件
  —— 那才是二进制 / `.wasm` 落地的时间。
- **APK 另问一句**：它内嵌 `dist/web`，所以还要「apk 不早于它内嵌的 web 包」（Go 源码全新 ≠ wasm 全新）。

输出是人话，带可复制的下一步：

```
freshness: the newest source is app/views.go — 11-16 06:05
FAIL windows/arm64 zip: built 11-15 22:43 — 7.4 h BEHIND app/views.go (11-16 06:05). Rebuild: ./scripts/dist.sh windows
```

**判据有牙**（M68-D6 实测）：重建前的 `dist/` 在这套判据下有 16 条 FAIL（每个产物一条 + APK↔web 那条；首跑时还没单列 linux/arm64，实测 15 条）；重建后 74/74 绿；
`touch app/main.go` 再跑 → 15 条 FAIL 且点名 `app/main.go`（`- 0.0 h BEHIND`），还原 mtime 后回到 74/74。
它抓到的第一件真事不是假设：`dist.sh windows` / `linux` **默认只出一个 arch**，另一个 arch 的旧包会留在原地（§2）。

已知局限（诚实写在这里）：① 比的是 **mtime**，所以 `git clone` 出来的树（mtime = 检出时间）
会把任何包判成旧包 —— 这是保守方向，用 `--no-freshness` 关掉即可；② 它不覆盖：`go.sum` 指向的依赖内容
（改 `go.mod` 会触发，只换模块缓存不会）、编译器版本、`CGO` / 构建旗标。


**判据有牙**（`M42-D5` 实测）：把 arm64 的 `roost.exe` 冒充进 `windows-amd64/` → 
`FAIL windows/amd64: COFF machine = x86-64 (got arm64)`；把 icns 魔数改成 `XXXX` → 
`FAIL mac: AppIcon.icns is a real icon — 54543 bytes, header says 0, 0 entries`；
往一个 `roostd` tar 包尾追加 1 字节 → `FAIL roostd: … MISMATCH: linux-amd64/…`。

它读不了的东西也照实说：APK 的 AndroidManifest 是二进制 XML，本脚本不解析权限位
（`INTERNET` 由 asuka 库 manifest 给，见 [`M8-3`](M8-3.md)）；签名状态（mac 的 codesign、
Windows 的 Authenticode、APK 的 v2/v3 签名）不在检查范围内，需要真平台上的工具。

已知坑：

| 坑 | 处理 |
|---|---|
| 源码里的 `var version = "0.9.0-m7h1"` 是开发串，只有走 `dist.sh` 才被改成发布版本 | 判断手上的包从哪来：`roostd version` 打印 `0.9.0-m7h1` 就是源码树里 `go build` 的 |
| macOS 首次运行被 Gatekeeper 拦（未公证） | `xattr -d com.apple.quarantine roostd`，或去「隐私与安全性」放行 |
| Windows SmartScreen 报未知发布者 | 「更多信息 → 仍要运行」；签名要证书，本轮没有 |
| `roostd serve` 仍要**手动**启动，分发包里没有 service unit / 自启项 | D0 规则 7，故意如此 |
| 计划任务/守护进程 | 不在分发范围内；想常驻请自己写 unit，文档不给模板以免变成「默认常驻」 |

## 9. 在 CI 上重建（`.github/workflows/dist.yml`，M71-D7）

§8.1 的新鲜度判据能告诉你「这个包旧了」，但它不会自己把包重建出来 —— `M68-D6` 抓到的真事就是
「所有包都正确描述自己，只是都停在九轮前」。所以重建这件事现在也交给机器：

```bash
gh workflow run dist.yml            # 手动触发（main 上任意提交）
gh run watch                       # 看它跑
gh run download <run-id> -n roost-dist-<sha>   # 取回 dist/
git tag v0.x.y && git push origin v0.x.y       # 或者打标签：tag 触发同一条流水线
```

四个 job（`native-cli` 有四个原生 runner）：

| job | 做什么 |
|---|---|
| `gate` | 门禁原文：`go build ./...` → `CGO_ENABLED=0 go build ./...` → `go vet ./...` → `go test -count=1 ./...` → `grep -rn "state.db" app internal cmd \| wc -l` 必须 0。**不过就不打包** |
| `dist` | `scripts/dist.sh precheck` → `roostd`（六个桌面目标 + SHA256SUMS）→ `windows --arch amd64` → `windows --arch arm64` → `mac --unsigned` → `linux`（amd64，落在 `dist/linux`，新鲜度判据看的就是这个目录）→ `linux --arch arm64` → `web` → `android`（APK）→ `verify`，然后上传 `dist/`（30 天） |
| `native-cli` | 下载同批 `dist/`，在 Linux amd64、macOS amd64/arm64、Windows amd64 上校验并解压 `roostd` 归档，执行帮助、退出码、fixture 读接口、鉴权 hub、退出清理；任何一个失败都阻止发布 |
| `release` | **只在打 tag 且 `dist`、四支 `native-cli` 全通过时**：把 `dist/` 打成扁平资产并发布 —— 见 §10 |

原生探针只需 Python 3，无 GUI、Go 或 agent 安装依赖。下载上面的 Actions artifact 后，在匹配的机器运行：

```bash
python3 scripts/smoke-native-cli.py --dist dist/roostd --target linux-amd64
python3 scripts/smoke-native-cli.py --dist dist/roostd --target darwin-amd64
python3 scripts/smoke-native-cli.py --dist dist/roostd --target darwin-arm64
# Windows PowerShell：
python scripts/smoke-native-cli.py --dist dist/roostd --target windows-amd64
```

每台机器只运行对应的一条；源码 checkout 的版本必须匹配归档版本。脚本在临时目录里放一个明确的
Claude fixture，以随机 token 显式启动 loopback hub，退出后清理；不会读取用户 agent 配置。
此项证明 CLI/hub 能执行，GUI 启动、签名、Windows/Linux arm64 原生执行仍未覆盖。
Windows 探针使用 `TerminateProcess` 收进程，不代表 Ctrl+C 优雅退出已验。

在干净 Ubuntu runner 上，`dist.sh` 自己处理了它的三个「macOS 才有」依赖：`lipo` 借 `llvm-lipo`
（workflow 里装 `llvm` 并软链成 `lipo`）、`iconutil` 借 `scripts/icns.py`（脚本内置）、
`codesign` 在 `--unsigned` 下用一个 no-op 垫片，并在输出里明确写 `the .app is UNSIGNED`。
所以 CI 出的 `.app` **没有 ad-hoc 签名**，要发给人就在 Mac 上补一句：

```bash
codesign --force --deep -s - dist/mac/roost.app
```

**apk 现在也在 CI 里**（2026-11-16 起，见 [`M76-T1`](M76-T1.md)）：`scripts/apk.sh` 要的
`android.jar` + `aapt2`/`d8`/`zipalign`/`apksigner` 由 runner 镜像**自带**的 `sdkmanager` 装，
平台与 build-tools 的版本**写死在 workflow 里**（`platforms;android-35` + `build-tools;35.0.0`）——
`scripts/apk.sh` 是按 glob 取最新版的，跟着 runner 镜像的更新节奏走就等于包的内容不可复现。
（不再用 `android-actions/setup-android@v3`：它第一步装的 `tools` 包已从 Google 仓库下架，
action 自己就 exit 1，见那次 run 的日志。）
签名仍是被丢弃的临时 key（`build/apk/roost-debug.keystore`，D0：不往仓库外写），所以 CI 出的 APK
**能装不能上架**；上架走 §4.1 的 `.aab`。`verify` 那一步不再传 `--skip android`：
八个平台都是这一步自己建的，短的检查清单不该再被跳过。

手动出 APK 仍然是 §4 那一条命令（`ANDROID_HOME=… ./scripts/apk.sh`）。

为什么不在每次 `push` 上跑：一次是 6 个 `roostd` 目标 + 4 个桌面包 + 一次 wasm 构建，几分钟的 runner
时间换一个没人下载的包。`workflow_dispatch` + `v*` tag 够了。

## 10. 发布：把 `dist/` 变成一个人能下载的东西（M88-D10）

`dist/` 是构建树，不是下载：`.app` 是目录、`roostd` 是六个目标各自的子目录、`web/` 是站点目录、
`android/` 里还躺着一个只给 `adb` 用的 `.apk.idsig`。一个 release 要的是**扁平文件**，所以
中间这一步是一个脚本，同一条命令本地和 CI 都跑：

```bash
./scripts/release-assets.sh                       # dist/ → release/（默认）
./scripts/release-assets.sh --tag v0.0.1          # 顺带证明 tag 与 app/asuka.json 的版本一致
```

打包优先使用 `sha256sum`，没有时使用 macOS 自带的 `shasum -a 256`；两者均缺失或
哈希执行失败会退出并保留上一份发布目录。Mac 可用下面的命令核对下载清单：

```bash
(cd release && shasum -a 256 -c SHA256SUMS)
```

§10.1 的 `verify-release.sh` 同样支持 `shasum -a 256`，解包兼容 BSD tar，
无需另装 GNU coreutils / GNU tar；仍需 Python 3。打包实跑见 [M137-D21](M137-D21.md)，
完整校验的工具兼容性与未验范围见 [M138-D22](M138-D22.md)。

产出 13 个资产 + `SHA256SUMS` + `release-manifest.txt`（名 · 字节 · sha256）：

| 资产 | 是什么 |
|---|---|
| `roost-<ver>-mac-universal.zip` | macOS `.app`（arm64 + x86_64）—— 由 `dist/mac/roost.app` **打包**，exec 位保留；CI 出的没签名，落地后 `codesign --force --deep -s - roost.app`（§9） |
| `roost-<ver>-windows-{amd64,arm64}.zip` | Windows `roost.exe` |
| `roost-<ver>-linux-{amd64,arm64}.tar.gz` | Linux 桌面包（二进制 + `.desktop` + 图标） |
| `roostd-<ver>-<os>-<arch>.{tar.gz,zip}` | **六个桌面**的 hub + CLI：Web 端与手机没有它就没有数据（§7） |
| `roost-<ver>.apk` | Android，`adb install` 可装；临时 key 签名，能装不能上架（§4.1 的 `.aab` 才上架） |
| `roost-<ver>-web.tar.gz` | 静态站点（解开就是 `web/`），要配一台 `roostd serve` |
| `SHA256SUMS` | `sha256sum -c SHA256SUMS` 逐条核对下载 |

**缺任何一个平台就 `exit 1` 并点名**（包括 `--tag` 与版本号不一致）：一个「九个平台里少了
Android」的 release 从外面看和完整的一模一样 —— 这正是 §8.1 新鲜度判据的同一种谎。

发布（`dist.yml` 的 `release` job，只在 tag 上跑；`workflow_dispatch` 只出 artifact 不发布）：

```bash
git tag v0.0.1 && git push origin v0.0.1     # gate → dist → verify → release
gh run watch                                 # 9 分钟左右
gh release view v0.0.1 --json url,assets     # 13 个资产 + SHA256SUMS + manifest
```

job 会先下载 `dist` job 已 `verify` 过的那份 `dist/`，再跑同一个脚本，release notes 里直接贴
manifest；重跑同一个 tag 是 `upload --clobber` + `edit --notes-file`，不会因为「release 已存在」失败。

### 10.1 下载回来再验一遍（`M89-D11`）

上面所有判据都停在**构建树**上；「一个人从 release 页面下载到的字节」是另一件事。判据是一条命令，
它把资产真的下载下来，再按 §10 的表逐条核对（资产集合恰好 13+2、SHA-256 清单 13/13、manifest
二次记录、mac 可执行位与两种 Mach-O 架构、PE32+/ELF64 的 CPU、apk 的 manifest/dex/assets、web 的 wasm、roostd 六平台）：

```bash
./scripts/verify-release.sh --tag v0.0.1     # gh release download → 全部判据（~90 MB）
./scripts/verify-release.sh --dir release     # 只看磁盘上的目录，声明了就不联网
```

`--dir` 复用已下载的目录是唯一的省时路径；判 FAIL 时它会打印 release 页面与「哪条命令看构建 job」。
私有仓库需要先 `gh auth login`。

`M102-D12` 起还需要 Python 3（仅标准库）：下载包里的平台与架构必须与文件名相符；
universal 必须有不同的 amd64/arm64 切片，切片范围与内部头也必须一致。
发布流水线在上传前跑同一校验；`python3 scripts/test_verify_release.py` 覆盖哈希正确的错包、
重复切片与截断头。这是文件格式检查，不能替代真 Mac/Windows 上的启动验收。

`--out` / `--dest` 现在一律转绝对路径：workflow 传的 `--out dist --dest release` 是相对路径，
而 `zip_dir` 会 `cd` 进 `dist/mac` 再打包 —— `M89-D11` 的第一次真 release 就因此死在
`zip I/O error: No such file or directory`（本机默认走的是绝对路径，所以从没覆盖到）。
