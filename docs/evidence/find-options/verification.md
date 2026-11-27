# Loaded-history find options

2026-11-28, Linux/mygo v0.10.0, isolated HOME/XDG at
`/tmp/roost-find-options-pE3pJg`, Xvfb `:126`, discovery allowlist `[]`.
Two private loopback Hermes-shaped fixtures H/J share names/session IDs. No real
runtime, credentials, terminal or private agent database was accessed.

## Implemented behavior

The existing Ctrl/Cmd+F bar gains an explicit scope selector and Match case checkbox.
Default is all loaded history entries, case-insensitive. User/assistant scopes use
both EventMessage and the exact Role; tools/reasoning use EventKind, not guessed
text or role. All includes notices/errors as well. It matches literal substrings
in text/title/tool name, counts each entry once, trims the query as before, and
never searches the separate live preview. No regex, whole-word or per-occurrence
highlight/navigation is implied. Case folding uses Go's Unicode ToLower, not locale
collation, accent stripping, normalization or full multi-code-point case folding.

Options are window navigation state. They do not hide transcript rows, fetch
history, send, save, resume following or automatically scroll/unfold. Changing
options clears the current marker and pending global-result jump; a fresh Enter or
arrow is required. History refresh preserves selected matching ID without repeating
a jump. Closing find, switching conversation and opening a global result reset the
options; exact-ID search-result navigation and missing-ID text fallback remain.

A second compact native row keeps the field, count, arrows and exit usable at
520×460. Scope uses a bounded native popup with keyboard navigation and localized
accessible value; Match case uses a checkbox. No new shortcut overrides text keys.
Normal polling/history refresh and already armed queue behavior continue; find is
not a modal pause or offline mode.

## Checks and observations

- Four new app tests: all four scopes, once-per-entry count, case, Unicode and
  literal punctuation; tool name; invalid/closed scope; preview exclusion;
  source-bound draft/unknown queue untouched; options never alter ListState;
  first/reverse/wrap navigation expands tool/reasoning; snapshot reindex preserves
  ID; pending result invalidation; exact ID, semantic ID and text fallback defaults;
  EN/ZH labels and accessible enum names. Pure App tests have no client/network.
- Focused find/palette/bookmark/composer/conversation/guide regressions pass.
  New-find-only app race passes; `go build ./...` and current diff check pass.
  EN/ZH each have 534 unique matching keys, find literal references checked.
- Native mixed history has one user message containing three occurrences, one
  assistant message with lowercase needle and 中文 ÉCOLE, folded reasoning and
  tool entries with uppercase Needle, and a system notice with NEEDLE. All finds
  five entries; case-sensitive needle finds two; tools scope finds two or zero
  depending on case. A tool-name query finds ReadFile without relying on its body.
- Enter and Shift+Enter wrap; tool/reasoning matches expand on explicit navigation.
  Literal `[a.*]` is not regex; école lowercases matching ÉCOLE, while Match case
  distinguishes them. Chinese query finds the assistant entry.
- EN/ZH wide and 520×460 screenshots read. At minimum height, queued work leaves a
  very small transcript viewport; scrolling/scrollIntoView can reveal the matching
  body while keeping pending state and composer accessible. This does not promise
  the full expanded tool body is visible immediately; it remains independently
  scrollable, and the screenshot shows actual tool lines after scrolling.
- Escape closes a scope popup first, then the find bar; closing find retains the
  historical reading position. Reopening and moving H→J with the same session ID
  resets options and preserves each draft. F1 guide modal Enter/Ctrl+Enter does not
  submit the background draft. Ctrl+Enter in find navigates, not sends.
- Global semantic result locates ID7 even without query text and restores default
  options. Opening a delayed J/4 result then choosing User messages clears pending
  navigation; after load there is one match but no automatic marker/jump. Fresh
  Enter works. HTTP503 on explicit history refresh retains scoped cached matches
  and safe error text; the private provider marker is not rendered.
- Native local-only find actions added no provider Search requests. Ordinary polls
  and history reads still appear, and explicit global search/open/Refresh legitimately
  issue requests. Audit records only GET and WS-ticket POST; zero runtime mutations.
  Original H/J drafts, local titles, pin and paused/sending/wait uncertainty remain.

## Iteration notes and limits

The first native scope value exposed numeric enum 0..3 to accessibility even though
visible text was localized. A String method now supplies localized scope values;
final EN/ZH snapshots verify it. English counts were made `Matching entries: N` to
avoid singular grammar errors. Guide text states normal refresh continues.

Scripts initially assumed custom Select children appeared separately in the tree,
guessed Chinese metadata/empty-result labels, and looked for a virtualized J row
outside the viewport. Correct labels were read from snapshots; explicit J search
scope made the row reachable. A resize invalidated a ref; a new snapshot supplied
the current one. These are script corrections, not successful checks on the failed
attempts. Pre-refinement snapshots remain only where they document tested behavior;
final scope values/count grammar are in final EN and Chinese snapshots.

No new adapter/core/transport protocol, persistent index or storage format. Scope
classification depends on existing adapter event mapping; it is not inferred author
identity. Not full historical coverage or per-occurrence highlighting. No real
service, full legacy suite, whole-app race, macOS/Windows/IME or huge-history
performance acceptance. The smallest-height pending queue layout remains dense;
no broad composer redesign was included in this change.
