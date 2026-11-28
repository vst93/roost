# Current-conversation request navigation — 2026-11-28

## Contract

When the current conversation has multiple received requests, a compact menu above
the bounded reply region locates an exact original request card. It does not
answer, focus an answer, switch conversation, read additional history, reconnect,
renew a stale form, persist a request or modify the composer/queue. Zero or one
request does not add a menu row. Normal polling and armed queue scheduling remain
unchanged. Offline retained cards can be located, not presumed pending remotely.

`request_jump.go` uses UI-local state keyed to client and source/session. Menu
openings deep-copy received asks, sort by timestamp/ID, and freeze their positions.
Observed changed/ended rows become permanently stale, disabled with a reason;
returning to original content does not rearm them. Reopen for new snapshots/new
arrivals. Labels include source/session/request ID, truncated prompt title and
stale explanation; the trigger description includes the live received count.
Typed answers and secrets are never accessed. Snapshots cannot guarantee every
transient external change is observed and do not invent a server identity lease.

The choice rechecks client, selection, snapshot, modal, terminal and reading layout,
then uses the existing single-frame request reveal. There is no timer, late history
callback or replay; navigation does not discard/renew stale answer forms. Native
menu keys and bounded scrolling remain; long titles are two-line labels, not full
prompt views. Read the complete prompt and answer separately in the original card.

## Evidence

Four new tests cover exact current-session inventory, deep copies, stable order,
no answer-holder access, zero-request UI, changed-returned/ended/client/context
rejection, actual menu Home/End/Enter/Escape, closure after activation, one-shot
intent, exact unsaved draft/queue/old stale answer retention and EN/ZH literals.
Related request/reveal, clarification/answer-form, reading-focus, composer and guide
regressions pass. Jump/reveal-only race, build, current diff and EN/ZH 583-key parity
pass. This is not full-suite or whole-app race acceptance.

Native run `/tmp/roost-request-jump-lkvL4V`, private HOME/XDG, discovery `[]`, Xvfb
`:132`, automation `request-jump`; private H/J loopback fixtures only. H/h-one has
14 requests, H/h-two a separate long approval, one unlisted request, J/shared the
same ID in an independent source. No real services or credentials accessed.

- English 1240×820 and 520×460: menu includes only H/h-one; Home/End/Enter locates
  first/last card, repeated selection works, Escape closes. Exact multiline
  unsent answer survives navigation/resize; J's single request has no menu and H
  input is not borrowed. A jump never focuses its answer input. Final first/last
  cards and narrow final menu row were visually read.
- Open-menu request replacement disables its old row. Original content returns
  without rearming it. Fresh opening allows navigation but leaves the original
  stale answer form read-only and retaining its value. New request appears only
  after reopening; a cancelled row is disabled and then omitted on reopening.
- Chinese 520×460/wide: long title labels bounded to two lines; keyboard reaches
  last item, explicit wheel exposes the changed last-row reason completely.
  Fresh jump shows stale-form explanation rather than replacing input. F1 closes
  the menu behind the true modal; reading focus hides it. First original card and
  last menu rows are visible in read screenshots.
- HTTP 503: exact retained card still navigable; original choice/answer controls
  disabled, safe diagnosis, no provider error marker exposed. An extra all-cancel
  attempt after H was disconnected was not observed in five seconds. It is NOT
  native zero-request proof; zero is covered by unit and single-request by native.
- Audit: zero runtime mutations, client WS responses, provider Search or answer
  persistence. Original three-session draft/title/pin/queue/paused/sending/wait
  fields unchanged. Ordinary GET polling, explicit overview Open reads, fixture
  restarts and auth ws-ticket traffic are not misreported as navigation reads.
  Owned app/helpers/fixtures/Xvfb identity-checked and cleaned.

## Corrections and scope limits

Initial unit compile used string instead of i18n.Lang; corrected before tests.
Initial native keyboard choice located the card but kept the menu open. Setting
Key after MenuBase.Item construction changed the identity after its internal
click/close bookkeeping. Removing that post-construction key uses the menu's
frozen row order; a closure assertion and final native rerun pass. The pre-fix
screenshot is retained and is not final evidence.

Initial accessible menu labels omitted visual title/stale reason and trigger
count. These are now exposed. Other failed probes were script errors: guessed
question/offline labels, a stale ref during responsive resize, and reopening
before the fixture's reverted frame arrived (correctly staling the fresh snapshot
when it later arrived). Final probes wait for actual layout and a subsequent
received-count change, then recheck. No product text changed to fit guessed labels.

No automatic focus, approval, next-request dispatch, bulk action, new protocol,
core/adapter/transport change, server request completeness or identity lease.
Long cards still require their own scroll; a small window does not show every
field or action at once. No real runtime execution, macOS/Windows/IME, full legacy
suite, very large request list or universal accessibility-platform acceptance.
