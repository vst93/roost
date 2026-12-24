package app

import (
	"context"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"testing"
	"time"
)

type focusFixture struct{ testFixture }

func (focusFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapApprove | core.CapInterrupt
}
func (focusFixture) Send(context.Context, core.SendRequest) error {
	return nil
}
func (focusFixture) Interrupt(context.Context, string) error {
	return nil
}
func (focusFixture) Answer(context.Context, core.AskKey, string, map[ // focusFixture is shared by the app interaction tests. It intentionally has
// every capability used by the request, queue, and composer fixtures.
string]string, string) error {
	return nil
}
func focusTestApp(t *testing.T) *App {
	a := newTestNoSource(t)
	settings := a.settings.Get()
	settings.Notify = false
	settings.InventoryOrder = []string{"hermes", "herdr", "history"}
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
	a.selected.Set(core.SessionKey{Source: "H", ID: "recent"})
	a.hasSel.Set(true)
	a.setInventory(inventoryHermes)
	return a
}
