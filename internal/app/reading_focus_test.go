package app

import (
	"context"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// focusFixture is shared by the app interaction tests. It intentionally has
// every capability used by the request, queue, and composer fixtures.
type focusFixture struct{ groupFixture }

func (focusFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapApprove | core.CapInterrupt
}
func (focusFixture) Send(context.Context, core.SendRequest) error { return nil }
func (focusFixture) Interrupt(context.Context, string) error      { return nil }
func (focusFixture) Answer(context.Context, core.AskKey, string, map[string]string, string) error {
	return nil
}

func focusTestApp(t *testing.T) *App {
	a := newTestNoSource(t)
	settings := a.settings.Get()
	settings.Notify = false
	if err := a.settings.Save(settings); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "H", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return focusFixture{}, nil
	})
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 3 && time.Now().Before(until) {
		waitTickOf(a)
	}
	if len(a.client.Sessions()) != 3 {
		t.Fatal("fixture unavailable")
	}
	a.selected, a.hasSel = core.SessionKey{Source: "H", ID: "recent"}, true
	return a
}
