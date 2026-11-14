# roost

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android%20%7C%20iOS%20%7C%20Web-lightgrey.svg)](.)

<div align="center">

A self-hosted, account-free client for your coding agents — and for herdr.

**English** · **[中文](#中文)**

</div>

---

## English

`roost` is where your agents come home to roost.

It puts every coding agent you run — **codex**, **claude code**, **dsh**, **pi**, and anything else that lives in a terminal — plus your **herdr** workspaces, tabs and panes, into one place: who needs you first, as a conversation you can answer, from any device, local or remote.

- **One binary of UI, six platforms.** macOS, Windows, Linux, Android, iOS and the browser, from one Go codebase ([Asuka](https://asuka.egoist.dev)).
- **Two things connected, not one.** herdr's TUI and `herdr-core` are separate runtimes that do not share agents, so roost speaks to both.
- **Official protocols, not screen scraping.** Each agent is driven through its own JSON/JSON-RPC surface (`codex app-server`, `claude --output-format stream-json`, `pi --mode rpc`, `dsh`), with herdr panes as the universal fallback for anything unfamiliar.
- **Local or remote, same client.** A resident hub on each machine runs your agents; the client reaches it over a local socket, SSH, or your LAN.
- **Self-hosted.** No account, no cloud, nothing of yours passes through anyone else.

**Status:** planning. There is no code yet — the research and implementation plan live in [`docs/PLAN.md`](docs/PLAN.md).

### Shape

```
  clients (Asuka, one Go codebase, six platforms)
     │  JSON-RPC 2.0 + event stream
     ▼
  roostd — hub, one per machine
     ├── herdr    Herdr TUI socket · herdr CLI · herdr-core (hc / OpenRPC) · OSC 7501 status
     └── agent    codex · claude code · dsh · pi · generic (herdr pane)
```

### Name

A roost is where a flock comes back to — *come home to roost*. The herd metaphor around `herdr` was taken three times over, and the birds found a free branch.

## 中文

`roost` 是你的 agent 归巢的地方。

它把你跑的每一个 coding agent —— **codex**、**claude code**、**dsh**、**pi**，以及任何活在终端里的东西 —— 连同你的 **herdr** 工作区、标签与面板，收进一个界面：谁需要你先处理，以会话的形式读和答，任何设备、本地或远端都能用。

- **一套 Go 代码，六个平台**：macOS / Windows / Linux / Android / iOS / 浏览器（基于 [Asuka](https://asuka.egoist.dev)）。
- **要接两套运行时**：herdr TUI 与 `herdr-core` 是互不相通的两个运行时，所以两边都接。
- **走官方协议，不抓屏**：每个 agent 都用它自己的 JSON / JSON-RPC 通道（`codex app-server`、`claude --output-format stream-json`、`pi --mode rpc`、`dsh`），不认识的 agent 一律降级到 herdr 面板通道兜底。
- **本地和远端是同一个客户端**：每台机器上常驻一个 hub，客户端通过本地 socket / SSH / 局域网连它。
- **自托管**：无账号、无云、你的数据不经过第三方。

**状态**：规划阶段，还没有代码 —— 调研与实施规划见 [`docs/PLAN.md`](docs/PLAN.md)。

### 命名

roost 是鸟群归来的地方（*come home to roost*）。`herdr` 周围的「牧群」语义场已经被占了三次，鸟这边还空着一根树枝。

## License

MIT
