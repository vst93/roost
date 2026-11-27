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

go build -o roost ./cmd/roost && ./roost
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
go build ./...          # 编译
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

## 交叉编译

```sh
for t in linux/amd64 linux/arm64 windows/amd64 darwin/arm64 darwin/amd64; do
  GOOS=${t%/*} GOARCH=${t#*/} go build -o /dev/null ./cmd/roost || echo "FAIL $t"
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
