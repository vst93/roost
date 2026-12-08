# roost

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20iOS%20%7C%20Android-lightgrey.svg)](.)

<div align="center">

**A calm place to follow the agents and terminals you already use.**

See what needs your attention, read the full conversation, answer when you are ready,
and return to the real terminal whenever you need it.

[English](README.md) · [中文](README.zh-CN.md) · [Technical notes](docs/TECHNICAL.md)

</div>

---

## What roost does

roost brings existing agent sessions into one readable workspace. It turns live updates and stored transcripts into conversations, keeps requests that need an answer easy to find, and gives you a direct path back to the selected terminal.

The basic flow is simple:

1. Open **History** for local conversations, or connect a live service in **Settings → Sources**.
2. Look at the sidebar to see which sessions need you, which are working, and which are quiet.
3. Open a conversation to read messages, thinking, tool calls, tool results, and streamed replies in their original order.
4. Answer from the composer when the connection supports replies.
5. Switch to Terminal when you need to inspect or operate the selected pane directly.

roost connects to the services that run your agents. Closing roost leaves those services, terminals, configuration, and histories in place.

## Connections

| Connection | What you can do | Where the data comes from |
|---|---|---|
| **Hermes** | Read, reply, answer requests, and stop work | An existing Hermes service over its official API and event stream, including the 0.23 cursor-paged transcript |
| **herdr TUI** | Read agent conversations, reply through a selected pane, stop work, and open the terminal | The agent session file when herdr reports one; otherwise the selected pane snapshot and terminal stream |
| **herdr-core** | Read and control an existing terminal-backed session when its capabilities are available | The configured herdr-core service |
| **ACP** | Use the capabilities negotiated by the configured adapter | An already-running local ACP adapter socket |
| **Codex history** | Read saved conversations and continue in local herdr | Rollout JSONL files, read-only |
| **Claude Code history** | Read saved conversations and continue in local herdr | Transcript JSONL files, read-only |
| **Pi history** | Read saved conversations and continue in local herdr | Pi JSONL session files, read-only |

The interface follows the connection's actual capabilities. A read-only history source does not show a reply composer or imply that a message can be sent. A connection without approval or stop support does not show controls for those actions.

Local and remote connections can live together in the same sidebar. Hermes can use a local or remote service, and configured relay or forwarding paths can make an existing service available from another machine. roost does not scan remote networks or silently create a replacement connection.

## Local agent history

The third sidebar tab, **History**, brings together saved Pi, Codex, and Claude Code conversations. **Settings → Sources → Local services → Agent history** shows which tools Roost detected. Installed tools are enabled by default and use their default history folders. Turn off any tool to hide its default history. If you install a tool while Roost is open, choose **Discover again**.

Open a saved conversation and select **Continue conversation**. The running local herdr instance focuses a pane that already reports the same session or opens a new workspace and asks the agent to resume it. If herdr is unavailable, Roost tells you how to proceed.

## Conversations that stay readable

A conversation is presented as a transcript rather than as a terminal dump. User messages, agent messages, thinking, tool calls, and tool results remain distinct so you can tell what happened and what is waiting for you.

Long histories load in pages as you move upward. Earlier events are requested automatically when possible, the reading position is preserved when they arrive, and a retry or manual load action remains available when a source needs another attempt. New streamed events update the tail without discarding earlier pages you have already loaded.

The composer hands each submission directly to the agent runtime. If delivery is unconfirmed, roost keeps the draft so you can check the original conversation before trying again. Use **Recovered messages** in keyboard shortcut help to find messages saved by an earlier version of roost.

On desktop, hover over the settings gear to switch theme or language. Click the gear for the full settings page.

Press `↑` in an empty composer to bring back the last message you sent. The context ring shows how much of the model's window is occupied when the runtime reports it: blue while there is room, amber as it fills, red near the limit. Select it to see the provider, model, token counts, and working directory. Pi reports this reading through the optional extension described in [integrations/pi](integrations/pi/README.md).

`/new` and `/model` are handled where the runtime supports them. `/new` starts a session on a source that can create one. `/model` uses the agent's own command, so the model picker stays the one the agent provides. Other slash commands are sent to the agent unchanged, which means each agent keeps its own vocabulary.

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
- **New terminal** opens a tab in the selected pane's herdr instance and workspace, starting in that pane's current directory. If no pane is selected, it uses the workspace's own default directory.

The terminal target is always the pane you selected. roost does not choose another pane when a capability is missing, and it does not send input to an unselected workspace.

## Privacy and boundaries

roost is designed to stay out of the way of the runtimes you use:

- It does not start, stop, install, or configure an agent service.
- It does not read agent databases.
- JSONL histories are read without modifying their content or modification time.
- Credentials are kept in the operating system keychain through the native application layer.
- Local drafts, recovered messages, titles, pins, and filters belong to roost and are stored separately from runtime data.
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

On first launch, use **History** to browse conversations from installed tools. To add an existing live service, open **Settings → Sources** and use **Test connection** before saving.

For build requirements, packaging, cross-compilation, and troubleshooting, see [docs/BUILD.md](docs/BUILD.md). Product boundaries and connection behavior are described in [docs/POSITIONING.md](docs/POSITIONING.md) and [docs/PRINCIPLES.md](docs/PRINCIPLES.md). Technical implementation details, frameworks, and acknowledgements are in [docs/TECHNICAL.md](docs/TECHNICAL.md).

## License

MIT
