# Pinned-only conversation filter — 2026-11-28

The sidebar adds a native Pinned only checkbox on the same row as Has draft.
It intersects existing source, local group, status, text and draft conditions,
using the existing source/session-local pin projection. It changes neither selected
conversation, current composer, runtime, grouping nor sorting. Clear filters clears
the checkbox, not stored pins. Next needs attention still examines all sessions and
uses the existing draft-safe navigation after clearing filters. Short-window
collapsed extra-filter count includes pin; hiding controls does not deactivate it.
Filter state remains window-only; pins retain their existing persistence.

## Verification

Three new tests cover same-ID source isolation, Needs priority, combined conditions
including unread/ungrouped, empty results, no editor/store/runtime mutation, reset,
native checkbox Space behavior, short-window collapsed count, next-needs escape,
successful pin/unpin, failed unpin persistence and EN/ZH literals. Related group,
title, navigation, composer, requests and view regressions pass. Filter-only race,
build and current diff checks pass. EN/ZH have 584 matching unique keys. No core,
adapter, transport, storage format or dependency change.

Native private `/tmp/roost-pinned-filter-0Xj755`, HOME/XDG isolation, discovery `[]`,
Xvfb `:133`, automation `pinned-filter`; H/J loopback fixtures only. H/h-two pinned
with original draft/uncertain paused queue; J/h-one pinned with empty draft; H/h-one
unpinned with a received request and preserved draft. Same source names and session
IDs, independent local titles. Local Review group contains the two pinned sessions.

- EN 1240×820: pin shows two rows, draft restricts to H/h-two, group keeps it, J
  source makes no matches while H/h-one editor/draft remains unchanged. Clear
  restores four listed sessions. Text query narrows pinned J; next-needs from J
  reaches unpinned H/h-one and clears filters. No implicit answer/send.
- ZH 520×460 and wide: restart resets window filter and retains stored pins. Space
  toggles pin checkbox. Pin+draft+nonmatching text shows collapsed count 3 and
  clear recovery. Next-needs opens unpinned H/h-one with exact original draft.
- Minimum height with extra filters expanded leaves a very small list viewport.
  Early expanded screenshots prove controls, not row visibility. Collapse extra
  filters then wheel the independent sidebar; final
  `pinned-last-visible-minimum-zh.png` shows the full J pinned row. Key screenshots
  were actually read; no claim that all filters and rows fit simultaneously.
- Audit: zero runtime mutations, client WS responses or provider Search. Original
  three sessions' draft/title/pin/queue/paused/sending/wait semantic values remain
  unchanged. J's explicitly seeded empty draft is omitted by the existing JSON
  omitempty on normal persistence; decoded empty value is unchanged. No nonempty
  draft was lost. All owned app/helpers/fixtures/Xvfb were identity-checked and
  cleaned up.

## Corrections and limits

The first native script guessed Filter sources instead of the actual Filter by
source. A Select press did not give its trigger the expected keyboard focus; the
corrected script focuses the trigger, opens with Down and explicitly commits.
A context probe initially compared an ASCII-escaped middle dot to visible Unicode;
correcting it still did not complete the native unpin action. Persisted pins stayed
unchanged. Do not claim that native unpin passed: successful/failed pin-save and
result updates are exercised by the deterministic new unit test. No extended
context-menu debugging was needed for this read-only filter change.

Short-window expanded-list crowding is a pre-existing layout limitation, not
claimed solved by this batch; collapse restores space. No automatic fallback to
all rows when filters match nothing. Pin filtering does not mean hiding all
unavailable targets from other local inventories. No full legacy suite, whole-app
race, real runtime, macOS/Windows or IME acceptance.
