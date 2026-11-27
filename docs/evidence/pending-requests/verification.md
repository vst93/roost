# Pending-request overview — isolated observation, 2026-11-28

## Contract and implementation

- `internal/app/requests.go`: reads only the current client's received asks. One row
  per existing source/request key, source/session/request identity visible, oldest
  supplied ask timestamp first with identity tie-breaks. No server query, persisted
  inbox, completeness claim, dismissal, approval, or bulk operation.
- Sidebar requests count (the next-needs arrow remains), View menu, F1 guide and
  reading-focus summary enter the overview. Filtering is local, literal and case
  insensitive over request prompts/kind/identity and cached display titles. It does
  not inherit sidebar filters, examine typed answer holders, or search history.
- Review clones the request, including nested choices. Once an ended/changed request
  is observed, that detail remains stale; old/closed/replaced owners cannot act.
  Back to the list and a new Review creates a fresh intent. This is not a server-side
  request lease or a guarantee of observing every transient external change.
- Open requires the exact currently listed source/session and successful current
  draft persistence, then opens the original conversation and restores its reply
  layout. Missing targets do not reconnect, create or substitute same-name sessions.
  It does **not** auto-scroll to a specific question, focus an answer, or approve.
  Offline retained requests are explained, not asserted still pending remotely.
- List/filter/exit and detail identity/actions stay fixed, content scrolls. The modal
  guards background shortcuts and send/interrupt/answer paths, but normal polling,
  in-flight work and previously armed queue scheduling are unchanged. Escape returns
  detail → list → close. Enter in the filter does nothing; Enter on a focused button
  deliberately activates that button.
- Window state only. Request payloads, query/detail state and typed answer/secret
  holders are not added to roost storage. Provider prompts are shown as plain text;
  only generated, non-sensitive fixture prompts were used in these captures.

## Environment and operations

Private RUN `/tmp/roost-requests-ZWQaw5`, HOME/XDG under RUN, discovery `[]`,
Xvfb `:128`, automation session `requests`, two isolated Hermes-shaped fixtures H/J.
No real runtime, agent, token file, user pane/workspace, LAN discovery or mutation.
The already committed append-only `ws_frames` fixture capability injects clarify,
approval, secret-request and request.cancel events; no production adapter changes.

- 17 requests: same request/session IDs across H/J; 60-line approval on H/h-two;
  secret-input prompt; unlisted H/ghost; twelve further H questions.
- EN 1240×820 and 520×460: filtering two shared IDs, Review with static choices,
  modal navigation guards, missing target disabled, failed local draft write.
  After explicit retry the exact J conversation opened; H's unsaved draft had first
  been saved. The fixture H draft was later explicitly restored through the editor.
- Final build: View-menu entry and F1 dispatch; source-specific changed/cancelled
  requests invalidate old details, even after the original text returns. New Review
  is required. A J cancellation leaves the H request with the same ID untouched.
- Typed `ISOLATED UNSENT ANSWER` only in the original J free-text answer field.
  It is absent from detail and not searchable in the overview, survives open/close
  and same-target focus-layout restoration, and is never submitted or persisted.
- ZH 520×460/wide: final compact Review buttons, list's last J entry scrolled into
  view and activated with focus/Enter; 60-line request bottom **actually visible**
  with lines 48–59 and last options in `long-detail-bottom-minimum-zh.png`.
  Identity, Done and bottom actions remain visible. Screenshots were read.
- H `/api/sessions` returns controlled HTTP503: retained-request explanation appears,
  raw provider marker does not. Opening cached original conversation is allowed,
  but its original approval buttons are disabled while offline. J updates continue.
- Fresh app with no configured sources/no selection still opens an honest known=0
  overview through F1. Request list is not restored from disk. EN/ZH both 568 unique,
  matching translation keys; literal references checked.

## Evidence and corrections

- Six new `TestRequests…` tests cover snapshot copies, source isolation, local query,
  no answer data/actions, stale/missing/closed owners, failed draft save, exact target,
  reading layout, modal keys, translations, queue eligibility and answer-holder
  preservation. Related composer/find/guide/navigation/queue/draft/title/recovery
  tests, request-only race, `go build ./...`, current diff check passed.
- Initial modal test pressed Enter in a detail with Done focused, correctly closing
  the dialog; following shortcuts then ran. The test was corrected to exercise
  Enter in the filter, with separate explicit focused-button activation checks.
  This was a test-intent error, not evidence that every Enter should be swallowed.
- Initial full-width Review buttons were visually heavy; changed to a compact
  right-aligned row. First compile used an unavailable `JustifyContent` API;
  corrected to mygo v0.10.0 `Justify`, rebuilt and reran final checks.
- Initial long-body `scrollIntoView` only moved its top (a 915px element); it did not
  prove the bottom visible. Final check reveals the last option and reads the actual
  bottom screenshot. Earlier images are not cited as bottom-visibility evidence.
- `browse-read-counts.json` shows no additional history/Search for the sampled local
  browse/filter/review sequence. Overall GET counts include normal polling/history
  refresh, explicit Open and restarts, including background activity during the
  execution interruption; that interval is **not** credited as effective work.
- Final `request-and-state-audit.txt`: zero runtime mutations, zero client WS
  responses, zero provider Search. Original three drafts, local titles, pin,
  paused/sending/wait uncertainty and queue contents preserved field-by-field.
  Only navigation/unread/reading fields may legitimately update.
- Current RUN-owned app, automation/dbus helpers, H/J fixtures and Xvfb stopped;
  identity checked by cmdline and private HOME/XDG, not blindly reused PIDs.

## Limits

Only received asks, not an exhaustive server inbox, request history or background
organization service. Ask identity follows the existing source/request-ID core
contract; no new generation/session identity protocol. Opening returns to the
original pending area but does not automatically locate a specific card among many.
Offline cached asks may no longer be pending. Normal refresh and previously armed
queues continue; this modal is not a pause/cancel mechanism. No actual approval or
queue delivery was exercised. No full legacy suite, whole-app race, real services,
macOS/Windows/IME, huge request inventory or cross-device acceptance is claimed.
