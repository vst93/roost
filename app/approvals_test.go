package main

import (
	"context"
	"errors"
	"fmt"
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
	failWith error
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

func (f *approvalFake) Answer(requestID string, _ map[string]string) error {
	return fmt.Errorf("%w: %s", agent.ErrNoRequest, requestID)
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
// hub over an adapter with no server→client requests answers 501, and the window
// shows no panel at all. A control that never works is worse than no control.
func TestAppHidesApprovalsWhenUnsupported(t *testing.T) {
	server := newHubServer(t, hubFixture(), "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.ExpectNo(approvalsTitle, approvalCannotAnswer)
	// And it is hidden for the right reason: the hub's 501 was understood as the
	// adapter's own "I do not surface approvals", not as a failed read that would
	// be retried on every list load.
	// Until, not a sleep: the condition is a state bit the panel draws nothing
	// for, and ui.Post only runs when the harness pumps.
	a.Until("the 501 to be read as unsupported", func() bool {
		st := liveWindow.Load()
		return st != nil && st.pendingOff.Peek()
	})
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
