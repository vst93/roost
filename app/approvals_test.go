package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// approvalFake is the hub's agent.Approver behind these tests: one request, and
// a record of what the window asked for. Nothing here decides on the user's
// behalf — an unknown id is ErrNoRequest, exactly as the hermes adapter answers.
type approvalFake struct {
	mu       sync.Mutex
	pending  []proto.Approval
	answered []string // "id=choice"
	// typed is what a clarify answer carried, one entry per answer call. The
	// question ids are the service's, so the test asserts the map, not its text.
	typed    []map[string]string
	replied  []string // "id=value" for a sudo/secret answer (M58-H30)
	failWith error
}

// Reply is the sudo/secret half (M58-H30): the one string, kept whole so a test
// can prove the window sent the typed secret and nothing else.
func (f *approvalFake) Reply(requestID, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return f.failWith
	}
	for i, a := range f.pending {
		if a.RequestID != requestID {
			continue
		}
		if !a.WantsValue {
			return fmt.Errorf("replied to a %s that does not want a value", a.Kind)
		}
		f.pending = append(f.pending[:i], f.pending[i+1:]...)
		f.replied = append(f.replied, requestID+"="+value)
		return nil
	}
	return fmt.Errorf("%w: %s", agent.ErrNoRequest, requestID)
}

// replies is what value answers carried so far.
func (f *approvalFake) replies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.replied...)
}

func (f *approvalFake) Pending() []proto.Approval {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.Approval(nil), f.pending...)
}

func (f *approvalFake) Approve(requestID, choice string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return f.failWith
	}
	for i, a := range f.pending {
		if a.RequestID != requestID {
			continue
		}
		f.pending = append(f.pending[:i], f.pending[i+1:]...)
		f.answered = append(f.answered, requestID+"="+choice)
		return nil
	}
	return fmt.Errorf("%w: %s", agent.ErrNoRequest, requestID)
}

// Answer answers a clarify: the same bookkeeping as Approve, with the question
// map kept whole (a client that dropped a question would show up here).
func (f *approvalFake) Answer(requestID string, answers map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return f.failWith
	}
	for i, a := range f.pending {
		if a.RequestID != requestID {
			continue
		}
		if a.Kind != "clarify" {
			return fmt.Errorf("answered a %s with answers", a.Kind)
		}
		f.pending = append(f.pending[:i], f.pending[i+1:]...)
		cp := make(map[string]string, len(answers))
		for k, v := range answers {
			cp[k] = v
		}
		f.typed = append(f.typed, cp)
		return nil
	}
	return fmt.Errorf("%w: %s", agent.ErrNoRequest, requestID)
}

// clarifyAnswers is what the clarify answers carried so far.
func (f *approvalFake) clarifyAnswers() []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]map[string]string, len(f.typed))
	copy(out, f.typed)
	return out
}

func (f *approvalFake) choices() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.answered...)
}

// approvalFixture is a hub backend whose agent is blocked on one command that
// offers the four choices hermes offers.
func approvalFixture() *hubFake {
	b := hubFixture()
	b.approvals = &approvalFake{pending: []proto.Approval{{
		RequestID: "appr-7",
		SessionID: "s1",
		Kind:      "approval",
		Prompt:    "rm -rf ./build",
		Choices:   []string{"once", "session", "always", "deny"},
	}}}
	return b
}

