# roost

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20iOS%20%7C%20Android-lightgrey.svg)](.)

<div align="center">

**Where your agents come home to roost.**

See who needs you. Open the chat. Answer in a tap. Get back to your terminal.

Built with [mygo](https://github.com/egoist/mygo) native UI: one Go binary, no webview, no frontend build.

**English** · **[中文](#中文)**

</div>

---

## What it is

roost is a client for agents you already run. Like [Alma](https://alma.now), it turns their
transcripts into a chat you can read and answer. The herdr view organizes running panes by workspace and tab, including plain shells.

It is **an observation and remote-control layer, not a host**:

- roost never starts an agent, never edits an agent's configuration, never reads its database.
- Uninstall roost and your agents, terminals, config and network are exactly as they were.
- Every connection says what it can do, and the interface is shaped by that: a read-only
  source shows no composer, and nothing silently falls back to another channel.

## What it connects to

| Source | Read | Reply | Approve | Stop | Notes |
|---|:-:|:-:|:-:|:-:|---|
| **Hermes** (`hermes serve`) | ✅ | ✅ | ✅ | ✅ | REST + JSON-RPC WebSocket; local or remote; token or account + password (PKCE) |
| **herdr** (TUI socket) | ✅ | ✅ | — | ✅ | reads the agent's own session file when the runtime names one, else the pane; types into the pane you chose; terminal grid size follows the native view |
| **herdr-core** (`hc serve`) | ✅ | ✅ | — | ✅ | OpenRPC terminal views with status from OSC 7501 reports. Verified with a fixture in this build. |
| **Codex** | ✅ | — | — | — | rollout JSONL, read-only |
| **Claude Code** | ✅ | — | — | — | transcript JSONL, read-only |

Local and remote sources use the same client. Hermes connects directly over HTTPS/WSS or through
SSH and Roost Relay. herdr and herdr-core support direct sockets, SSH forwarding, and the authenticated
Roost Relay; its binary stream also carries Herdr's versioned terminal resize messages. The desktop
app can run the relay itself, and `roostd` provides a headless relay service.

## The interface

Alma's organisation with Codex's restraint:

- **Hermes and herdr.** Switch at the top of the sidebar or press `Cmd/Ctrl+Shift+H`. Hermes groups conversations as Needs you, Working and Recent. herdr shows the connection’s workspaces and tabs in runtime order. Codex and Claude sources appear under History when configured.
- **Find the right session.** Filter by source, title/project/agent, or attention/working/unread state; collapse groups and jump to the next session needing attention with `Cmd/Ctrl+Shift+J`.
- **One large control.** The composer is the only big thing on screen; everything else is text,
  a hairline, and a six-point status dot.
- **Tool calls are one line.** Monospace, muted, folded; opened they become a code block with a
  copy button.
- **Review pending requests across sources.** Use the sidebar request count, View menu or F1 guide. Inspect received requests locally, then open the exact original conversation at that request to answer. No approval buttons or typed answers appear in the overview; offline requests are retained, not assumed current. In a conversation with several requests, use **Jump to request** above the reply area to locate one directly without answering.
- **Focus on pinned conversations.** Combine Pinned only with source, local group, status, text and Has draft filters. The current conversation stays open; Next needs attention still reaches unpinned requests. Pins persist, filter choices do not.
- **Write multiline clarification answers.** Enter or Shift+Enter adds a line in a free-text question; Answer or Ctrl/Cmd+Enter submits once every question is filled. Indentation and blank lines are preserved. These inputs stay in memory, not saved drafts.
- **Answers stay with the question.** A changed request preserves the previous input read-only; explicit confirmation opens a fresh empty form. Submitting disables repeated clicks; unconfirmed results keep input and ask you to check the runtime before retrying. Queued messages can be inspected and taken back without replacing an existing draft.
- **Small metadata.** Model, directory, time and tokens stay at 11px and never compete with the
  reply.
- **Dark by default**, near-black greys, one accent (white), and status colors that only ever
  mean one thing: amber working, red blocked, green done, grey unknown.

## Architecture

```
cmd/roost       the window (the only package that imports the UI toolkit)
internal/app        views, theme, settings, system integration
internal/view       pure presentation: groups, rows, labels, timestamps
internal/client     every source behind one interface, merged
internal/adapter    the contract + hermes / herdrtui / herdrcore / history / fake
internal/core       the domain: sessions, events, asks, capabilities
internal/store      settings (atomic JSON) and local state (drafts, per source)
internal/discovery  bounded local candidates: Hermes loopback, herdr TUI, herdr-core
internal/d0         docs/PRINCIPLES.md as a test over the tree's own source
internal/i18n       English and Chinese
```

Nothing below `internal/app` imports the toolkit, the network, or the filesystem, which is what
makes the rules testable without a window: `go test ./...` runs 440 tests (571 counting
subtests) across 22 packages, with no GPU, no display and no agent. One skip is deliberate —
`TestShots` only writes its 34 pictures when `ROOST_SHOTS` names a directory. The workspace fixture captures three additional Terminal views.

Search results arrive source by source (up to four concurrent reads per client).
You can open received results while other sources are still searching, or stop and
keep the partial results. Retry searches the selected scope again; progress counts
finished sources, not guaranteed coverage of every message.

Press **F1** (or the sidebar/settings **?**) for a filterable shortcut guide and
explicit navigation buttons. Key descriptions distinguish editor, find and search
focus; typing in the guide never submits a message or runs a command.

Conversation rows can have a **local display title** (right-click, or find it in
the F1 guide). It is stored only by roost, per source/session. Saving an empty
title restores the runtime name; it never renames the remote conversation.

## Getting started

```sh
export GOPROXY=https://goproxy.cn,direct GOTOOLCHAIN=auto GOSUMDB=sum.golang.google.cn
go build -o roost ./cmd/roost && ./roost
```

On a fresh install roost opens with sample sessions so the interface can be looked at. Add your
own source in **Settings → Sources** and press **Test connection** before saving. Credentials go
to the system keychain, never to a file.

See [docs/BUILD.md](docs/BUILD.md) for requirements, cross-compilation, packaging and
troubleshooting, and [docs/ACCEPTANCE.md](docs/ACCEPTANCE.md) for what has been verified
against a real runtime and what has not.

### Desktop integration

- **One instance.** A second launch hands its command line to the running window.
- **Deep links.** `roost://session/<source>/<id>`, `roost://settings`, `roost://search?q=…`.
- **Tray.** The Roost mark in the menu bar, with the count of what is waiting or new.
- **Unread.** Per session, per source, cleared by opening; shown in the sidebar and the title.
- **Terminal.** Shell tabs open in the detail pane. A herdr agent can switch between Chat and Terminal with `Cmd/Ctrl+Shift+T`. The desktop Terminal uses MyGo’s Ghostty renderer and sends keyboard input to the selected herdr pane. Mobile and connections without a keyboard channel retain the line editor. The rendered screen is refreshed from herdr snapshots. Full-screen apps that rely on PTY modes or mouse reporting use the herdr client. Copy includes the snapshot’s source, target and timestamp. The row menu also offers a local auxiliary shell.

## Documents

- [docs/POSITIONING.md](docs/POSITIONING.md) — what roost is, and what it refuses to be
- [docs/PRINCIPLES.md](docs/PRINCIPLES.md) — the eight rules a connection must keep
- [docs/HERMES-API.md](docs/HERMES-API.md) — the Hermes service surface, measured
- [docs/DESIGN.md](docs/DESIGN.md) — the design tokens
- [docs/BUILD.md](docs/BUILD.md) — build, test, package
- [docs/legacy/REWRITE-PLAN.md](docs/legacy/REWRITE-PLAN.md) — the plan this rewrite followed
- [docs/legacy/](docs/legacy/) — the previous Asuka implementation's milestone records, archived

## 中文

`roost` 是你的 agent 归巢的地方。

像 [Alma](https://alma.now) 一样，它把 agent 的对话记录变成可以读、可以回的聊天界面。侧栏可以切换 **Hermes** 会话和 **herdr** 工作区，后者按当前连接展示 tab 和窗格，包括普通 shell。

**它是观察与遥控层，不是宿主**：不启动 agent、不改 agent 的配置、不读 agent 的数据库。卸载 roost 之后，你的 agent、终端、配置和网络与从没装过完全一样。每个连接都会声明自己能做什么，界面据此成形——只读来源不显示输入框，也不会悄悄切换到别的通道。

界面上：**等你处理 / 进行中 / 最近会话** 三段，等你处理的永远排在最前；输入框是屏幕上唯一的大件；工具调用折叠成一行等宽灰字；元信息 11px，永远不跟正文抢注意力。默认深色。

已接：Hermes（读/回/审批/停止，本地或远端，令牌或账号密码）、herdr TUI、herdr-core、ACP、以及 Codex、Claude、pi 的只读历史。ACP 通过已运行的本地适配器套接字接入，不启动 Agent。

```sh
export GOPROXY=https://goproxy.cn,direct GOTOOLCHAIN=auto GOSUMDB=sum.golang.google.cn
go build -o roost ./cmd/roost && ./roost
```

首次启动带示例会话，可以直接看界面；在 **设置 → 来源** 里添加你自己的连接，先点「测试连接」再保存。凭据存进系统钥匙串，不写文件。构建细节见 [docs/BUILD.md](docs/BUILD.md)。

### 键盘

主要动作不需要鼠标，`Escape` 逐层后退（浮层 → 确认框 → 设置 → 终端 → 搜索栏）：

| 键 | 做什么 |
| --- | --- |
| `F1` | 可筛选的快捷键与导航指南（其他浮层外） |
| `Cmd/Ctrl` + `1`…`9` | 打开侧栏第 n 个会话或窗格 |
| `Cmd/Ctrl` + `Shift` + `H` | 切换侧栏模式 |
| `Cmd/Ctrl` + `Shift` + `T` | 切换 herdr agent 的对话和终端 |
| `Cmd/Ctrl` + `Shift` + `J` | 打开下一条待处理会话（跨来源，不受筛选/折叠影响） |
| `Cmd/Ctrl` + `K` | 全局搜索（会话信息与来源支持的正文） |
| `Cmd/Ctrl` + `F` | 在当前会话里查找 |
| `Cmd/Ctrl` + `,` | 设置 |
| `Cmd/Ctrl` + `R` | 刷新来源 |
| `Enter` / `Shift+Enter` | 对话输入框内换行 |
| `Cmd/Ctrl` + `Enter` | 发送对话消息或加入队列 |

既有路径有 `internal/app/k_test.go`；最近迭代使用隔离 fixture 与原生窗口观察，不代表全套旧测试或真实运行时兼容验收。
侧栏可组合来源、标题/项目/agent、状态、“有草稿”与“只看置顶”筛选，分组支持折叠；右键可标记已读或置顶。
置顶按来源/会话独立保留，重启后仍在原分组内优先，不越过待处理事项。
筛选只影响列表，不切换当前会话；“下一待处理”仍可跨筛选到达。短窗“更多筛选”显示附加条件数，
收起后条件仍生效；“清除筛选”会清掉置顶筛选，不取消任何置顶。筛选开关本身不持久化。
有筛选时始终可清除，并显示匹配数/已列会话数（含折叠分区内匹配，非服务端完整总量）；
当前会话被筛掉会有提示，但仍保持原会话与草稿。清除筛选不自动展开已折叠分区。
全局搜索区分会话信息与多条正文命中，按来源/会话/消息标识定位；选中后保留查询。
没有消息标识的结果按会话聚合并明确标注，在当前历史中实际查找，未找到则说明原因。
审批/澄清提交中防重复点击，失败保留输入；队列可展开查看并取回编辑，不覆盖已有草稿。
队列失败或中途退出后保守暂停，核对原运行时后主动恢复；当前草稿不被重试覆盖。
每条排队消息支持查看完整内容、复制、取回编辑及确认后单独移除；暂停时输入区明确提示“加入队列”，不会误称立即发送。
暂停且无在途/不确定投递的队列，还可直接编辑指定条目，不覆盖当前会话草稿、不恢复发送。保存失败保留输入；队列变化后需重开核对。编辑中外部链接不会切走或稍后自动重放；退出应用前需明确保存或丢弃。
普通 shell 直接打开右侧终端。herdr agent 可在右侧抬头切换对话和终端，保留草稿和阅读位置。
桌面终端由 MyGo 的 Ghostty 组件渲染。聚焦终端后，可以直接向选中的 herdr 窗格输入。手机和仅支持单行提交的连接保留底部输入框。终端支持定期刷新、手动刷新和快照复制。复制内容包含来源、目标、读取时间和截断提示。右键菜单可打开本地辅助 shell。
来源设置显示结构化连接状态、可用能力和本地草稿/待确认队列；重试连接不会恢复不确定投递。
本轮对标范围与未验项见 [Alma 客户端体验对标](docs/ALMA-ITERATION.md)。

## Name

A roost is where a flock comes back to — *come home to roost*.

## License

MIT

### 本地服务接入

设置默认列出本机 Hermes、herdr TUI/core 的标准端点，选择“开启接入”后才读取会话。
发现不启动服务、不读取外部凭据；需要认证时使用已有设置认证。停用只断开 roost，保留草稿并暂停队列。
非标准地址仍可高级手工配置；原有远端配置保持不变。当前变更接入会保守重连其他来源，保留队列需核对后恢复。

远端来源有独立的逐项新增、认证、只读测试、保存和移除入口；不会扫描远端网络。
设置按“本地服务 / 远端来源 / 高级本地配置”分区，同名来源显示独立 ID。
认证留空保留旧值；切换认证方式前可确认清除已存凭据，凭据仍只保存在系统钥匙串。

### 会话本地分组

用侧栏“分组”、标题栏 `#`、会话右键或 `Ctrl/Cmd+Shift+G` 创建、改名和调整分组归属。
一个会话可属于多个组；全部/未分组/指定组可与来源、状态、草稿筛选组合，待处理导航仍跨组可达。
组及来源隔离的归属保存在 roost 的 `groups.json`，不会改运行时、草稿或发送目标；删除组需要确认。
筛选和折叠仍是窗口内导航状态，重启保留的是组定义与归属。

输入区支持单行自动增高、展开长文编辑及离线草稿。`Enter`（或 `Ctrl/Cmd+Enter`）执行按钮所写的
发送/排队动作，`Shift+Enter` 换行；未知投递不会因继续输入而自动恢复。保存失败时会保留当前编辑器并
阻止切换会话，请保持窗口开启、复制草稿或点击“重试保存”。

如果启动时无法读取 `local.json`，roost 会保留原文件、禁用发送并显示“检查本地数据”。
请先保留文件副本，再修复或还原你自己的备份；“重新读取本地数据”成功后，恢复的队列仍全部暂停。
若当前输入与文件里的草稿不同，会保留冲突而不覆盖；新输入在恢复前仅留在窗口中，请勿直接关闭。

**本地草稿**：侧栏“草稿”或 `Ctrl/Cmd+Shift+D` 可跨来源查找未发送内容，包含已停用、已移除来源和暂时不在会话列表中的本地草稿。
可查看完整原文、复制或确认移除；只有当前列表里精确匹配的来源/会话能打开，且打开不会发送或创建替代会话。
移除草稿不删除排队消息，当前未保存输入也会明确标注，不冒充已存本机。

**本地队列**：侧栏底部“队列”或 `Ctrl/Cmd+Shift+O` 可查看各来源保留的排队消息，包含当前已不可用的来源/会话。
查看不会自动暂停或恢复发送；可逐会话暂停后续投递、完整复制或确认移除单条本地消息。
暂停不能取消已开始的请求，移除不能撤回已送达的内容；取回草稿或恢复投递仍须打开原会话核对。
草稿/队列筛选保留全库存数量，提供匹配数与“清除筛选”；队列按整个会话匹配，“内含消息数”不是逐条命中数。清除不会删除本地内容、改变当前目标或恢复投递。

**会话后退/前进**：标题栏箭头可返回本窗口访问过的会话；Linux/Windows 用 `Alt+←/→`，macOS 用 `Cmd+[/]`。
访问记录只在当前窗口保留，最多64步；后退后打开新会话会建立新分支。它按来源和会话精确返回，
不会自动创建替代目标；未保存草稿会阻止切换，目标暂不可用时留在原处并说明。

全局搜索可选择具体来源，或勾选“仅会话信息”只查已有标题、路径、agent 与来源/会话 ID。
这个模式不发起正文搜索，但不会停止已有连接的常规轮询；打开结果仍会读取会话。
界面显示可用正文搜索来源数，来源离线/停用/不支持时不会偷偷扩大范围；部分搜索失败仍保留可用结果。

正文搜索按来源增量显示，同一 client 最多四个并发读取；慢来源未完成时也可先打开已收到的结果。
“停止搜索”保留部分结果，重试重新搜索当前范围；进度计数包含失败来源，不保证全部历史覆盖。

**快捷键与导航**：按 `F1`，或点击侧栏/设置里的 `?`。可按动作名称或键位筛选；筛选框 Enter 不执行，
用 Tab 聚焦“打开”按钮再 Enter 才导航。发送、换行等仅作场景说明；设置中查指南不会丢弃未保存表单。

**会话本地标题**：右键会话或从 F1 指南打开编辑器，为难辨认的会话设置本机显示名。单行最多 64 个字符，
留空并保存恢复运行时标题；原运行时名称仍可搜索。只改 roost 本地状态，不重命名远端、不改草稿或投递目标。

**正文查找**：`Ctrl/Cmd+F` 可限定已加载历史中的用户消息、助手消息或工具与推理，并选择区分大小写。
计数按匹配条目而非词频；Enter/Shift+Enter循环定位。更改选项不会自动跳转，关闭或切换会话恢复默认。
只查当前历史快照，不查临时预览、不额外请求正文；常规刷新仍继续，也不暂停已有队列。

**专注阅读**：回复区“阅读”、`Ctrl/Cmd+Shift+L` 或 F1 指南可先保存草稿，再收起输入和待处理区。
底部仍显示待回答与队列状态；“显示回复区”或逐层 Escape 返回。隐藏时不能提交草稿/答案，但已有请求和队列仍继续，
这不是暂停或取消。保存失败保持输入区可见；切换会话或重启恢复普通布局，当前窗口内的文本和撤销记录保留。

待回答请求总览：侧栏请求数、View 菜单或 F1 入口可按来源/会话/内容筛选已收到的请求。
先查看，再显式打开原会话并定位该请求，另行回答；总览不审批、不展示已输入回答，也不代表所有来源的完整请求列表。
草稿保存失败不切换目标，离线保留请求会明确说明。

请求内容变化时，旧回答和旧问题一起保留为只读；明确确认丢弃后才打开空白的新表单，旧答案不会自动套到新问题。
未确认的回答先核对运行时再重试；本地版本校验不保证服务端在检查后不再变化。
原会话有多个请求时，回复区上方“跳到请求”可直接定位原卡片。菜单只导航，不回答；变化项需重开菜单重新查看。
自由文本问题支持多行：Enter/Shift+Enter 换行，所有问题填完后用“回答”或 Ctrl/Cmd+Enter 提交。
缩进与空行原样保留；回答只在内存中，不是持久草稿。秘密输入与单题选项的一次点击回答语义不变。
