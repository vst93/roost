# Active sidebar filters and recovery — 2026-11-28

Active source/group/query/status/draft/pin filters now expose matching / locally
listed counts and a single Clear action whether results are empty or not. Short
windows reuse the More filters row; wide windows hide the summary when inactive.
Only a currently selected, still-listed conversation excluded by these filters gets
the explanatory notice. Missing inventory, closed conversation or bucket collapse
is not mislabeled as a filter mismatch.

Counts use one local view projection before and after filtering. Collapsed matches
still count; these are not on-screen virtual rows, successful source coverage or
complete server totals. Existing filter reset changes only filters and sidebar
scroll offset. No source/session switch, draft/pin/queue change, store write,
auto-expansion, transcript scroll/read, reconnect or send. No format/protocol change.

## Tests and actual native observations

Four new tests cover all active conditions and whitespace query, current source/
session identity, zero/missing/closed/collapsed cases, read-only Clear during local
write failure, retained exact unsaved text and queue/reading/collapse state, query
focus and Undo across status changes, compact controls and EN/ZH strings. Related
pinned/group/title/navigation/composer/view regressions pass; summary+pin-only race,
build and current diff pass. EN/ZH contain 587 matching unique keys. Not full-suite
or whole-app race acceptance.

Private `/tmp/roost-filter-status-iNY8iM`, private HOME/XDG, discovery `[]`, Xvfb
`:134`, automation `filter-status`, H/J private loopback fixtures. No real services
or credentials. Same-name sources, H/h-two pinned draft+unknown queue, J/h-one
pinned without draft, unpinned H/h-one current draft+received request.

- EN wide: pinned 2/4 leaves H current and explains exclusion; direct Clear works
  while matches exist. Query remains the same native editor ID and keeps focus/
  Undo through summary appearance/disappearance. Matching H suppresses exclusion.
  Collapsing Recent keeps 2/4; Clear restores filters but preserves that collapse.
  Source+group+pin+draft produces 0/4 with a single Clear, retaining exact H draft.
- EN minimum: collapsed controls show 2/4 and keyboard-focusable Clear without
  reopening filters; Enter activates only Clear. Returning to session-list view
  does not call the retained target filtered-out when no conversation is open.
- ZH 520×460, 1240×820 and short-wide 1240×460: compact row and current notice fit
  the 288px sidebar. Zero results have one Clear, not duplicate empty-state action.
  Restart has no persisted filter status. Turning local.json into a directory
  in the private run does not prevent Clear; exact input/target remain, and the
  run's own original file is restored. Key screenshots were read.
- Audit: zero runtime mutations/client WS answers/provider Search. Original three
  sessions' draft/title/pin/queue/paused/sending/wait semantic values unchanged.
  Normal polling and explicit session-open history requests remain. All owned
  app/helpers/fixtures/Xvfb stopped after cmdline/private HOME/XDG identity checks.

## Correction and limits

Initial pin regression failed `keyboard toggle failed`: dynamic sibling insertion
of current-excluded text moved the identity of later filter controls. Fixed by a
single stable-key summary Column retained Hidden when inactive. Both the existing
Space test and new query-focus/Undo test pass; native query ID verified unchanged.
This failed initial probe is recorded, not passed coverage.

Short-window expanded filters still leave limited row space; collapse restores
space. No claim to keep every row/control simultaneously visible, auto-unfold
buckets, watch external writers, enumerate every server session, or validate real
runtime/macOS/Windows/IME/full legacy suite.
