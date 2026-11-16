package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/asuka/host/fake"
	"github.com/egoist/asuka/ops"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
	rui "github.com/vst93/roost/internal/ui"
)

// fakeSource is the Source the tests mount the app with: no database, no
// goroutines of its own, deterministic data.
type fakeSource struct {
	sessions   []proto.Session
	transcript map[string][]proto.Event
	listErr    error
	trErr      error

	// M3-H2's write side. send is the fake turn; nil means a turn that answers
	// "ok" in the session it was given. log records what it was asked (from the
	// sending goroutine, hence the mutex inside sendLog).
	send func(ctx context.Context, req SendRequest) (SendResult, error)
	log  *sendLog
}

// sendLog is what the fake turn was asked, safe to read from the test's
// goroutine while a turn runs.
type sendLog struct {
	mu   sync.Mutex
	reqs []SendRequest
}

func (l *sendLog) add(r SendRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reqs = append(l.reqs, r)
}

func (l *sendLog) all() []SendRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]SendRequest(nil), l.reqs...)
}

func (f fakeSource) Send(ctx context.Context, req SendRequest) (SendResult, error) {
	if f.log != nil {
		f.log.add(req)
	}
	if f.send != nil {
		return f.send(ctx, req)
	}
	return SendResult{SessionID: req.SessionID, Text: "ok"}, nil
}

func (f fakeSource) Sessions(context.Context) ([]proto.Session, error) {
	return f.sessions, f.listErr
}

func (f fakeSource) Transcript(_ context.Context, id string) ([]proto.Event, error) {
	if f.trErr != nil {
		return nil, f.trErr
	}
	return f.transcript[id], nil
}

func fixture() fakeSource {
	at := time.Now().Add(-4 * time.Minute)
	return fakeSource{
		sessions: []proto.Session{
			// s1 is a session roost created itself (the Hermes adapter labels those
			// "roost"): one press sends. s2 came from Feishu, which roost does not
			// own: it is external (docs/M2-D0.md §3).
			{ID: "s1", Agent: "hermes", Title: "Fix the build", Source: "roost", UpdatedAt: &at, Status: proto.StatusDone},
			{ID: "s2", Agent: "hermes", Title: "", Source: "feishu", UpdatedAt: &at, Status: proto.StatusUnknown},
		},
		transcript: map[string][]proto.Event{
			"s1": {
				{ID: 1, Type: proto.EventSessionMeta},
				{ID: 2, Type: proto.EventUserMessage, Text: "why is it red", Timestamp: at},
				{ID: 3, Type: proto.EventThinking, Text: "look at the log", Timestamp: at},
				{ID: 4, Type: proto.EventToolCall, ToolName: "web_search", Text: `{"q":"herdr"}`, Timestamp: at},
				{ID: 5, Type: proto.EventAssistantText, Text: "fixed it", Timestamp: at},
			},
		},
	}
}

// absFrame is v's frame in the window's coordinates: the host's frames are
// relative to the parent, and a row's second line is several levels down.
func absFrame(v *fake.View) [4]float32 {
	f := v.Frame
	for p := v.Parent; p != nil; p = p.Parent {
		f[0] += p.Frame[0]
		f[1] += p.Frame[1]
	}
	return f
}

// sendInert reports whether pressing the send circle asks the source for
// nothing.
//
// The circle is a pressable View, not a platform button (docs/M3-H5.md §1: a
// GtkButton cannot be 32 points wide), so there is no `Disabled` prop to ask —
// what gates it is send() itself, and whether a press starts a turn is exactly
// that fact, seen from the user's side.

