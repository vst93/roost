package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/proto"
)

// The approvals panel is the client's half of docs/M7-H2.md: the hub has been
// able to list what the agent is blocked on and answer it since that milestone,
// and `roostd approvals` / `roostd approve` are the CLI's half. Until this file
// the window could only watch a blocked agent: the whole point of a remote
// client — unblocking a turn from the phone — was a terminal away.
//
// Three facts shape it:
//
//   - the request lives only in the hub's memory (the adapter's pending map), so
//     the list is read, never cached across a switch: what the panel shows is
//     what the hub says right now;
//   - answering is a write, and D0 rule 6 says roost only writes when the user
//     says so: nothing here answers by itself, and no default choice is ever
//     pre-selected;
//   - a request roost cannot answer (a vault.*/GUI bridge, or a clarify over a
//     channel that cannot carry free text) is shown as a fact with the id, not
//     as a button that would silently deny it. A sudo/secret prompt is answered
//     here with a masked field (M58-H30): its wire shape is one string.

const (
	// approvalsTitle is the panel's one heading. It says the state, not the
	// feature: the agent is blocked *on the person*, which is the whole reason
	// the panel is on screen.
	approvalsTitle = "Waiting for you"

	// approvalCannotAnswer is what a request with nothing to answer says instead
	// of controls. `roostd approve` cannot answer those either, so pointing at
	// the CLI here would be a lie.
	approvalCannotAnswer = "roost cannot answer this one — open the agent's own window."

	// approvalValuePlaceholder names the masked box a sudo/secret prompt gets. It
	// is not the value: without it an empty line in a card is just an empty line.
	approvalValuePlaceholder = "value"

	// approvalReplyLabel sends a sudo/secret value. Not "Answer": that is the
	// clarify button's word, and a screen with two of them makes a text-driven
	// press a coin toss.
	approvalReplyLabel = "Reply"

	// approvalAnswerFailed prefixes the sentence a refused answer leaves behind.
	approvalAnswerFailed = "the answer did not go through"

	// approvalRefreshLabel re-reads the list. It is not the sidebar's "Refresh":
	// two controls with one word would make a text-driven click a coin toss.
	approvalRefreshLabel = "Re-read"

	// clarifyPlaceholder is what a clarify's field says before it has text. It is
	// not the answer to a question — the question is above it — it names the box:
	// without it an empty line in a card is just an empty line.
	clarifyPlaceholder = "your answer"

	// approvalSendLabel sends a clarify's typed answers. Not "Send": that is the
	// composer's button, and a screen with two of them makes a text-driven press
	// a coin toss (the same reason the refresh button says "Re-read").
	approvalSendLabel = "Answer"
)

// errUnsupported marks "this adapter does not surface approvals" (the hub's 501,
// docs/M7-H2.md §3): a permanent fact about the backend, not a failure to retry.
// The panel disappears on it instead of showing a red line forever.
var errUnsupported = errors.New("this adapter does not surface pending approvals")

// loadApprovals reads what the agent is blocked on, if the source can say.
//
// It is called after every list read, after every turn, and when the feed
// carries a request id — the three moments a pending request can appear or go
// away. No timer: a window that is not talking to the agent does not ask it
// anything (M3-H1's rule, kept).
//
// Two answers are already on the wire, so it asks neither (M95-S12): a channel
// whose pending list is off (the hub said `approvals:false`, or the adapter's own
// 501 did) is asked nothing, and a hub that has not answered /api/v1/agents yet
// is asked nothing either — that answer decides whether the ask is worth making,
// and applyAgentCaps makes it once, when it lands.
func (s *state) loadApprovals() {
	src := s.source()
	app, ok := src.(Approver)
	if !ok {
		// A source with no approval surface (a test's fake, the direct read of an
		// adapter that has none): no panel, and not an error.
		s.pending.Set(nil)
		s.pendingOff.Set(false)
		return
	}
	if s.pendingOff != nil && s.pendingOff.Peek() {
		s.pending.Set(nil)
		return
	}
	if _, isHub := src.(*httpSource); isHub && !s.agentsSettled {
		return // the hub's own answer lands in applyAgentCaps and asks, if worth it
	}
	gen := s.listGen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		list, err := app.Approvals(ctx)
		ui.Post(func() {
			// A hub was saved, or another agent chosen, while this read ran: its
			// answer is the one that belongs on screen.
			if s.listGen != gen || s.source() != src {
				return
			}
			if err != nil {
				if errors.Is(err, errUnsupported) {
					s.pendingOff.Set(true)
					s.pending.Set(nil)
					return
				}
				// A read that failed says nothing about the requests: keep the ones
				// on screen (they were true a moment ago) and log the failure, which
				// is what the rest of the window does with a failed refresh.
				log.Printf("roost: approvals: %v", err)
				return
			}
			s.pendingOff.Set(false)
			s.keepClarify(list)
			s.pending.Set(list)
		})
	}()
}

