package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// The echo of a sent message is a stand-in, not a row of the conversation.
//
// A terminal-backed runtime (herdr TUI, herdr core) reports one pane screen and
// never message rows, so nothing in a read can ever match the echo. Left in,
// it sat at the end of the conversation forever, in every session it was
// switched to. The echo must go once a read after acceptance has come back.
func TestSentEchoDoesNotStayAtTheEndOnAScreenBackedRuntime(t *testing.T) {
	f := &screenFixture{
		sessions: []core.Session{{ID: "one", Source: "s", Title: "Pane", Status: core.StatusIdle, Writable: true}},
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "s", Kind: core.KindHerdrTUI, Name: "Pane"}, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, "s", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "s", ID: "one"}
	a.open(k)
	waitLoad(t, a)

	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.addAttachmentPaths(k, []string{file})
	a.composer.Set("see file")
	a.send()
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.sent) == 1
	})
	// The read after the send has landed.
	for i := 0; i < 60; i++ {
		a.drainPending()
		a.pumpQueues()
		time.Sleep(5 * time.Millisecond)
	}
	rows, _ := a.transcriptRows()
	for _, e := range rows {
		if e.Role == core.RoleUser || e.ID == localSentID {
			t.Fatalf("the sent message is still drawn at the end after the read: %+v", e)
		}
	}
	// Switching away and back does not bring it back either.
	a.open(core.SessionKey{Source: "s", ID: "missing"})
	a.open(k)
	waitLoad(t, a)
	rows, _ = a.transcriptRows()
	for _, e := range rows {
		if e.ID == localSentID {
			t.Fatal("the echo came back after switching sessions")
		}
	}
}

// A runtime that reports message rows keeps the echo only until its own copy
// arrives, and that copy is matched even when the adapter appended the
// attachment references to the prompt text.
func TestSentEchoMatchesARowThatCarriesAttachmentReferences(t *testing.T) {
	f := &rowFixture{
		sessions: []core.Session{{ID: "one", Source: "q", Title: "Rows", Status: core.StatusIdle, Writable: true}},
		status:   core.StatusIdle,
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "q", Kind: core.KindHermes, Name: "Rows"}, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, "q", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "q", ID: "one"}
	a.open(k)
	waitLoad(t, a)

	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.addAttachmentPaths(k, []string{file})
	a.composer.Set("see file")
	a.send()
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.requests) == 1
	})
	// The runtime stores the prompt text with the reference appended, as a
	// terminal-backed adapter sends it.
	f.mu.Lock()
	f.events = append(f.events, core.Event{
		ID: "u1", Kind: core.EventMessage, Role: core.RoleUser,
		Text: adapter.AttachmentText("see file", f.requests[0].Attachments), At: time.Now(),
	})
	f.mu.Unlock()
	a.refreshTranscript()
	for i := 0; i < 60; i++ {
		a.drainPending()
		time.Sleep(5 * time.Millisecond)
	}
	rows, _ := a.transcriptRows()
	users := 0
	for _, e := range rows {
		if e.Role != core.RoleUser {
			continue
		}
		users++
		if e.ID == localSentID {
			t.Fatal("the echo stayed beside the runtime's own copy")
		}
		if e.Text != "see file" {
			t.Fatalf("the stored copy still shows the reference line: %q", e.Text)
		}
		if len(e.Attachments) != 1 || e.Attachments[0].Name != "notes.txt" {
			t.Fatalf("the runtime copy lost its attachment row: %+v", e)
		}
	}
	if users != 1 {
		t.Fatalf("transcript has %d user rows, want the runtime's one: %+v", users, rows)
	}
}

