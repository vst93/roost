package app

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// cacheRestartFixture is a remote-like source whose first app writes the local
// cache, and whose reopened app blocks every network read so the test sees
// only what the cache painted.
type cacheRestartFixture struct {
	mu              sync.Mutex
	blockList       chan struct{}
	blockTranscript chan struct{}
	blockScreen     chan struct{}
	listCalls       atomic.Int32
	transcriptCalls atomic.Int32
	screenCalls     atomic.Int32
	sessions        []core.Session
	events          []core.Event
	screen          adapter.Screen
}

func (f *cacheRestartFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (f *cacheRestartFixture) Close() error { return nil }
func (f *cacheRestartFixture) SendTerminalInput(context.Context, core.Session, string) error {
	return nil
}
func (f *cacheRestartFixture) wait(ctx context.Context, gate chan struct{}) bool {
	if gate == nil {
		return true
	}
	select {
	case <-gate:
		return true
	case <-ctx.Done():
		return false
	}
}
func (f *cacheRestartFixture) List(ctx context.Context) ([]core.Session, error) {
	f.listCalls.Add(1)
	if !f.wait(ctx, f.blockList) {
		return nil, ctx.Err()
	}
	return append([]core.Session(nil), f.sessions...), nil
}
func (f *cacheRestartFixture) Transcript(ctx context.Context, _ string, _ int) ([]core.Event, error) {
	f.transcriptCalls.Add(1)
	if !f.wait(ctx, f.blockTranscript) {
		return nil, ctx.Err()
	}
	return append([]core.Event(nil), f.events...), nil
}
func (f *cacheRestartFixture) ReadScreen(ctx context.Context, _ string) (adapter.Screen, error) {
	f.screenCalls.Add(1)
	if !f.wait(ctx, f.blockScreen) {
		return adapter.Screen{}, ctx.Err()
	}
	return f.screen, nil
}

// On a cold start a cached source list, conversation and terminal screen are
// painted before the remote runtime answers; the fresh reads still replace
// them when they land. The path is the same on desktop and phone.
func TestLocalCachePaintsSessionsConversationAndTerminalOnReopen(t *testing.T) {
	for _, platform := range []string{"", "ios"} {
		name := "desktop"
		if platform == "ios" {
			name = "phone"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			settings, err := store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			local := store.OpenLocal(dir)
			src := core.Source{ID: "remote", Kind: core.KindHerdrTUI, Name: "Remote", Remote: true, Transport: "ssh"}
			sessions := []core.Session{{
				ID: "s1", Source: src.ID, Title: "Remote conversation", Status: core.StatusIdle, Runtime: "tui",
				Workspace: "w1", WorkspaceLabel: "Work", Tab: "w1:t1", TerminalID: "term1",
				Updated: time.Unix(100, 0),
			}}
			events := []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "cached reply"}}
			screen := adapter.Screen{Target: "s1", Workspace: "w1", Tab: "w1:t1", Text: "$ echo cached", ANSI: "\x1b[32m$ echo cached\x1b[0m"}

			a := New(nil, settings, local)
			a.platform = platform
			live := &cacheRestartFixture{sessions: sessions, events: events, screen: screen}
			a.client.Add(a.ctx, src, func(core.Source) (adapter.Adapter, error) { return live, nil })
			waitSessions(t, a)
			key := core.SessionKey{Source: "remote", ID: "s1"}
			a.open(key)
			waitForApp(t, a, func() bool {
				return len(a.transcript.Peek()) == 1 && a.transcript.Peek()[0].Text == "cached reply" && !a.loading.Get()
			})
			a.openTerminal()
			waitTerminal(t, a)
			waitForApp(t, a, func() bool {
				entry, ok := a.cache.SourceSessions(src.ID, cacheSourceFingerprint(src))
				return ok && len(entry.Sessions) == 1
			})
			a.flushCache()
			a.Close()

			cache := store.OpenCache(dir)
			if _, ok := cache.SourceSessions(src.ID, cacheSourceFingerprint(src)); !ok {
				t.Fatal("saved session cache is missing after close")
			}
			if entry, ok := cache.Transcript(cacheTranscriptKey(key), cacheSourceFingerprint(src)); !ok || len(entry.Events) != 1 || entry.Events[0].Text != "cached reply" {
				t.Fatalf("saved transcript cache = %+v, ok=%v", entry, ok)
			}
			if entry, ok := cache.Terminal(cacheTerminalKey(identityOf(sessions[0])), cacheSourceFingerprint(src)); !ok || entry.Text != "$ echo cached" {
				t.Fatalf("saved terminal cache = %+v, ok=%v", entry, ok)
			}

			// Simulate an app restart with the remote unreachable: every live
			// read blocks until the test closes it.
			settings2, err := store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			local2 := store.OpenLocal(dir)
			b := New(nil, settings2, local2)
			b.platform = platform
			blocked := &cacheRestartFixture{
				blockList:       make(chan struct{}),
				blockTranscript: make(chan struct{}),
				blockScreen:     make(chan struct{}),
				sessions:        sessions, events: events, screen: screen,
			}
			defer close(blocked.blockList)
			defer close(blocked.blockTranscript)
			defer close(blocked.blockScreen)
			if !b.seedCachedSources([]core.Source{src}) {
				t.Fatal("reopened app did not seed its cached source list")
			}
			if rows := b.client.Sessions(); len(rows) != 1 || rows[0].Title != "Remote conversation" {
				t.Fatalf("seeded sessions = %+v", rows)
			}
			b.client.Add(b.ctx, src, func(core.Source) (adapter.Adapter, error) { return blocked, nil })
			b.open(key)
			if got := b.transcript.Peek(); len(got) != 1 || got[0].Text != "cached reply" {
				t.Fatalf("cached conversation did not paint before the live read: %+v", got)
			}
			b.openTerminal()
			waitForApp(t, b, func() bool {
				return b.term != nil && b.term.snapshotCached && b.term.screen.Text == "$ echo cached"
			})
			b.Close()
		})
	}
}