// answerApproval answers one request with one of its choices.
//
// It is the one write in this file, and it only happens because a person pressed
// a choice: there is no default, no auto-approve, and a request whose choices
// this window cannot list is never answered from here.
func (s *state) answerApproval(requestID, choice string) {
	if requestID == "" || choice == "" {
		return
	}
	app, ok := s.source().(Approver)
	if !ok {
		return
	}
	s.answerWith(requestID, func(ctx context.Context) error {
		return app.Approve(ctx, requestID, choice)
	})
}

// answerClarify sends what a person typed for a clarify.
//
// Every question's field is read on the main thread *before* the request goes
// out, and every one of them must have text: the service waits for the whole
// answer map, and sending half of it would leave the turn blocked with the
// panel already gone. Blank is therefore "do nothing", never "answer empty".
func (s *state) answerClarify(requestID string, questions []proto.Question) {
	if requestID == "" || len(questions) == 0 {
		return
	}
	ans, ok := s.source().(Answerer)
	if !ok {
		return
	}
	answers := make(map[string]string, len(questions))
	for _, q := range questions {
		v := s.clarifyAnswer(requestID, q)
		if v == "" {
			return
		}
		answers[q.ID] = v
	}
	s.answerWith(requestID, func(ctx context.Context) error {
		return ans.Answer(ctx, requestID, answers)
	})
}

// answerReply sends the one string a sudo/secret prompt asked for.
//
// It is the third write in this file and the only one that carries a secret:
// the value goes to the hub (or the direct adapter) and nowhere else. Nothing
// here logs it, and the field is masked. An empty box is "do nothing", never
// "skip" — an empty value already means skip on the wire, so sending it would
// be answering nothing while looking like an answer.
func (s *state) answerReply(requestID, value string) {
	if requestID == "" || strings.TrimSpace(value) == "" {
		return
	}
	rep, ok := s.source().(Replier)
	if !ok {
		return
	}
	s.answerWith(requestID, func(ctx context.Context) error {
		return rep.Reply(ctx, requestID, value)
	})
}

// replyField is a sudo/secret prompt's value, created on first render and kept
// only while its request is pending: a secret typed for one request must not
// survive into the next one that reuses the id.
func (s *state) replyField(requestID string) *signal.Signal[string] {
	if f, ok := s.replyValue[requestID]; ok {
		return f
	}
	f := signal.New("")
	s.replyValue[requestID] = f
	return f
}

// answerWith is the one write both answers share: one at a time, nothing
// auto-sent, the list re-read whichever way it went (a refusal is often "already
// answered", a success leaves the request gone).
func (s *state) answerWith(requestID string, send func(context.Context) error) {
	if s.answering.Peek() != "" {
		return // one at a time: the second press is a double click, not intent
	}
	s.answering.Set(requestID)
	s.answerErr.Set("")

	gen := s.listGen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		err := send(ctx)
		ui.Post(func() {
			if s.listGen != gen {
				return // the window has left that hub: its answer is not ours to report
			}
			s.answering.Set("")
			if err != nil {
				s.answerErr.Set(approvalAnswerFailed + ": " + err.Error())
			} else {
				s.answerErr.Set("")
			}
			// Both ways: a refusal may be "already answered" (the list is stale) and
			// a success leaves the request gone. Either way the list is re-read.
			s.loadApprovals()
		})
	}()
}

// clarifyKey keys one field by the request and the question it answers: two
// requests can carry the same question id, and their text must not mix.
func clarifyKey(requestID, questionID string) string { return requestID + "\x00" + questionID }

