# roost technical notes

[English README](../README.md) · [中文说明](../README.zh-CN.md) · [Technical notes](TECHNICAL.md) · [Liquid glass baseline](GLASS.md)

---

## Implementation characteristics

- **Native application**: roost is written in Go and uses [mygo](https://github.com/egoist/mygo) for native windows, input, secrets, and platform integration. Desktop builds are a single Go application without a webview or a frontend build pipeline.
- **Simple user surface**: the product is organized around a small number of clear actions: find a session, read its conversation, answer when possible, and return to the selected terminal.
- **Capability-driven adapters**: Hermes, herdr TUI, herdr-core, ACP, and local history sources share one client and adapter contract. The UI asks each connection what it can do before showing an action.
- **Hermes protocol versions**: the transcript reader uses Hermes 0.23's keyset paging (`order=latest`, `before_cursor`, `pagination.next_cursor`) and falls back to the pre-0.23 request shape when a server refuses it. A stored body is arbitrary JSON, so typed part lists, display overrides, compaction summaries, hidden scaffolding, and shortened tool bodies are all read the way the service defines them.
- **Transcript projection**: JSONL sources are parsed into ordered events with stable identities, role-aware rendering, tool-call/result pairing, and cursor pagination. Transcript history and terminal screen data stay on separate paths.
- **Local history handoff** uses executable lookup to detect installed tools. When you choose Continue conversation, roost reads the saved session’s ID or path and sends structured arguments to the local herdr socket.
- **Streaming updates**: protocol events remain ordered while redraw work is coalesced. Streaming tails, working states, unread counts, drafts, and request status are updated independently.
- **Runtime context reports**: ACP supplies `usage_update`, Hermes supplies `session.usage` and `session.stats`, and the optional Pi extension reports `pane.report_metadata` tokens. Pi reports carry a hash of the session file, so a report cannot describe a conversation that replaced it in the same terminal.
- **Terminal creation**: herdr's `tab.create` follows the selected pane's foreground directory and workspace. The pane identity is checked first, and an unknown pane never falls back to another directory.
- **Composer commands**: `↑` recalls the last prompt from the transcript or the last accepted submission. `/new` and `/model` use the runtime's own entry point, while every other slash command travels through the normal prompt path.
- **Prompt delivery** submits the editor's text directly to the selected adapter. Roost allows one pending submission per session and keeps the draft if delivery cannot be confirmed. Legacy messages remain available for manual recovery.
- **Frozen liquid glass baseline**: [GLASS.md](GLASS.md) records the material system — one window canvas, the material layers with their tints and rims, the sidebar lens, shadows and radii — and `internal/app/glass_baseline_test.go` pins its numbers. Controls inside the window stay real glass (`refract`) and add no second rim; replacing them with a flat fill is the regression that test catches.
- **Native terminal transport**: the desktop terminal uses MyGo's terminal component and the Herdr terminal control protocol. Raw bytes preserve application key sequences, mouse reports, wheel input, alternate-screen behavior, scrollback, and full-screen programs.
- **Small, testable layers**: domain rules, adapters, client merging, local state, internationalization, and presentation logic are separated from the native window layer.
- **Local state separation** stores drafts, recovered messages, titles, pins, and filters separately from runtime data.

## Project structure

```text
cmd/roost           desktop application entry point
cmd/roostd          optional relay service
internal/app        native window and interaction layer
internal/client     source connections and merged updates
internal/adapter    Hermes, herdr, ACP, history, and test adapters
internal/core       sessions, events, requests, and capabilities
internal/store       settings, credentials, drafts, and recovered messages
internal/view        presentation models and list projections
internal/i18n       English and Chinese interface text
docs                 product boundaries, build notes, and design documentation
```

The core, view, adapter, store, client, and internationalization layers do not depend on the native window toolkit. This keeps protocol rules, transcript parsing, local state, and presentation behavior testable without a display.

## Build and verification

The project uses Go 1.27.3 or newer. The standard build is:

```sh
export GOPROXY=https://goproxy.cn,direct
export GOTOOLCHAIN=auto
export GOSUMDB=sum.golang.google.cn

go build -o roost ./cmd/roost
go test ./...
```

`go test ./...` runs 510 tests (637 counting subtests) across 23 packages. A herdr pane's transcript is read from the agent's own session file, which the runtime names in `agent_session`. The map from pane to file is filled by `List`, so a transcript asked for before a list has run re-asks the runtime instead of falling back to the pane's screen: that fallback drew the whole terminal as one block of text.

The visual test command only writes its 34 pictures when `ROOST_SHOTS` points to an output directory. Tests cover adapters, transcript parsing, pagination, capability-driven UI, local state, keyboard behavior, and native terminal routing.

Additional build, packaging, cross-compilation, and troubleshooting details are in [docs/BUILD.md](BUILD.md).

## Frameworks, protocols, and acknowledgements

roost uses:

- [Go](https://go.dev)
- [mygo](https://github.com/egoist/mygo) for native application UI and platform integration
- [coder/websocket](https://github.com/coder/websocket) for WebSocket transport
- Hermes, herdr, herdr-core, and ACP through their public services or local protocols
- documented JSONL session formats for supported history sources

Thanks to the maintainers of mygo, Hermes, herdr, ACP, Codex, Claude Code, and Pi for the tools and protocols that make this client useful.

## License

MIT
