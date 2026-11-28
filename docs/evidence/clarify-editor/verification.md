# Multiline clarification answers — 2026-11-28

## Implemented boundary

`internal/app/answers.go` uses a bounded native TextArea for clarification questions
without options. Enter/Shift+Enter adds lines. The explicit Answer button or exactly
Ctrl/Cmd+Enter submits only when every question is nonblank. `clarify_editor.go`
collects exact strings and uses the current native key-event text for the focused
field, including its most recent edit before the next binding pass. Whitespace is
trimmed only to check readiness, never to construct the answer payload.

Existing snapshot, form-owner, source/session, modal, reading-focus, busy,
connection and capability guards remain in the answer path. Single-question
choices still answer on click; multiple-question choices collect values first.
Secret inputs and unsupported multiple-selection semantics are unchanged. Inputs
are memory-only, not saved drafts. No protocol, core, adapter, transport or storage
format changes. Focus hints and a non-dispatching F1 entry explain the keyboard
behavior in English and Chinese.

## Focused verification

Three new tests cover exact modifier selection, actual native newline editing,
text preservation, incomplete multiple-question submission and stale/modal/focus/
selection/busy/form-owner/unknown-field/source/snapshot rejection. Related answer
forms, requests/reveal, reading focus, composer and guide tests pass. Editor and
answer-form-only race passes. Build and current diff checks pass; EN/ZH have 578
matching unique keys and referenced literals exist. This is not full-suite,
whole-app race, multi-platform or real runtime compatibility acceptance.

Private run `/tmp/roost-clarify-editor-a1XELH`, HOME/XDG isolated, discovery `[]`,
Xvfb `:131`, automation `clarify-editor`; only private loopback H/J fixtures. H/shared
has `plan`, `notes`, and one option question; J/shared has an independent `plan`.
No user service or real secret accessed. All owned processes were identity-checked
and stopped (`cleanup.txt`).

- EN 1240×820 / 520×460: ordinary Enter and Shift+Enter insert exact lines;
  incomplete Ctrl+Enter does not answer. Native multiline accessibility is present.
  Forty generated lines including trailing blank lines survive resize, exact native
  clipboard copy, within-layout replace/Undo, reading-focus hide/show and H/J
  navigation. The same request ID on another source keeps its own typed text.
- One explicit H/shared Ctrl+Enter answer: exact `plan`, `notes` including just-typed
  `FINAL`, and `choice: Code review`. `expected-payload.json` is compared against
  the single recorded client WS response. J has no response and retains its input.
  No additional send/approve/interrupt/create/retry/fallback or provider Search.
- ZH 520×460 / wide: exact Unicode indentation/newlines; incomplete Ctrl+Enter and
  mixed modifier chords do not submit. F1 help is a non-action entry. Changed
  questions preserve old multiline text read-only; Enter/Ctrl+Enter cannot mutate
  or answer it. Explicit confirmed replacement is empty; Undo cannot resurrect
  the discarded form. Thirty-line Chinese content scrolls to its end internally.
- Small-window pending region is independently scrollable to the final Answer
  button. `answer-action-wheel-minimum-zh.png` proves the full last action is
  visible. It is disabled there because other replacement fields are empty.
  No screenshot asserts the entire form fits at once. Key screenshots were read.
- Original three-session draft/title/pin/queue/paused/sending/wait values remain
  unchanged; answer text is absent from local.json. GET/polling and auth ws-ticket
  requests are separate from the single intentional answer. Polling during long
  environment interruptions is not credited as development time.

## Failed probes, corrections and limitations

The first chord test assumed Ctrl and Cmd were distinct on every build; on this
platform they alias. The corrected expectation follows the actual modifier bits.
The newline test clicked a question's text label rather than its editor; it now
Tabs to the first focusable field. Final focused/race runs pass.

The first native script asserted the editor ID stayed equal across the wide/narrow
responsive breakpoint. That failed; ancestry/native ID can change. The corrected
contract checks exact text instead. Undo was checked within the current layout,
not across the breakpoint. No cross-breakpoint undo claim is made.

Initial action-scroll screenshots still show the textarea, not the Answer button.
The focused native editor's caret reveal can counter accessibility scrollIntoView;
blurring alone also did not establish final visibility. The final explicit outer
wheel capture shows the final choice and whole Answer button. Earlier images are
retained as failed probes, not acceptance evidence. The first narrow multiline
image clips the lower lines; the stale-input image later shows all three lines.

No real runtime execution or exactly-once guarantee is implied by a fixture WS
write. Request protection remains locally observed snapshot protection, not a
server identity lease. No native macOS/Windows/IME, full legacy suite, crash-durable
answers, cross-breakpoint undo, real delivery or live secret submission tested.
