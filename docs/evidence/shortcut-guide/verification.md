# Shortcut guide and explicit navigation

2026-11-28, Linux native mygo v0.10.0, Xvfb `:124`, private HOME/XDG under
`/tmp/roost-shortcut-guide-13zYdD`, discovery allowlist `[]`. H/J are separate
loopback fixtures, with three drafts, an uncertain paused/sending/wait queue and
source-isolated local bookmarks. No real source, token, workspace or pane used.

## Shipped behavior

- F1, sidebar title `?`, settings toolbar `?`, and View menu expose a filterable
  local reference. Categories separate navigation, reading/search, and editing.
  Labels/hints/key strings are filterable, case-insensitively; no runtime query
  is dispatched merely by opening/filtering it. No shortcut remapping is added.
- Explicit Open buttons dispatch a small known-ID navigation allowlist: global
  search, drafts, queues, all/current bookmarks, groups, next-needing-attention,
  back/forward, settings and conversation find. Composer Enter, newline, Escape,
  search arrows and numeric sidebar shortcuts are explanation only, not commands.
- Filter Enter/Ctrl+Enter do nothing. Tab to an actual Open button then Enter is
  deliberate activation. Background navigation/send shortcuts are guarded while
  the guide is modal; F1 cannot stack over an existing modal. Existing async
  requests, polling and already-armed queue scheduling are not paused/cancelled.
- Buttons explain no-selection/no-trail/unlisted-target states. Settings exposes
  the reference with navigation disabled, preserving the current unsaved form.
  Old panel actions re-check owner/context; existing top-level transitions clear
  the guide. Back/Forward retain existing source/session and draft-save guards.
- EN/Linux/Windows text uses Ctrl and Alt arrows; macOS text uses Cmd and brackets,
  not Option arrows. macOS and Windows chord descriptions are unit-tested only;
  actual native keyboard observation is Linux.

## Actual checks

1. Open via F1 and visible `?`, filter Shift+D; Enter, Ctrl+Enter, Ctrl+K, Ctrl+1
   and Alt-left did not dispatch or change the background draft/target. History
   and search request counts stayed unchanged while using the reference.
2. Tab/Enter opened Local drafts. Queue/library/group destinations replaced the
   guide, and F1 did not stack on their modal. Search destination opened a fresh
   empty global query rather than running the guide's filter. An explicit needle
   query was then used to visit J/message4; this accounts for the body-search RPCs.
3. Submit-key explanation contains no executable button. Back/Forward returned
   to the exact H/J sessions. Turning private `local.json` into a directory blocked
   Back and kept J's unsaved text. Restoring it let the switch save precisely
   `UNSAVED J GUIDE`; other drafts and unknown-queue fields stayed unchanged.
4. Explicit next-needing-attention, local find and Settings entries were exercised.
   Settings help preserved `UNSAVED GUIDE SOURCE` in an unsaved remote form, disabled
   guide navigation with an explanation, and blocked Ctrl+K. Dismissing help left
   the same form intact; it was never saved to settings or sent to a source.
5. Restart reset guide/filter and window visit trail. At 520×460 without a selected
   conversation, Find was disabled with a reason. Current-bookmarks button opened
   the all-bookmarks inventory, via Tab/Enter. Existing Ctrl+Shift+D still worked.
6. Chinese list was scrolled to its last reference (not merely filtered to it).
   EN/ZH wide/minimum screenshots and focus/empty/disabled states were inspected.
   First-pass full-width Open buttons were visually noisy; second pass uses compact
   right-side actions, giving more space to references without adding footer rows.
   `guide-wide.png` is before this adjustment; `*-final.png` is after.
7. All fixture requests were GET or WS-ticket setup; no runtime sends, approvals,
   creates, terminal controls or queue recovery requests. Unsaved source form did
   not change the two saved sources. Request/local checks are in the JSON audit.

## Corrections and verification scope

The initial translation-filter test expected exactly one match for “全部本地书签”,
but the current-bookmark hint also legitimately contains it; changed the assertion
rather than narrowing a useful filter. Final review removed an obsolete count-format
branch when the needs-navigation entry switched to its stable accessible label.
Automation initially guessed “Next conversation”, “Search conversation” and a
zero-count source-section label; current snapshots showed “Next visited conversation”,
“Search” and “Remote sources”. Those scripts were corrected, not product strings.

Six guide tests cover catalog identity/translation/platform labels, modality and
no-mutation, settings retention, availability/actions, draft failure, F1/Escape,
filter Enter, changed context and stale ownership. These plus touched bookmark,
search scope, navigation and composer checks passed. Guide-only app race checks
passed. Build and current diff checks passed; EN/ZH each have 518 unique keys with
matching sets. Literal and dynamic guide translation references were checked.

No full historical suite, broad app race, platform matrix, real runtime, actual
macOS/Windows menu-key dispatch or IME was claimed. Native system Edit/Quit roles
are unchanged. This is a local guide and safe navigation hub, not an arbitrary
command executor or an exhaustive manual for every operating-system editor key.
