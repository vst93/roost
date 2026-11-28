# Isolated local observations

These probes only connect to temporary Unix sockets that they create. No runtime discovery,
agent launch or user workspace operation is performed. Run from the repository root on Linux:

```sh
go run ./scripts/local-observe
```

**Expected on `6e9065b`: exit 1, four unsafe observations.** This is not a green test suite.
The probes measure a lost prompt reply followed by an automatic second send, cancellation of
TUI/core screen reads, and a core request waiting behind an occupied connection past its deadline.
No automatic fix or production configuration change is attempted.

`ui-fixture.py /tmp/<private-run-directory>` starts the Unix fixture for window observation.
It exposes two isolated sessions, reads an optional Claude-format `history.jsonl` from that
same directory, returns a distinct original screen, and rejects both sending methods. It logs
requests to `window-rpc.jsonl`. Stop the process after observing the window.

For window observation, build `go build -tags e2e -o <run>/roost-e2e ./cmd/roost` and use an isolated
HOME, XDG_CONFIG_HOME, XDG_CACHE_HOME, XDG_DATA_HOME, XDG_RUNTIME_DIR, D-Bus session and Xvfb display.
A plain `go build` binary uses `roost-e2e` as the application data directory name, **not** the
packaged `dev.roost.client`. Put settings under `<isolated-config>/roost-e2e/settings.json`:

```json
{"sources":[{"id":"fixture","kind":"herdr-tui","name":"Isolated fixture","addr":"/tmp/<private-run-directory>/fixture.sock"}],"theme":"dark","lang":"en","notify":false}
```

The observation seeded `local.json` with the following recovery state:

```json
{"fixture\u0000p-one":{"draft":"KEEP THIS DRAFT","queue":["Uncertain message","Second message"],"queueSending":true,"follow":true}}
```

The history fixture contained 18 alternating user/assistant messages, with `needle` in messages
1, 4, 7, 10, 13 and 16. Each line used this Claude JSONL format (vary uuid/type/role/text):

```json
{"uuid":"0","timestamp":"2026-11-27T12:00:00Z","type":"user","message":{"role":"user","content":[{"type":"text","text":"Message 1: needle matching history"}]}}
```

Drive only this app's `MYGO_AUTOMATION=<run>/app.sock` socket with mygo-automation. Observe recovery,
find navigation and the original screen; do not send to a user service. Screenshots and textual
observations for this run are in `docs/evidence/alma-local/`. The native app ran under Xvfb with
llvmpipe: this is a real local window, **not** evidence of physical-display rendering or a real
herdr server's compatibility. The app, fixture and Xvfb processes were stopped after observation.

After the delivery fix, `go run ./scripts/local-observe -only delivery` runs just
that scenario; expected exit 0 and exactly `[agent.prompt]` with a returned error.
The historical full-run failure output remains evidence for `6e9065b`, not a
claim about the latest version.

After the lifecycle fix, the full probe expects exit 0. Cancellation must return
`context.Canceled`, with no extra TUI read/verification request; core's blocked
request must return `context.DeadlineExceeded`. `transport-after.txt` records this
focused run; it is not a claim that unrelated old tests all pass.

`go run ./scripts/local-observe/search-fixture <run>` starts a read-only Hermes-shaped
HTTP/WebSocket fixture on a randomly assigned loopback port, written to `search-url.txt`.
Two isolated session IDs have 18 history messages. Search cases `needle`, `semantic`,
`fallback`, `textonly`, and `TitleOnly` cover exact IDs, non-literal IDs, missing IDs,
no IDs, and title-only matches. Optional `search-state.json` accepts `delay_ms` and
`errors` maps keyed by path (including `?q=...` for search). Requests are logged to
`search-rpc.jsonl`; only the stub WS-ticket setup POST is supported, not mutations.
Use it only as an isolated roost source and stop it after observation. This does not
validate compatibility with a real Hermes installation.

The Unix window fixture also accepts optional `fixture-state.json` with `agents`,
`screen` (`text`, `truncated`), `delay` (seconds by method), and `errors` (by method).
These switches affect only the fixture, not production transport behavior.

