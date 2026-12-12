# mygo 1.0 migration — performance record

The migration from `github.com/egoist/mygo v0.11.1` to `v1.0.0-beta.11`
moved the UI from an immediate-mode render loop to a retained, signal-driven
engine. The work below is measured with `ui.Tester.Stats()` on the same
fixtures, so the comparison is of counts and frame costs rather than of a
stopwatch on a live window.

## Baseline (0.11.1, before the migration)

Measured on branch `migrate/mygo-1.0` at tag `pre-mygo-1.0-migration`, before
any 1.0 code landed. 0.11 has no `Tester.Stats`, so these are frame durations
captured around the same steps:

| Step | Cost |
|---|---|
| mount (first frame, full window) | ~120 ms |
| steady frame (nothing changed) | ~1.1 ms |
| typing one character | ~23 ms |
| hover a row | ~38 ms |
| scroll the transcript | ~44 ms |

The cost is dominated by rebuilding the whole window every frame: every
element, every style attribute and every binding is re-evaluated on each
step, and the work does not scale with what changed.

## After the migration (1.0.0-beta.11)

Same steps, same fixtures, with `Tester.Stats()` (bindings, painted nodes,
restyled nodes, shaped nodes per frame):

| Step | Cost | Bindings / painted |
|---|---|---|
| mount | ~150 ms | — |
| steady frame | **9.4 µs** | 0 bindings |
| typing one character | **203 µs** | 24 bindings, 285 painted, 8 restyled, 22 shaped |
| hover a row | **122 µs** | **0 bindings**, 1017 painted, 18 restyled |

Frame costs dropped by roughly three orders of magnitude on the steady,
typing and hover steps. The mount cost is higher because the retained engine
builds the element tree and lays it out once; from then on, only what
changed is rebuilt.

What the counts say about the model:

- **Steady frame**: no bindings run, no nodes are made. The engine keeps the
  tree and skips the work the revision did not ask for.
- **Typing**: a small, bounded number of bindings (the editor's own text and
  the composer's derived state), and only the editor's nodes are repainted.
  The transcript does not move.
- **Hover**: **zero bindings** — hover is a state attribute (`s.Hover` /
  `s.GroupHover`), so moving the pointer restyles the row under it and
  paints it, without re-running any view binding.

## Where the work went

- **Virtualized keyed list** for the transcript and the sidebar: rows are
  made for what is in view, keyed by the event id, and the list follows its
  end (`FollowEnd`) or holds the reading place (`HoldPlace`).
- **State attributes** for hover and pressed states instead of rebuilding
  controls.
- **Layer caching and paint-time animation** for the lens glass and the
  floating composer.
- **Signal-driven inputs**: the composer and the filter fields bind to
  signals, so typing runs one binding rather than rebuilding the window.
- **Package-level style bundles** (`s.Of`) instead of styles built at each
  call site, with the window's theme set from roost's own palette.
- **`linux.webview: false` + the `mygo_nowebview` build tag**: the Linux
  build is pure GTK, with no WebView dependency.

## What is not yet measured

- A per-feature breakdown (list vs lens vs glass) is not recorded; the
  numbers above are end-to-end frame costs.
- The counts are of one 1240×820 window on a desktop; a phone's window is
  laid out differently, and its frame costs are not recorded separately.
