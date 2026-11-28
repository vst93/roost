# Local inventory filter status — 2026-11-28

## Behavior

Draft and queue inventories now show matched/total status plus a single Clear filter action whenever their query is nonempty. Queue heading counts remain the full local inventory instead of shrinking with the query. Queue filtering still returns whole matching conversations: the message count explicitly says **containing**, not that every message individually matched or is on screen. Draft inventory continues to treat the current in-memory composer as authoritative, including an unsaved/empty value.

Each frame builds one inventory then filters it without mutating the original slice. The summary row has a stable key and stays constructed/Hidden when inactive, preserving the query editor and subsequent list identity. Clear only resets the window query and displays the already-read full list; it does not write, pause/resume, switch conversation, reset sidebar filters or reconnect. Detail/back keeps the query. Whitespace queries use the existing trim/case-insensitive matching behavior; Clear can still remove them.

Empty local inventory now has its own wording, separate from a nonempty inventory with no matches. Unreadable local data is never represented as a complete zero inventory: drafts retain the current-editor-only header and recovery warning; queues stay unavailable. No store schema, runtime API, send semantics or dependency changes.

## Verification

- Four new test groups: full local counts/current composer/cross-source identity/whole-queue semantics/nonmutating filters; Clear under a failed-write path preserving all local state/selection/composer/client/sidebar and following mode; typing/Undo and detail/back query retention; empty vs sealed inventory and bilingual strings.
- Related drafts/queue overview/queue editor/recovery/sidebar status tests passed with `-tags=e2e`; new-test-only race passed. Final duplicate-label removal retested. `go build ./...` and `git diff --check` passed. EN/ZH: 605 unique matching keys.
- Private HOME/XDG, Xvfb :136, zero configured sources and empty e2e discovery allowlist. No runtime endpoint was configured or probed. The native fixture contains 3 local drafts, 3 queues/4 messages with duplicate session IDs across H/J, an unavailable source, an uncertain queue and an armed unavailable queue.
- EN1240×820: matched/no-match, full totals, draft and queue detail/back, query native typing and Undo; queue match includes the other nonmatching message in the matching queue. Both Clear actions worked while local.json was a directory, leaving the fixture unchanged. ZH520×460: matched/no-match/clear, restored inventories after restart, visible summary/actions. Final full local.json semantic equality confirmed every original payload/flag/title/draft unchanged.
- Native sealed-file restart: EN520×460 drafts show current-editor-only scope, no false complete count, and Clear; queue shows unreadable/recovery, not empty. The invalid file remained unchanged. Restored only the isolated fixture backup after app shutdown. Screenshots were opened, including final sealed-polish image. Owned processes were identity-checked and stopped.

## Corrections and limits

The initial diagnosis overclaimed missing no-match wording: it already existed. The actual additions are full-inventory context, Clear and distinct genuinely-empty wording. A test initially compared entire ListState values across View frames; runtime layout legitimately populates internal state and function fields cannot be deep-equal. The assertion now checks relevant app state/following mode, and native payload checks remain independent. This is not a promise that every virtual-list internal field stays byte-identical.

The first script guessed “Back to drafts”; the actual label is “All drafts”, corrected using a fresh snapshot. One screenshot named `queue-zero-minimum-en` was captured before resize settled and is actually wide; it is not included as narrow evidence. Chinese settled screenshots and sealed English narrow screenshots provide that evidence. Final sealed view removes a redundant repeated “Current editor only” summary label; the header already supplies that scope.

No full legacy suite, whole-app race, Android/IME/physical-phone or huge-inventory performance certification. No new network audit against a live service: this run intentionally has no runtime sources. Current preview .3 predates this filter-status batch; it is not silently repackaged under the same version.
