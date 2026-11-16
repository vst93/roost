# roost

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android%20%7C%20iOS%20%7C%20Web-lightgrey.svg)](.)

<div align="center">

An Alma-style client with Hermes by default; the positioning requires both herdr runtimes.

**English** · **[中文](#中文)**

</div>

---

## English

`roost` is where your agents come home to roost.

Like [Alma](https://alma.now), roost brings agent transcripts and herdr workspaces, tabs and panes into a chat interface: see who needs you, reply, and return to the real terminal. **Hermes is the default agent connection.** roost is an observation and remote-control client; it does not host agents.

- **One binary of UI, six platforms.** macOS, Windows, Linux, Android, iOS and the browser, from one Go codebase ([Asuka](https://asuka.egoist.dev)).
- **Hermes by default; herdr TUI connected.** Hermes provides messaging, approvals, clarification, interruption, events, and remote Token or username/password authentication. The herdr adapter connects to existing TUI runtimes, with reading and replies through herdr's own `agent.prompt` / `send-keys` after explicit pane selection and workspace validation. The positioning also requires a separate `herdr-core` (OpenRPC) connection; that connection is not yet implemented.
- **Read-only history for other agents.** Direct Codex and Claude connections render history; replies to those agents go through an existing herdr pane. pi currently connects only through herdr. roost must not launch or take over agent processes.
- **Local or remote, same client.** An optional, explicitly started `roostd serve` hub exposes connections to existing services; it does not run agents. CLI commands using `--hub` default to that hub's primary connection; use `--agent hermes` to select its Hermes connection explicitly.
- **Self-hosted.** No roost account or mandatory cloud service; authenticate to your own Hermes or hub instance.

**Status:** implemented and under active development. R1–R3 finalized the positioning, removed direct Codex execution, added source / Linux process-tree guards, and disabled New session on read-only channels. R10 verified live Hermes send / search / interrupt against the configured remote service. R11 confirmed that the separate herdr-core connection still needs implementation and acceptance. Local isolated Hermes smoke, herdr TUI prompt, and window review also remain open; new features stay paused. See the [positioning acceptance checklist](docs/POSITIONING.md#实施与验收状态2026-11-17) for evidence, prerequisites and a reproducible Codex history comparison, and [`docs/PLAN.md`](docs/PLAN.md) §10 for delivered milestones.

### Shape

```
  clients (Asuka, one Go codebase, six platforms)
     │  direct desktop connections / optional HTTP + SSE hub
     ▼
  roostd — optional, explicitly started hub; no agent hosting
     ├── Hermes  default · official REST + JSON-RPC WS
     ├── herdr   Herdr TUI socket · existing panes (core/OpenRPC not yet implemented)
     └── history Codex · Claude (read-only boundary; Codex execution removed in R2)
```

### Name

A roost is where a flock comes back to — *come home to roost*. The herd metaphor around `herdr` was taken three times over, and the birds found a free branch.

## 中文

`roost` 是你的 agent 归巢的地方。

它是 [Alma](https://alma.now) 那样的客户端：把 agent transcript 与 herdr 工作区、标签和面板收进聊天界面，看清谁需要你、回复会话、随时切回真实终端。**默认接 Hermes**，定位要求双接 herdr（TUI + core）；只做「看 + 回」，**不托管任何 agent**。

- **一套 Go 代码，六个平台**：macOS / Windows / Linux / Android / iOS / 浏览器（基于 [Asuka](https://asuka.egoist.dev)）。
- **默认 Hermes，已接 herdr TUI**：Hermes 承担发消息、审批、clarify、中断、事件与远端 Token / 账号密码双认证。现有 herdr 适配器连接 TUI 运行时；用户显式选择 pane、硬校验 workspace 后，经 herdr 自己的 `agent.prompt` / `send-keys` 可看可回。定位要求的 `herdr-core`（OpenRPC）独立接入尚未实现。
- **其他 agent 直连只读历史**：Codex / Claude 只做历史渲染；要回复就经 herdr 写到正在运行的 pane。pi 目前仅经 herdr 接入。roost 不启动、不接管 agent 进程。
- **本地和远端是同一个客户端**：可选 hub `roostd serve` 由用户显式启动，连接已有服务，不运行 agent。CLI 带 `--hub` 时默认选择该 hub 的主 agent；显式传 `--agent hermes` 才指定其 Hermes 连接。
- **自托管**：无需 roost 账号或强制云服务；按自己 Hermes / hub 实例的配置认证。

**状态**：已有实现，持续迭代中。R1–R3 已定稿定位、删除 Codex 直接执行路径、加入源码 / Linux 进程树检查，并按能力位禁用只读通道的新建入口。R10 已在既有远端实测 Hermes send / search / interrupt；R11 确认 herdr-core 独立接入尚需实现与验收。本地隔离 Hermes smoke、herdr TUI prompt 与真窗口复核仍待验，继续暂停新功能。证据、待验条件与可复跑的 Codex 历史对拍命令见[定位验收清单](docs/POSITIONING.md#实施与验收状态2026-11-17)，已交付里程碑见 [`docs/PLAN.md`](docs/PLAN.md) §10。

### 命名

roost 是鸟群归来的地方（*come home to roost*）。`herdr` 周围的「牧群」语义场已经被占了三次，鸟这边还空着一根树枝。

## License

MIT
