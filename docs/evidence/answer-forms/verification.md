# Version-bound answer forms — 2026-11-28

## Defect and bounded correction

The previous application checked only source/request ID before answering. If the
runtime replaced that ID's prompt/session/choices, existing holders could silently
become answers to the replacement. A late successful application callback also
unconditionally applied AskDone for that ID. This batch protects the **locally
observed** version without changing core, adapters, transport or runtime protocols.

- `internal/app/answer_forms.go`: each rendered request owns a deep-copied Ask
  snapshot. Changes (including session, timestamp, question/choice or secret kind)
  permanently mark the form stale. Old prompt and old inputs stay together,
  read-only; choice/Answer actions are disabled. Ordinary input can be selected and
  copied through native controls. Secret inputs remain password-masked, not exported.
- A compact Review current request action asks confirmation before discarding old
  inputs, including secrets. Cancel preserves them. Confirm binds the latest exact
  snapshot to a new form/editor identity, with empty holders/undo history; no
  implicit migration or answer. The same render pass stops building the old form
  after replacement so it cannot recreate cleared holders.
- Newly confirmed Review uses the already verified one-frame request reveal to
  start at the new prompt. It does not focus an input/approve button. Long forms
  remain in the bounded, independently scrollable pending area.
- App submission requires the selected exact conversation, no modal/reading focus,
  matching live request and non-stale form. Busy protection remains. A stale or
  replaced owner/client cannot label/clear a new form on completion; even an
  observed change followed by identical original content stays stale.
- `internal/client/answers.go`: AskMatches and AnswerCurrent reject an already
  observed mismatch, closed client, cancelled context, disconnected source or
  missing approval capability before the existing adapter method. It is called
  once, with no retry, fallback or new send channel. Existing Answer API remains.
- CompleteAnswer compares and folds AskDone in one client lock using the original
  notice-update path. Concurrent replacement is not deleted. Deferred UI AskDone
  callbacks retain—but conservatively stale—a still-present same-ID form instead
  of deleting its input. A genuine ended request clears its holders as before.
- Failure UI no longer renders raw provider errors; generic unconfirmed-result text
  retains the input and asks the user to check the original runtime before retrying.
  Changing forms cannot cancel an answer that already entered transport; Review is
  disabled while that old application answer is in flight.

## Tests

Three new client tests cover all snapshot dimensions/pre-cancel/offline/capability/
closed guards, exact adapter invocation, delayed response with newer same-ID request,
source isolation, matching-only completion/status updates and 100 concurrent
completion/replacement pairs.

Five new app tests cover deep snapshots, readonly original inputs, same-content
return remaining stale, confirmation/busy/owner gates, source and session isolation,
secret-holder reset, late success/error/client and queued AskDone isolation, generic
error text, translations, and real UI confirmation not rebuilding old holders.
Related request/reveal/focus/composer/navigation/guide/closed-client tests pass.
Answer-only client+app race, build, current diff and EN/ZH 575-key parity/literal
references pass. This is not full-suite or whole-app race acceptance.

## Native observation

Private `/tmp/roost-answer-forms-xttpd1`; isolated HOME/XDG, discovery `[]`, Xvfb
`:130`, automation `answer-forms`, private H/J Hermes-shaped fixtures only. Original
three conversation drafts, local titles, pin and uncertain paused/sending/wait queue
seeded independently. Same source/request/session IDs across H/J; free-text clarify
and a generated secret-input prompt, no real credential or real runtime.

- EN 1240×820: type independent H/J answers; revise H using appended server frame.
  Old H prompt/value remains readonly and retains the same native input ID. Typing,
  Enter and Ctrl+Enter there neither edits nor answers. Explicit native copy matches
  the old text. J remains current and retains its own value.
- Cancel replacement preserves old text. Replaying original text never re-arms it.
  Confirm replacement opens an empty editor with a new native ID; Ctrl+Z cannot
  resurrect discarded input. A subsequent focus-hidden update still stales before
  restoring the answer area. Generated secret text is masked in accessibility and
  screenshots; confirmed replacement has no value.
- ZH 520×460: changed banner/identity, readonly old input, discard confirmation,
  cancel/keyboard-confirm, new prompt start and long prompt/input all observed.
  Old/new input and confirmation are separately scrollable; not all controls fit
  at once. Screenshots were read. New prompt start was added after first captures
  showed replacement preserving an old offset with its title clipped.
- Overview Open only returns to a stale form; it does not discard it. F1 modal
  Enter/Ctrl+Enter does not submit background answers. H cancellation leaves J;
  reissued H gets empty new inputs. Restart does not restore any answer input.
- **Exactly one explicit fixture answer**: J/shared, clarify field `branch`, generated
  value `ISOLATED EXPLICIT J ANSWER`. Native Answer action sends one WS result and
  retires J locally. H's same-ID current request remains. No H answer, secret
  response, extra WS write, retry, alternate channel, create, interrupt or send.
  Socket write is not proof of real runtime execution or exactly-once delivery.
- In-flight replacement/result and busy/error combinations use deterministic unit
  fixtures, not a falsely claimed native delayed-approval test. Native tests cover
  actual request changes, stale inputs, explicit fresh answer and source isolation.
- Final audit: all original draft/title/pin/queue fields preserved across three
  stored sessions, zero persisted answer/form state, zero provider Search. All
  owned app/helpers/H/J/Xvfb processes removed after identity checks.

## Corrections and limitations

Initial startup assumed a particular draft would be auto-selected; asynchronous
source arrival selected J/h-two instead. Revised scripts wait for actual Message
editor, then explicitly navigate by exact request. A later restart retained narrow
geometry, so waiting for the wide sidebar's requests label also failed; changed to
wait for the editor. Failed follow-on probe did not submit anything. Both failures
were fixture/navigation assumptions, not passed coverage.

The full-width Review action was reduced to a compact button, old form badge now
says Previous request, and identity includes request ID. Input keys explicitly name
field IDs; editor identity belongs to the form, not its mutable flags. Final EN
observations rerun on the last binary; final ZH screenshots include the prompt-start
refinement. A final conservative queued-AskDone stale guard is exercised by tests.

Snapshot equality is conservative: an adapter that repeats an otherwise identical
request with a different timestamp requires Review again. No new server generation
or identity lease is invented. A runtime/adapter can change after the local preflight
check, and wire cancellation with only a request ID cannot be versioned by this UI.
No claim of remote atomicity, transport cancellation or secure memory erasure.
Inputs are memory-only; actual cancellation/reconnect/exit clears them, and hard
termination cannot preserve them. Current protocol/adapter answer semantics remain
unchanged. Real runtime, multi-platform/IME, full historical suite, huge lists and
provider acknowledgement behavior were not accepted by these fixtures.