For the multi-hit iteration, `needle` now returns IDs 1/4/10 plus a duplicate 4
in the same session; `textonly` returns two ID-less snippets for that session.
Connect two distinct roost source IDs to the fixture to observe source isolation,
message-ID deduplication and explicit per-session aggregation of ID-less hits.
Historical screenshots under `search-location/` describe the earlier fixture version.

For source diagnostics, `search-state.json` also accepts a `status` map of HTTP
status codes keyed by path; `errors` supplies the fixture response body (default
status 503). Use only artificial non-secret markers in response bodies. This
covers 401/403 versus unknown HTTP status without relying on substring guessing.

### Local discovery isolation

With `-tags e2e`, discovery **never** falls back to real local defaults. Set
`ROOST_DISCOVERY_FIXTURE` to a private JSON file containing an array of
`{"kind":"hermes","addr":"http://127.0.0.1:<fixture-port>"}` and/or
`herdr-tui` / `herdr-core` absolute fixture socket paths. Missing or invalid
files yield no discovery candidates. Keep HOME, all XDG paths and secrets in
the isolated run environment as before. Saved enabled sources still connect,
so seed settings with fixture addresses only. Do not point this allowlist at
user services. Read-only discovery tests use ephemeral loopback HTTP servers
and temporary Unix sockets; the Defaults test only inspects paths, never probes.

Current native-window evidence: `docs/evidence/local-discovery/`. Discovery
connects to Unix sockets with **zero RPC payload**, and only requests Hermes
`/api/health`; adapter List/Watch/Transcript begin only after explicit enable.

Local session groups: `docs/evidence/session-groups/` records three isolated
sources sharing session IDs, group create/rename/multi-membership, combined
filters, failed atomic writes, restart and removal. Focused checks:
`go test ./internal/store ./internal/app -run '^TestGroups|^TestGroupFilter|^TestGroupMatches'`.
Use isolated settings/local/groups files. To simulate a save failure, replace
only a private fixture's groups.json with a directory and restore the fixture
file afterward; never do this to the user's app data.

Reading bookmarks: `search-state.json` accepts an optional `messages` array for
controlled Hermes history snapshots (omit to retain the default 18 rows; `[]`
returns empty history). Use this to remove a real ID while leaving identical
text under another ID; bookmark navigation must refuse that substitute.
`docs/evidence/reading-bookmarks/` records isolated ID/source separation,
missing/slow/failed history, explicit retry, persistence and save failures.
Focused checks: `go test ./internal/store ./internal/app -run '^TestBookmark'`.

Local-state recovery: `docs/evidence/local-state-recovery/` covers malformed and
unreadable isolated `local.json`, conflict protection, failed pause persistence,
explicit repair/retry, and paused restart. Only alter private fixture files:
never inject corruption/permissions into the user's actual app state.
Focused checks: `go test ./internal/store ./internal/app -run '^TestLocal'`.

Local drafts: `docs/evidence/local-drafts/` records the global inventory,
unavailable/disabled/removed source drafts, exact long-text clipboard, guarded
open/remove, unsaved editor and unreadable-store recovery. Focused checks:
`go test ./internal/app -run '^TestDraft'` (alongside touched composer/local tests).
Fixture reads and WS-ticket setup are not proof of real-service compatibility.

Queue overview: `docs/evidence/queue-overview/` covers cross-source retained
messages, disabled/missing targets, pause/remove persistence and guarded detail.
Focused checks: `go test ./internal/app -run '^TestQueueOverview'` plus touched
Draft/Local/Composer checks. Two explicitly triggered rejected `agent.prompt`
requests against the private TUI fixture exercise pause during in-flight sends;
all other activity stays read-only/WS-ticket. Pausing is not cancellation.

Conversation back/forward: `docs/evidence/conversation-history/` records
window-only navigation, same-ID cross-source binding, unsaved-draft failure,
missing target reappearance, slow search return and reading-row preservation.
Focused checks: `go test ./internal/app -run '^TestConversation'`, with touched
composer/local/draft/queue-overview regression checks. The Linux keyboard path
was exercised; macOS Cmd-brackets remains implementation-only evidence.

Search scope: `docs/evidence/search-scope/` uses separate H/J loopback fixtures
so per-source search counts demonstrate dispatch isolation and zero new body
searches in metadata-only mode (normal source polling continues). It also covers
scope/mode cancellation, safe partial errors, unavailable cached sources and
short-window results. Focused checks: `go test ./internal/app -run '^TestPaletteScope'`.

