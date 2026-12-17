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

打包（默认六个平台：Linux amd64/arm64、macOS amd64/arm64、Windows amd64/arm64）：

```sh
./scripts/package-server.sh
# 产物在 dist/roostd/：
#   <os>-<arch>/roostd[.exe] + LICENSE
#   roostd-<version>-<os>-<arch>.tar.gz（Windows 为 .zip）
#   SHA256SUMS
./scripts/package-server.sh --out dist/roostd --version 0.3.0 --targets "linux/amd64 linux/arm64"
```

脚本会先检查 `go list -deps ./cmd/roostd` 不包含 mygo / `internal/app`，再以 `CGO_ENABLED=0` 交叉编译并打归档。
`./scripts/release.sh` 会同时生成 `roostd` 归档并随桌面端一起发布。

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

## 排错

| 现象 | 原因 | 处理 |
|---|---|---|
| `requires go >= 1.27.3` | 工具链没切换 | 设 `GOTOOLCHAIN=auto`，并让 `GOPROXY` 指向可用镜像 |
| `golang.org/toolchain ... i/o timeout` | 直连被墙 | `GOPROXY=https://goproxy.cn,direct` |
| `mygo: native UI draws without the GPU` | 无 GPU（容器/llvmpipe） | 正常，CPU 软件渲染，功能不受影响 |
| Linux 起窗失败 | 没有显示服务 | `xvfb-run` 或设 `DISPLAY` |
| `no hermes socket` / 连不上 Hermes | 服务没起 | roost 不启动 agent；自己先起 `hermes serve` 或 `hc serve`，再在设置里点“测试连接” |
