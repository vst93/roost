package client

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

type answerProbe struct {
	accessProbe
	calls         int
	key           core.AskKey
	values        map[string]string
	gate, entered chan struct{}
}

func (*answerProbe) Pending() []core.Ask { return nil }
func (p *answerProbe) Answer(_ context.Context, key core.AskKey, _ string, values map[string]string, _ string) error {
	p.calls++
	p.key = key
	p.values = values
	if p.entered != nil {
		close(p.entered)
		<-p.gate
	}
	return nil
}
func answerClient() (*Client, *answerProbe, core.Ask) {
	c := New()
	p := &answerProbe{}
	for _, src := range []core.SourceID{"H", "J"} {
		c.conns[src] = &Conn{Source: core.Source{ID: src}, State: StateConnected, Caps: core.CapApprove, Adapter: p}
	}
	a := core.Ask{Source: "H", Session: "same", ID: "same", Kind: core.AskClarify, Title: "Original", Questions: []core.AskQ{{ID: "q", Question: "Which?"}}, At: time.Unix(100, 0)}
	c.Apply(core.Notice{Source: a.Source, Session: a.Session, Ask: &a})
	return c, p, a
}
func TestAnswerCurrentRejectsObservedChangesAndUnavailable(t *testing.T) {
	c, p, a := answerClient()
	defer c.Close()
	for _, change := range []func(*core.Ask){func(a *core.Ask) { a.Title = "changed" }, func(a *core.Ask) { a.Session = "other" }, func(a *core.Ask) { a.At = a.At.Add(time.Second) }, func(a *core.Ask) { a.Source = "J" }, func(a *core.Ask) { a.Secret = true }} {
		x := a
		change(&x)
		if c.AskMatches(x) || !errors.Is(c.AnswerCurrent(t.Context(), x, "", nil, ""), ErrAskChanged) {
			t.Fatal("changed request accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(c.AnswerCurrent(ctx, a, "", nil, ""), context.Canceled) {
		t.Fatal("pre-cancelled answer accepted")
	}
	c.conns["H"].State = StateError
	if c.AnswerCurrent(t.Context(), a, "", nil, "") == nil {
		t.Fatal("offline accepted")
	}
	c.conns["H"].State = StateConnected
	c.conns["H"].Caps = 0
	if c.AnswerCurrent(t.Context(), a, "", nil, "") == nil {
		t.Fatal("missing approve capability")
	}
	c.conns["H"].Caps = core.CapApprove
	if p.calls != 0 {
		t.Fatal("rejected request reached adapter")
	}
	values := map[string]string{"q": "exact answer"}
	if err := c.AnswerCurrent(t.Context(), a, "", values, ""); err != nil {
		t.Fatal(err)
	}
	if p.calls != 1 || p.key != a.Key() || !reflect.DeepEqual(p.values, values) {
		t.Fatal("existing adapter call changed")
	}
	c.Close()
	if c.AskMatches(a) || c.AnswerCurrent(t.Context(), a, "", nil, "") == nil || c.CompleteAnswer(a) {
		t.Fatal("closed client allowed work")
	}
}
func TestAnswerCompletionIsConditionalAndSourceIsolated(t *testing.T) {
	c, p, a := answerClient()
	defer c.Close()
	j := a
	j.Source = "J"
	c.Apply(core.Notice{Source: j.Source, Session: j.Session, Ask: &j})
	c.sessions = []core.Session{{ID: a.Session, Source: a.Source, Status: core.StatusBlocked, Pending: 1}, {ID: j.Session, Source: j.Source, Status: core.StatusBlocked, Pending: 1}}
	p.gate = make(chan struct{})
	p.entered = make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- c.AnswerCurrent(t.Context(), a, "", map[string]string{"q": "old"}, "") }()
	<-p.entered
	newer := a
	newer.Title = "Revised"
	c.Apply(core.Notice{Source: a.Source, Session: a.Session, Ask: &newer})
	close(p.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	notices := 0
	c.Subscribe(func(core.Notice) { notices++ })
	if c.CompleteAnswer(a) || notices != 0 || !c.AskMatches(newer) || !c.AskMatches(j) {
		t.Fatal("old success retired replacement")
	}
	if !c.CompleteAnswer(newer) || notices != 1 || c.AskMatches(newer) || !c.AskMatches(j) {
		t.Fatal("exact completion isolation")
	}
	if st, _ := c.Session(core.SessionKey{Source: "H", ID: "same"}); st.Pending != 0 || st.Status != core.StatusWorking {
		t.Fatal("pending state not folded", st)
	}
	if c.CompleteAnswer(newer) {
		t.Fatal("duplicate completion")
	}
}
func TestAnswerCompletionConcurrentReplacementNeverDeletesNewer(t *testing.T) {
	for i := 0; i < 100; i++ {
		c, _, a := answerClient()
		newer := a
		newer.Title = "Replacement"
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); c.CompleteAnswer(a) }()
		go func() {
			defer wg.Done()
			c.Apply(core.Notice{Source: newer.Source, Session: newer.Session, Ask: &newer})
		}()
		wg.Wait()
		if !c.AskMatches(newer) {
			t.Fatal("replacement lost")
		}
		c.Close()
	}
}