// clarifyField is one question's text, created on first render and kept while
// its request is pending: typing into it does not survive into another request,
// and does not vanish on an unrelated re-render.
func (s *state) clarifyField(requestID, questionID string) *signal.Signal[string] {
	k := clarifyKey(requestID, questionID)
	if f, ok := s.clarify[k]; ok {
		return f
	}
	f := signal.New("")
	s.clarify[k] = f
	return f
}

// clarifyPick is one multi-select question's picked labels, created on first
// render and kept while its request is pending — the same lifetime and the same
// main-thread rule as clarifyField. An empty list is "nothing picked yet",
// which is not an answer.
func (s *state) clarifyPick(requestID, questionID string) *signal.Signal[[]string] {
	k := clarifyKey(requestID, questionID)
	if f, ok := s.clarifyPicks[k]; ok {
		return f
	}
	f := signal.NewFunc([]string(nil), samePicks)
	s.clarifyPicks[k] = f
	return f
}

// toggleClarifyPick adds the label when it is not picked and removes it when it
// is: a multi-select press is the same button meaning both "choose" and
// "unchoose", so the person must be able to look at the button and see which
// one it is. Order is not the person's pressing order — the answer is a set.
func (s *state) toggleClarifyPick(requestID, questionID, choice string) {
	if requestID == "" || questionID == "" || choice == "" {
		return
	}
	sig := s.clarifyPick(requestID, questionID)
	cur := sig.Get()
	next := make([]string, 0, len(cur)+1)
	found := false
	for _, c := range cur {
		if c == choice {
			found = true
			continue
		}
		next = append(next, c)
	}
	if !found {
		next = append(next, choice)
	}
	sig.Set(next)
}

// clarifyAnswer is what one question sends. A single-select or open question is
// the typed field (the M53-H25 choices write into it). A multi-select one is the
// picked labels encoded as the JSON array the service's `_clean_answer` parses
// (`tools/clarify_tool.py`), and the field under it is the service's own "Other"
// free-text row (MAX_CHOICES note in that file: "the UI always appends an Other"),
// so typed text there is an answer like a pick and goes in the same list — the
// service maps the labels it offered back by position and keeps every other
// string verbatim. An empty pick set with no text is "not answered yet".
// Reading the signals here (not Peek) is deliberate: the Answer button's ready
// rule is a signal.Func over this, so it must follow what a press changes.
func (s *state) clarifyAnswer(requestID string, q proto.Question) string {
	if !q.MultiSelect {
		return strings.TrimSpace(s.clarifyField(requestID, q.ID).Get())
	}
	picks := s.clarifyPick(requestID, q.ID).Get()
	// Typed text is read even when picks exist: the field is not a decoration
	// next to the buttons, and dropping what a person typed without saying so is
	// the one thing this card must never do.
	other := strings.TrimSpace(s.clarifyField(requestID, q.ID).Get())
	if len(picks) == 0 {
		return other
	}
	// Emit in the service's own order, so the answer reads like the card: walk
	// the offered choices and keep the picked ones.
	ordered := make([]string, 0, len(picks)+1)
	for _, c := range q.Choices {
		for _, p := range picks {
			if p == c {
				ordered = append(ordered, c)
			}
		}
	}
	for _, p := range picks { // a pick the service did not offer: never drop it
		if !containsLabel(q.Choices, p) {
			ordered = append(ordered, p)
		}
	}
	// The typed "Other" answer joins the list, last (that is where the service's
	// row sits), unless the same words are already a pick.
	if other != "" && !containsLabel(ordered, other) {
		ordered = append(ordered, other)
	}
	b, err := json.Marshal(ordered)
	if err != nil {
		return "" // []string of strings cannot fail to marshal; "nothing" is the safe take
	}
	return string(b)
}

// containsLabel says whether label is already in list: used both for "the
// service offered this label" and "the answer list already says it", so the
// typed Other row is not sent twice.
func containsLabel(list []string, label string) bool {
	for _, c := range list {
		if c == label {
			return true
		}
	}
	return false
}

