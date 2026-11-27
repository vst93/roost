package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func TestComposerSubmitChords(t *testing.T) {
	for _, tc := range []struct {
		key  ui.Key
		mods ui.Modifiers
		want bool
	}{
		{ui.KeyEnter, 0, true}, {ui.KeyEnter, ui.Ctrl, true}, {ui.KeyEnter, ui.Cmd, true},
		{ui.KeyEnter, ui.Shift, false}, {ui.KeyEnter, ui.Alt, false},
		{ui.KeyEnter, ui.Ctrl | ui.Shift, false}, {ui.KeyEscape, 0, false}, {ui.KeySpace, 0, false},
	} {
		if got := composerSubmit(tc.key, tc.mods); got != tc.want {
			t.Errorf("%v / %v = %v", tc.key, tc.mods, got)
		}
	}
	for _, h := range []float32{460, 820, 1200} {
		lo, hi, limit := composerHeight(h, false)
		elo, ehi, elim := composerHeight(h, true)
		if lo != 1 || hi != 4 || elo < 2 || ehi <= hi || limit >= elim || elim > h*.35 {
			t.Fatal("unbounded editor height", h)
		}
	}
}

func TestComposerFailedSaveKeepsTargetAndDraft(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	k := core.SessionKey{Source: "A", ID: "same"}
	other := core.SessionKey{Source: "B", ID: "same"}
	a.selected, a.hasSel = k, true
	a.composer = "old saved draft"
	if !a.persistDraft() {
		t.Fatal("initial save")
	}
	file := filepath.Join(filepath.Dir(a.settings.Path()), "local.json")
	if err := os.Rename(file, file+".backup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	text := "  new multiline\n    indented\n\n"
	a.composer = text
	if a.persistDraft() {
		t.Fatal("failed path reported saved")
	}
	a.open(other)
	if a.selected != k || a.composer != text {
		t.Fatal("switch discarded unsaved draft")
	}
	if a.prepareReconnect() {
		t.Fatal("reconnect allowed with unsaved draft")
	}
	if a.local.Get(k).Draft != "old saved draft" || a.local.Get(other).Draft != "" {
		t.Fatal("failed write changed store")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file+".backup", file); err != nil {
		t.Fatal(err)
	}
	if !a.persistDraft() || a.local.Get(k).Draft != text {
		t.Fatal("retry lost whitespace")
	}
}

type composerFixture struct{ groupFixture }

func (composerFixture) Caps() core.Cap { return core.CapList | core.CapRead | core.CapSend }

var _ adapter.Sender = composerFixture{}

func (composerFixture) Send(context.Context, core.SendRequest) error {
	panic("paused/offline fixture must never send")
}

func TestComposerQueuesExactTextAndProtectsDraft(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	for _, id := range []core.SourceID{"A", "B"} {
		a.client.Add(t.Context(), core.Source{ID: id, Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) { return composerFixture{}, nil })
	}
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 6 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(a.client.Sessions()) != 6 {
		t.Fatal("fixture connection")
	}
	k := core.SessionKey{Source: "A", ID: "recent"}
	b := core.SessionKey{Source: "B", ID: "recent"}
	a.selected, a.hasSel = k, true
	text := "  first\n    indented\n\n" + strings.Repeat("多行 long draft\n", 400)
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Queue = []string{"UNCERTAIN"}
		s.QueuePaused = true
		s.QueueSending = true
	})
	a.local.Update(b, func(s *store.SessionLocal) { s.Draft = "KEEP OTHER" })
	a.composer = text
	a.saveDraft()
	a.send()
	st := a.local.Get(k)
	if !reflect.DeepEqual(st.Queue, []string{"UNCERTAIN", text}) || !st.QueuePaused || !st.QueueSending || a.composer != "" {
		t.Fatal("queue or uncertainty changed")
	}
	if a.local.Get(b).Draft != "KEEP OTHER" {
		t.Fatal("cross-source mutation")
	}
	a.composer = "existing draft"
	a.takeQueued(k, 1, text)
	if a.composer != "existing draft" || len(a.queueOf(k)) != 2 {
		t.Fatal("take overwrote draft")
	}
	a.composer = ""
	a.takeQueued(k, 1, text)
	if a.composer != text || a.local.Get(k).Draft != text || len(a.queueOf(k)) != 1 {
		t.Fatal("take lost exact text")
	}
	before := a.local.All()
	a.palette.open = true
	a.send()
	a.palette.open = false
	a.newChat.open = true
	a.send()
	a.newChat.open = false
	a.confirm.open = true
	a.send()
	a.confirm.open = false
	a.screen = ScreenSettings
	a.send()
	a.screen = ScreenChat
	if !reflect.DeepEqual(before, a.local.All()) || a.composer != text {
		t.Fatal("background submit changed draft/queue")
	}
	a.client.Close()
	a.send()
	if !reflect.DeepEqual(before, a.local.All()) || a.composer != text {
		t.Fatal("offline submit changed draft/queue")
	}
}

func TestComposerReadOnlyHasNoSendAction(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.client.Add(t.Context(), core.Source{ID: "read", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) { return groupFixture{}, nil })
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 3 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	a.selected, a.hasSel = core.SessionKey{Source: "read", ID: "recent"}, true
	tt := ui.NewTester(a.composerView, 640, 460)
	tt.Frame()
	if _, ok := tt.Find(S("composer.label")); ok {
		t.Fatal("empty read-only source exposed reply editor")
	}
	a.composer = "existing draft to copy"
	a.saveDraft()
	tt.Frame()
	if _, ok := tt.Find(S("composer.label")); !ok {
		t.Fatal("read-only source hid existing draft")
	}
	if _, ok := tt.Find(S("composer.send")); ok {
		t.Fatal("read-only source exposed Send")
	}
	a.send()
	if a.composer != "existing draft to copy" || len(a.queueOf(a.selected)) != 0 {
		t.Fatal("read-only action mutated draft")
	}
}