// A queued backlog drains one turn at a time and leaves exactly one row per
// message in the transcript; nothing piles up at the end.
func TestQueuedBacklogLeavesOneRowPerMessage(t *testing.T) {
	f := &rowFixture{
		sessions: []core.Session{{ID: "one", Source: "q", Title: "Queue", Status: core.StatusWorking, Writable: true}},
		status:   core.StatusWorking,
		echo:     true,
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "q", Kind: core.KindHermes, Name: "Queue"}, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, "q", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "q", ID: "one"}
	a.open(k)
	waitLoad(t, a)

	for _, text := range []string{"one", "two", "three"} {
		a.composer.Set(text)
		a.send()
	}
	if len(a.queuedOf(k)) != 3 {
		t.Fatalf("queue = %+v", a.queuedOf(k))
	}
	for i := 0; i < 3; i++ {
		f.mu.Lock()
		f.status = core.StatusWorking
		f.mu.Unlock()
		a.client.Apply(core.Notice{Source: "q", Session: "one", Status: core.StatusWorking})
		a.drainPending()
		f.mu.Lock()
		f.status = core.StatusDone
		f.mu.Unlock()
		a.client.Apply(core.Notice{Source: "q", Session: "one", Status: core.StatusDone})
		a.drainPending()
		a.pumpQueues()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && a.draining[k] {
			a.drainPending()
			time.Sleep(5 * time.Millisecond)
		}
		a.drainPending()
		a.refreshTranscript()
		for j := 0; j < 20; j++ {
			a.drainPending()
			time.Sleep(5 * time.Millisecond)
		}
	}
	f.mu.Lock()
	sent := len(f.requests)
	f.mu.Unlock()
	if sent != 3 {
		t.Fatalf("sent %d messages, want 3", sent)
	}
	count := func() int {
		rows, _ := a.transcriptRows()
		users := 0
		for _, e := range rows {
			if e.Role == core.RoleUser {
				users++
			}
		}
		return users
	}
	if got := count(); got != 3 {
		t.Fatalf("transcript has %d user rows for 3 sent messages", got)
	}
	// Switching away and back does not duplicate them either.
	a.open(core.SessionKey{Source: "q", ID: "missing"})
	a.open(k)
	waitLoad(t, a)
	if got := count(); got != 3 {
		t.Fatalf("after switching, transcript has %d user rows, want 3", got)
	}
}