// TestHTTPSourceApprovals is the client side of docs/M7-H2.md at the wire: the
// list comes back as proto values, an answer posts {choice}, and the next read
// is empty because the hub's request is gone. A backend with no approval surface
// is errUnsupported, not an error sentence a person would try to fix.
func TestHTTPSourceApprovals(t *testing.T) {
	backend := approvalFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	list, err := src.Approvals(ctx)
	if err != nil {
		t.Fatalf("Approvals: %v", err)
	}
	if len(list) != 1 || list[0].RequestID != "appr-7" || list[0].Prompt != "rm -rf ./build" {
		t.Fatalf("approvals = %+v, want the one pending request", list)
	}
	if len(list[0].Choices) != 4 || list[0].Choices[0] != "once" {
		t.Fatalf("choices = %v, want the service's four", list[0].Choices)
	}

	if err := src.Approve(ctx, "appr-7", "once"); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if got := backend.approvals.choices(); len(got) != 1 || got[0] != "appr-7=once" {
		t.Fatalf("answered = %v, want one answer appr-7=once", got)
	}
	list, err = src.Approvals(ctx)
	if err != nil {
		t.Fatalf("Approvals after the answer: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("approvals after the answer = %+v, want none", list)
	}

	// The same id again: the hub answers 404 with the adapter's own words, and
	// that is a sentence, not errUnsupported.
	if err := src.Approve(ctx, "appr-7", "once"); err == nil {
		t.Fatal("answered the same request twice, want an error")
	} else if errors.Is(err, errUnsupported) {
		t.Fatalf("a stale id reported as unsupported: %v", err)
	}

	// A backend with no approval surface (the fixture every other app test uses).
	plain := newHTTPSource(hubConfig{URL: newHubServer(t, hubFixture(), "tok").URL, Token: "tok"})
	if _, err := plain.Approvals(ctx); !errors.Is(err, errUnsupported) {
		t.Fatalf("Approvals on a backend without an approval surface = %v, want errUnsupported", err)
	}
}

// sudoFixture is a hermes-shaped backend blocked on a sudo prompt: no choices,
// no questions — one masked value, which is what M58-H30 made answerable.
func sudoFixture() *hubFake {
	b := hubFixture()
	b.approvals = &approvalFake{pending: []proto.Approval{{
		RequestID:  "sudo-9",
		SessionID:  "s1",
		Kind:       "sudo",
		Prompt:     "/usr/bin/systemctl restart roost",
		WantsValue: true,
	}}}
	return b
}

// TestHTTPSourceReplySendsValue is M58-H30 at the wire: a sudo prompt comes back
// marked WantsValue, Reply posts {"value": …}, and the next read is empty because
// the hub's pending request is gone. An empty value is refused before the
// network: on the wire an empty value already means "skip".
func TestHTTPSourceReplySendsValue(t *testing.T) {
	backend := sudoFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	list, err := src.Approvals(ctx)
	if err != nil {
		t.Fatalf("Approvals: %v", err)
	}
	if len(list) != 1 || list[0].Kind != "sudo" || !list[0].WantsValue {
		t.Fatalf("approvals = %+v, want one sudo request that wants a value", list)
	}
	if list[0].Prompt != "/usr/bin/systemctl restart roost" {
		t.Fatalf("prompt = %q, want the sudo command", list[0].Prompt)
	}

	if err := src.Reply(ctx, "sudo-9", "hunter2"); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if got := backend.approvals.replies(); len(got) != 1 || got[0] != "sudo-9=hunter2" {
		t.Fatalf("replies = %v, want one sudo-9=hunter2", got)
	}
	list, err = src.Approvals(ctx)
	if err != nil {
		t.Fatalf("Approvals after the reply: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("approvals after the reply = %+v, want none", list)
	}

	if err := src.Reply(ctx, "sudo-9", ""); err == nil {
		t.Fatal("Reply with an empty value succeeded, want a refusal (empty means skip on the wire)")
	}
}

// TestAppShowsApprovalAndAnswers is the panel's whole reason to exist: a blocked
// turn is visible in the window, and pressing one of the service's choices is
// what unblocks it. The press is the only thing that answers (D0 rule 6): until
// it lands, the fake has nothing.
func TestAppShowsApprovalAndAnswers(t *testing.T) {
	backend := approvalFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(approvalsTitle)
	a.Expect("approval: rm -rf ./build", "once", "session", "always", "deny", "approval · appr-7")
	if got := backend.approvals.choices(); len(got) != 0 {
		t.Fatalf("answered %v before any press, want none", got)
	}

	a.Tap("once")
	a.WaitGone(approvalsTitle)
	if got := backend.approvals.choices(); len(got) != 1 || got[0] != "appr-7=once" {
		t.Fatalf("answered = %v, want one answer appr-7=once", got)
	}
	// No red line: a good answer leaves nothing behind.
	a.ExpectNo(approvalAnswerFailed)
}

// TestAppSudoPromptTakesMaskedValue is M58-H30 in the window: a sudo prompt has
// no choices and no questions, so before this it was a dead card. Now it carries
// the command, one masked box and a Reply button, and pressing Reply sends the
// typed value and nothing else.
func TestAppSudoPromptTakesMaskedValue(t *testing.T) {
	backend := sudoFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(approvalsTitle)
	a.Expect("sudo: /usr/bin/systemctl restart roost", approvalValuePlaceholder, approvalReplyLabel)
	a.ExpectNo(approvalCannotAnswer)
	if got := backend.approvals.replies(); len(got) != 0 {
		t.Fatalf("replied %v before any press, want none", got)
	}

	a.Type(approvalValuePlaceholder, "hunter2")
	a.Tap(approvalReplyLabel)
	a.WaitGone(approvalsTitle)
	if got := backend.approvals.replies(); len(got) != 1 || got[0] != "sudo-9=hunter2" {
		t.Fatalf("replies = %v, want one sudo-9=hunter2", got)
	}
	a.ExpectNo(approvalAnswerFailed)
}

// TestAppApprovalAnswerRefused is the failure side: the hub refuses the answer
// (the request timed out under the window), and the panel says so instead of
// pretending the turn is unblocked.
func TestAppApprovalAnswerRefused(t *testing.T) {
	backend := approvalFixture()
	backend.approvals.failWith = fmt.Errorf("%w: appr-7", agent.ErrNoRequest)
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(approvalsTitle)
	a.Tap("deny")
	a.WaitFor(approvalAnswerFailed)
	a.Expect("approval · appr-7")
}

// TestAppHidesApprovalsWhenUnsupported is the other half of the capability: a
// hub over an adapter with no server→client requests says `approvals:false` in
// /api/v1/agents, and the window shows no panel at all — and, since M95-S12, it
// does not ask either. A control that never works is worse than no control; a
// request whose answer the hub already gave is worse than both.
func TestAppHidesApprovalsWhenUnsupported(t *testing.T) {
	backend := hubFixture()
	server, approvalsReads := newHubServerCounting(t, backend, "tok", "/approvals", nil)
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.ExpectNo(approvalsTitle, approvalCannotAnswer)
	// Until, not a sleep: the condition is a state bit the panel draws nothing
	// for, and ui.Post only runs when the harness pumps.
	a.Until("the hub's approvals:false to reach the panel", func() bool {
		st := liveWindow.Load()
		return st != nil && st.pendingOff.Peek()
	})
	// And no read ever left the window: the hub said this adapter has none, so
	// there was nothing to ask it one 501 per list load to find out (M95-S12).
	if got := approvalsReads(); got != 0 {
		t.Fatalf("the window read /approvals %d time(s) from a hub that said approvals:false, want 0", got)
	}
}

// newHubServerCounting serves the same real hub as newHubServer, and counts the
// requests whose path ends in part — the window's side of a question the hub
// already answered (M95-S12).
func newHubServerCounting(t *testing.T, backend *hubFake, token, part string, before func(*http.Request)) (*httptest.Server, func() int) {
	t.Helper()
	inner := hubHandler(t, backend, token)
	var mu sync.Mutex
	reads := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if before != nil {
			before(r)
		}
		if strings.HasSuffix(r.URL.Path, part) {
			mu.Lock()
			reads++
			mu.Unlock()
		}
		inner.ServeHTTP(w, r)
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server, func() int {
		mu.Lock()
		defer mu.Unlock()
		return reads
	}
}

// TestAppShowsUnanswerableApproval is a request roost cannot answer (sudo, a
// clarify): it is listed with its id and the sentence that says where to answer
// it, and there is no button to press — inventing a choice would deny the
// command.
func TestAppShowsUnanswerableApproval(t *testing.T) {
	backend := hubFixture()
	backend.approvals = &approvalFake{pending: []proto.Approval{{
		RequestID: "clarify-1", Kind: "clarify", Prompt: "question: which branch?",
	}}}
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(approvalsTitle)
	a.Expect("clarify: question: which branch?", approvalCannotAnswer, "clarify · clarify-1")
}

// clarifyFixture is a hub backend whose agent asked a question it needs an
// answer to: two questions with service ids, no choices (a clarify is not a
// yes/no).
func clarifyFixture() *hubFake {
	b := hubFixture()
	b.approvals = &approvalFake{pending: []proto.Approval{{
		RequestID: "clarify-9",
		SessionID: "s1",
		Kind:      "clarify",
		Prompt:    "2 questions: which branch?",
		Questions: []proto.Question{
			{ID: "q-branch", Question: "which branch?"},
			{ID: "q-remote", Question: "push to which remote?"},
		},
	}}}
	return b
}

// clarifyChoiceFixture is a clarify whose first question the service narrowed
// to options and whose second is open: the two shapes a real batch mixes
// (`gateway/session_clarify_batch.py` sends `choices` per question).
func clarifyChoiceFixture() *hubFake {
	b := hubFixture()
	b.approvals = &approvalFake{pending: []proto.Approval{{
		RequestID: "clarify-c",
		SessionID: "s1",
		Kind:      "clarify",
		Prompt:    "2 questions: which branch?",
		Questions: []proto.Question{
			{ID: "q-branch", Question: "which branch?", Choices: []string{"main", "release"}},
			{ID: "q-remote", Question: "push to which remote?"},
		},
	}}}
	return b
}

// TestAppClarifyChoicesAreSelectedNotSent is M53-H25's behavior: a question
// that offered choices shows them as buttons, and pressing one is a selection
// (it fills that answer) rather than a send — the service waits for the whole
// question set, so a press alone must leave the panel and the wire alone.
func TestAppClarifyChoicesAreSelectedNotSent(t *testing.T) {
	backend := clarifyChoiceFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(approvalsTitle)
	// The offered labels are on screen, in the service's own words, next to the
	// question they answer.
	a.Expect("which branch?", "push to which remote?", "main", "release", approvalSendLabel)

	// One press selects; it does not answer while the open question is blank.
	a.Tap("release")
	a.WaitFor(approvalsTitle)
	if got := backend.approvals.clarifyAnswers(); len(got) != 0 {
		t.Fatalf("answered %v after a choice press, want none: a choice is a selection", got)
	}

	// The open question still needs text, and the answer map carries the pressed
	// label under the question id (the press really fed that field).
	a.Type("push to which remote?", "origin")
	a.Tap(approvalSendLabel)
	a.WaitGone(approvalsTitle)
	sent := backend.approvals.clarifyAnswers()
	if len(sent) != 1 || sent[0]["q-branch"] != "release" || sent[0]["q-remote"] != "origin" {
		t.Fatalf("answers = %v, want q-branch=release q-remote=origin", sent)
	}
}

// clarifyMultiFixture is a clarify whose first question is multi-select (the
// service asks for more than one of its options) and whose second is open: the
// two shapes a real batch mixes.
func clarifyMultiFixture() *hubFake {
	b := hubFixture()
	b.approvals = &approvalFake{pending: []proto.Approval{{
		RequestID: "clarify-m",
		SessionID: "s1",
		Kind:      "clarify",
		Prompt:    "2 questions: which parts?",
		Questions: []proto.Question{
			{ID: "q-parts", Question: "which parts ship?", Choices: []string{"src", "docs", "app"}, MultiSelect: true},
			{ID: "q-note", Question: "release note?"},
		},
	}}}
	return b
}

// TestAppClarifyMultiSelectTogglesAndSendsList is M55-H26's behavior: a
// multi-select question's options are toggle buttons (a second press takes the
// label back out), the answer is the JSON array the service parses, and the
// open question in the same batch is still a typed field. Nothing is sent
// before Answer.
func TestAppClarifyMultiSelectTogglesAndSendsList(t *testing.T) {
	backend := clarifyMultiFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(approvalsTitle)
	a.Expect("which parts ship?", "release note?", "src", "docs", "app", approvalSendLabel)

	// Picking two is still a selection, not a send; the non-picked one is not in
	// the set, and pressing a picked one again takes it back out.
	a.Tap("src")
	a.Tap("docs")
	a.Tap("docs")
	a.Tap("app")
	if got := backend.approvals.clarifyAnswers(); len(got) != 0 {
		t.Fatalf("answered %v after toggling, want none: a press is a selection", got)
	}

	// The open question still needs text; the answer map carries the picked
	// labels as the service's JSON list, in the service's own order.
	a.Type("release note?", "none")
	a.Tap(approvalSendLabel)
	a.WaitGone(approvalsTitle)
	sent := backend.approvals.clarifyAnswers()
	if len(sent) != 1 {
		t.Fatalf("answers = %v, want the one clarify answer", sent)
	}
	if got := sent[0]["q-parts"]; got != `["src","app"]` {
		t.Fatalf("q-parts = %q, want the picked labels as a JSON list", got)
	}
	if got := sent[0]["q-note"]; got != "none" {
		t.Fatalf("q-note = %q, want the typed answer", got)
	}
}

// TestAppClarifyMultiSelectSendsTheTypedOther is the row the service puts under
// every multi-select question (tools/clarify_tool.py: "the UI always appends an
// Other (type your answer) row"): picks and typed text are one answer, not two
// alternatives. M55-H26's rule was "picks win over the field", so a person who
// ticked src and typed "or blog" had the words dropped without a word of notice.
func TestAppClarifyMultiSelectSendsTheTypedOther(t *testing.T) {
	backend := clarifyMultiFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(approvalsTitle)

	a.Tap("src")
	a.Type("which parts ship?", "or blog")
	a.Type("release note?", "none")
	a.Tap(approvalSendLabel)
	a.WaitGone(approvalsTitle)

	sent := backend.approvals.clarifyAnswers()
	if len(sent) != 1 {
		t.Fatalf("answers = %v, want the one clarify answer", sent)
	}
	if got := sent[0]["q-parts"]; got != `["src","or blog"]` {
		t.Fatalf("q-parts = %q, want the pick and the typed Other row in one list", got)
	}
}

// TestAppClarifyMultiSelectDoesNotRepeatATypedPick is the other side: typing the
// very word that is already picked must not send it twice — the service would
// report the same answer twice to the model.
func TestAppClarifyMultiSelectDoesNotRepeatATypedPick(t *testing.T) {
	backend := clarifyMultiFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(approvalsTitle)

	a.Tap("src")
	a.Type("which parts ship?", "src")
	a.Type("release note?", "none")
	a.Tap(approvalSendLabel)
	a.WaitGone(approvalsTitle)

	sent := backend.approvals.clarifyAnswers()
	if len(sent) != 1 {
		t.Fatalf("answers = %v, want the one clarify answer", sent)
	}
	if got := sent[0]["q-parts"]; got != `["src"]` {
		t.Fatalf("q-parts = %q, want the label once", got)
	}
}

// TestHTTPSourceAnswersAClarify is the wire half of M24-A2: the question ids
// reach the client (proto.Approval.Questions), and the answer goes back as
// {"answers": {id: text}} — not as a choice, which would deny the command.
func TestHTTPSourceAnswersAClarify(t *testing.T) {
	backend := clarifyFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	list, err := src.Approvals(ctx)
	if err != nil {
		t.Fatalf("Approvals: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("approvals = %+v, want the one clarify", list)
	}
	got := list[0].Questions
	if len(got) != 2 || got[0].ID != "q-branch" || got[0].Question != "which branch?" ||
		got[1].ID != "q-remote" || got[1].Question != "push to which remote?" {
		t.Fatalf("questions = %+v, want the service's two ids and words", got)
	}
	if len(list[0].Choices) != 0 {
		t.Fatalf("choices = %v, want none: a clarify is not a yes/no", list[0].Choices)
	}

	if err := src.Answer(ctx, "clarify-9", map[string]string{"q-branch": "main", "q-remote": "origin"}); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	sent := backend.approvals.clarifyAnswers()
	if len(sent) != 1 || sent[0]["q-branch"] != "main" || sent[0]["q-remote"] != "origin" {
		t.Fatalf("answers = %v, want both questions by id", sent)
	}
	if got := backend.approvals.choices(); len(got) != 0 {
		t.Fatalf("choices = %v, want none: the answer was text", got)
	}
	list, err = src.Approvals(ctx)
	if err != nil {
		t.Fatalf("Approvals after the answer: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("approvals after the answer = %+v, want none", list)
	}

	// Nothing to send is refused here, not posted: an empty answer map would be a
	// 400 from the hub, and a wasted round trip is not a thing to report.
	if err := src.Answer(ctx, "clarify-9", nil); err == nil {
		t.Fatal("Answer with no answers: want an error")
	} else if errors.Is(err, errUnsupported) {
		t.Fatalf("an empty answer reported as unsupported: %v", err)
	}
}

// TestAppAnswersAClarify is the panel's other verb: a clarify shows its
// questions with one field each, Send stays dim until every field has text, and
// pressing it sends all of them by id. Nothing is sent before the press.
func TestAppAnswersAClarify(t *testing.T) {
	backend := clarifyFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(approvalsTitle)
	// The questions are labelled by the service's own words, and there is no
	// "cannot answer" line: this channel can carry text.
	a.Expect("which branch?", "push to which remote?", clarifyPlaceholder, approvalSendLabel)
	a.ExpectNo(approvalCannotAnswer)
	if got := backend.approvals.clarifyAnswers(); len(got) != 0 {
		t.Fatalf("answered %v before any press, want none", got)
	}

	// One field filled is not an answer: Answer is disabled, so pressing it is
	// not a press at all, and the panel stays (there is no partial answer to
	// fall back to).
	//
	// Since M169-U5 this control is a real ui.Button rather than a View with an
	// OnPress, so its disabled state is a fact the platform knows — uitest.Tap
	// refuses a disabled control outright, which is the behaviour a screen reader
	// and a mouse both get. The old assertion (tap and watch nothing happen) was
	// only possible because a View ignored its own Disabled prop.
	a.Type("which branch?", "main")
	if !a.Disabled(approvalSendLabel) {
		t.Fatal("Answer is enabled with one field blank")
	}
	a.WaitFor(approvalsTitle)
	if got := backend.approvals.clarifyAnswers(); len(got) != 0 {
		t.Fatalf("answered %v with one field blank, want none", got)
	}

	a.Type("push to which remote?", "origin")
	a.Tap(approvalSendLabel)
	a.WaitGone(approvalsTitle)
	sent := backend.approvals.clarifyAnswers()
	if len(sent) != 1 || sent[0]["q-branch"] != "main" || sent[0]["q-remote"] != "origin" {
		t.Fatalf("answers = %v, want both questions by id", sent)
	}
	a.ExpectNo(approvalAnswerFailed)
}

// TestApprovalsAreAskedOnlyWhereTheAdapterHasThem (M95-S12): the same hub, the
// same window, the same turn — only the agent's `approvals` bit differs.
//
// codex/claude/herdr have no server→client requests, so their hub says
// `approvals:false`; until this round the window answered that by asking anyway,
// once per list load and once per turn, and reading the 501 back as the same
// fact. An adapter that does have them (hermes) must still be asked, or the
// panel would never appear.
//
// The order of the two startup reads is pinned on purpose: /api/v1/agents is
// held until the session list has landed. That is the ordering in which the
// list load's own ask is *deferred* (the answer has not arrived), so the count
// afterwards has exactly one possible author — the answer itself.
func TestApprovalsAreAskedOnlyWhereTheAdapterHasThem(t *testing.T) {
	for _, tc := range []struct {
		name       string
		approvable bool
		wantReads  int // at least; the exact count is the ask the answer triggers
	}{
		{name: "an adapter with server→client requests", approvable: true, wantReads: 1},
		{name: "an adapter with none", approvable: false, wantReads: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := hubFixture()
			// Not an external session: this test is about the pending read, not
			// about the two-press confirmation in front of it.
			backend.sessions[0].Source = "roost"
			if tc.approvable {
				backend.approvals = approvalFixture().approvals
			}
			agentsGo := make(chan struct{})
			srv, reads := newHubServerCounting(t, backend, "tok", "/approvals", func(r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/agents") {
					<-agentsGo
				}
			})
			src := newHTTPSource(hubConfig{URL: srv.URL, Token: "tok"})
			a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))

			// The list lands while /agents is still in flight: nothing has been
			// asked about pending requests at this point.
			a.WaitFor("2 sessions")
			if got := reads(); got != 0 {
				close(agentsGo)
				t.Fatalf("the window read /approvals %d time(s) before the hub answered whether it should, want 0", got)
			}
			close(agentsGo)

			a.Tap("Fix the build")
			a.WaitFor("why is it red")
			if tc.approvable {
				a.WaitFor(approvalsTitle)
				// The ask was not swallowed: the request on screen is listed, in the
				// adapter's own words.
				a.Expect("approval: rm -rf ./build")
			}

			// A turn is the other moment the window asks — so the answer has to
			// hold there too, not just on the first list load.
			a.Type(placeholder, "hello")
			a.Tap(sendLabel)
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if len(backend.turns()) > 0 {
					break
				}
			}
			if got := len(backend.turns()); got != 1 {
				t.Fatalf("the turn reached the adapter %d times, want 1", got)
			}
			a.Until("the turn to finish", func() bool {
				st := liveWindow.Load()
				return st != nil && !st.sending.Peek()
			})
			// The turn's own ask, if the window still makes one, leaves right
			// after the reply. Wait it out — bounded, because this is the one
			// judgement about something that must not happen.
			for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if tc.approvable && reads() >= tc.wantReads {
					break
				}
				if !tc.approvable && reads() > 0 {
					break
				}
			}

			if got := reads(); got < tc.wantReads {
				t.Fatalf("the window read /approvals %d time(s) with approvals=%v, want at least %d",
					got, tc.approvable, tc.wantReads)
			} else if !tc.approvable && got != 0 {
				t.Fatalf("the window read /approvals %d time(s) from a hub that said this adapter has none, want 0", got)
			}
			if tc.approvable {
				// And the panel survived the turn's own re-read.
				a.Expect(approvalsTitle, "once", "deny")
			} else {
				a.ExpectNo(approvalsTitle, approvalCannotAnswer)
			}
		})
	}
}