// samePicks is the equality a []string signal needs so re-publishing the same
// selection does not rebuild the buttons.
func samePicks(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// keepClarify drops fields and picks whose request is no longer pending: an
// answered or expired clarify must not leave text or a selection behind that a
// later request with the same id could be answered with.
func (s *state) keepClarify(list []proto.Approval) {
	live := make(map[string]bool, len(list))
	for _, a := range list {
		live[a.RequestID] = true
	}
	for k := range s.clarify {
		if i := strings.IndexByte(k, '\x00'); i >= 0 && !live[k[:i]] {
			delete(s.clarify, k)
		}
	}
	for k := range s.clarifyPicks {
		if i := strings.IndexByte(k, '\x00'); i >= 0 && !live[k[:i]] {
			delete(s.clarifyPicks, k)
		}
	}
	// A sudo/secret value is keyed by the request itself and must not outlive it:
	// the box going away is the only sign the secret was accepted.
	for k := range s.replyValue {
		if !live[k] {
			delete(s.replyValue, k)
		}
	}
}

// sameApprovals is the equality a []proto.Approval signal needs: re-publishing an
// identical list would rebuild every row for nothing.
func sameApprovals(a, b []proto.Approval) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].RequestID != b[i].RequestID || a[i].Kind != b[i].Kind ||
			a[i].Prompt != b[i].Prompt || a[i].SessionID != b[i].SessionID ||
			a[i].WantsValue != b[i].WantsValue ||
			len(a[i].Choices) != len(b[i].Choices) ||
			len(a[i].Questions) != len(b[i].Questions) {
			return false
		}
		for j := range a[i].Choices {
			if a[i].Choices[j] != b[i].Choices[j] {
				return false
			}
		}
		for j := range a[i].Questions {
			if !sameQuestion(a[i].Questions[j], b[i].Questions[j]) {
				return false
			}
		}
	}
	return true
}

// sameQuestion is the equality proto.Question needs now that it carries a
// choice list: a slice makes the struct uncomparable, so `==` is out and the
// fields are walked by hand (and a re-ordered or re-worded list is a change).
func sameQuestion(a, b proto.Question) bool {
	if a.ID != b.ID || a.Question != b.Question || a.MultiSelect != b.MultiSelect ||
		len(a.Choices) != len(b.Choices) {
		return false
	}
	for i := range a.Choices {
		if a.Choices[i] != b.Choices[i] {
			return false
		}
	}
	return true
}

// approvalsPane is the strip between the transcript and the composer: the one
// place a blocked turn is answered without leaving the session on screen.
//
// It takes no room when there is nothing pending, and none when the adapter said
// it does not surface approvals at all (501): a permanent "not supported" line
// would be a control that never works.
func approvalsPane(s *state) ui.Node {
	shown := signal.Func(func() bool {
		off := s.pendingOff.Get()
		pending := len(s.pending.Get())
		return !off && pending > 0
	})
	return ui.Show(shown, func() ui.Node {
		// M155-U2: the card a person has to answer is an L2 card like the
		// composer it sits above, with the working color as its rim — the one
		// token that means "not yet, look at me".
		card := cardGlass(theme.Elevated, radiusComposer)
		card.BorderColor = theme.Working
		// U3: a phone has 852 points and this card can hold a command, four
		// choices and a question form — unbounded it pushed the composer out of
		// the window and over the system bar (measured: the card ended 18 points
		// from the edge with the 96-point clearance gone). It gets a ceiling and
		// scrolls inside it, so the one place a person answers a blocked turn
		// never costs them the place they type.
		body := func() ui.Node {
			return ui.Column(ui.Style{Gap: space2, Align: ui.AlignStretch},
				ui.For(s.pending, func(a proto.Approval) string { return a.RequestID }, approvalRow(s)),
				ui.Show(signal.Func(func() bool { return s.answerErr.Get() != "" }), func() ui.Node {
					return ui.Column(ui.Style{Gap: space1},
						ui.Text(ui.Val(approvalAnswerFailed), ui.Style{
							Font: fontButton, Color: theme.Blocked, Lines: 1,
						}),
						ui.Text(signal.Func(func() string {
							return strings.TrimPrefix(s.answerErr.Get(), approvalAnswerFailed+": ")
						}), ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 3}),
					)
				}),
			)
		}
		content := body()
		if e := windowEnv(); isPhone(e) {
			// A height, not a ceiling: Asuka's layout gives a column's auto-height
			// child its content's size and this card's content is what pushes the
			// composer off the screen (measured: a 635-point card in an 852-point
			// window). A fixed box that scrolls inside is the shape that holds.
			content = ui.Scroll(ui.ScrollProps{
				Style: ui.Style{Height: ui.Pt(approvalsMaxPhone(e)), Shrink: ui.NoShrink},
			}, body())
		}
		return ui.View(ui.ViewProps{Style: ui.Style{
			Margin:       ui.Edges{Left: space4, Right: space4, Bottom: space2},
			Padding:      ui.Symmetric(space2, space3),
			Gap:          space2,
			Background:   card.Background,
			Gradient:     card.Gradient,
			Material:     card.Material,
			CornerRadius: card.CornerRadius,
			BorderWidth:  card.BorderWidth,
			BorderColor:  card.BorderColor,
			Align:        ui.AlignStretch,
		}},
			ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
				ui.Text(ui.Val(approvalsTitle), ui.Style{
					Font: fontButton, Color: theme.Working, Lines: 1, Shrink: ui.NoShrink,
				}),
				ui.Show(signal.Func(func() bool { return len(s.pending.Get()) > 1 }), func() ui.Node {
					return ui.Text(signal.Func(func() string {
						return fmt.Sprintf("%d more waiting", len(s.pending.Get())-1)
					}), ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1})
				}),
				ui.View(ui.ViewProps{Style: ui.Style{Grow: 1}}),
				ghostButtonTouch(ui.Val(approvalRefreshLabel), func() { s.loadApprovals() }, nil),
			),
			content,
		)
	})
}