// A message sent with an attachment reads as the person's words with the file
// beside them, never as a raw path in the prose.
func TestAttachmentReferenceLinesAreNotShownAsProse(t *testing.T) {
	file := "/tmp/roost-attach-test/notes.txt"
	att := []core.Attachment{{Kind: core.AttachmentFile, Name: "notes.txt", Path: file}}
	for _, tc := range []struct {
		name, in, want string
	}{
		{"mention", "see file\n@" + file, "see file"},
		{"quoted mention", "see file\n@\"" + file + "\"", "see file"},
		{"hermes ref", "see file\n@file:notes.txt", "see file"},
		{"bare path", "see file\n" + file, "see file"},
		{"only a reference", "@" + file, ""},
		{"no reference", "see file", "see file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripAttachmentRefLines(tc.in, att); got != tc.want {
				t.Fatalf("stripAttachmentRefLines(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	// A line that is prose mentioning a path is left alone.
	if got := stripAttachmentRefLines("please read /etc/hosts carefully", att); got != "please read /etc/hosts carefully" {
		t.Fatalf("prose was stripped: %q", got)
	}
}

// The projection reaches the transcript rows a read returns.
func TestTranscriptProjectionStripsReferencesFromStoredRows(t *testing.T) {
	file := "/tmp/roost-attach-test/shot.png"
	events := []core.Event{{
		ID: "u1", Kind: core.EventMessage, Role: core.RoleUser,
		Text:        "look\n@" + file,
		Attachments: []core.Attachment{{Kind: core.AttachmentImage, Name: "shot.png", Path: file}},
	}}
	out := projectAttachmentRefs(events)
	if out[0].Text != "look" {
		t.Fatalf("projected text = %q, want %q", out[0].Text, "look")
	}
	if len(out[0].Attachments) != 1 {
		t.Fatalf("projection dropped the attachment row: %+v", out[0])
	}
	// The input slice is not mutated.
	if events[0].Text == "look" {
		t.Fatal("projectAttachmentRefs mutated its input")
	}
}

// The echo of a message whose transport is still in flight is never dropped by
// a read: nothing has been accepted yet, so no read can contain it.
func TestInFlightEchoSurvivesARead(t *testing.T) {
	a := newTestNoSource(t)
	k := core.SessionKey{Source: "s", ID: "one"}
	a.sent = map[core.SessionKey]*core.Event{
		k: {ID: localSentID, Kind: core.EventMessage, Role: core.RoleUser, Text: "waiting"},
	}
	a.sentMeta = map[core.SessionKey]sentMeta{k: {}}
	events := []core.Event{{ID: "pane-one", Kind: core.EventScreen, Role: core.RoleSystem, Text: "screen"}}
	if a.settleSent(k, events) {
		t.Fatal("an in-flight echo was dropped by a read")
	}
	if a.sent[k] == nil {
		t.Fatal("the in-flight echo is gone")
	}
}

// Once accepted, a screen-backed read settles the echo at once; a row-backed
// read settles it after a few reads, so a message that is about to arrive is
// not dropped early.
func TestSettleSentRules(t *testing.T) {
	k := core.SessionKey{Source: "s", ID: "one"}
	screen := []core.Event{{ID: "pane-one", Kind: core.EventScreen, Role: core.RoleSystem, Text: "screen"}}
	rows := []core.Event{{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "hi"}}

	a := newTestNoSource(t)
	a.sent = map[core.SessionKey]*core.Event{k: {ID: localSentID, Kind: core.EventMessage, Role: core.RoleUser, Text: "hello"}}
	a.sentMeta = map[core.SessionKey]sentMeta{k: {accepted: time.Now()}}
	if !a.settleSent(k, screen) || a.sent[k] != nil {
		t.Fatal("a screen-backed read did not settle the echo")
	}

	a.sent = map[core.SessionKey]*core.Event{k: {ID: localSentID, Kind: core.EventMessage, Role: core.RoleUser, Text: "hello"}}
	a.sentMeta = map[core.SessionKey]sentMeta{k: {accepted: time.Now()}}
	for i := 0; i < sentEchoReads-1; i++ {
		if a.settleSent(k, rows) {
			t.Fatalf("row-backed echo dropped after only %d read(s)", i+1)
		}
	}
	if !a.settleSent(k, rows) || a.sent[k] != nil {
		t.Fatal("a row-backed echo was not settled after the read budget")
	}
}

// A message that only had an attachment, sent to Hermes, is recognised by the
// bracketed sentence Hermes writes in its place.
func TestAttachmentOnlyMessageMatchesSynthesisedText(t *testing.T) {
	sent := &core.Event{
		Role: core.RoleUser, Kind: core.EventMessage, Text: "",
		Attachments: []core.Attachment{{Kind: core.AttachmentImage, Name: "shot.png"}},
	}
	events := []core.Event{{
		ID: "u1", Kind: core.EventMessage, Role: core.RoleUser,
		Text: "[User attached image: shot.png]",
	}}
	if !sentPresent(events, sent) {
		t.Fatal("a synthesised attachment-only copy was not recognised")
	}
	if sentPresent([]core.Event{{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "something else"}}, sent) {
		t.Fatal("an unrelated message was taken for the attachment-only send")
	}
}

// screenFixture is a terminal-backed runtime: it only reports a pane screen,
// never per-message rows, and it stores the prompt text with the attachment
// references the adapter appended.
type screenFixture struct {
	mu       sync.Mutex
	screen   string
	sessions []core.Session
	sent     []core.SendRequest
}

func (f *screenFixture) Close() error { return nil }
func (f *screenFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapAttachments
}
func (f *screenFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.Session(nil), f.sessions...), nil
}
func (f *screenFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return []core.Event{{ID: "pane-one", Kind: core.EventScreen, Role: core.RoleSystem, Text: f.screen}}, nil
}
func (f *screenFixture) Send(_ context.Context, req core.SendRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, req)
	f.screen += "\n$ " + adapter.AttachmentText(req.Text, req.Attachments)
	for i := range f.sessions {
		f.sessions[i].Status = core.StatusDone
	}
	return nil
}

// rowFixture reports each accepted prompt as a user row, like Hermes does.
type rowFixture struct {
	mu       sync.Mutex
	sessions []core.Session
	events   []core.Event
	requests []core.SendRequest
	status   core.Status
	// echo makes Send append the runtime's own row, as a message-reporting
	// runtime does; a test that writes the row itself leaves it off.
	echo bool
}

func (f *rowFixture) Close() error { return nil }
func (f *rowFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapAttachments | core.CapInterrupt
}
func (f *rowFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]core.Session, len(f.sessions))
	copy(out, f.sessions)
	for i := range out {
		out[i].Status = f.status
	}
	return out, nil
}
func (f *rowFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.Event(nil), f.events...), nil
}
func (f *rowFixture) Send(_ context.Context, req core.SendRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	if f.echo {
		f.events = append(f.events, core.Event{
			ID: "u" + strings.Repeat("x", len(f.events)+1), Kind: core.EventMessage, Role: core.RoleUser,
			Text: req.Text, Attachments: copyAttachments(req.Attachments), At: time.Now(),
		})
	}
	return nil
}
func (f *rowFixture) Interrupt(context.Context, string) error { return nil }

// The all-settings row and the sent-message echo live in different layers;
// this keeps the shared tester import used by the helpers above honest.
var _ = ui.NewTester

// Sending the same words twice in a row is two messages, not one: the echo of
// the second is matched against the row that arrived after it, never against
// the earlier identical row.
func TestRepeatedPromptIsNotMistakenForItsOwnEcho(t *testing.T) {
	f := &rowFixture{
		sessions: []core.Session{{ID: "one", Source: "q", Title: "Repeat", Status: core.StatusIdle, Writable: true}},
		status:   core.StatusIdle,
		echo:     true,
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "q", Kind: core.KindHermes, Name: "Repeat"}, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, "q", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "q", ID: "one"}
	a.open(k)
	waitLoad(t, a)

	for round := 0; round < 2; round++ {
		// The echo matching is what is under test here, not the turn gate:
		// let the next prompt go out directly as an idle session's would.
		a.queueGates = nil
		a.composer.Set("continue")
		a.send()
		waitForApp(t, a, func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return len(f.requests) == round+1
		})
		a.refreshTranscript()
		for i := 0; i < 20; i++ {
			a.drainPending()
			time.Sleep(5 * time.Millisecond)
		}
	}
	rows, _ := a.transcriptRows()
	users := 0
	for _, e := range rows {
		if e.Role == core.RoleUser {
			users++
			if e.ID == localSentID {
				t.Fatal("an echo of a repeated prompt stayed in the transcript")
			}
		}
	}
	if users != 2 {
		t.Fatalf("transcript has %d user rows for two identical prompts, want 2", users)
	}
}

