# Open a reviewed request at its original card — 2026-11-28

## Small follow-up to the received-request overview

The overview previously opened the exact conversation but left many-request users
searching its pending area again. Successful **Open conversation** now also requests
one immediate local card reveal. This supersedes the prior batch's limitation that
Open never locates a specific card; it does not turn Open into an approval.

- `requestReveal` contains a copied `core.Ask`, not only a text/query/row index.
  `shouldRevealRequest` requires the exact current source/session/request snapshot,
  selected original conversation, ordinary reply layout, no terminal and no modal.
- Existing `askCard` uses mygo's `ScrollIntoView(Block: ScrollStart)`. Tall cards start
  at their description, not a danger/approve button. It never calls Focus, sets an
  answer value or changes submission/adapter semantics.
- `View` captures the intent at frame start and expires that same pointer at frame
  end, whether rendered or absent/changed/hidden. A newer intent created by an Open
  later in the frame survives for the next frame. Navigation/settings/reconnect
  discard old intents. No transcript callback, timer, history-match fallback or
  persistent replay is installed.
- Explicit Open retains the existing draft-save and stale-detail guards. Success
  restores the reply area; failure installs no reveal. Same-target Open does not
  reset transcript follow/ListState, editor state or typed answer holders.
- Layout alone changes viewport height; preserving a reading anchor is not a promise
  that a whole historical message stays visible after leaving reading focus.
  Pending cards and transcript remain independently scrollable.

## Tests and isolated native evidence

Private `/tmp/roost-request-reveal-Y3wkmL`, HOME/XDG beneath RUN, discovery `[]`,
Xvfb `:129`, session `request-reveal`, only private H/J Hermes-shaped fixtures.
Initial 17 controlled requests, same request/session IDs across H/J, twelve later
questions in H/h-one, a 60-line H/h-two approval, original three local drafts and
paused/sending/wait unknown queue. No real service/pane, no real credentials.

- Three new tests: exact snapshot/source/session, changed/hidden contexts, frame
  lifetime/new-intent retention, absent-then-returned no late jump; draft failure
  with no reveal and latest Open wins; no editor focus, answer submission, repeated
  intent, follow/ListState or local-state mutation.
- Related Requests, ReadingFocus, Composer, Conversation, FindOptions and
  ShortcutHelp tests pass. Request+reveal-only race, build and current diff check
  pass. EN/ZH 568 unique matching keys; existing Open hint updated bilingually.
- Native EN 520×460 and 1240×820: last request `review-11` visibly opens at its card;
  same-selected and reading-focus return preserve unsent answer; original J/shared
  target remains separate; tall approval reveals its title. No answer field is
  focused. Manual scrolling back to the first request is not immediately reversed.
- Native ZH 520×460: H/h-one history delayed 2200ms; already received last request
  visible after 0.054871s (measured Open→visible snapshot). Manually scroll to first
  card; history completion does not re-reveal. A changed last-request event also
  does not jump. New Review/Open is required to reveal the revised card.
- The answer button of a tall-enough card can remain below the small pending
  viewport after revealing its title. Final wheel screenshot shows its **actual**
  complete button; no activation. This is deliberate independent scrolling, not
  an automatic focus/scroll to approval.
- Same-target Open after finding history message 9 preserves its row/anchor;
  restoring the reply layout shrinks the transcript viewport so initially only its
  header is visible. A separate transcript wheel step makes real message 9 body
  readable (`history-body-wheel-visible-minimum-zh.png`), while the target question's
  answer control is still visible. Screenshots were read; offscreen accessibility
  flags alone are not treated as proof of complete visibility.
- Audit: zero runtime mutations, client WS responses and provider Search. Original
  three drafts/titles/pin and all unknown queue flags/text remain field-identical.
  Typed answer and reveal pointer were not persisted. Ordinary read activity and
  explicit original-conversation loads continue. All owned processes cleaned up.

## Validation corrections and limits

The first auxiliary Answer lookup matched another pending card's identically named
button; subsequent lookup used the revised card's snapshot subtree. Even that
scrollIntoView capture left its disabled button partly clipped, so final wheel
captures are the visibility evidence. The first history-position probe queried
nonexistent `Message 4` (fixture row 4 is a tool), before a list-return read completed.
It was corrected to actual Message 9 after history ready. Neither failed probe is
counted as passed coverage.

No runtime identity lease, guaranteed reveal after a request changes/vanishes,
auto-answer, new send pathway or persistent request navigation. Existing approval
semantics and compact pending viewport are unchanged; long content still needs
scrolling. No real approvals/queue dispatch, full legacy suite/whole-app race,
macOS/Windows/IME, huge inventory performance or server-side cancellation acceptance.