// approvalRow is one pending request: what it is (the command, the question),
// the choices the service offered, and the id a person needs for the CLI.
func approvalRow(s *state) func(item signal.Accessor[proto.Approval], _ signal.Accessor[int]) ui.Node {
	return func(item signal.Accessor[proto.Approval], _ signal.Accessor[int]) ui.Node {
		prompt := signal.Func(func() string {
			a := item.Get()
			if a.Prompt == "" {
				return a.Kind
			}
			return a.Kind + ": " + a.Prompt
		})
		choices := signal.Func(func() []string { return item.Get().Choices })
		id := signal.Func(func() string { return item.Get().RequestID })
		wantsValue := signal.Func(func() bool { return item.Get().WantsValue })
		// A clarify is answerable only when the questions carry ids (the wire's
		// half) *and* this channel can send free text back (the source's half).
		// Either one missing is the same fact on screen: open the agent's window.
		answerable := signal.Func(func() bool {
			a := item.Get()
			if len(a.Questions) == 0 {
				return false
			}
			_, ok := s.source().(Answerer)
			return ok
		})
		return ui.Column(ui.Style{Gap: space2},
			ui.Text(prompt, ui.Style{Font: fontBody, Color: theme.Text, Lines: 3}),
			// A request with choices is answerable here; one without (sudo, secret,
			// a clarify over a channel that cannot carry text) says so and shows the
			// id, which is what a person carries back to the agent's window.
			ui.Show(signal.Func(func() bool { return len(choices.Get()) > 0 }), func() ui.Node {
				return ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
					ui.For(choices, func(c string) string { return c }, approvalChoice(s, id)),
				)
			}),
			ui.Show(answerable, func() ui.Node { return clarifyFields(s, item) }),
			// A sudo/secret prompt (M58-H30): one masked value, one button. Its
			// answer is a single string, so there is nothing to choose and no
			// question id to fill — exactly the shape WantsValue names.
			ui.Show(wantsValue, func() ui.Node { return replyField(s, item) }),
			ui.Show(signal.Func(func() bool {
				offered := len(choices.Get())
				canAnswer := answerable.Get()
				wantsText := wantsValue.Get()
				return offered == 0 && !canAnswer && !wantsText
			}), func() ui.Node {
				return ui.Text(ui.Val(approvalCannotAnswer), ui.Style{
					Font: fontMeta, Color: theme.Text2, Lines: 2,
				})
			}),
			// The id is what a person carries to the CLI (roostd approve --id …)
			// when the window is not the place to answer it. The kind says which
			// flag that takes (--choice for an approval, --answer for a clarify).
			ui.Text(signal.Func(func() string {
				return item.Get().Kind + " · " + item.Get().RequestID
			}), ui.Style{Font: fontMeta, Color: theme.Text3, Lines: 1}),
		)
	}
}

