# Paused queue text editing — 2026-11-28

## Contract and implementation

A queue detail can edit its indexed text directly, including an unavailable source's local queue, without taking it into the current conversation draft. The whole queue must be paused with no draining, Sending, Wait, Failed or FailErr marker. A tail item cannot bypass head uncertainty. Pause is not cancellation; removing a queue item is not recall.

`Local.ReplaceQueued` checks valid/nonblank UTF-8 and compares the entire ordered snapshot, index and all persisted safety flags under the existing persistence lock. It changes only that item, preserving exact whitespace and all concurrent Draft/pin/title/reading fields. Atomic-write failure restores memory; sealed local state refuses writes. No schema or adapter contract changes, no implicit resume/retry/fallback.

The app binds detail/editor/overview owner and full snapshot. Observed queue or safety changes permanently stale the intention, even if the old content returns. Save failure retains editable text. Cancel/Escape asks before discarding modified text; Enter/Ctrl+Enter do not save or send. Each new edit has independent native state/Undo.

Final review found that a notification callback or deep link could bypass the modal input barrier and clear the temporary editor. Guarded direct session/settings/source navigation, overview open/close and reconnect preparation; search deep links stop before launching Search. The editor explains the block. Navigation is NOT retained for later replay. Background polling is unaffected. This additional fix is absent from Android preview .2; preview .3 is rebuilt with it.

## Automated checks

- Three store tests: exact duplicate-item index/whitespace/durable reopen/cross-source identity; unsafe head/tail, invalid text/index/snapshot, failed writes and sealed state; concurrent text updates allow one snapshot winner and preserve concurrent draft/pin.
- Five app tests: current-vs-unavailable target isolation, retained composer/selection/list; failure/permanent stale/unsafe/owner guards; native newlines/Cancel/Keep/Discard/new Undo; unsafe entry/translations; direct notification-path and valid deep links while editing, unchanged queues/settings/client/discovery, explanation and no replay after Save.
- Relevant queue/overview/composer/conversation/recovery/source/settings/deep-link regressions passed. Queue-edit-only `-race` across app/store passed; `go build ./...` and `git diff --check` passed. Final app runs use e2e empty discovery allowlist. EN/ZH translation parity: 600 unique keys.

## Native evidence

Private HOME/XDG, Xvfb :135, separate H/J loopback fixtures, discovery allowlist `[]`; no real runtime/credentials. Initial EN/ZH observations predate the Android interruption; final current-source build was observed again at 17:44–17:47. Owned helpers/fixtures/Xvfb were identity-checked and stopped; `final-cleanup.txt` records this. Background polling during interruption is not effective work time.

- EN1240×820 and 520×460: duplicate `SAME` queue, edit only item2, exact indentation/newlines, keyboard and app-menu navigation barrier, failed local write then explicit retry, fresh Undo, unknown edit disabled, unavailable local target edit, J60-line copy/Undo/cancel without saving.
- ZH520×460/1240×820: restart retained saved text, 40-line editor reaches end, blank text disables Save rather than deleting, save failure retains full Unicode text, explicit retry only updates paused index, unknown/unpaused entries disabled without silently pausing, original selected-conversation detail shares the editor. Screenshots were opened, including bottom actions.
- Final ZH520×460: typed `LAST TYPED` at the end, delivered three actual second-instance links for Settings, Search and another source/session while editing. The editor, text and owner stayed; the blocked-navigation explanation was visible. Explicit Save/Dismiss/Done did not replay a link or launch Search, and selected H/h-two with its held draft remained. Final exact expected payload is JSON, preserving spaces without committing trailing-whitespace text artifacts.
- Full fixture RPC summary: zero runtime mutations, zero client WS payloads, zero Search. POST ws-ticket is connection setup only. Whole-run and final-run local snapshots preserve all original drafts/titles/pins/uncertain markers; only H/index2 and the explicitly edited removed-source queue differ. The deliberately added unpaused unavailable queue stays unpaused. Explicit navigation can change reading fields. `rpc-summary.json` is the final endpoint count, while the earlier `final-audit.txt` counts precede cleanup by a few read-only polls.

Initial final-build automation attached before the app was ready and received connection refused on the old socket; attachment succeeded after checking the app log, without restarting or resetting state. Earlier exact-payload and UTF-8 tests are not replaced with a visual claim. No full-suite, whole-app race, physical-phone/IME, real runtime or external-writer correctness guarantee. Queue edit is temporary until Save; application exit/restart does not persist the unsaved edit. No live OS notification was generated; its exact navigation method is unit-tested, while second-launch links are native-tested.
