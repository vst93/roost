# Global saved-bookmark library

2026-11-28, private HOME/XDG `/tmp/roost-bookmark-library-FIkiqg`, Xvfb `:123`,
mygo v0.10.0 native Linux, discovery allowlist `[]`, separate H/J loopback fixtures.
No real service or token used. D is disabled, `removed/old` and `H/missing` are
unlisted, and H/J share source names and session IDs. Initial data: 22 bookmarks,
three drafts and an uncertain paused/sending/wait queue.

## Actual observation

- Sidebar footer ☆ and View menu expose All local bookmarks. Per-session ☆ /
  Ctrl+Shift+B retains the existing path, with All local bookmarks inside; without
  a selected conversation the shortcut opens the inventory directly.
- The list includes all 22 references, newest saved first, with source/session/ID
  visible. Filtering and reviewing saved labels did not add history reads; no
  `/api/sessions/search` was recorded. Normal connection polling is not stopped.
- The removed reference remains reviewable with Open disabled and explanation.
  Reviewing J/4 did not fetch; explicit Open fetched its 1.4s delayed snapshot,
  kept the review panel and required another explicit Go. Go located J/4, never
  same-ID H. Opening H/18 saved J's explicitly edited draft first.
- Making private `local.json` a directory blocked opening H and retained J's
  unsaved editor plus the review. Restoring it allowed the switch and saved exactly
  `UNSAVED J BLOCKED`; H drafts and uncertain queue fields remained unchanged.
- Minimum 520×460 list end was scrolled into view and keyboard-focused/activated
  (H/message1). Chinese long-label review and confirmation remain scrollable;
  title/exit, identity and recovery controls stay visible. Footer entry did not
  add a new row or squeeze the existing search button.
- Only one confirmed removal (`removed/old` message4) was performed. A directory
  replacing private `bookmarks.json` caused safe failure; retry after restore
  removed just that reference. J/4 and H/4 stayed intact. Restart retained 21.
  Cancel on a disabled source's long-label confirmation did not alter the file.
- H's loaded history was changed to ID7 with the same label as saved H/4. Go
  refused; Refresh read a restored snapshot but did not navigate until a fresh Go.
  Closing a panel during delayed J Open did not later install a bookmark jump.
- Enter/Ctrl+Enter within the global filter did not submit the background draft.
  All 21 references remained available after restarting with no configured source.
- Broken private bookmarks file showed unreadable, not zero saved references; its
  original marker was neither displayed nor overwritten. Repair was tested by
  restoring the user's own fixture copy and restarting, not by automatic recovery.
- Screenshots were read: wide/short EN/ZH, last item, missing ID, unreadable, no
  sources, final cancel, failed save. One initial screenshot caught a real missing
  translation key (`action.cancel`); changed to existing `settings.cancel`, rebuilt
  and verified final English/Chinese Cancel. `remove-failed-minimum.png` is the
  pre-fix failure evidence; `confirm-minimum-final.png` is the final button wording.

## Corrections and checks

The initial unit fixture populated live source kinds but not settings, so the
bookmark source lookup correctly rejected an unsupported kind. After storing the
fixture source config, a test-only nil `stop` call was replaced with an explicitly
cancelled headless context; synthetic snapshots no longer race asynchronous load.
Native windows verify real asynchronous reads. A few automation assertions guessed
old action text (e.g. `Bookmarked message 4` vs `Bookmarked message · 4`, “前往” vs
“转到”, “仅刷新” vs “只刷新”); current accessibility snapshots were used to correct
those checks, without changing product labels to satisfy the scripts.

Focused store/app tests, bookmark-store race and new library-only app race passed;
raw output included. Build/current diff checks passed. EN/ZH each have 482 unique
keys and referenced literal UI keys in the two bookmark files were checked.
Final source review also rejects old panel/mode/event actions after switching out
of a detail. Only GET and WS-ticket requests occurred; no sends, approvals, creates
or runtime control. `request-and-state-audit.json` records request/state checks.

## Limits

This is a local inventory of saved references, not full-message storage or search.
Excerpt filters are literal/case-insensitive over saved labels and cached identity;
labels may be old/truncated and cannot establish message identity. Definitions
persist; query, detail, scroll and panel state are window-only. Only the existing
Hermes unique positive canonical row IDs may locate history. Missing or ambiguous
IDs never get text fallback; unavailable targets do not reconnect/create/retarget.
No bulk remove, automatic jump, cross-device sync, new protocol or service identity
lease was added. Broken bookmarks still need user repair/restart; this feature does
not implement a recovery writer, live file monitor or external backup finder.
No full historical suite, real runtime, platform matrix or huge-library benchmark
was claimed. Deletion confirmation is new on library details; existing row-star
and in-conversation list removal retain their previous one-action behavior.