Incremental search: `docs/evidence/search-progress/` uses separate H/J fixtures,
H delays of 4s/25s, early errors and the existing 20s UI deadline to demonstrate
fast results, stable selection, Stop/Retry and retained partial results. Focused
checks: `go test ./internal/client ./internal/app -run '^TestSearchProgress|^TestPalette'`
and `go test -race ./internal/client -run '^TestSearchProgress|^TestClosedClient'`.
Do not interpret the four per-client slots as service-side cancellation: adapters
which ignore context keep their slots until they return. Only fixture GET and
WS-ticket setup requests were recorded, with drafts/uncertain queues unchanged.

Bookmark library: `docs/evidence/bookmark-library/` records a 22-reference inventory
including unavailable sources, source-isolated review/open/explicit Go, draft-save
and remove failures, delayed/missing history, last-item keyboard navigation, restart
and unreadable/no-source states. Use private `bookmarks.json` only. Focused checks:
`go test ./internal/store ./internal/app -run '^TestBookmark'`; targeted race checks
cover the store and `^TestBookmarkLibrary` (not the full legacy app suite).

Shortcut guide: `docs/evidence/shortcut-guide/` records native F1, local filtering,
Tab/Enter navigation, focus-specific editing references, modal guards, settings-form
retention, failed-draft navigation and EN/ZH short-window behavior. Focused checks:
`go test ./internal/app -run '^TestShortcutHelp'` (also run with `-race` for this scope).
Settings entry may perform existing discovery, so native fixtures must keep the
allowlist isolated; unit checks do not invoke real discovery. Opening this guide
is not a promise to suspend polling, in-flight requests or armed queue scheduling.

Local conversation titles: `docs/evidence/local-titles/` verifies per-source label
persistence, original-title search, native context-menu target, explicit reset/save,
write failure, absent-source inventories and sealed local state. Focused checks:
`go test ./internal/store ./internal/view ./internal/app -run '^TestLocalTitle'`,
including `-race` for this new scope. For native context menus, convert window-local
accessibility bounds using the window's screen origin before clicking. Title editing
must record no runtime rename/send RPC and must preserve drafts/uncertain queues.

Loaded-history find options: `docs/evidence/find-options/` covers literal scope/case
matching, tool/reasoning expansion, cross-source reset, delayed-result invalidation,
cache retention after failed read and unchanged drafts/unknown queues. Use mixed
`messages` fixture rows with role/user/assistant/tool/system and optional reasoning.
`go test ./internal/app -run '^TestFindOptions'` (also with `-race`) is the new scope.
Count provider Search separately from normal polling/history refresh; native find
itself issues no new request. At minimum height, scroll to read actual matched body.

Reading focus: `docs/evidence/reading-focus/` compares actual short-window transcript
bounds, verifies draft-save failure, native undo/answer holders, hidden submission
guards and newly arriving asks. `go test ./internal/app -run '^TestReadingFocus'`
(and `-race`) covers the new layout/state scope. Headless tests injecting asks must
disable native notifications; otherwise Notification.Show waits for a missing UI
loop. `search-fixture` optionally accepts append-only `ws_frames` JSON-RPC frames
in private search-state.json; each connection emits each frame once, replays after
reconnect, and logs all client WS responses. An empty frame list is still silent.
Use isolated generated clarify/approval/request.cancel frames, never real secrets.
Pending counts add a native window-title suffix, so Xvfb window matching must allow
`roost · N` while remaining restricted to the owned display/process.

Pending requests: `docs/evidence/pending-requests/` and
`go test ./internal/app -run '^TestRequests'` (also `-race`). Use two private sources
with the same request/session ID, long approval text, unlisted targets and generated
secret-input prompts. Append changed/same-text/cancel frames; never answer from the
overview. Compare local browse read counts separately from ordinary polling, verify
zero client WS responses, and preserve drafts/uncertain queues. A long text element's
`scrollIntoView` can reveal only its start: reveal a final option and inspect the
actual screenshot before claiming that the last body line is visible.

