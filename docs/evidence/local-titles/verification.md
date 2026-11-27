# Source-isolated local conversation titles

2026-11-28, native Linux/mygo v0.10.0, isolated HOME/XDG
`/tmp/roost-local-title-pENeIh`, Xvfb `:125`, discovery allowlist `[]`, two private
loopback H/J fixtures sharing names and session IDs. No real service or credentials.

## Scope

A local display title lives in roost's `local.json`, not in the runtime. A session
row context menu or F1 guide opens the editor; the latter requires a selected
conversation. The editor shows source/session identity, runtime title and local
field. Empty restores runtime display, but reset only edits the field: explicit
Save commits, Cancel/Escape does not. Enter inside the input does not save or send;
Tab to Save then Enter is intentional activation. Source/session keys, model title,
activity time, Needs-you priority, pin order, drafts and queues are not renamed.

Title validation accepts empty or <=64 Unicode code points, trims surrounding
space, and rejects control/newline/paragraph-separator/invalid UTF-8 input.
`Local.SetTitle` compares the originally opened title under the same persistence
lock; a conflict never writes. After observing a conflict the panel stays stale.
Failure retains the old file/memory and editable input. Sealed local data refuses
updates and does not show its unavailable titles as authoritative values.

The same local title projects into sidebar/header, search result labels, draft and
queue inventories, bookmark lists, group manager, copy-title and notification body.
Sidebar/global metadata filters retain both runtime and local names. Local saved
inventories can still use aliases when the runtime/source is no longer listed.
Runtime state and authoritative transcripts remain unchanged.

## Native observation

- H/h-two `Held work`, H/h-one `Atlas review`, J/h-one `J research` saved separately;
  no extra history/search requests came from editing. H/J drafts and unknown queue
  were seeded and compared after each test sequence.
- Global metadata query by alias finds only H; original `Needle research` finds H
  and J with their respective display titles. Draft/queue/bookmark filters show the
  same identity and name. Runtime history message IDs/text were unchanged.
- 65-character input failed validation. Making private `local.json` a directory
  produced save failure without changing the alias or draft. Reset+Cancel kept the
  alias; Reset+Save removed it; a later explicit save restored the override.
- Restart retained aliases. The Chinese native context menu edited an unselected
  H/h-one without switching the selected H/h-two or its composer. Sidebar alias and
  original-title filters both worked. 64 Chinese code points saved via Tab/Enter;
  the 520×460 title truncates visually without displacing source identity/actions.
- Chinese final H alias `最终复核`, J alias `J research`, and H/h-two `Held work`
  survived restart. Temporarily removing H configuration left its labels searchable
  in local draft/queue/bookmark inventories, with unavailable-target guidance.
- A malformed private local file disabled Save/Reset with a safe explanation;
  input/Enter could not overwrite it, and no private raw marker appeared. Restoring
  our own fixture copy and restarting recovered exact titles, drafts and queue.
- Final editor key uses fixed source/session identity, not mutable form data.
  A final native check observed the same field ref before/after editing, Ctrl+Z
  restored the opened value, and explicit Save kept that restored value.
- Screenshots read: editor, renamed history, failed/invalid saves, native context
  target, long Chinese title, unlisted saved alias, sealed store, final restart.
  Requests were GET/WS-ticket only; no rename protocol, send, approval or create.

## Corrections and test evidence

The initial script guessed draft/queue filter labels; snapshots supplied the real
accessibility names. The native context-menu probe initially used window-relative
coordinates as screen coordinates (window origin 80,90), opening J/h-two instead
of H/h-one. Identity was checked before editing; it was cancelled, never saved.
After adding the window origin, the intended H/h-one context target was verified.
One startup F1 attempt raced automatic initial selection and its guide was cleared;
readiness was checked and the action retried. A shortcut token in a verification
command did not open its panel; the explicit key chord was then sent and checked.
These script/readiness issues are not evidence of runtime renaming or misdelivery.

Five storage tests cover validation, restart/isolation, failed writes, concurrent
compare-and-set, malformed-load sealing and explicit recovery keeping titles plus
paused uncertainty. One pure-view test checks original domain data, priority and
runtime-title fallback. Three app tests cover filters/panels, failed/stale/closed
intent and modal keys; focused related local/composer/bookmark/navigation/search/
guide/draft/queue checks pass. New-title-only store/view/app race checks pass.
Build/current diff checks pass; EN/ZH each have 528 unique matching keys.

## Limits

This is not a server rename, filesystem rename, title sync or source identity lease.
The editor opens only listed source/session keys; a cached alias is not proof that a
reused endpoint/session key still represents the same remote conversation. Normal
polling/in-flight work continues. Alias input, panel and filters are window state;
only saved titles persist. Old versions with strict unknown-field rejection may
seal `local.json` after seeing the new `title` field; no downgrade compatibility is
promised, and no automatic removal/migration is performed. Recovery is not an
external-writer monitor or backup finder. No full suite, whole-app race, platform
matrix, real service, notification/clipboard platform acceptance or IME is claimed.