// waitTurns waits until the fake source has recorded n turns. The record is
// made on the sending goroutine, not on the main thread, so "the button was
// pressed" and "the source saw a turn" are two different instants: checking
// inertness before the first record lands counts the first turn as a second
// (flaky by construction, M7-H2 found it).
func waitTurns(t *testing.T, log *sendLog, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(log.all()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("source saw %d turns, want %d", len(log.all()), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func sendInert(t *testing.T, a *uitest.App, log *sendLog) bool {
	t.Helper()
	before := len(log.all())
	a.Tap(sendLabel)
	return len(log.all()) == before
}

// TestAppExternalChip is the row's half of §3: a session roost does not own says
// so, in the row, after the time — and a session it does own does not.
func TestAppExternalChip(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(fixture()) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Expect(rui.ExternalLabel) // s2 is from Feishu

	// The chip is on the row's second line (below its title) and inside the
	// 264-point sidebar: the row's 52 points did not have to grow for it.
	chip := absFrame(a.Get(rui.ExternalLabel))
	title := absFrame(a.Get("(untitled)"))
	if chip[1] <= title[1] {
		t.Errorf("chip at y=%v, want it on the second line (title at y=%v)", chip[1], title[1])
	}
	if chip[0]+chip[2] > sidebarWidth {
		t.Errorf("chip ends at x=%v, want it inside the %d-point sidebar", chip[0]+chip[2], sidebarWidth)
	}
	if chip[3] > sessionRowHeight {
		t.Errorf("chip is %v tall, want it inside the %d-point row", chip[3], sessionRowHeight)
	}

	only := fixture()
	only.sessions = only.sessions[:1] // s1, which roost created
	a = uitest.Mount(t, func() ui.Node { return AppWith(only) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("1 session")
	a.ExpectNo(rui.ExternalLabel)
}

// externalFixture is the app on an external session (s2, from Feishu) with a
// transcript of its own, plus a log of the turns that were asked for.
func externalFixture(t *testing.T) (fakeSource, *sendLog) {
	t.Helper()
	log := &sendLog{}
	src := fixture()
	src.log = log
	src.transcript["s2"] = []proto.Event{{ID: 1, Type: proto.EventUserMessage, Text: "from feishu"}}
	return src, log
}

// TestAppExternalSendNeedsConfirmation is §3: the first Send on an external
// session only arms the button (and says why); the second one sends, once.
func TestAppExternalSendNeedsConfirmation(t *testing.T) {
	src, log := externalFixture(t)
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("(untitled)")
	a.WaitFor("from feishu")

	a.Type(placeholder, "hello there")
	a.Tap(sendLabel)
	a.Expect(externalConfirmText)
	if n := len(log.all()); n != 0 {
		t.Fatalf("the first press sent %d turns, want none", n)
	}
	a.ExpectNo(sendingLabel)

	a.Tap(sendLabel)
	a.WaitGone(sendingLabel)
	a.ExpectNo(externalConfirmText)
	reqs := log.all()
	if len(reqs) != 1 {
		t.Fatalf("the source was asked for %d turns, want 1", len(reqs))
	}
	if reqs[0].SessionID != "s2" || reqs[0].Text != "hello there" || reqs[0].New {
		t.Errorf("turn = %+v, want s2 / %q / not new", reqs[0], "hello there")
	}
}

// TestAppExternalConfirmResets is §3's other half: typing, Esc and switching
// session all disarm the confirmation, and none of them sends anything.
func TestAppExternalConfirmResets(t *testing.T) {
	src, log := externalFixture(t)
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("(untitled)")
	a.WaitFor("from feishu")
	a.Type(placeholder, "hello")

	// ① typing again disarms it.
	a.Tap(sendLabel)
	a.Expect(externalConfirmText)
	a.Type(placeholder, "hello!")
	a.ExpectNo(externalConfirmText)

	// ② Esc disarms it.
	a.Tap(sendLabel)
	a.Expect(externalConfirmText)
	if !a.Key("escape") {
		t.Fatal("the composer did not take Escape")
	}
	a.ExpectNo(externalConfirmText)

	// ③ switching session disarms it, and coming back does not re-arm it.
	a.Tap(sendLabel)
	a.Expect(externalConfirmText)
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.ExpectNo(externalConfirmText)
	a.Tap("(untitled)")
	a.WaitFor("from feishu")
	a.ExpectNo(externalConfirmText)

	if n := len(log.all()); n != 0 {
		t.Fatalf("the source was asked for %d turns, want none", n)
	}
}

// TestAppChannelTag is §4: the header says which channel the window is on, and
// a source-less window says nothing rather than guessing.
func TestAppChannelTag(t *testing.T) {
	src := fixture()
	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelDirectHermes, endpoint: "http://127.0.0.1:9119"})
	}, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Expect(hermesLabelPrefix + "127.0.0.1:9119")

	a = uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelDirectHerdr})
	}, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Expect(localHerdrLabel)

	a = uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.ExpectNo(hermesLabelPrefix, localHerdrLabel, hubLabelPrefix)
}