// approvalChoice is one choice button. The word is the service's own token
// ("once", "session", "always", "deny"): translating it would be roost inventing
// a policy, and a person comparing this screen with the agent's terminal should
// see the same four words.
func approvalChoice(s *state, requestID signal.Accessor[string]) func(choice signal.Accessor[string], _ signal.Accessor[int]) ui.Node {
	return func(choice signal.Accessor[string], _ signal.Accessor[int]) ui.Node {
		busy := signal.Func(func() bool { return s.answering.Get() == requestID.Get() })
		return ui.View(ui.ViewProps{
			OnPress: func() { s.answerApproval(requestID.Get(), choice.Get()) },
			Style: ui.StyleFunc(func() ui.Style {
				// mobile.go: the service's own four words ("once", "deny", …) are
				// the most consequential press on this screen, and on a phone they
				// were 28 points tall.
				e := windowEnv()
				return ui.Style{
					Padding:      ui.Symmetric(space1, space2),
					CornerRadius: radiusRow,
					BorderWidth:  hairlineWidth,
					BorderColor:  theme.Hairline,
					Align:        ui.AlignCenter,
					Hovered:      hoverFor(e),
					Shrink:       ui.NoShrink,
					MinHeight:    minHeight(tapTarget(e, 0)),
					MinWidth:     minWidth(tapTarget(e, 0)),
				}
			}),
		},
			ui.Text(choice, ui.StyleFunc(func() ui.Style {
				st := ui.Style{Font: fontButton, Color: theme.Text, Lines: 1}
				if busy.Get() {
					st.Color = theme.Text3 // this row's answer is in flight
				}
				return st
			})),
		)
	}
}

// replyField is a sudo/secret prompt's one masked input and the button that
// sends it. The field is masked (a sudo password or a secret is a password), it
// never sends while empty, and a press goes through answerWith so nothing is
// auto-sent and the card goes away when the hub says the request is gone.
func replyField(s *state, item signal.Accessor[proto.Approval]) ui.Node {
	requestID := signal.Func(func() string { return item.Get().RequestID })
	value := signal.Func(func() string { return s.replyField(requestID.Get()).Get() })
	busy := signal.Func(func() bool { return s.answering.Get() == requestID.Get() })
	return ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
		ui.TextField(ui.TextFieldProps{
			// Built once from the current id; the field's own signal is what changes.
			Value:       s.replyField(signal.Untrack(requestID.Get)),
			Placeholder: ui.Val(approvalValuePlaceholder),
			Secure:      true,
			Plain:       true,
			OnSubmit: func() {
				s.answerReply(requestID.Get(), s.replyField(requestID.Get()).Get())
			},
			Disabled: busy,
			Style:    ui.Style{Grow: 1, Lines: 1, Font: fontUI, Color: theme.Text},
		}),
		ghostButtonTouch(ui.Val(approvalReplyLabel), func() {
			s.answerReply(requestID.Get(), s.replyField(requestID.Get()).Get())
		}, signal.Func(func() bool {
			empty := strings.TrimSpace(value.Get()) == ""
			inflight := busy.Get()
			return empty || inflight
		})),
	)
}

