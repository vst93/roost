package app

import (
	"context"
	"errors"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestComposerSubmitChords(t *testing.T) {
	for _, tc := range // The fixture reports the session working, which is what a second prompt waits
	// for. This test is about the handoff and the kept draft, so the turn is ended
	// first: a send during a turn is queued, which is a different path with its own
	// test. Ending it is the fixture's own job — see promptFixture.List.
	[]struct {
		key  ui.Key
		mods ui.Modifiers
		want bool
	}{{ui.KeyEnter, 0, false}, {ui.KeyEnter, ui.Ctrl, true}, {ui.KeyEnter, ui.Cmd, true}, {ui.KeyEnter, ui.Shift, false}, {ui.KeyEnter, ui.Alt, false}, {ui.KeyEnter, ui.Ctrl | ui.Shift, false}, {ui.KeyEscape, 0, false}, {ui.KeySpace, 0, false}} {
		if got := composerSubmit(tc.key, tc.mods); got != tc.want {
			t.Errorf("%v / %v = %v", tc.key, tc.mods, got)
		}
	}
	for _, h := range []float32{460, 820, 1200} {
		maxHeight := composerEditorMaxHeight(h)
		if maxHeight < 44 || maxHeight > h*.60 {
			t.Fatalf("editor max height %g is outside the 60%% viewport contract for %g", maxHeight, h)
		}
	}
}
func TestComposerFailedSaveKeepsTargetAndDraft(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	k := core.SessionKey{Source: "A", ID: "same"}
	other := core.SessionKey{Source: "B", ID: "same"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.composer.Set("old saved draft")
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
	a.composer.Set(text)
	if a.persistDraft() {
		t.Fatal("failed path reported saved")
	}
	a.open(other)
	if a.selected.Get() != k || a.composer.Get() != text {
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

type composerFixture struct{ testFixture }

func (composerFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend
}

var _ adapter.Sender = composerFixture{}

func (composerFixture) Send(context.Context, core.SendRequest) error {
	panic("paused/offline fixture must never send")
}

type promptFixture struct {
	composerFixture
	requests chan core.SendRequest
	reply    chan error
}

func (f promptFixture) List(ctx context.Context) ([]core.Session, error) {
	rows, err := f.composerFixture.List(ctx)
	rows[1].Status = core.StatusWorking
	return rows, err
}
func (f promptFixture) Send(ctx context.Context, req core.SendRequest) error {
	f.requests <- req
	select {
	case err := <-f.reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestComposerHandsOffToRuntimeOnceAndKeepsUnconfirmedDraft(t *testing.T) {
	f := promptFixture{requests: make(chan core.SendRequest, 4), reply: make(chan error, 1)}
	a := newTestWith(t, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "recent"}
	a.open(k)
	waitLoad(t, a)
	if err := a.local.Update(k, func(st *store.SessionLocal) {
		st.Queue = []string{"older message"}
	}); err != nil {
		t.Fatal(err)
	}
	holdTurn := a.holdTurn
	a.holdTurn = func() bool {
		return false
	}
	defer func() {
		a.holdTurn = holdTurn
	}()
	text := "  exact multiline\n    keep the indentation\n"
	a.composer.Set(text)
	a.send()
	a.send()
	readRequest := func() {
		t.Helper()
		select {
		case req := <-f.requests:
			if req.Session != k.ID || req.Text != text {
				t.Fatalf("unexpected request: %+v", req)
			}
		case <-time.After(time.Second):
			t.Fatal("the runtime received no request")
		}
	}
	readRequest()
	if st := a.local.Get(k); st.Draft != text || !st.DraftUnconfirmed || !reflect.DeepEqual(st.Queue, []string{"older message"}) {
		t.Fatalf("changed the legacy outbox or lost the current draft: %+v", st)
	}
	f.reply <- errors.New("connection closed before acknowledgement")
	waitForApp(t, a, func() bool {
		return !a.draining[k]
	})
	disk := store.OpenLocal(filepath.Dir(a.local.Path())).Get(k)
	if disk.Draft != text || !disk.DraftUnconfirmed {
		t.Fatal("lost the unconfirmed draft on disk")
	}
	a.applyNotice(core.Notice{Source: k.Source, Session: k.ID, Status: core.StatusIdle})
	a.send()
	readRequest()
	a.composer.Set("next draft")
	a.saveDraft()
	f.reply <- nil
	waitForApp(t, a, func() bool {
		return !a.draining[k]
	})
	if st := a.local.Get(k); st.Draft != "next draft" || st.DraftUnconfirmed || st.LastSent != text || len(st.Queue) != 1 {
		t.Fatalf("acknowledgement changed a new draft or a legacy message: %+v", st)
	}
	if len(f.requests) != 0 {
		t.Fatal("unexpected automatic or duplicate submit")
	}
}
func TestComposerProtectsDraftAcrossNavigationAndOffline(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	for _, id := range []core.SourceID{"A", "B"} {
		a.client.Add(t.Context(), core.Source{ID: id, Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
			return composerFixture{}, nil
		})
	}
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 6 && time.Now().Before(until) {
		waitTickOf(a)
	}
	if len(a.client.Sessions()) != 6 {
		t.Fatal("fixture connection")
	}
	k := core.SessionKey{Source: "A", ID: "recent"}
	b := core.SessionKey{Source: "B", ID: "recent"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	text := "  first\n    indented\n\n" + strings.Repeat("多行 long draft\n", 400)
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Queue = []string{"UNCERTAIN", text}
		s.QueuePaused = true
		s.QueueSending = true
	})
	a.local.Update(b, func(s *store.SessionLocal) {
		s.Draft = "KEEP OTHER"
	})
	a.composer.Set(text)
	a.saveDraft()
	if a.local.Get(b).Draft != "KEEP OTHER" {
		t.Fatal("cross-source mutation")
	}
	a.composer.Set("existing draft")
	a.takeQueued(k, 1, text)
	if a.composer.Get() != "existing draft" || len(a.queueOf(k)) != 2 {
		t.Fatal("take overwrote draft")
	}
	a.composer.Set("")
	a.takeQueued(k, 1, text)
	if a.composer.Get() != text || a.local.Get(k).Draft != text || len(a.queueOf(k)) != 1 {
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
	a.screen.Set(ScreenSettings)
	a.send()
	a.screen.Set(ScreenChat)
	if !reflect.DeepEqual(before, a.local.All()) || a.composer.Get() != text {
		t.Fatal("background submit changed draft/queue")
	}
	a.client.Close()
	a.send()
	if !reflect.DeepEqual(before, a.local.All()) || a.composer.Get() != text {
		t.Fatal("offline submit changed draft/queue")
	}
}
func TestComposerReadOnlyHasNoSendAction(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.client.Add(t.Context(), core.Source{ID: "read", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return testFixture{}, nil
	})
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 3 && time.Now().Before(until) {
		waitTickOf(a)
	}
	a.selected.Set(core.SessionKey{Source: "read", ID: "recent"})
	a.hasSel.Set(true)
	tt := ui.NewTester(func() {
		ui.Dynamic(func() {
			a.rev.Get()
			a.composerView()
		})
	}, 640, 460)
	tt.Frame()
	if _, ok := tt.Find(S("composer.label")); ok {
		t.Fatal("empty read-only source exposed reply editor")
	}
	a.composer.Set("existing draft to copy")
	a.saveDraft()
	a.refresh()
	tt.Frame()
	if _, ok := tt.Find(S("composer.label")); !ok {
		t.Fatal("read-only source hid existing draft")
	}
	if _, ok := tt.Find(S("composer.send")); ok {
		t.Fatal("read-only source exposed Send")
	}
	a.send()
	if a.composer.Get() != "existing draft to copy" || len(a.queueOf(a.selected.Get())) != 0 {
		t.Fatal("read-only action mutated draft")
	}
}