// TestChannelLabel is the three values §4 names, in one place.
func TestChannelLabel(t *testing.T) {
	cases := []struct {
		kind channelKind
		url  string
		want string
	}{
		{channelDirectHermes, "http://127.0.0.1:9119", "hermes · 127.0.0.1:9119"},
		{channelDirectHermes, "127.0.0.1:9122", "hermes · 127.0.0.1:9122"},
		{channelDirectHermes, "", "hermes"},
		{channelDirectHerdr, "", "local · herdr"},
		{channelHub, "127.0.0.1:7799", "hub · 127.0.0.1:7799"},
		{channelHub, "http://192.168.1.9:7799/", "hub · 192.168.1.9:7799"},
		{channelNone, "", ""},
	}
	for _, c := range cases {
		if got := channelLabel(c.kind, c.url); got != c.want {
			t.Errorf("channelLabel(%v, %q) = %q, want %q", c.kind, c.url, got, c.want)
		}
	}
	// A config that names no channel is read off its Source.
	if got := channelTag(&hermesSource{}, channelNone, "http://127.0.0.1:9119"); got != hermesLabelPrefix+"127.0.0.1:9119" {
		t.Errorf("channelTag(hermesSource) = %q, want hermes · 127.0.0.1:9119", got)
	}
	// M3-H6 §4 / M16-H7: the suffix says which failure it is. Nothing answering
	// is (offline); a service that answered and refused the token is (token),
	// because it is up and a paste fixes it. ok and failed keep the plain tag.
	hubTag := channelLabel(channelHub, "127.0.0.1:7799")
	for _, c := range []struct {
		state connState
		want  string
	}{
		{connUnreachable, hubTag + " (offline)"},
		{connUnauthorized, hubTag + " (token)"},
		{connOK, hubTag},
		{connFailed, hubTag},
	} {
		if got := stateTag(hubTag, c.state); got != c.want {
			t.Errorf("stateTag(%v) = %q, want %q", c.state, got, c.want)
		}
	}
	if got := stateTag("", connUnreachable); got != "" {
		t.Errorf("stateTag(\"\") = %q, want empty", got)
	}
	if got := channelTag(newHTTPSource(hubConfig{URL: "http://127.0.0.1:7799", Token: "t"}), channelNone, ""); got != "hub · 127.0.0.1:7799" {
		t.Errorf("channelTag(httpSource) = %q, want hub · 127.0.0.1:7799", got)
	}
}

// TestAppListAndTranscript is the M3-H1 UI contract: the count, a title with an
// "(untitled)" fallback, the empty state, and a tool line that folds and opens.
func TestAppListAndTranscript(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(fixture()) }, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("2 sessions")
	a.Expect("Fix the build", "(untitled)")
	a.Expect("Pick a session")
	a.ExpectNo("▸ web_search")

	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.Expect("You", "Assistant", "thinking", "▸ web_search")
	a.ExpectNo("session_meta")  // the boundary marker is not rendered
	a.ExpectNo(`{"q":"herdr"}`) // a folded tool line hides its text

	a.Tap("▸ web_search")
	a.Expect("▾ web_search", `{"q":"herdr"}`)

	a.Tap("▾ web_search")
	a.Expect("▸ web_search")
	a.ExpectNo(`{"q":"herdr"}`)
}

// TestRealHermesStartup mounts the real App (the real hermesSource) in the fake
// host: no window, no display, no screenshot, but the exact startup path, so the
// "roost: loaded N sessions" log is the app's own. Opt-in, because it needs a
// running `hermes serve`; `go test ./...` stays hermetic without ROOST_REAL_DB=1.
func TestRealHermesStartup(t *testing.T) {
	if os.Getenv("ROOST_REAL_DB") == "" {
		t.Skip("set ROOST_REAL_DB=1 with a running `hermes serve` to read the real session list")
	}
	// Read the same list the app will read, to know what it must show.
	src := newSource()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sessions, err := src.Sessions(ctx)
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if len(sessions) == 0 {
		t.Fatal("the Hermes service listed no sessions")
	}

	a := uitest.Mount(t, App, uitest.Platform(ui.PlatformMacOS))
	a.WaitGone("Loading…")

	count := rui.CountLabel(len(sessions))
	a.Expect(count) // "194 sessions"
	t.Logf("count text on screen: %s", count)

	// Open the first session: the transcript path against the real service.
	title := rui.SessionTitle(sessions[0])
	a.Tap(title)
	a.WaitGone("Loading…")
	a.Expect(title) // the transcript's header
	t.Logf("first session %s (%q); rows on screen: %d", sessions[0].ID, title, len(a.Texts()))
}