Request reveal: `docs/evidence/request-reveal/`, tests `^TestRequestReveal` and
`^TestRequests`. Open the last of many received requests while original history is
slow; it should reveal immediately, once, without answer focus. Manually scroll
away before history completes and before changing that request; neither update
should replay the reveal. Use exact card subtree for duplicate Answer labels, and
verify actual clipping via screenshot/wheel rather than `offscreen` flags alone.

Answer version binding: `docs/evidence/answer-forms/`; new `^TestAnswer` tests in
`internal/client` and `internal/app`, also with focused `-race`. Append same-ID
requests with revised prompt/session/choices; old inputs must stay readonly with
old prompts, not silently migrate. Confirm replacement should create empty input
and separate native undo identity; Cancel retains it. Only generated non-credentials
in password fields; never record their value. Native write audit allows one explicit
J/shared clarify response in this batch, unlike prior read-only batches. Delayed
completion/concurrent replacement are deterministic test fixtures, not claimed
native remote delivery coverage. Startup selection depends on arrival order; wait
for actual editor then navigate explicitly, not a particular default draft/sidebar.

Multiline clarification editor: `docs/evidence/clarify-editor/`, `^TestClarify`
and related answer/request/focus tests. Isolated H/J `shared` requests: H has two
free-text questions and a choice, J an independent text question. Check plain and
Shift+Enter newlines, incomplete/mixed-chord non-submission, exact native copy,
within-layout undo, resize/hide/show/source isolation, stale readonly and fresh
empty replacement. Only one intentional private H/shared Ctrl+Enter WS result;
compare all fields including indentation, trailing newlines and last typed text.
Long text has its own scroll; to observe the final Answer action, blur the text
editor without activating another action and wheel the outer pending region.
`scrollIntoView`/accessibility presence alone is not proof of full visibility.
Native IDs may change across the responsive layout breakpoint; text retention is
verified, not cross-breakpoint undo. No real-service answer or IME/platform claim.

Current-conversation request jump: `docs/evidence/request-jump/`, `^TestRequestJump`.
Use the received-request fixture with H/h-one 14 requests and J/shared same ID.
Only current-session prompts belong to the menu. Test Home/End/Enter/Escape,
repeat selection, source switch, stale/open-menu updates, cancellation and new
arrivals without reordered rows; reopen to see fresh snapshots. Changed rows'
accessible labels include the reason, while typed answer/secret never enters the
menu. A jump must preserve an old stale answer form, not silently renew it.
Check narrow Chinese long labels, actual final-row visibility, offline retained
navigation/disabled answer controls, modal close and reading-focus hide. No WS
response or runtime write is expected. MenuBase items must not change identity
with a post-construction Key; assert the menu closes after selection as well as
checking the jump. Do not expect disconnected fixtures' later cancel frames to
prove received state, or infer full visibility from accessibility presence.

Pinned-only sidebar filter: `docs/evidence/pinned-filter/`, `^TestPinnedFilter`.
Seed H/h-two pinned with a draft/uncertain paused queue and J/h-one pinned without
a draft, plus an unpinned H/h-one received ask. Combine pin/draft/group/source/text,
check no-match retains the current editor, Clear removes conditions not pins, and
Next needs attention reaches unpinned targets. Check Space toggling, restart filter
reset versus persistent pins, EN/ZH wide and 520x460 collapsed active counts.
With extra filters expanded at minimum height the list viewport is small; collapse
them and wheel to the final pinned row for actual visibility evidence. Failed pin
save/result retention uses a deterministic store-path failure unit test. Native
unpin did not complete in this run and must not be reported as passed. Compare
JSON decoded values: an explicitly seeded empty draft may become omitted under
the existing omitempty schema, without any nonempty text change.

Filter status/recovery: `docs/evidence/filter-status/`, `^TestSidebarFilter` plus
pinned/group/title/navigation regressions. Reuse H/J pinned fixtures; check counts
before bucket collapse, active clear for nonempty and zero rows, current-excluded
notice only for listed selected targets. Clear preserves selected/editor, stored
pins and collapsed buckets. Check native query ID/focus/Undo when status appears
or disappears; a conditional sibling must not recreate later native controls.
Short 288px sidebar combines toggle/count/Clear. A directory at this run's local.json
path verifies clearing filters needs no persistence; restore the run's own file.
No runtime mutation/Search, no server completeness or full row visibility claims.
