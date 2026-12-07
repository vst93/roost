# roost

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20iOS%20%7C%20Android-lightgrey.svg)](.)

<div align="center">

**A calm place to follow the agents and terminals you already use.**

See what needs your attention, read the full conversation, answer when you are ready,
and return to the real terminal whenever you need it.

[English](#roost) · [中文](#中文) · [Technical notes](#technical-notes)

</div>

---

## What roost does

roost brings existing agent sessions into one readable workspace. It turns live updates and stored transcripts into conversations, keeps requests that need an answer easy to find, and gives you a direct path back to the selected terminal.

The basic flow is simple:

1. Connect a service or an existing local history in **Settings → Sources**.
2. Look at the sidebar to see which sessions need you, which are working, and which are quiet.
3. Open a conversation to read messages, thinking, tool calls, tool results, and streamed replies in their original order.
4. Answer from the composer when the connection supports replies.
5. Switch to Terminal when you need to inspect or operate the selected pane directly.

roost is an observation and control client. It does not host agents, create agent processes, or replace the services that run them. Closing roost leaves those services, terminals, configuration, and histories in place.

## Connections

| Connection | What you can do | Where the data comes from |
|---|---|---|
| **Hermes** | Read, reply, answer requests, and stop work | An existing Hermes service over its official API and event stream |
| **herdr TUI** | Read agent conversations, reply through a selected pane, stop work, and open the terminal | The agent session file when herdr reports one; otherwise the selected pane snapshot and terminal stream |
| **herdr-core** | Read and control an existing terminal-backed session when its capabilities are available | The configured herdr-core service |
| **ACP** | Use the capabilities negotiated by the configured adapter | An already-running local ACP adapter socket |
| **Codex history** | Read and search history | Rollout JSONL files, read-only |
| **Claude Code history** | Read and search history | Transcript JSONL files, read-only |
| **Pi history** | Read and search history through a reported runtime session | Pi JSONL session files, read-only |

The interface follows the connection's actual capabilities. A read-only history source does not show a reply composer or imply that a message can be sent. A connection without approval or stop support does not show controls for those actions.

Local and remote connections can live together in the same sidebar. Hermes can use a local or remote service, and configured relay or forwarding paths can make an existing service available from another machine. roost does not scan remote networks or silently create a replacement connection.

## Conversations that stay readable

A conversation is presented as a transcript rather than as a terminal dump. User messages, agent messages, thinking, tool calls, and tool results remain distinct so you can tell what happened and what is waiting for you.

Long histories load in pages as you move upward. Earlier events are requested automatically when possible, the reading position is preserved when they arrive, and a retry or manual load action remains available when a source needs another attempt. New streamed events update the tail without discarding earlier pages you have already loaded.

The composer keeps your work local until you submit it. Drafts survive ordinary navigation, and queued messages can be reviewed, copied, edited, paused, or removed. A failed or uncertain delivery stays visible so you can check the original runtime before trying again.

Requests that need attention are easy to reach. Approvals and clarification forms stay attached to the conversation that created them. The request overview helps you locate the original session; it does not answer or approve anything on your behalf.

## Sidebar and navigation

The sidebar keeps the most useful decisions close at hand:

- Sessions are grouped by **Needs you**, **Working**, and **Recent**.
- Unread activity, drafts, pinned sessions, source, status, title, project, and agent can be used to filter the list.
- Search can look through session information and the message history provided by each source.
- The current conversation and its draft remain safe while you change filters.
- `F1` opens a searchable shortcut guide.
- `Cmd/Ctrl+Shift+J` opens the next session that needs attention.
- `Cmd/Ctrl+Shift+H` switches the main sidebar view when multiple connection groups are available.
- `Cmd/Ctrl+Shift+T` switches a herdr agent between its conversation and terminal.

The interface is dark by default, with restrained status colors: amber means working, red means blocked, green means done, and grey means unknown. The glass surfaces provide depth while keeping the transcript and the answer area easy to read.

## Terminal mode

Terminal mode is for the selected pane. It does not turn a screen snapshot into a fake conversation history.

- An ordinary shell opens as a terminal view.
- A herdr agent can switch between its conversation and its actual pane.
- The native terminal keeps keyboard input, application mouse reporting, wheel events, alternate-screen behavior, scrollback, and full-screen applications together.
- Terminal bytes are sent in order, including input generated before the remote control stream finishes connecting.
- A missing session file still leaves the Agent pane visible; it only limits how much structured history can be shown.
- A pane without a reported history source is presented honestly as a terminal snapshot or live terminal view.

The terminal target is always the pane you selected. roost does not choose another pane when a capability is missing, and it does not send input to an unselected workspace.

## Privacy and boundaries

roost is designed to stay out of the way of the runtimes you use:

- It does not start, stop, install, or configure an agent service.
- It does not read agent databases.
- JSONL histories are read without modifying their content or modification time.
- Credentials are kept in the operating system keychain through the native application layer.
- Local drafts, queue state, titles, pins, and filters belong to roost and are stored separately from runtime data.
- The UI shows whether a source is connected, offline, writable, or read-only.
- `roostd` is an optional relay process that you start yourself; the desktop app does not silently start a background service.

## Getting started

Build and run the desktop application with Go:

```sh
export GOPROXY=https://goproxy.cn,direct
export GOTOOLCHAIN=auto
export GOSUMDB=sum.golang.google.cn

go build -o roost ./cmd/roost
./roost
```

On first launch, sample sessions make it possible to explore the interface. To use your own sessions, open **Settings → Sources**, add an existing service or history directory, and use **Test connection** before saving.

For build requirements, packaging, cross-compilation, and troubleshooting, see [docs/BUILD.md](docs/BUILD.md). Product boundaries and connection behavior are described in [docs/POSITIONING.md](docs/POSITIONING.md) and [docs/PRINCIPLES.md](docs/PRINCIPLES.md).

## 中文

roost 把你已经在使用的 Agent 会话和终端集中到一个清晰的工作区里。它会告诉你哪些会话需要处理，按原顺序展示完整对话，并在需要时回到你选中的真实终端。

基本使用流程很简单：

1. 在 **设置 → 来源** 中添加已有的服务或本地历史记录。
2. 从侧栏查看“等你处理”“进行中”和“最近会话”。
3. 打开会话，按原顺序阅读用户消息、Agent 消息、思考、工具调用、工具结果和流式回复。
4. 连接支持回复时，在输入框中回答。
5. 需要操作实际窗格时，切换到终端视图。

roost 是观察和控制客户端，不是 Agent 宿主。它不会创建 Agent 进程，也不会替换运行 Agent 的服务。关闭 roost 后，原有服务、终端、配置和历史记录仍由它们自己管理。

### 支持的来源

- **Hermes**：读取会话、发送回复、处理请求和停止工作。数据来自已有 Hermes 服务的官方接口和事件流。
- **herdr TUI**：读取 Agent 对话，经用户选中的 pane 回复、停止工作并打开终端。herdr 报告会话文件时读取该文件；没有会话文件时，显示选中的窗格快照和终端流。
- **herdr-core**：在能力可用时读取并控制已有的终端会话。
- **ACP**：连接用户已经运行的本地 ACP 适配器套接字，使用双方协商出的能力。
- **Codex 历史**：只读 rollout JSONL 文件。
- **Claude Code 历史**：只读 transcript JSONL 文件。
- **Pi 历史**：通过运行时报告的会话文件读取和搜索 Pi JSONL 历史。

界面会根据来源真实提供的能力显示内容。只读历史不会显示回复输入框；不支持审批或停止的连接也不会显示对应按钮。不同机器上的本地和远端来源可以同时出现在一个侧栏中，roost 不会扫描远程网络，也不会悄悄创建替代连接。

### 对话、历史和草稿

roost 将会话渲染成可阅读的聊天记录，而不是把终端屏幕当成历史。用户消息、Agent 消息、思考、工具调用和工具结果保持独立，方便判断事情已经进行到哪一步。

长历史向上滚动时会分段加载。roost 会自动请求更早的内容，尽量保持当前阅读位置；如果来源需要再次请求，也会提供重试或手动加载入口。新的流式事件只更新尾部，不会丢掉已经加载的旧页面。

输入内容在提交前只保存在本地。草稿在普通切换中保留，排队消息可以查看、复制、编辑、暂停或删除。发送失败或投递状态不确定时，内容会继续显示，方便先回到原运行时确认。

审批和澄清请求会留在产生它们的原会话中。请求总览帮助你找到对应会话，但不会替你批准或回答。

### 侧栏和快捷操作

侧栏按“等你处理”“进行中”“最近会话”组织内容，并支持未读、草稿、置顶、来源、状态、标题、项目和 Agent 等筛选。全局搜索可以查找会话信息和各来源提供的历史正文；当前会话和草稿不会因为筛选改变而丢失。

- `F1`：打开可搜索的快捷键指南
- `Cmd/Ctrl+Shift+J`：打开下一条需要处理的会话
- `Cmd/Ctrl+Shift+H`：切换侧栏主视图
- `Cmd/Ctrl+Shift+T`：在 herdr Agent 的对话和终端之间切换
- `Cmd/Ctrl+F`：查找当前会话中的内容
- `Cmd/Ctrl+K`：全局搜索
- `Cmd/Ctrl+,`：打开设置

默认使用深色主题。状态颜色保持单一含义：琥珀色表示进行中，红色表示阻塞，绿色表示完成，灰色表示未知。玻璃材质用于层次和触感，正文和回复区域仍优先保证清晰。

### 终端模式

终端模式始终对应用户选中的 pane，不会把屏幕快照冒充成完整会话历史。

普通 shell 会直接打开终端视图。herdr Agent 可以在对话和真实 pane 之间切换。原生终端负责键盘输入、应用鼠标报告、滚轮、备用屏幕、滚动缓冲区和全屏程序；包括控制流刚建立时产生的输入，也会按顺序发送。

如果 Agent 暂时没有会话文件，它仍会出现在 Agent 会话列表中，只是结构化历史范围会受到限制。没有历史来源的 pane 会明确显示为终端快照或实时终端。roost 不会因为能力不足而自动选择另一个 pane，也不会向未选择的 workspace 注入输入。

### 边界和本地数据

roost 不启动、停止、安装或修改 Agent 服务，不读取 Agent 数据库，也不会修改 JSONL 历史的内容或修改时间。凭据通过原生应用层保存到系统钥匙串；草稿、队列、标题、置顶和筛选属于 roost，和运行时数据分开保存。

界面会明确显示来源是否在线、是否可写以及是否只读。`roostd` 是可选的中继服务，只有在你主动启动时才运行，桌面应用不会偷偷启动后台服务。

### 开始使用

```sh
export GOPROXY=https://goproxy.cn,direct
export GOTOOLCHAIN=auto
export GOSUMDB=sum.golang.google.cn

go build -o roost ./cmd/roost
./roost
```

首次启动会提供示例会话，方便先查看界面。使用自己的会话时，在 **设置 → 来源** 中添加已有服务或历史目录，保存前先点击“测试连接”。构建和打包说明见 [docs/BUILD.md](docs/BUILD.md)，产品边界见 [docs/POSITIONING.md](docs/POSITIONING.md) 和 [docs/PRINCIPLES.md](docs/PRINCIPLES.md)。

## Technical notes

- **Native application**: roost is written in Go and uses [mygo](https://github.com/egoist/mygo) for native windows, input, secrets, and platform integration. Desktop builds are a single Go application without a webview or a frontend build pipeline.
- **Capability-driven adapters**: Hermes, herdr TUI, herdr-core, ACP, and local history sources share one client and adapter contract. The UI asks each connection what it can do before showing an action.
- **Transcript projection**: JSONL sources are parsed into ordered events with stable identities, role-aware rendering, tool-call/result pairing, and cursor pagination. Transcript history and terminal screen data stay on separate paths.
- **Streaming updates**: protocol events remain ordered while redraw work is coalesced. Streaming tails, working states, unread counts, drafts, and request status are updated independently.
- **Native terminal transport**: the desktop terminal uses MyGo's terminal component and the Herdr terminal control protocol. Raw bytes preserve application key sequences, mouse reports, wheel input, alternate-screen behavior, scrollback, and full-screen programs.
- **Small, testable layers**: domain rules, adapters, client merging, local state, internationalization, and presentation logic are separated from the native window layer.
- **Verification**: `go test ./...` runs 447 tests (571 counting subtests) across 22 packages. The repository's visual test command only writes its 34 pictures when `ROOST_SHOTS` points to an output directory. The suite covers adapters, transcript parsing, pagination, capability-driven UI, local state, keyboard behavior, and native terminal routing.

### Frameworks and acknowledgements

roost uses Go, [mygo](https://github.com/egoist/mygo), and [coder/websocket](https://github.com/coder/websocket). It connects to Hermes, herdr, herdr-core, and ACP through their public services or local protocols, and reads the documented JSONL session formats for supported history sources.

Thanks to the maintainers of mygo, Hermes, herdr, ACP, Codex, Claude Code, and Pi for the tools and protocols that make this client useful.

## License

MIT