// TestLayoutTwoPanes checks the two-pane geometry: the transcript pane starts to
// the right of the fixed-width session pane, and the empty state is in it.
func TestLayoutTwoPanes(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(fixture()) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")

	refresh := a.Get("Refresh").Frame      // in the session pane
	empty := a.Get("Pick a session").Frame // centred in the transcript pane
	if empty[0] < refresh[0]+300 {
		t.Errorf("transcript pane at x=%v, want it right of the session pane (Refresh at x=%v)", empty[0], refresh[0])
	}

	// Selecting swaps the empty state for the transcript, in that same pane.
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.ExpectNo("Pick a session")
}

// TestAppErrorsDoNotCrash: a failing source shows the error text, and the app
// keeps its empty state instead of panicking.
func TestAppErrorsDoNotCrash(t *testing.T) {
	src := fakeSource{listErr: errors.New("hermes: open: no such file")}
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("hermes: open: no such file")
	// The pick prompt yes, a count no: the read failed, so "0 sessions" would be
	// a fact about a question nobody answered (M86-B18).
	a.Expect("Pick a session")
	a.ExpectNo("0 sessions")

	// A transcript error shows in the right pane.
	src = fixture()
	src.trErr = errors.New("hermes: unknown session \"s1\"")
	a = uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor(`hermes: unknown session "s1"`)
}

// fieldText is the composer field's text as the widget holds it (not what a
// transcript row happens to say).
func fieldText(t *testing.T, a *uitest.App) string {
	t.Helper()
	return a.Get(placeholder).String(ops.PropTextFieldValue)
}

// TestAppSendTurn is the M3-H2 send contract: type, press Send, see Sending…
// with the buttons in their sending state, and after the turn the field is empty
// and the fake was asked for exactly (sessionID, text).
func TestAppSendTurn(t *testing.T) {
	log := &sendLog{}
	release := make(chan struct{})
	src := fixture()
	src.log = log
	src.send = func(_ context.Context, req SendRequest) (SendResult, error) {
		<-release // hold the turn open so the sending state can be inspected
		return SendResult{SessionID: req.SessionID, Text: "OK"}, nil
	}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.Expect(sendLabel, cancelLabel, placeholder)

	a.Type(placeholder, "reply with exactly: OK")
	a.Tap(sendLabel)
	waitTurns(t, log, 1) // the first turn exists before "a second one" can be counted

	// ② while the turn runs: Sending… shows, the field is disabled, Cancel is
	// not, the circle is inert (a second press starts no second turn), and the
	// text is still there (and editable in the widget's value, so nothing is
	// lost if the turn fails).
	a.Expect(sendingLabel)
	if !a.Disabled(placeholder) {
		t.Error("the field is editable while a turn is running")
	}
	if !sendInert(t, a, log) {
		t.Error("Send started a second turn while one was running")
	}
	if a.Disabled(cancelLabel) {
		t.Error("Cancel is disabled while a turn is running")
	}
	if got := fieldText(t, a); got != "reply with exactly: OK" {
		t.Errorf("field during the turn = %q, want the text still in it", got)
	}

	close(release)
	a.WaitGone(sendingLabel)

	// ① the fake got exactly (sessionID, text).
	reqs := log.all()
	if len(reqs) != 1 {
		t.Fatalf("the source was asked for %d turns, want 1", len(reqs))
	}
	if reqs[0].SessionID != "s1" || reqs[0].Text != "reply with exactly: OK" || reqs[0].New {
		t.Errorf("turn = %+v, want s1 / %q / not new", reqs[0], "reply with exactly: OK")
	}

	// Success empties the field and hands the composer back.
	if got := fieldText(t, a); got != "" {
		t.Errorf("field after the turn = %q, want empty", got)
	}
	if a.Disabled(placeholder) {
		t.Error("the field is still disabled after the turn")
	}
	a.Expect("why is it red") // the re-read transcript is on screen
}

// TestAppSendWithShortcut: Cmd/Ctrl+Enter sends too, from the field.
func TestAppSendWithShortcut(t *testing.T) {
	log := &sendLog{}
	src := fixture()
	src.log = log

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")

	a.Type(placeholder, "hi")
	if !a.Key("primary+enter") {
		t.Fatal("the composer did not take Cmd/Ctrl+Enter")
	}
	a.WaitGone(sendingLabel)

	reqs := log.all()
	if len(reqs) != 1 || reqs[0].Text != "hi" {
		t.Fatalf("turns = %+v, want one with text \"hi\"", reqs)
	}
}

