# roost

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android-lightgrey.svg)](.)

<div align="center">

**把正在跑的 coding agent，收进一个安静的窗口。**

roost 把 Hermes、herdr，以及本地保存的 Codex / Claude Code / Pi 对话汇到一个顺眼的工作区。
谁在等你一眼就能看到，对话像聊天一样读，审批和回复顺手完成，需要时一键回到真实终端。

[English](README.md) · [中文](README.zh-CN.md) · [构建与打包](docs/BUILD.md) · [技术说明](docs/TECHNICAL.md)

</div>

---

## 安装

**macOS / Linux**

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash
```

**Windows（PowerShell）**

```powershell
irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1 | iex
```

脚本会自动识别系统和架构，下载最新稳定版并校验 SHA-256 后安装：macOS 把 DMG
装进 `/Applications`；Linux 用 deb/rpm 包（没有对应包管理器时装到
`~/.local/roost.app`）；Windows 运行安装程序。安装前会请你确认。

安装预览版或指定版本：

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --pre-release
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --version 0.3.1
```

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1))) -Version 0.3.1
```

**国内网络慢？** 两个脚本都会先直连 GitHub，失败后自动换镜像（ghfast.top、
ghproxy 等）。加 `--skip-github`（Windows：`-SkipGitHub`）只用镜像；加
`--mirror <url>`（`-Mirror <url>`）指定镜像前缀。Linux / macOS 脚本同时读取
`HTTPS_PROXY` / `ALL_PROXY` 环境变量。

**Android：** 从 [Releases](https://github.com/vst93/roost/releases) 下载 APK。
Android 版是远程客户端，请连接手机可达的 Hermes 服务或 `roostd` 中继。

其余文件——安装包、归档、无界面 `roostd` 服务端（Linux / macOS / Windows 的
amd64 与 arm64，外加 Android arm64 命令行版）和校验和——都在
[Releases](https://github.com/vst93/roost/releases)。桌面端支持基于签名的应用内自动更新。

## herdr 接入引导

roost 的主工作流基于 **herdr**：herdr 负责终端窗格和运行在窗格里的 coding agent，
roost 读取它们的对话、发送回复，并随时切回真实终端。roost 不会安装、启动或修改
herdr，只连接你自己运行的 herdr。

roost 首次打开时会显示简短的开屏引导；之后也可以从「设置 → 通用 → herdr 工作流」
或应用菜单重新打开。桌面端会按当前系统给出对应的安装 → 启动 → 连接步骤，命令可
一键复制，并实时检查 herdr 可执行文件、socket 和 roost 连接状态。

**macOS / Linux**

```sh
curl -fsSL https://herdr.dev/install.sh | sh
herdr
```

macOS 也可以使用 `brew install herdr`。**Windows（PowerShell）：**

```powershell
powershell -ExecutionPolicy Bypass -c "irm https://herdr.dev/install.ps1 | iex"
herdr
```

如果脚本执行被策略拦截，可以使用命令提示符备选命令：

```cmd
curl.exe -fsSLo install.cmd https://herdr.dev/install.cmd && install.cmd && del install.cmd
```

安装完成后，在项目目录运行 `herdr` 并在窗格里启动 coding agent，再到「设置 →
来源 → 本地服务」开启发现到的 herdr 连接。Homebrew、mise、Nix 和手动下载方式见
[herdr.dev](https://herdr.dev/tui/docs/install/)。

**手机端**（Android / iOS）roost 是远程客户端，手机本身不需要安装 herdr；首次引导
只说明远程使用方式：在电脑或服务器上运行 herdr 和 Agent，用 `roostd` 中继或 SSH
共享连接，再在「设置 → 来源 → 远端来源」添加来源即可。

## 版本与发布逻辑

- **当前源码版本：`0.3.1`。** `mygo.json` 是默认版本号，
  `internal/version.Fallback` 与之保持一致，供未打包的 `go build` 使用；正式构建
  会链接 mygo 打包的版本号，因此应用、安装包、`roost --version` 与 GitHub tag
  始终一致。
- **发布版本由工作流决定。** `.github/workflows/release.yml` 使用手动输入的
  `version` 或推送的 `v*` tag，在构建时覆盖 `mygo.json` 里的默认值。版本号含
  `-alpha`、`-beta`、`-preview` 或 `-rc` 时自动发布为 GitHub 预览版，不会推进稳定版
  `latest`。安装脚本默认安装最新稳定版；需要预览版时加 `--pre-release`
  （Windows 为 `-PreRelease`），指定版本时加 `--version` / `-Version`。
- **桌面端自动更新**读取每个 release 里签名的 `update-<target>.json` 和对应的
  `roost-<version>-<target>.tar.gz` 归档；Android 不使用自动更新清单，直接安装新的
  APK 或通过应用商店升级。
- **服务端 `roostd` 与应用共享同一版本和 release。** 发布工作流会在同一个 tag 里用
  `scripts/package-server.sh` 构建纯 Go 的 `roostd`，通过
  `-X main.version=<version>` 注入版本号（`cmd/roostd` 的源码兜底值同样为
  `0.3.1`）；`roostd version` 和 `roostd -version` 都会输出这个注入的版本号。
  `roostd` 会为 Linux / macOS / Windows 的 amd64 与 arm64 以及 Android arm64 命令行
  打包，并和主应用进入同一个 GitHub release 与统一的 `SHA256SUMS`。`roostd` 不在
  自动更新清单里，升级时替换二进制并重启即可。本地的 `scripts/release.sh` 也会用
  同一版本号同时打包桌面端和 `roostd`。

## 你能得到什么

- **先看该你处理的。** 会话按「等你处理 / 进行中 / 最近」分组，支持未读、草稿、
  置顶、来源、状态、项目筛选。`Cmd/Ctrl+Shift+J` 直接跳到下一条等你的会话。
- **对话像聊天一样好读。** 用户消息、思考、工具调用、工具结果和流式回复按顺序
  展示，而不是一大屏终端输出。长历史向上滚动自动加载，阅读位置保持不动。
- **不用切窗口就能回复和审批。** 审批和澄清请求变成会话里的按钮；在输入框回复、
  停止工作、继续上次的话题。发送未确认时草稿会保留，不会丢内容。
- **一键回到真实终端。** 任意 herdr agent 都能在对话和真实 pane 之间切换，键盘、
  鼠标、滚轮回滚和全屏程序照常工作。没有历史文件时，实时终端依然可用。
- **本地历史集中在一处。** 「历史记录」标签汇总 Pi、Codex、Claude Code 保存的
  会话，只读不改；打开后点「继续对话」就能交给正在运行的本地 herdr 恢复。
- **本地或远端都行。** 可以连本机服务，也可以连另一台机器；可选的 `roostd`
  中继用 Bearer Token 通过 HTTP(S) 共享服务，不用把 agent 暴露给整个网络。

## 怎么用

1. 打开「历史记录」看本地对话，或在「设置 → 来源」里连接正在运行的服务（保存前
   先点「测试连接」）。
2. 从侧栏选一个会话，像读聊天一样阅读。
3. 回复、审批、停止——或者切到「终端」直接操作那个 pane。

roost 只观察并连接你已经运行的 agent。关掉 roost，原有服务、终端、配置和历史
都留在原地。

## 支持的来源

| 来源 | 可以做什么 |
|---|---|
| **Hermes** | 读取、回复、处理审批和澄清、停止工作——走官方接口和事件流 |
| **herdr TUI** | 读取 Agent 对话，经选中的 pane 回复、停止、打开终端 |
| **herdr-core** | 在能力允许时读取并控制终端会话 |
| **ACP** | 使用已配置的本地 ACP 适配器支持的能力 |
| **Codex / Claude Code / Pi 历史** | 只读浏览已保存的对话，可在本地 herdr 中继续 |

界面只显示来源真实支持的操作：只读历史没有回复框，不支持审批的来源不显示审批按钮。

## 不打扰你的环境

- roost 不启动、停止、安装或修改 agent 服务。
- 不读取 agent 数据库；JSONL 历史只读，内容和修改时间都不动。
- 凭据保存在操作系统钥匙串里。
- 草稿、置顶、标题和筛选属于 roost，与运行时数据分开存放。
- `roostd` 只在你自己启动时运行；桌面应用不会偷偷拉起后台服务。

## 支持平台

macOS（Apple Silicon / Intel 分开打包，13+）、Windows（x86_64 / ARM64）、Linux（x86_64 / ARM64，
deb/rpm 或便携归档）、Android（远程客户端）。桌面端支持签名自动更新。

## 从源码构建

```sh
go build -tags mygo_nowebview -o roost ./cmd/roost
./roost
```

打包、交叉编译和排错见 [docs/BUILD.md](docs/BUILD.md)；实现细节和致谢见
[docs/TECHNICAL.md](docs/TECHNICAL.md)。

## 许可证

MIT