// A terminal-backed runtime stores only the prompt text, with the references
// the adapter appended. Every agent must draw that message the same way: the
// words, and the file beside them, never the path in the prose.
func TestTerminalBackedAttachmentTextBecomesRows(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "shot.png")
	txt := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(img, mediaPNG(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txt, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Exactly what the adapter sends: an image as a bare path, a file as an
	// @mention.
	stored := "look at these\n" + img + "\n@" + txt
	events := []core.Event{{
		ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: stored,
	}}
	out := projectAttachmentRefs(events)
	if out[0].Text != "look at these" {
		t.Fatalf("prose kept the reference lines: %q", out[0].Text)
	}
	if len(out[0].Attachments) != 2 {
		t.Fatalf("inferred %d attachments, want 2: %+v", len(out[0].Attachments), out[0].Attachments)
	}
	if out[0].Attachments[0].Kind != core.AttachmentImage || out[0].Attachments[0].Name != "shot.png" || out[0].Attachments[0].Path != img {
		t.Fatalf("image row = %+v", out[0].Attachments[0])
	}
	if out[0].Attachments[1].Kind != core.AttachmentFile || out[0].Attachments[1].Name != "notes.txt" || out[0].Attachments[1].Size != 5 {
		t.Fatalf("file row = %+v", out[0].Attachments[1])
	}
	// A message that was only a reference keeps the row and drops the text.
	only := projectAttachmentRefs([]core.Event{{ID: "u2", Kind: core.EventMessage, Role: core.RoleUser, Text: "@" + txt}})
	if only[0].Text != "" || len(only[0].Attachments) != 1 {
		t.Fatalf("attachment-only message = %+v", only[0])
	}
	// A sentence that mentions a path is prose, not a reference.
	prose := projectAttachmentRefs([]core.Event{{ID: "u3", Kind: core.EventMessage, Role: core.RoleUser, Text: "please check /etc/hosts for me"}})
	if prose[0].Text != "please check /etc/hosts for me" || len(prose[0].Attachments) != 0 {
		t.Fatalf("prose was rewritten: %+v", prose[0])
	}
	// A mid-message path is left alone too: the adapters append references,
	// so only trailing lines are peeled.
	mid := projectAttachmentRefs([]core.Event{{ID: "u4", Kind: core.EventMessage, Role: core.RoleUser, Text: "@" + txt + "\nand then explain it"}})
	if mid[0].Text != "@"+txt+"\nand then explain it" || len(mid[0].Attachments) != 0 {
		t.Fatalf("a mid-message reference was peeled: %+v", mid[0])
	}
}

// The projection is idempotent: the reading cache keeps projected events, and
// a later read of the same conversation must not strip anything more.
func TestAttachmentProjectionIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	once := projectAttachmentRefs([]core.Event{{
		ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "see\n@" + file,
	}})
	twice := projectAttachmentRefs(once)
	if len(twice[0].Attachments) != 1 || twice[0].Text != "see" || twice[0].Attachments[0].Path != file {
		t.Fatalf("second projection changed the event: %+v", twice[0])
	}
}

// Hermes answers a staged file with "@file:<ref>" in the prompt text and stores
// that in the message body. The echo must match it and the stored copy must
// lose the reference line once the file row carries the same fact.
func TestHermesFileRefIsMatchedAndStripped(t *testing.T) {
	file := "/tmp/roost-hermes-ref/notes.txt"
	events := []core.Event{{
		ID: "u1", Kind: core.EventMessage, Role: core.RoleUser,
		Text: "see\n@file:notes.txt",
	}}
	sent := &core.Event{
		Role: core.RoleUser, Kind: core.EventMessage, Text: "see",
		Attachments: []core.Attachment{{Kind: core.AttachmentFile, Name: "notes.txt", Path: file}},
	}
	if !sentPresent(events, sent) {
		t.Fatal("a Hermes @file: copy was not recognised as the sent message")
	}
	out := projectAttachmentRefs(events)
	if out[0].Text != "see" {
		t.Fatalf("the @file: line stayed in the prose: %q", out[0].Text)
	}
	if len(out[0].Attachments) != 1 || out[0].Attachments[0].Name != "notes.txt" {
		t.Fatalf("the inferred row = %+v", out[0].Attachments)
	}
}