// TestAppSendFailure: a failed turn shows its reason above the field and keeps
// the text, so the retry costs one click and no typing.
func TestAppSendFailure(t *testing.T) {
	src := fixture()
	src.send = func(context.Context, SendRequest) (SendResult, error) {
		return SendResult{}, errors.New("hermes: chat exited 1: boom")
	}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")

	a.Type(placeholder, "reply with exactly: OK")
	a.Tap(sendLabel)
	a.WaitFor("hermes: chat exited 1: boom")
	a.WaitGone(sendingLabel)

	if got := fieldText(t, a); got != "reply with exactly: OK" {
		t.Errorf("field after a failed turn = %q, want the text kept", got)
	}
	if a.Disabled(placeholder) {
		t.Error("the field is disabled after a failed turn: it cannot be retried")
	}
}

// TestAppCancelSend: Cancel is usable while sending, and the turn's context is
// cancelled (the fake observes it), which is what kills the child process.
func TestAppCancelSend(t *testing.T) {
	started := make(chan struct{}, 1)
	ctxDone := make(chan error, 1)
	src := fixture()
	src.send = func(ctx context.Context, _ SendRequest) (SendResult, error) {
		started <- struct{}{}
		<-ctx.Done()
		ctxDone <- ctx.Err()
		return SendResult{}, ctx.Err()
	}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")

	a.Type(placeholder, "slow question")
	a.Tap(sendLabel)
	<-started
	a.Expect(sendingLabel)
	a.Tap(cancelLabel)
	a.WaitFor(cancelledText)
	a.WaitGone(sendingLabel)

	if err := <-ctxDone; !errors.Is(err, context.Canceled) {
		t.Errorf("the turn's context ended with %v, want context.Canceled", err)
	}
	if got := fieldText(t, a); got != "slow question" {
		t.Errorf("field after Cancel = %q, want the text kept", got)
	}
	if a.Disabled(placeholder) {
		t.Error("the field is disabled after Cancel")
	}
}

// TestAppMergesIncrementalFrames is ④: one reply arrives as several
// assistant_text frames ("AG" + "AIN", as Hermes really sends it) and must read
// as one bubble, "AGAIN".
func TestAppMergesIncrementalFrames(t *testing.T) {
	src := fixture()
	src.transcript["s1"] = []proto.Event{
		{ID: 1, Type: proto.EventUserMessage, Text: "reply with exactly: AGAIN"},
		{ID: 2, Type: proto.EventAssistantText, Text: "AG"},
		{ID: 3, Type: proto.EventAssistantText, Text: "AIN"},
	}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("AGAIN")
	a.ExpectNo("AG", "AIN") // not two bubbles
}

// TestAppLiveFramesMerge is the same rule on the live path: frames a running
// turn streams are merged as they arrive, before any re-read.
func TestAppLiveFramesMerge(t *testing.T) {
	release := make(chan struct{})
	src := fixture()
	src.send = func(_ context.Context, req SendRequest) (SendResult, error) {
		for _, part := range []string{"AG", "AIN"} {
			if err := req.OnEvent(proto.SendEvent{Type: proto.EventAssistantText, Text: part}); err != nil {
				return SendResult{}, err
			}
		}
		<-release
		return SendResult{SessionID: req.SessionID, Text: "AGAIN"}, nil
	}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")

	a.Type(placeholder, "reply with exactly: AGAIN")
	a.Tap(sendLabel)
	a.WaitFor("AGAIN")      // both frames, one bubble, while the turn still runs
	a.ExpectNo("AG", "AIN") // and not one bubble per frame
	a.Expect(sendingLabel)
	close(release)
	a.WaitGone(sendingLabel)
}

// TestAppComposerNeedsSession is ⑤: with nothing selected the composer is there
// but unusable, and Pick a session still says what to do.
func TestAppComposerNeedsSession(t *testing.T) {
	log := &sendLog{}
	src := fixture()
	src.log = log
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Expect("Pick a session", sendLabel, cancelLabel, placeholder)

	for _, text := range []string{cancelLabel, placeholder} {
		if !a.Disabled(text) {
			t.Errorf("%q is enabled with no session selected", text)
		}
	}
	if !sendInert(t, a, log) {
		t.Error("Send asked for a turn with no session selected")
	}

	// Selecting one hands the composer over.
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	if a.Disabled(placeholder) {
		t.Error("the composer is still disabled after selecting a session")
	}
	if !a.Disabled(cancelLabel) {
		t.Error("Cancel is enabled with no turn running")
	}
}

