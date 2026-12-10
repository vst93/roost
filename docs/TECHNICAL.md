# roost technical notes

[English README](../README.md) · [中文说明](../README.zh-CN.md) · [Technical notes](TECHNICAL.md) · [Liquid glass baseline](GLASS.md)

---

## Implementation characteristics

- **Native application**: roost is written in Go and uses [mygo](https://github.com/egoist/mygo) for native windows, input, secrets, and platform integration. Desktop builds are a single Go application without a webview or a frontend build pipeline.
- **Simple user surface**: the product is organized around a small number of clear actions: find a session, read its conversation, answer when possible, and return to the selected terminal.
- **Capability-driven adapters**: Hermes, herdr TUI, herdr-core, ACP, and local history sources share one client and adapter contract. The UI asks each connection what it can do before showing an action.
- **Hermes session listing**: `/api/sessions` is asked for the conversations a person started — `exclude_sources` names the labels Hermes stores for scheduled, webhook, kanban, tool, one-shot and subagent runs — and the listing is walked page by page at the route's 100-row cap. Pinned rows are back-filled past the window, so the offset advances by the unpinned rows in a page. A gateway that predates the parameter ignores it rather than refusing, so the rows are filtered here as a fallback. The adapter reports the service's own `total` through `adapter.ListReporter`; the sidebar's heading counts that number, not the page length. `internal/adapter/hermes/list_test.go` pins all of it: the 100-runs-and-3-conversations case, a 250-row walk, the ignoring gateway, pinned rows, and the page cap.
- **Hermes protocol versions**: the transcript reader uses Hermes 0.23's keyset paging (`order=latest`, `before_cursor`, `pagination.next_cursor`) and falls back to the pre-0.23 request shape when a server refuses it. A stored body is arbitrary JSON, so typed part lists, display overrides, compaction summaries, hidden scaffolding, and shortened tool bodies are all read the way the service defines them.
- **Transcript projection**: JSONL sources are parsed into ordered events with stable identities, role-aware rendering, tool-call/result pairing, and cursor pagination. Transcript history and terminal screen data stay on separate paths.
- **Local history handoff** uses executable lookup to detect installed tools. When you choose Continue conversation, roost reads the saved session’s ID or path and sends structured arguments to the local herdr socket.
- **Streaming updates**: protocol events remain ordered while redraw work is coalesced. Streaming tails, working states, unread counts, drafts, and request status are updated independently.
- **Runtime context reports**: ACP supplies `usage_update`, Hermes supplies `session.usage`, `session.stats` and `session.info`, and the optional Pi extension reports `pane.report_metadata` tokens. Pi reports carry a hash of the session file, so a report cannot describe a conversation that replaced it in the same terminal. A report is layered field by field onto the session (`client.mergeUsage`): `session.stats` answers about the context window, `session.info` about the route, and neither silences the other.
- **Reasoning depth is one vocabulary**: the four runtimes spell the thinking depth four ways — pi's `thinkingLevel`, Codex's `effort` in a `turn_context` row, ACP's `thought_level` config option, Hermes' `reasoning_effort` — and some providers send a token budget instead of a word. `core.ParseReasoning` maps all of them onto off/minimal/low/medium/high/xhigh/max, keeps the runtime's own spelling in `ThinkingRaw` for the detail panel, and refuses to promote an unknown word to a level it might not mean. A saved session that records the depth per response feeds the composer through `latestResponseMetadata`, so a read-only history shows its model and depth too.
- **The live tail is a transcript row**: a streaming reply is appended to the transcript's rows and drawn by the same renderer as a saved message, so Markdown, tables and code blocks parse while the text is still arriving. A mid-stream snapshot that already carries the reply replaces the row instead of duplicating it.
- **A room is a container, not a session**: a Hermes group chat lives in the runtime's own log, with its own id, members and sequence numbers, reached through the `groups.*` JSON-RPC family on the socket the adapter already holds — never through `/api/sessions`. `core.Room` carries it, and it is read under a session-shaped key (`room:<id>`) so one list and one transcript pane serve both. Three shapes are not what the method names suggest: `groups.context` is a *writer* (reading the room's context is the `context` field of `groups.state`), `groups.log` pages by `since_seq` rather than an offset, and `groups.capabilities` reports `seatable_profiles` — the only authoritative list of who may be seated. A gateway that predates the family answers `-32601`, which is reported as `adapter.Unsupported` so the sidebar draws no section at all; any other failure is shown. Of the ten kinds in a room's log only `message.user` and `message.member` become transcript rows — the rest is turn bookkeeping, and drawing it as prose would put machine noise in the middle of a discussion.
- **Three inventories, three filter surfaces**: `sidebarSurfaceFor` is the table that decides what each inventory's panel offers (Hermes: status/origin/drafts/pins; herdr: pane kind/runtime order; History: tool and project grouping). The panel, the reset, the "is it filtered" check and the condition count all read that one table, so a control cannot be offered against a field the inventory does not have.
- **A pane screen is not prose**: a herdr pane with no runtime-reported session file is read as its screen, which is returned as `core.EventScreen` rather than a notice. The window draws it as a labelled monospace capture in the code surface, folded when long; `herdrtui.conversationRegion` cuts the TUI's own composer box and status bar off the bottom before it is shown.
- **Terminal creation**: herdr's `tab.create` follows the selected pane's foreground directory and workspace. The pane identity is checked first, and an unknown pane never falls back to another directory.
- **Composer commands**: `↑` recalls the last prompt from the transcript or the last accepted submission. `/new` and `/model` use the runtime's own entry point, while every other slash command travels through the normal prompt path.
- **Prompt delivery** submits the editor's text directly to the selected adapter. Roost allows one pending submission per session and keeps the draft if delivery cannot be confirmed. Legacy messages remain available for manual recovery.
- **Frozen liquid glass baseline**: [GLASS.md](GLASS.md) records the material system — one window canvas, the material layers with their tints and rims, the sidebar lens, shadows and radii — and `internal/app/glass_baseline_test.go` pins its numbers. Controls inside the window stay real glass (`refract`) and add no second rim; replacing them with a flat fill is the regression that test catches.
- **Native terminal transport**: the desktop terminal uses MyGo's terminal component and the Herdr terminal control protocol. Raw bytes preserve application key sequences, alternate-screen behavior, scrollback, and full-screen programs.
- **A pane's mouse belongs to the pane's terminal**: Herdr's terminal stream carries *rendered rows*, never the program's own output, so the program's mouse modes (`?1000`, `?1006`, `?1049`) never appear in it. A client that waits for them in the bytes waits forever, and the click stays a text selection while the wheel scrolls a scrollback that is not there. Two things fix it, and both are needed. Herdr's `ServerMessage::MouseCapture` (server message 8) says whether the controlled pane's program takes the mouse; the local emulator is told that answer (`setMouseTracking`), so it encodes a click as a report instead of selecting. The report is then decoded (`internal/app/terminal_pointer.go`) and sent back as `ClientMessage::AttachMouse` (16) or `AttachScroll` (6), and *Herdr* encodes it for the program's real mode and drops it when the program asked for none — which is why a click never reaches a shell prompt as escape bytes. Sending the emulator's bytes verbatim would put SGR sequences in a shell; telling the emulator nothing would swallow the click. `pixel_mouse` stays `false` in `TerminalHello`/`Resize`: this client reports cells, and a client that claims pixels must send mode-1016 reports with exact geometry that Herdr validates and disconnects over.
- **A replayed pane read never scrolls**: what arrives from the runtime is painted rows, not the program's output, and a full-screen program's read can be longer than the pane it is shown in. Replayed with newlines, the rows past the bottom scroll the screen, and every scrolled row lands in the emulator's scrollback — which is what drew a bar down the right edge over a TUI, pointing at rows the wheel cannot reach because the pane's real history lives in the runtime. Each row is placed with an absolute cursor move (`snapshotVT`), so nothing scrolls and no scrollback exists.
- **A history row is named after its first question**: `rollout-2026-02-03T09-14-22-019c7f.jsonl` tells a person nothing, and a list of two hundred of them tells them nothing two hundred times. The history adapter reads the head of each file and takes the first message the person wrote, cut to sixty characters at a word. Injected context — an instructions file, an environment block, a skills manifest, a local-command caveat — is skipped rather than titled from: Codex sends its instructions as the first user turn, and every row would otherwise read "AGENTS.md instructions". Pi's tree is walked without resolving it, because the list reads up to two hundred files once and resolving each tree cost seconds.
- **A copy says so**: the native terminal writes the clipboard on a selection, on the copy keys and on the context menu, and none of those looks any different from a selection a person abandoned. The terminal's `OnCopy` reports every one of them as the same transient message, drawn centred near the bottom above the composer. Copy-on-select is a setting on the terminal page and is on by default, including for settings files written before it existed; an empty write stays silent, because a program clears the clipboard with an empty `OSC 52` and a message there would report a copy nobody made.
- **A section heading folds its own section**: every heading in the sidebar draws through one block, so the fold has to reach the right state. A heading carries an explicit `fold` key when it is a workspace, a tool or a project (they fold in `collapsedWorkspaces`); a heading with none is a status bucket and folds in the navigation's own map. The archive's groups carry no source, so the earlier rule — "ask whether the row has a source" — sent their headings to the bucket map under an empty bucket, where a click wrote a key nothing read and the section never closed.
- **The composer footer answers "what will this run on"**: the send key on the left, then the model, the thinking depth and the context window on the right, in the order a person asks them. It used to be one sentence — "provider · model · depth · agent" — in which the three facts a person changes sat in the middle and the one they never change sat at the end. The provider moved into the model's panel: a person picks a model, and the provider is how it is reached. A phone keeps only the ring, because the model and the depth are facts a person chose and the ring is the one that changes by itself.
- **A Pi session's context is read from its file**: every response records the model and the tokens it used, and the window comes from Pi's own `models.json`. Without the second half the ring has a numerator and no denominator, which is why a Pi history showed nothing even though every number it needed was on disk. The window is never guessed: a model the file does not list leaves the ring unknown.
- **An agent draws its own mark, in its own colours, wherever a conversation appears**: the sidebar row, the history row, the header beside the title. A vendor's mark is a logo, and a logo in one colour is a different logo — the reason to draw it is recognition — so these are the only drawings in the set that keep their vendor's palette and gradient. What they share with roost's own is the box: one size, no vendor padding, transparent background, and no filter. An agent without a drawing keeps its name, because a generic mark beside a name reads as "we do not know this one" while a wrong logo reads as a fact.
- **A live Pi pane reads its context from its own session file**: the Pi extension is an optional integration, and a window that only knew a context occupancy on machines where it was installed had a blank ring on most of them. The pane names its session file, and the file records the model and the tokens of every response; Pi's `models.json` supplies the window. A model the file does not list leaves the ring unknown, and the route is still shown.
- **Only the exception is marked**: a local conversation carries no source tag. A pill saying "Local" on every row is a column of identical words a person stops seeing, and it costs the title the width it needs; a conversation on another machine is the one whose latency, permissions and missing files a person has to remember.
- **A count is abbreviated above a thousand**: 12.4K rather than 12,431, because three six-digit counts on one row is arithmetic rather than information. The exact number is in the tooltip, which is where a number that wants to be exact belongs.
- **An agent draws its own mark when this window knows it**: Claude, Codex, GitHub Copilot and OpenAI carry their vendors' drawings, taken from dashboardicons.com and reduced to one path in `currentColor` on the 24-point canvas the vendor drew. An agent without one keeps its name, because a generic mark beside a name reads as "we do not know this one" while a wrong logo reads as a fact.
- **Opening is not returning**: a conversation this window has not shown yet starts at its newest message, because "open that conversation" means "show me what it says now"; one it has shown before resumes where the person left it, so a glance at another conversation does not throw away a long read. The trail decides which — it is asked before the conversation is recorded on it, or every open would look like a return. A conversation that opened on its first message also showed a jump-to-latest control over a transcript nobody had scrolled.
- **A transcript clock is a date and a time**: `03-14 15:04` this year, `2024-12-31 23:59` before it. A time alone says nothing about when a message from three weeks ago was written, and a transcript read back later is mostly those; the year is left off the current one, which is the only part a person can already infer.
- **Marks are drawings, not words**: a row's source, its agent, a tool call and the sidebar's draft/pinned/terminal/read-only flags are 16-point drawings, each keeping its word as the accessible name and the tooltip. Four short grey labels on a 320-point row were competing with the title for the width it needed. They are roost's own line drawings rather than vendor logos: a logo arrives with its own weight, its own palette and its own licence, and one brand-coloured glyph in a set of single-weight strokes reads as a mistake.
- **The reading-width button draws the width in use, and its tooltip says what a click does**: the two halves answer two questions. A person looks at the icon to confirm the state they are reading in, and at the tooltip to learn where the click leads. Both were the other way round — the icon drew the other view, which reads as "you are in this one" because an icon cannot say "this is not what you have", and the label named the current state. The details control keeps the opposite rule on purpose: it is a one-shot command with no state to show, so it names what it will do.
- **A header switch shows where it leads**: reading width and the details control both choose between two views, so each draws the view it switches to and names it — a narrow column in full width, a full width in the standard column; every detail folded or every detail open. A highlighted square said "this is on" and left the direction to be discovered by clicking it, and one drawing for both directions was the same mistake in a different shape.
- **The wide header's overflow menu is empty**: every action it held has a button on the surface, and its one item repeated the reading-width button. A menu a person opens for nothing is worse than no menu; a phone, with no room for the buttons, still carries them.
- **The reading width is a switch, not a state**: the header button offers the view it switches to — a narrow column in full width, a full width in the standard column — and the two carry different drawings (`width-narrow`, `width-wide`). It used to highlight itself when wide, which said "this is on" and left the direction to be discovered by clicking. The overflow menu names the same thing for the same reason: "Toggle reading width" made a person click to learn which way it went.
- **Local state separation** stores drafts, recovered messages, titles, pins, and filters separately from runtime data.

- **Small, testable layers**: domain rules, adapters, client merging, local state, internationalization, and presentation logic are separated from the native window layer.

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

`go test ./...` runs 619 tests (747 counting subtests) across 23 packages. herdr reads the session file reported by `agent_session` and reuses its history reader for refreshes and older pages. Codex and Claude history reads verify the existing file prefix before decoding appended records.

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
