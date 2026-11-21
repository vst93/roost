# roost

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android%20%7C%20iOS%20%7C%20Web-lightgrey.svg)](.)

<div align="center">

An Alma-style client with Hermes by default and both herdr runtimes: **needs you first → open the chat → answer in a tap → back to the real terminal**, built on desktop first.

**English** · **[中文](#中文)**

</div>

---

## Asuka v0.2.12 · 当前开发入口

`app/` 已重写为 Asuka 语言应用，旧 Go UI 已移除；Go module 只负责 CLI、hub 与适配器。
当前交付为 **Linux 只读会话列表与正文**：连接用户独立运行的 hub，点会话标题查看 Markdown、展开工具输出、复制完整原文；支持手动刷新及离线/401/503/重定向错误。
发送、设置持久化、玻璃材质与其他平台尚未移植。下方旧功能介绍描述的是 hub/CLI 能力，不代表新窗口已支持。

使用 **v0.2.12** CLI（不要使用 PATH 中旧 v0.1 CLI；安装方式见下）：

```sh
# 一次性安装（仓库外目录，绝不覆盖 ~/go/bin/asuka 的 v0.1.x 线）：
GOBIN=/tmp/asuka-v0212 http_proxy=http://127.0.0.1:7890 https_proxy=http://127.0.0.1:7890 \
  go install github.com/egoist/asuka/cmd/asuka@v0.2.12

CC=clang /tmp/asuka-v0212/asuka dev -p linux app
CC=clang /tmp/asuka-v0212/asuka build -p linux app
# 升级后先问一句「窗口用的每个 std 成员还在吗」：
python3 scripts/asuka-api-check.py
```

在窗口输入 hub 地址和 token；也可由运行时环境 `ROOST_HUB_URL` / `ROOST_HUB_TOKEN` 提供。
客户端不启动 hub/agent，不保存 token，不读取旧设置。仅支持 HTTPS 或数字回环 HTTP 地址，拒绝所有重定向。
Linux 需要 GTK ≥4.14、libadwaita ≥1.5 和 libcurl；本机 Xvfb 验证需 `GDK_BACKEND=x11 GSK_RENDERER=cairo`。
发布包为 `app/dist/linux-amd64/roost-0.2.0-linux-amd64.tar.gz`，解包后运行 `roost/bin/roost`，无需 CLI 或源码。

回归：`TMPDIR=/tmp go build ./...`、`TMPDIR=/tmp go vet ./...`、`TMPDIR=/tmp go test -count=1 ./...`、
`asuka check app`、`asuka test app`、`python3 scripts/smoke/asuka-r1-network.py`。
正文使用 CommonMark/GFM；未知语法可切换原文查看，代码块与工具内容可完整复制。链接按系统默认应用打开，当前没有 Mermaid/数学公式渲染。单次响应上限 4 MiB，超限显式报错。
真窗口验收：给 `ROOST_HUB_URL` / `ROOST_HUB_TOKEN` 后执行 `python3 scripts/smoke/asuka-r1.py`，只连接已有 hub。正文验收脚本为 `scripts/smoke/asuka-r2.py`，使用已有真实 Markdown 会话。

## English

`roost` is where your agents come home to roost.

Like [Alma](https://alma.now), roost brings agent transcripts and herdr workspaces, tabs and panes into a chat interface: see who needs you, reply, and return to the real terminal. **Hermes is the default agent connection.** roost is an observation and remote-control client; it does not host agents.

Iteration follows Alma's experience axis, fixed 2026-11-21: **needs you first → open the chat → answer in a tap → back to the real terminal.** The connection work already delivered (Hermes, approvals / clarify / Stop, both herdr runtimes, Web + mobile, settings) is the base layer under that axis and is kept as bug-fix only. That axis is built and verified **on desktop** (desktop-first, same day): Web and Android drop to maintenance — bug fixes only, no new lines of work. Terminal switching is **A**: wrap herdr's existing pane scrape + `send-keys` in a terminal view; no pty.

- **Asuka v0.2.12 UI + Go hub.** The rewritten window currently supports a read-only Linux session list and Markdown transcripts; the other client platforms remain to be ported.
- **Hermes by default; herdr TUI connected.** Hermes provides messaging, approvals, clarification, interruption, events, and remote Token or username/password authentication. The herdr adapter connects to existing TUI runtimes, with reading and replies through herdr's own `agent.prompt` / `send-keys` after explicit pane selection and workspace validation. The separate `herdr-core` (OpenRPC) runtime is connected as well: list, transcript, prompt, interrupt and push (C1–C7).
- **Read-only history for other agents.** Direct Codex and Claude connections render history; replies to those agents go through an existing herdr pane. pi currently connects only through herdr. roost must not launch or take over agent processes.
- **Local or remote, same client.** An optional, explicitly started `roostd serve` hub exposes connections to existing services; it does not run agents. CLI commands using `--hub` default to that hub's primary connection; use `--agent hermes` to select its Hermes connection explicitly.
- **Self-hosted.** No roost account or mandatory cloud service; authenticate to your own Hermes or hub instance.

**Status:** Hermes and herdr TUI connections are implemented; direct Codex and Claude connections are read-only. Direct Codex execution has been removed. Remote Hermes send / search / interrupt and herdr TUI list / read have been verified. herdr-core list / read / prompt / interrupt / push are implemented against a real `hc serve`; local isolated Hermes smoke, herdr TUI prompt, and window review remain open. Iteration now follows the experience axis fixed above. See the [acceptance checklist](docs/POSITIONING.md#实施与验收状态2026-11-17) for evidence and remaining checks, and [`docs/PLAN.md`](docs/PLAN.md) §10 for delivered milestones.

### Shape

```
  client (Asuka v0.2.12; Linux read-only R1)
     │  HTTP to an independently running hub
     ▼
  roostd — optional, explicitly started hub; no agent hosting
     ├── Hermes  default · official REST + JSON-RPC WS
     ├── herdr   Herdr TUI socket + herdr-core (OpenRPC) · existing panes
     └── history Codex · Claude (read-only boundary; Codex execution removed in R2)
```

### Name

A roost is where a flock comes back to — *come home to roost*. The herd metaphor around `herdr` was taken three times over, and the birds found a free branch.

## 中文

`roost` 是你的 agent 归巢的地方。

它是 [Alma](https://alma.now) 那样的客户端：把 agent transcript 与 herdr 工作区、标签和面板收进聊天界面，看清谁需要你、回复会话、随时切回真实终端。**默认接 Hermes**，定位要求双接 herdr（TUI + core）；只做「看 + 回」，**不托管任何 agent**。

迭代锚定 Alma 的体验轴（2026-11-21 固定）：**谁需要你优先 → 打开聊天 → 一键回答 → 随时切回真实终端**。已建成的连接闭环（Hermes、审批 / clarify / Stop、herdr 双接入、Web 与移动、设置）是这条轴的底座，只修 bug、不再新开线。体验轴全部在**桌面端**构建与验收（同日拍板的桌面优先）：Web 与 Android 降为维护态，只修 bug 不新开线。终端切换取 **A**：复用 herdr 已有的 pane 读屏 + `send-keys` 包终端视图，不接 pty。

- **Asuka v0.2.12 窗口 + Go hub**：新版目前交付 Linux 只读列表与 Markdown 正文，其余客户端平台待移植。
- **默认 Hermes，已接 herdr TUI**：Hermes 承担发消息、审批、clarify、中断、事件与远端 Token / 账号密码双认证。现有 herdr 适配器连接 TUI 运行时；用户显式选择 pane、硬校验 workspace 后，经 herdr 自己的 `agent.prompt` / `send-keys` 可看可回。定位要求的 `herdr-core`（OpenRPC）也已接入：列表 / 正文 / prompt / 中断 / 推送（C1–C7）。
- **其他 agent 直连只读历史**：Codex / Claude 只做历史渲染；要回复就经 herdr 写到正在运行的 pane。pi 目前仅经 herdr 接入。roost 不启动、不接管 agent 进程。
- **本地和远端是同一个客户端**：可选 hub `roostd serve` 由用户显式启动，连接已有服务，不运行 agent。CLI 带 `--hub` 时默认选择该 hub 的主 agent；显式传 `--agent hermes` 才指定其 Hermes 连接。
- **自托管**：无需 roost 账号或强制云服务；按自己 Hermes / hub 实例的配置认证。

**状态**：已接入 Hermes 与 herdr TUI；Codex / Claude 直连只读，Codex 直接执行路径已删除。远端 Hermes send / search / interrupt、herdr TUI list / read 已实测。herdr-core 的列表 / 读 / prompt / 中断 / 推送已对真 `hc serve` 落地；本地隔离 Hermes smoke、herdr TUI prompt 与真窗口复核仍待验。迭代已按上方体验轴走。证据与待验条件见[定位验收清单](docs/POSITIONING.md#实施与验收状态2026-11-17)，已交付里程碑见 [`docs/PLAN.md`](docs/PLAN.md) §10。

### 命名

roost 是鸟群归来的地方（*come home to roost*）。`herdr` 周围的「牧群」语义场已经被占了三次，鸟这边还空着一根树枝。

## License

MIT