// TestAppNewSession: New session clears the transcript and enables the composer;
// its first Send creates a session in $HOME, and the app switches to the id the
// turn reports.
func TestAppNewSession(t *testing.T) {
	log := &sendLog{}
	src := fixture()
	src.log = log
	src.send = func(_ context.Context, req SendRequest) (SendResult, error) {
		return SendResult{SessionID: "s9", Text: "hello"}, nil
	}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")

	a.Tap(newLabel)
	a.WaitGone("why is it red")
	a.Expect(newTitle)

	a.Type(placeholder, "first turn")
	a.Tap(sendLabel)
	a.WaitGone(sendingLabel)

	reqs := log.all()
	if len(reqs) != 1 {
		t.Fatalf("the source was asked for %d turns, want 1", len(reqs))
	}
	if !reqs[0].New || reqs[0].SessionID != "" {
		t.Errorf("turn = %+v, want New with no session id", reqs[0])
	}
	if want := homeDir(); reqs[0].Cwd != want {
		t.Errorf("new session cwd = %q, want %q", reqs[0].Cwd, want)
	}
	a.Expect("s9") // the header follows the session the turn created
}

// TestRealHermesSend proves the app's write path against the real adapter: the
// exact call the composer makes (Source.Send → internal/agent/hermes.Send),
// with --new in /tmp/roost-probe so no existing session — and no session the
// user is working in — is touched. Opt-in, like TestRealHermesStartup.
func TestRealHermesSend(t *testing.T) {
	if os.Getenv("ROOST_REAL_SEND") == "" {
		t.Skip("set ROOST_REAL_SEND=1 to run one real headless turn in /tmp/roost-probe")
	}
	var streamed []proto.SendEvent
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := newSource().Send(ctx, SendRequest{
		New:  true,
		Cwd:  "/tmp/roost-probe",
		Text: "reply with exactly: OK",
		OnEvent: func(ev proto.SendEvent) error {
			streamed = append(streamed, ev)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.SessionID == "" {
		t.Error("the turn reported no session id")
	}
	if !strings.Contains(res.Text, "OK") {
		t.Errorf("reply = %q, want it to contain OK", res.Text)
	}
	t.Logf("session %s, %d streamed events, reply %q", res.SessionID, len(streamed), res.Text)
}

// TestAppLiveDoesNotGlue: the turn's streamed frames are a run of their own. The
// transcript's last assistant bubble is a different message, so "OK" must not
// become "fixed itOK".
func TestAppLiveDoesNotGlue(t *testing.T) {
	release := make(chan struct{})
	src := fixture() // s1 ends with the assistant's "fixed it"
	src.send = func(_ context.Context, req SendRequest) (SendResult, error) {
		if err := req.OnEvent(proto.SendEvent{Type: proto.EventAssistantText, Text: "OK"}); err != nil {
			return SendResult{}, err
		}
		<-release
		return SendResult{SessionID: req.SessionID, Text: "OK"}, nil
	}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")

	a.Type(placeholder, "hi")
	a.Tap(sendLabel)
	a.WaitFor("OK")
	a.Expect("fixed it") // its own bubble, not "fixed itOK"
	a.Expect(sendingLabel)
	close(release)
	a.WaitGone(sendingLabel)
}

// TestAppTurnDoesNotLeakIntoAnotherSession: navigating away while a turn runs
// keeps that turn's frames out of the session the reader moved to.
func TestAppTurnDoesNotLeakIntoAnotherSession(t *testing.T) {
	release := make(chan struct{})
	src := fixture()
	src.transcript["s2"] = []proto.Event{{ID: 1, Type: proto.EventUserMessage, Text: "other session"}}
	src.send = func(_ context.Context, req SendRequest) (SendResult, error) {
		<-release
		if err := req.OnEvent(proto.SendEvent{Type: proto.EventAssistantText, Text: "LATE ANSWER"}); err != nil {
			return SendResult{}, err
		}
		return SendResult{SessionID: req.SessionID, Text: "LATE ANSWER"}, nil
	}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")

	a.Type(placeholder, "hi")
	a.Tap(sendLabel)
	a.Expect(sendingLabel)

	a.Tap("(untitled)") // move to another session mid-turn
	a.WaitFor("other session")
	close(release)
	a.WaitGone(sendingLabel)

	a.ExpectNo("LATE ANSWER") // the turn belongs to s1, not to what is on screen
	a.Expect("other session")
}
