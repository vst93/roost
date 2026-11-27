# Incremental source search — isolated observation

2026-11-28, Linux native mygo v0.10.0, private HOME/XDG,
`/tmp/roost-search-progress-IBn36E`, Xvfb `:122`, discovery allowlist `[]`.
H and J are separate loopback search fixtures, with identical names/session IDs.
No real runtime or credentials used. The run retained three drafts and an unknown
paused/sending/wait queue to check that searching and cancellation do not send.

## Implementation and checks

- `Client.SearchProgress` uses at most four concurrent adapter calls across this
  client (including overlapping queries), and delivers per-source completion on
  its caller. Workers never touch the app UI. Existing aggregate `Search` keeps
  source-sorted batches and returns partial results alongside joined errors.
- Query/mode/source/close/client guards also protect incremental callbacks.
  New results append, deduplicated by source/session/type/event, without moving
  selection. A source completing does not mean its entire history was searched.
- J produced three body hits in ~0.080s while H was delayed 4s. The immediate
  J metadata selection remained on J after H appended. J/message10 could also
  open before H returned, through the existing exact-ID location path.
- Explicit Stop retains five loaded rows (two metadata, three J body hits),
  invalidates all pending callbacks and shows neutral incomplete-result guidance.
  Keyboard Stop and opening J/message10 after stopping were exercised in Chinese.
  Retry performs a new search of the same scope, yielding eight unique rows.
- Early J error while H is slow: safe error and progress coexist; H results append
  later. No provider error marker or URL appears. 520×460 leaves scrollable results
  below fixed progress/Stop/error/Retry controls. Wide and short EN/ZH screenshots
  were read, not just saved; no direction/style redesign was introduced.
- A 25s H delay exercised the existing 20s total deadline: at 20.083s the five
  available rows remained. Retry restored eight; the old late response did not
  append duplicates. This wait was necessary timeout verification, not idle time.
- J-only dispatch did not query H; metadata-only made no additional body queries.
  Switching to metadata while H was pending retained only two cached rows.
  Normal source polling/WS-ticket reads continue; this is not offline mode.
- Unit tests cover serialized completion counters, copy before qualifying adapter
  hits, scope/limit/order, partial error/deadline, pre-cancel, close cancellation,
  and a deliberately uncooperative adapter retaining shared slots across queries.
  App tests cover selection/deduplication/Stop/late intent plus prior scope guards.
- Focused tests and client-only race checks passed (raw `.txt` included), as did
  `go build ./...`, current `git diff --check`, and EN/ZH key parity (469 each).
  Early build cleanup removed the old unused `fmt` import; final review formatted
  only the client fields/constructor touched by this feature, not legacy regions.

## Limits

The shared four-call bound is not unlimited fairness: four hung providers can
occupy every slot until they return. A non-cooperative adapter may continue its
already-started I/O after cancellation, but cannot multiply it through new queries.
A replacement client has its own bound; Close asks old operations to stop and
closes its adapters. No service-side cancellation/lease or global process-wide
limit is claimed. Callbacks must return promptly and run serially on their caller.
The UI keeps its 20s query deadline and 60 hits per source; no pagination, full-text
index, full-history guarantee, real-server acceptance, full race suite or platform
matrix was added. Body order follows source completion, then each provider's order;
previously visible rows/selection are not re-sorted.

The initial implementation's build output was truncated in the carried checkpoint;
this document relies on subsequent explicit successful builds/tests, not that output.