// clarifyFields is a clarify's questions, one field each, and the one button that
// sends them.
//
// One field per question rather than one box: the service answers by question id,
// so a person needs to see which answer goes where. The button is dim until every
// field has text — the option the service is waiting for is the whole map, and a
// half answer would be refused after the turn looked answered.
func clarifyFields(s *state, item signal.Accessor[proto.Approval]) ui.Node {
	requestID := signal.Func(func() string { return item.Get().RequestID })
	questions := signal.Func(func() []proto.Question { return item.Get().Questions })
	ready := signal.Func(func() bool {
		a := item.Get()
		if len(a.Questions) == 0 {
			return false
		}
		// Read every field before deciding: returning at the first empty one
		// would leave the fields after it unwatched, so filling the last answer
		// would not re-enable the button (app/reads_test.go).
		filled := make([]bool, 0, len(a.Questions))
		for _, q := range a.Questions {
			filled = append(filled, s.clarifyAnswer(a.RequestID, q) != "")
		}
		for _, ok := range filled {
			if !ok {
				return false
			}
		}
		return true
	})
	busy := signal.Func(func() bool { return s.answering.Get() == requestID.Get() })
	return ui.Column(ui.Style{Gap: space2},
		ui.For(questions, func(q proto.Question) string { return q.ID }, func(q signal.Accessor[proto.Question], _ signal.Accessor[int]) ui.Node {
			// The question's own words are the field's label, so a person reading a
			// form reads the question above the box that answers it. A question
			// with no text falls back to its id: an id alone is still something to
			// answer against, and inventing a sentence would be roost talking.
			return ui.Column(ui.Style{Gap: space1},
				ui.Text(signal.Func(func() string {
					q := q.Get()
					if q.Question != "" {
						return q.Question
					}
					return q.ID
				}), ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 3}),
				// A question the service narrowed to options gets buttons, one press
				// each. Single-select: the press writes the choice into the field the
				// text would go in, so the Answer button's "every field has text" rule
				// is unchanged and a half answer is still never sent. Multi-select
				// (M55-H26): the press toggles that label in a pick set, and the answer
				// is the JSON array the service parses; the field below stays as the
				// "Other" free-text row.
				ui.Show(signal.Func(func() bool { return len(q.Get().Choices) > 0 }), func() ui.Node {
					return ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
						ui.For(signal.Func(func() []string { return q.Get().Choices }),
							func(c string) string { return c }, clarifyChoice(s, requestID, q)),
					)
				}),
				ui.TextField(ui.TextFieldProps{
					// Both are read once to build this field and never again (the
					// field's own signal is what changes): signal.Untrack says so
					// to asuka's vet, which otherwise calls it a missed dependency.
					Value:       s.clarifyField(signal.Untrack(requestID.Get), signal.Untrack(q.Get).ID),
					Placeholder: ui.Val(clarifyPlaceholder),
					Plain:       true,
					OnSubmit:    func() { s.answerClarify(requestID.Get(), questions.Get()) },
					Disabled:    busy,
					Style: ui.Style{
						Grow:  1,
						Lines: 1,
						Font:  fontUI,
						Color: theme.Text,
					},
				}),
			)
		}),
		ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
			ghostButtonTouch(ui.Val(approvalSendLabel), func() {
				s.answerClarify(requestID.Get(), questions.Get())
			}, signal.Func(func() bool {
				notReady := !ready.Get()
				inflight := busy.Get()
				return notReady || inflight
			})),
		),
	)
}

// clarifyChoice is one offered answer of a clarify question. It looks like an
// approval's choice button and behaves like typing the same word into the
// field below it: the press is a selection, not a send, because the service
// waits for the whole question set (a partial map would be refused after the
// turn looked answered). The label is the service's own, kept verbatim.
//
// A multi-select question's button is a toggle: pressing it again takes the
// label back out, and a picked button is filled so a person can see the set
// they are about to send (an unfilled button is the only difference, so the
// words stay the service's).
func clarifyChoice(s *state, requestID signal.Accessor[string], q signal.Accessor[proto.Question]) func(choice signal.Accessor[string], _ signal.Accessor[int]) ui.Node {
	return func(choice signal.Accessor[string], _ signal.Accessor[int]) ui.Node {
		busy := signal.Func(func() bool { return s.answering.Get() == requestID.Get() })
		picked := signal.Func(func() bool {
			qq := q.Get()
			if !qq.MultiSelect {
				return false
			}
			return containsLabel(s.clarifyPick(requestID.Get(), qq.ID).Get(), choice.Get())
		})
		return ui.View(ui.ViewProps{
			OnPress: func() {
				qq := q.Get()
				if qq.MultiSelect {
					s.toggleClarifyPick(requestID.Get(), qq.ID, choice.Get())
					return
				}
				s.clarifyField(requestID.Get(), qq.ID).Set(choice.Get())
			},
			Style: ui.StyleFunc(func() ui.Style {
				e := windowEnv()
				st := ui.Style{
					Padding:      ui.Symmetric(space1, space2),
					CornerRadius: radiusRow,
					BorderWidth:  hairlineWidth,
					BorderColor:  theme.Hairline,
					Align:        ui.AlignCenter,
					Hovered:      hoverFor(e),
					Shrink:       ui.NoShrink,
					MinHeight:    minHeight(tapTarget(e, 0)),
					MinWidth:     minWidth(tapTarget(e, 0)),
				}
				if picked.Get() {
					st.Background = theme.Selected
					st.BorderColor = theme.Working
				}
				return st
			}),
		},
			ui.Text(choice, ui.StyleFunc(func() ui.Style {
				st := ui.Style{Font: fontButton, Color: theme.Text, Lines: 1}
				if busy.Get() {
					st.Color = theme.Text3
				}
				return st
			})),
		)
	}
}