func TestCacheFingerprintRejectsAnotherConnection(t *testing.T) {
	dir := t.TempDir()
	c := store.OpenCache(dir)
	src := core.Source{ID: "remote", Kind: core.KindHerdrTUI, Name: "Remote", Addr: "host-a", Remote: true, Transport: "ssh"}
	c.PutSourceSessions(src.ID, cacheSourceFingerprint(src), []core.Session{{ID: "s1", Source: src.ID, Title: "Old"}})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	reopened := store.OpenCache(dir)
	other := src
	other.Addr = "host-b"
	if _, ok := reopened.SourceSessions(other.ID, cacheSourceFingerprint(other)); ok {
		t.Fatal("a cached list matched after the source moved to another host")
	}
	if entry, ok := reopened.SourceSessions(src.ID, cacheSourceFingerprint(src)); !ok || len(entry.Sessions) != 1 {
		t.Fatalf("same source lost its cache: %+v, ok=%v", entry, ok)
	}
}

// Start restores a source's cached rows before adding its connection, opens
// the first cached conversation immediately and shows its saved snapshot while
// the runtime is unreachable.
func TestStartOpensCachedConversationBeforeConnecting(t *testing.T) {
	dir := t.TempDir()
	settings, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	src := core.Source{ID: "remote", Kind: core.KindHermes, Name: "Remote", Addr: "http://127.0.0.1:1", Remote: true, Transport: "ssh", SSHHost: "example.invalid"}
	s := settings.Get()
	s.Sources = []core.Source{src}
	s.InventoryOrder = []string{"hermes", "herdr", "history"}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	key := core.SessionKey{Source: src.ID, ID: "s1"}
	cache := store.OpenCache(dir)
	cache.PutSourceSessions(src.ID, cacheSourceFingerprint(src), []core.Session{{
		ID: "s1", Source: src.ID, Title: "Cached conversation", Status: core.StatusIdle, Updated: time.Unix(100, 0),
	}})
	cache.PutTranscript(cacheTranscriptKey(key), cacheSourceFingerprint(src), []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "cached reply"}}, false, "")
	if err := cache.Save(); err != nil {
		t.Fatal(err)
	}

	a := New(nil, settings, store.OpenLocal(dir))
	a.platform = "linux" // no phone: a desktop still opens the first row beside the list
	t.Cleanup(a.Close)
	a.Start()
	if !a.hasSel.Get() || a.selected.Get() != key {
		t.Fatalf("cached selection = %+v, has=%v", a.selected.Get(), a.hasSel.Get())
	}
	if got := a.transcript.Peek(); len(got) != 1 || got[0].Text != "cached reply" {
		t.Fatalf("cached transcript = %+v", got)
	}
	if rows := sidebarSessionRows(a.sidebarFeed.Peek()); len(rows) != 1 || rows[0].Title != "Cached conversation" {
		t.Fatalf("cached sidebar rows = %+v", rows)
	}
}

// A phone opens on the session list: even with cached rows ready, start-up
// does not jump into the first conversation before the person picks one.
func TestPhoneStartLandsOnSessionList(t *testing.T) {
	dir := t.TempDir()
	settings, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	src := core.Source{ID: "remote", Kind: core.KindHermes, Name: "Remote", Addr: "http://127.0.0.1:1", Remote: true, Transport: "ssh", SSHHost: "example.invalid"}
	s := settings.Get()
	s.Sources = []core.Source{src}
	s.InventoryOrder = []string{"hermes", "herdr", "history"}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	key := core.SessionKey{Source: src.ID, ID: "s1"}
	cache := store.OpenCache(dir)
	cache.PutSourceSessions(src.ID, cacheSourceFingerprint(src), []core.Session{{
		ID: "s1", Source: src.ID, Title: "Cached conversation", Status: core.StatusIdle, Updated: time.Unix(100, 0),
	}})
	cache.PutTranscript(cacheTranscriptKey(key), cacheSourceFingerprint(src), []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "cached reply"}}, false, "")
	if err := cache.Save(); err != nil {
		t.Fatal(err)
	}

	a := New(nil, settings, store.OpenLocal(dir))
	a.platform = "ios" // no local runtime discovery; the path is otherwise the same
	t.Cleanup(a.Close)
	a.Start()
	if a.hasSel.Get() {
		t.Fatalf("phone start opened a conversation instead of the session list: %+v", a.selected.Get())
	}
	if rows := sidebarSessionRows(a.sidebarFeed.Peek()); len(rows) != 1 || rows[0].Title != "Cached conversation" {
		t.Fatalf("cached sidebar rows = %+v", rows)
	}
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !tt.HasText(S("tab.sessions")) || !tt.HasText("Cached conversation") {
		t.Fatalf("phone start does not show the session list: %v", tt.Texts())
	}
}
