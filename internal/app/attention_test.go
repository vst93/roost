package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The tray count is both kinds of attention and is pushed at the moment the
// person reads a session, not only when the app starts.
func TestReadingASessionClearsTheTrayCountAndModuleBadge(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	open := core.SessionKey{Source: "demo", ID: "s1"}
	other := core.SessionKey{Source: "demo", ID: "s2"}
	a.selected.Set(open)
	a.hasSel.Set(true)
	base := a.anyAsk()
	a.markUnread(other)
	a.markUnread(other)
	if a.trayTitle != itoa(base+2) || a.trayTip != S("tray.waiting") {
		t.Fatalf("tray = %q / %q, want %d / waiting", a.trayTitle, a.trayTip, base+2)
	}
	if n, urgent := a.inventoryAttention(inventoryHermes); n != base+2 || urgent != (base > 0) {
		t.Fatalf("module attention = %d urgent=%v, want %d %v", n, urgent, base+2, base > 0)
	}
	a.open(other)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (a.unreadOf(other) != 0 || a.trayTitle != itoa(base)) {
		waitTickOf(a)
	}
	if a.trayTitle != itoa(base) {
		t.Fatalf("tray after reading = %q, want %q (the pending request alone)", a.trayTitle, itoa(base))
	}
	if n, _ := a.inventoryAttention(inventoryHermes); n != base {
		t.Fatalf("module attention after reading = %d, want %d", n, base)
	}
}

func TestTrayCountsAPendingRequestAsWaiting(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s2"}
	ask := core.Ask{ID: "a1", Kind: core.AskApproval, Source: k.Source, Session: k.ID}
	a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, Ask: &ask})
	a.markUnread(k)
	if a.trayTitle != "2" || a.trayTip != S("tray.waiting") {
		t.Fatalf("tray = %q / %q, want 2 / waiting", a.trayTitle, a.trayTip)
	}
	if n, urgent := a.inventoryAttention(inventoryHermes); n != 2 || !urgent {
		t.Fatalf("module attention = %d urgent=%v, want 2 true", n, urgent)
	}
}

// Standing on one module still shows how many things wait in another: the
// switch itself carries the badge.
func TestModuleSwitchShowsBadgeForAnotherModule(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})
	a.hasSel.Set(true)
	a.setInventory(inventoryHerdr)
	a.refresh()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	radio, ok := tt.AccessByRole(ui.RoleRadio, "Hermes")
	if !ok {
		t.Fatalf("Hermes module switch missing: %v", tt.Texts())
	}
	before := cloneImage(tt.Image())
	a.markUnread(core.SessionKey{Source: "demo", ID: "s2"})
	a.refresh()
	tt.Frame()
	tt.Frame()
	after := tt.Image()
	changed := 0
	for y := int(radio.Bounds.Y); y < int(radio.Bounds.Y+radio.Bounds.H); y++ {
		for x := int(radio.Bounds.X); x < int(radio.Bounds.X+radio.Bounds.W); x++ {
			if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
				changed++
			}
		}
	}
	if changed == 0 {
		t.Fatal("the Hermes tab carries no unread badge while Herdr is open")
	}
}