// turnGateSource is an *httpSource whose turn is held open by the test: the real
// hub client (its reads, its approvals, its errors) with one door the test can
// stand in front of. Approvals and Approve still go to the real hub, which is
// what makes the answer's arrival at the backend mean something.
type turnGateSource struct {
	*httpSource
	turn func(SendRequest) (SendResult, error)
}

func (g *turnGateSource) Send(_ context.Context, req SendRequest) (SendResult, error) {
	return g.turn(req)
}

// TestAppAsksForApprovalWhileTheTurnRuns is the F3 approval slice's client half
// (M144-F3): a request the agent is blocked on arrives *in the middle of* the
// turn the window itself started.
//
// Every other ask in approvals.go is anchored to a moment that has already
// finished — a list load, the end of a turn — so a turn that blocks on a
// dangerous command had nobody to ask: the panel appeared only after the turn
// ended, which for a blocked turn means after the adapter's own wait ran out and
// it declined on the person's behalf. The window watched a working turn, then a
// refusal, and never showed the command.
//
// The turn's frames carry it: Hermes surfaces the request as a `status` frame
// with its request id (internal/agent/hermes/events.go), and the source's
// OnEvent is the only door those frames come through while the turn runs. So the
// assertion is on the panel appearing *before* the turn is released, and on the
// answer reaching the backend — not on the panel being there afterwards.
func TestAppAsksForApprovalWhileTheTurnRuns(t *testing.T) {
	backend := hubFixture()
	backend.sessions[0].Source = "roost"
	blocked := &approvalFake{pending: []proto.Approval{{
		RequestID: "appr-live",
		SessionID: "s1",
		Kind:      "approval",
		Prompt:    "rm -rf ./build",
		Choices:   []string{"once", "session", "always", "deny"},
	}}}
	backend.approvals = blocked
	server := newHubServer(t, backend, "tok")
	src := &turnGateSource{httpSource: newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})}

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	// The fixture's request is on screen from the list load; clear it so that what
	// the turn shows cannot be the earlier read.
	blocked.mu.Lock()
	blocked.pending = nil
	blocked.mu.Unlock()
	a.Tap(approvalRefreshLabel)
	a.WaitGone(approvalsTitle)

	release := make(chan struct{})
	src.turn = func(req SendRequest) (SendResult, error) {
		// The service asking, mid-turn: exactly the frame the adapter maps a
		// blocked turn onto. It must reach the panel while this goroutine is still
		// inside the turn.
		blocked.mu.Lock()
		blocked.pending = []proto.Approval{{
			RequestID: "appr-live", SessionID: "s1", Kind: "approval",
			Prompt: "rm -rf ./build", Choices: []string{"once", "session", "always", "deny"},
		}}
		blocked.mu.Unlock()
		if err := req.OnEvent(proto.SendEvent{
			Type: proto.EventStatus, Frame: "approval", SessionID: "s1",
			Text: "approval: rm -rf ./build", RequestID: "appr-live",
		}); err != nil {
			return SendResult{}, err
		}
		<-release // the turn is blocked on the person, as the agent is
		return SendResult{SessionID: req.SessionID, Text: "done"}, nil
	}

	a.Type(placeholder, "delete the build dir")
	a.Tap(sendLabel)
	// While the turn is still running: the card, its choices and its id.
	a.WaitFor(approvalsTitle)
	a.Expect("approval: rm -rf ./build", "once", "deny", "approval · appr-live")
	if got := blocked.choices(); len(got) != 0 {
		t.Fatalf("answered %v before any press, want none", got)
	}
	a.Tap("once")
	// The answer is a goroutine (answerWith): until, not a sleep, so the
	// assertion is on the backend's own record.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if got := blocked.choices(); len(got) > 0 {
			break
		}
	}
	if got := blocked.choices(); len(got) != 1 || got[0] != "appr-live=once" {
		t.Fatalf("answered = %v, want one answer appr-live=once", got)
	}
	close(release)
	a.Until("the turn to finish", func() bool {
		st := liveWindow.Load()
		return st != nil && !st.sending.Peek()
	})
	a.WaitGone(approvalsTitle)
}
