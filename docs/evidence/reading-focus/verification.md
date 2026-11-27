# Explicit reading-focus layout

2026-11-28, Linux/mygo v0.10.0. Private HOME/XDG at
`/tmp/roost-reading-focus-5QG6nP`, Xvfb `:127`, discovery allowlist `[]`, two
loopback Hermes-shaped H/J fixtures with same names/session IDs. No real service,
credential, terminal/pane or agent database was used.

## Behavior and safety

The composer toolbar's Read button, Ctrl/Cmd+Shift+L, View menu or F1 guide toggles
reading focus. Entering first persists the exact composer draft. Failure keeps the
reply area/target visible and gives a layout-specific safe message; unreadable
local storage cannot enter even when the apparent editor is empty. The existing
queue resume confirmation is dismissed, never silently reactivated later.

The reply and pending-action area uses mygo `Hidden`, not conditional destruction,
so native editor buffer/undo and in-memory answer holders survive a layout change.
The hidden tree has no accessible/focusable controls. App send/interrupt/answer
entry points also reject while reading focus is active. The summary's Show reply
area button restores it without automatically focusing the editor or sending.

Only layout changes. Existing requests and automatic queue scheduling continue;
entering/exiting does not drain, pause, resume or cancel them. The persistent
summary reports saved/unsaved draft, live pending-answer count and local queue
count/state; sending, uncertain-paused, paused, waiting-turn and armed are distinct.
No raw provider error or queue text is copied into this compact summary. Uncertain
queue is explicitly labelled paused, not merely "unconfirmed".

Focus is window state, not `local.json`. Another conversation, successful reconnect,
local recovery or Back to sessions restores the reply layout. Reopening the same
selected conversation does not unexpectedly reset it. A failed switch retains the
current target/layout. Settings dialogs preserve it but cannot toggle it; terminal
view must be closed before entering focus (leaving focus remains allowed). Escape closes existing overlays/find
before leaving reading focus; guide and other modal guards block the new chord.

## Evidence

- Five new `TestReadingFocus...` checks: failed save/current text, paused/sending/wait
  isolation, no hidden send/interrupt/approval, native headless Hidden accessibility,
  answer holders and expanded editor restoration, keyboard/Escape/guide/modal order,
  same-target vs new-target/failure/list transitions, queue-state translations,
  no automatic pause/dispatch of an armed queue, and unreadable local data.
- Related composer/find/guide/conversation/queue/draft/recovery regressions pass.
  Reading-focus-only app race passes; build and current diff check pass. EN/ZH each
  have 549 matching unique keys; literal strings in the new view/composer checked.
- Native minimum before/after uses the same selected H/h-two, paused uncertain queue,
  draft and find hit. `viewport-gain.json` records actual transcript list bounds:
  the reply layout left 40px; focused layout gives 205px in the English run.
  Screenshots show actual user and assistant text, not only hidden tree entries.
- Explicit Read/Show reply area, Ctrl+Shift+L, F1 destination, keyboard-focused exit
  and Escape layers work. Hidden Enter/Ctrl+Enter generated no send. Returning does
  not auto-submit. 40-line indented draft and trailing blank lines persist through
  focus; the same widget ID remains after hide/show and Ctrl+Z restores the previous
  text. Accessibility refs are regenerated when hidden nodes reappear: numeric ref
  equality is not an editor identity assertion.
- Replacing private `local.json` with a directory prevents hiding an unsaved draft;
  restoring our own fixture file permits the save. Final Chinese message correctly
  says the reply area stayed open, not that the conversation was not changed.
  H/J same-ID navigation retains separate drafts and restores the normal editor.
- While focused, private server clarify and approval frames update the summary to
  two requests without exposing action buttons. A typed clarify answer survives
  hiding and restoring. Enter/Ctrl+Enter while hidden sends no WS response. A server
  request.cancel reduces the count to one without expanding the UI or answering.
- The fixture optionally emits append-only `ws_frames` from its private state file;
  this is verification support only, not a new production protocol. Empty frames
  keep old silent behavior, reconnect replays the sequence. All client WS frames
  remain logged so accidental answers/sends cannot pass as reads.
- English and Chinese 520×460 plus Chinese 1240×820 screenshots were opened/read.
  Restart from active focus restores ordinary layout; in-memory answers are not
  promised to survive restart. HTTP503 list failure retains cached reading and
  permits layout switching without reconnect; raw provider marker is absent.
- Final native wide-window terminal check: an unsupported original-screen view can
  open beside focused history without starting a shell; the visible Show reply area
  action still exits focus. Entry while terminal is open remains blocked. This caught
  an overly broad entry/exit guard in review and a focused regression now covers it.
- Final audit: only GET/WS-ticket client requests, zero client WS replies and zero
  runtime mutations. Original three drafts, local labels, pin, uncertain queue and
  paused/sending/wait flags remain; no answer text or layout flag persisted.

## Corrections and limitations

The first headless test injected an ask with notifications enabled and blocked in
mygo's native Notification.Show waiting for a UI loop that does not exist in the
headless test. A bounded retry captured the stack (`timeout-stack.txt`); the isolated
fixture now disables notifications before adding its connection. Tests pass after
that test setup fix; no production notification rewrite. Two minutes of the initial
unproductive timeout are excluded from worklog accounting.

Automation initially used a key event for character insertion (which carries no
text), guessed "Collapse editor" instead of "Compact editor", compared an old
accessibility ref after hiding, and guessed a settings hint. Each was corrected
against snapshots. When pending asks arrived the native title became `roost · 1`,
so exact-name window lookup failed; lookup on the private display now allows the
badge suffix. No crash or runtime mutation accompanied these script failures.

Focus is not a read-only transport mode, cancellation, queue pause or automatic
response. Existing in-flight requests can complete while hidden. Armed queue
behavior is retained by code and local state tests, not a live automatic-delivery
acceptance test. Text holders remain in memory only; no process-crash guarantee.
Read-only empty sessions use shortcut/guide/menu rather than the absent composer
button. Normal layout remains dense in the minimum window, and focus is deliberately
opt-in. No full legacy suite, whole-app race, real runtime, macOS/Windows/IME or
clipboard/notification platform acceptance is claimed.
