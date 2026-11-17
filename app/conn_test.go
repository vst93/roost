package main

// The three-way verdict (M3-H6 §3) under test: ok / unauthorized / unreachable,
// plus the fourth answer (a service that answered badly) that keeps the list's
// own error line.
//
// Nothing here touches a real 9119 or 7799: the two answers come from an
// httptest server, and "nothing is there" comes from a listener that was open a
// moment ago and is closed now, so the kernel refuses the connection instead of
// the test waiting on a timeout.

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/asuka/ops"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/hub"
)

// connStateOfGET is one real GET, classified: the request half of the state
// machine, which is what a Source does before the verdict is made.
func connStateOfGET(t *testing.T, u string) connState {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return connStateOfErr(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return connStateOfStatus(resp.StatusCode, body)
}

// TestConnStatesOverHTTP is the spec's three answers, each from a real HTTP
// exchange: 200 + JSON is ok, 401 + {"error":"unauthenticated"} is unauthorized,
// a closed listener is unreachable.
func TestConnStatesOverHTTP(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   connState
	}{
		{"ok", http.StatusOK, `{"sessions":[],"total":0}`, connOK},
		{"unauthorized", http.StatusUnauthorized, `{"error":"unauthenticated"}`, connUnauthorized},
		// Hermes' own 401 body, and the 403 a proxy in front of it may make of
		// it: the body still names the credentials, so it is the same verdict.
		{"no_cookie", http.StatusForbidden, `{"error":"no_cookie"}`, connUnauthorized},
		{"answered badly", http.StatusInternalServerError, `{"error":"boom"}`, connFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()

			if got := connStateOfGET(t, srv.URL); got != c.want {
				t.Errorf("connState of %d %s = %v, want %v", c.status, c.body, got, c.want)
			}
		})
	}

	t.Run("unreachable", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		addr := listener.Addr().String()
		_ = listener.Close() // nothing is listening there now

		if got := connStateOfGET(t, "http://"+addr); got != connUnreachable {
			t.Errorf("connState of a closed port = %v, want unreachable", got)
		}
	})
}

// TestConnStateOfHubSource is the same three answers through the path the app
// actually takes: the hub source's own errors, classified.
func TestConnStateOfHubSource(t *testing.T) {
	server := newHubServer(t, hubFixture(), "tok")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"}).Sessions(ctx); connStateOfErr(err) != connOK {
		t.Errorf("a good token = %v, want ok (err %v)", connStateOfErr(err), err)
	}
	if _, err := newHTTPSource(hubConfig{URL: server.URL, Token: "stale"}).Sessions(ctx); connStateOfErr(err) != connUnauthorized {
		t.Errorf("a wrong token = %v, want unauthorized (err %v)", connStateOfErr(err), err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	if _, err := newHTTPSource(hubConfig{URL: "http://" + addr, Token: "tok"}).Sessions(ctx); connStateOfErr(err) != connUnreachable {
		t.Errorf("a closed port = %v, want unreachable (err %v)", connStateOfErr(err), err)
	}

	// A hub that answers 200 with something that is not roost JSON is a broken
	// answer, not a dead service: the guidance would be the wrong advice.
	junk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "not json")
	}))
	defer junk.Close()
	if _, err := newHTTPSource(hubConfig{URL: junk.URL, Token: "tok"}).Sessions(ctx); connStateOfErr(err) != connFailed {
		t.Errorf("a non-JSON 200 = %v, want failed (err %v)", connStateOfErr(err), err)
	}
}

// TestConnStateOfStatusKeepsUnavailableTogether: both unusable answers show the
// guidance and say (offline); only ok and failed show a list.
func TestConnStateOfStatusKeepsUnavailableTogether(t *testing.T) {
	for _, st := range []connState{connUnauthorized, connUnreachable} {
		if !st.unavailable() {
			t.Errorf("%v.unavailable() = false, want true", st)
		}
	}
	for _, st := range []connState{connOK, connFailed} {
		if st.unavailable() {
			t.Errorf("%v.unavailable() = true, want false", st)
		}
	}
	if got := connStateOfErr(nil); got != connOK {
		t.Errorf("connStateOfErr(nil) = %v, want ok", got)
	}
	// The Cancel button is not a broken channel.
	if got := connStateOfErr(context.Canceled); got != connFailed {
		t.Errorf("connStateOfErr(cancelled) = %v, want failed", got)
	}
}

// TestAppShowsHermesUnauthorized is the direct channel's 401 (M3-H6 §3): the
// same guidance as an unreachable service, plus the sentence that says the
// address is right and the token is not — and no "0 sessions", because roost
// never read a list. M16-H7: the header says (token), not (offline), because the
// service answered.
func TestAppShowsHermesUnauthorized(t *testing.T) {
	src := fixture()
	// The error internal/hermes returns for a 401: a typed one, so the verdict
	// does not depend on the wording.
	src.listErr = &hermesapi.HTTPError{
		Method: http.MethodGet, Path: "/api/sessions",
		Status: http.StatusUnauthorized, Body: `{"error":"unauthenticated"}`,
	}

	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelDirectHermes, endpoint: "http://127.0.0.1:9119"})
	}, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor(connectHermesTitle)
	a.Expect(connectHermesLine, connectHermesUnauthorized)
	a.Expect(openSettingsLabel, retryLabel)
	a.Expect("hermes · 127.0.0.1:9119 (token)")
	// M148-F6: the service is up and answered 401, so the command that starts it
	// is not the fix for this screen. Offering it was advice that could only
	// waste a trip — the fix is the token, and the panel is where it goes.
	a.ExpectNo(hermesStartCommand("http://127.0.0.1:9119"), "0 sessions", pickText, offlineSuffix)
}

// TestAppShowsEmptyHubAsZero is the other half of the rule: an empty list that
// was actually read says 0 sessions, and keeps the pick prompt — that is a fact,
// not a guess.
func TestAppShowsEmptyHubAsZero(t *testing.T) {
	server := newHubServer(t, &hubFake{}, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelHub, endpoint: server.URL})
	}, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("0 sessions")
	a.Expect(pickText)
	a.ExpectNo(connectHubTitle, offlineSuffix, tokenSuffix)
}

// TestConnectGuideNotes: only an unauthorized answer gets the second sentence,
// and each channel says its own thing.
func TestConnectGuideNotes(t *testing.T) {
	hermes := guideFor(channelDirectHermes, "http://127.0.0.1:9119", connUnauthorized, "/home/u/.config/roost/token")
	if hermes.Title != connectHermesTitle || hermes.Note != connectHermesUnauthorized {
		t.Errorf("hermes/unauthorized guide = %+v", hermes)
	}
	if got := guideFor(channelDirectHermes, "http://127.0.0.1:9119", connUnreachable, "/home/u/.config/roost/token"); got.Note != "" {
		t.Errorf("hermes/unreachable note = %q, want none", got.Note)
	}
	hub := guideFor(channelHub, "127.0.0.1:7799", connUnauthorized, "/home/u/.config/roost/token")
	if hub.Title != connectHubTitle || hub.Note != connectHubUnauthorized {
		t.Errorf("hub/unauthorized guide = %+v", hub)
	}
	// M148-F6: a hub that answered 401 is up and talking, so the command under
	// the sentence has to be the fix for the token — reading the file the hub
	// wrote — and not the command that starts a hub that is already running.
	if hub.Command != "cat /home/u/.config/roost/token" {
		t.Errorf("hub/unauthorized command = %q, want the token file", hub.Command)
	}
	// A build with no disk (the web) has no file to name and so no command: a
	// `cat` a browser cannot run is a fix that does nothing.
	if got := guideFor(channelHub, "127.0.0.1:7799", connUnauthorized, ""); got.Command != "" {
		t.Errorf("web hub/unauthorized command = %q, want none", got.Command)
	}
	// Nothing listening is the one state where starting the hub is the answer.
	if got := guideFor(channelHub, "127.0.0.1:7799", connUnreachable, "/home/u/.config/roost/token"); got.Command != hubStartCommand {
		t.Errorf("hub/unreachable command = %q, want %q", got.Command, hubStartCommand)
	}
	// M16-H7: a rejected hub token is the state token rotation (M15-H6) leaves a
	// window in, so the note has to name the fix, not just the symptom. The file
	// it names is the one `roostd serve` reads and rotation rewrites.
	if !strings.Contains(hub.Note, "~/.config/roost/token") {
		t.Errorf("hub/unauthorized note = %q, want the token file named", hub.Note)
	}
	if got := guideFor(channelHub, "127.0.0.1:7799", connUnreachable, "/home/u/.config/roost/token"); got.Note != "" {
		t.Errorf("hub/unreachable note = %q, want none", got.Note)
	}
}

// TestConnStateOfErrGatewayIsFailed is the asymmetry conn.go's own comment
// promised and did not deliver: connStateOfStatus calls a 502/503/504 failed
// ("the thing that answered is a hub or a proxy, and it is telling roost why the
// agent behind it failed"), while internal/hermes.IsUnreachable folds the same
// statuses into "nothing is listening". The typed status now wins, so one answer
// gets one verdict whichever channel it came through.
func TestConnStateOfErrGatewayIsFailed(t *testing.T) {
	for _, status := range []int{
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	} {
		err := &hermesapi.HTTPError{Method: http.MethodGet, Path: "/api/sessions", Status: status}
		if got := connStateOfErr(err); got != connFailed {
			t.Errorf("hermes %d = %v, want failed", status, got)
		}
		if got := connStateOfStatus(status, nil); got != connFailed {
			t.Errorf("status %d = %v, want failed", status, got)
		}
	}
	// The verdicts that must not have moved: a refused dial is still unreachable
	// (IsUnreachable's own *UnreachableError), and 401 is still the token.
	if got := connStateOfErr(&hermesapi.UnreachableError{URL: "http://127.0.0.1:9119"}); got != connUnreachable {
		t.Errorf("refused dial = %v, want unreachable", got)
	}
	if got := connStateOfErr(&hermesapi.HTTPError{Status: http.StatusUnauthorized}); got != connUnauthorized {
		t.Errorf("401 = %v, want unauthorized", got)
	}
}

// TestAppShowsUpstreamFailureAsAFailure is the direct channel's 502: the service
// answered badly, so the window must not claim "nothing is there" and must not
// hand over the start command — that would send a person to restart a service
// that is already answering. Its own sentence stays in the list's error line.
func TestAppShowsUpstreamFailureAsAFailure(t *testing.T) {
	src := fixture()
	src.listErr = &hermesapi.HTTPError{
		Method: http.MethodGet, Path: "/api/sessions",
		Status: http.StatusBadGateway, Detail: "upstream chat exited 1",
	}

	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelDirectHermes, endpoint: "http://127.0.0.1:9119"})
	}, uitest.Platform(ui.PlatformMacOS))

	// Has() matches a whole node's text, so the assertion is the sentence itself.
	a.WaitFor("hermes: GET /api/sessions: HTTP 502: upstream chat exited 1")
	a.ExpectNo(connectHermesTitle, hermesStartCommand("http://127.0.0.1:9119"))
}

// TestAppShowsHubUnavailableWithTheHubsHint: the hub is up, the agent behind it
// is not. The error line keeps the hub's own hint, and there is no connect
// guidance — the address and the token are both fine.
func TestAppShowsHubUnavailableWithTheHubsHint(t *testing.T) {
	backend := hubFixture()
	backend.listErr = &hub.UnavailableError{
		Err:  errors.New("hermes: cannot reach http://127.0.0.1:9119"),
		Hint: "start it with: hermes serve",
	}
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelHub, endpoint: server.URL})
	}, uitest.Platform(ui.PlatformMacOS))

	// M148-F6: the hub's sentence and its bare command, both in the main area.
	// The command is what a person pastes; it used to be prose inside the
	// sidebar's 4-line error label, which nothing could select or copy.
	a.WaitFor(repairTitle)
	a.Expect("hermes: cannot reach http://127.0.0.1:9119", "start it with: hermes serve", retryLabel)
	a.ExpectNo(connectHubTitle, hubStartCommand, pickText, "0 sessions")
}

// TestConnStateGatewayBodyIsNotATokenProblem is the bug this round found while
// wiring the hub's hint through (M30-H13): a hub answers 502 for an agent error
// and quotes the agent's own 401 verbatim in the body. Matching words in a body
// at *any* status turned that into "the hub refused your token" and offered
// "Use the hub's token", a fix that cannot work — the credential the agent
// refused is not the credential this window holds.
func TestConnStateGatewayBodyIsNotATokenProblem(t *testing.T) {
	quoted := []byte(`{"error":{"code":"upstream_error","message":"HTTP 401: Unauthorized (body: {\"error\":\"unauthenticated\",\"reason\":\"no_cookie\"})","hint":"this service wants an interactive login"}}`)
	for _, status := range []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		if got := connStateOfStatus(status, quoted); got != connFailed {
			t.Errorf("status %d quoting a 401 = %v, want failed", status, got)
		}
	}
	// The case the word match exists for must not have moved: a proxy in front of
	// the agent passes the refusal through with a status of its own.
	if got := connStateOfStatus(http.StatusForbidden, quoted); got != connUnauthorized {
		t.Errorf("403 with an unauthenticated body = %v, want unauthorized", got)
	}
	if got := connStateOfStatus(http.StatusBadRequest, []byte(`{"error":"no_cookie"}`)); got != connUnauthorized {
		t.Errorf("400 with no_cookie = %v, want unauthorized", got)
	}
}

// TestAppShowsUpstreamRefusalWithTheHubsHint is the window's half of M26-H12's
// blind spot 2: the browser (or any hub channel) gets the agent's refusal plus
// the hub's forwarded instruction, and no hub-token guidance — this window's
// token was accepted, the hub answered.
func TestAppShowsUpstreamRefusalWithTheHubsHint(t *testing.T) {
	backend := hubFixture()
	backend.listErr = errors.New(`HTTP 401: Unauthorized (body: {"error":"unauthenticated","reason":"no_cookie","login_url":"/login"})`)
	backend.authHint = "this service wants an interactive login (auth_providers: basic) — " +
		"start a second instance: HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --port 9120 --skip-build"
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelHub, endpoint: server.URL})
	}, uitest.Platform(ui.PlatformMacOS))

	// Has() matches a whole node's text, so the assertion is the error line
	// itself: the adapter's refusal, then the hub's forwarded instruction.
	a.WaitFor(`hub failed (502 Bad Gateway): HTTP 401: Unauthorized (body: {"error":"unauthenticated","reason":"no_cookie","login_url":"/login"}) — ` +
		"this service wants an interactive login (auth_providers: basic) — " +
		"start a second instance: HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --port 9120 --skip-build")
	a.ExpectNo(connectHubTitle, useHubTokenLabel, hubStartCommand)
}

// TestAppShowsHubUnavailableWithACopyableCommand is M148-F6 at the UI level, and
// it is the round's whole point: the hub answered 503 because the agent behind
// it is not running, and the one actionable part of that answer — the command
// that starts the missing service — has to be on screen as a command, not as
// prose inside a 4-line error label nothing can select or copy.
//
// The fake backend sends both shapes a real hub can send: the bare command (the
// hub this round talks to) and prose only (a hub too old to send one). The first
// draws the block and drops the duplicate sentence; the second keeps the prose,
// because a fix nobody can see is worse than one nobody can copy.
func TestAppShowsHubUnavailableWithACopyableCommand(t *testing.T) {
	backend := hubFixture()
	backend.listErr = &hub.UnavailableError{
		Err:     errors.New("hermes: cannot reach http://127.0.0.1:9119"),
		Hint:    "start it with: hermes serve",
		Command: "HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build",
	}
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelHub, endpoint: server.URL})
	}, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor(repairTitle)
	// The hub's own words for the cause, then the bare command in its block.
	a.Expect("hermes: cannot reach http://127.0.0.1:9119",
		"HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build",
		copyLabel, retryLabel, openSettingsLabel)
	// The prose wrapper is not repeated beside the block it wraps.
	a.ExpectNo("start it with: hermes serve")
	// This is not a connect problem: the hub is up, the token was accepted.
	a.ExpectNo(connectHubTitle, connectHubLine, pickText, "0 sessions")

	// The block's Copy button carries the command and nothing else — not the
	// sentence around it, which is the bug a "copy the whole label" design has.
	a.Tap(copyLabel)
	copied := a.Host.Commands(ops.CmdCopy)
	if len(copied) != 1 {
		t.Fatalf("Copy sent %d clipboard commands, want 1", len(copied))
	}
	if got := string(copied[0].Value.Bytes); got != "HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build" {
		t.Errorf("Copy put %q on the clipboard, want the bare command", got)
	}
}

// TestAppShowsHubUnavailableProseOnly: a hub that sends the prose fix and no bare
// command (every hub before this round) keeps its sentence on screen. Dropping it
// would leave the reader with a cause and nothing to do about it.
func TestAppShowsHubUnavailableProseOnly(t *testing.T) {
	backend := hubFixture()
	backend.listErr = &hub.UnavailableError{
		Err:  errors.New("hermes: cannot reach http://127.0.0.1:9119"),
		Hint: "start it with: hermes serve",
	}
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelHub, endpoint: server.URL})
	}, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor(repairTitle)
	a.Expect("start it with: hermes serve")
	// No block, so no Copy button that would copy an empty string.
	a.ExpectNo(copyLabel)
}

// TestHub503IsAnsweredNotUnreachable is the bug this round found with a real hub
// on the other end, and no unit test could have: `roostd serve` answers 503 with
// the *upstream's* transport error quoted in the message — "... dial tcp
// 127.0.0.1:59119: connect: connection refused". connStateOfErr's last resort
// matches transport words in the text, so the answer was classified
// connUnreachable, and the window showed "Connect to a hub" with the command that
// starts the hub: two wrong sentences for a hub that was up and had just told
// roost exactly what to run.
//
// The rule is conn.go's own: a typed answer beats a string match. This pins it
// with the body a real hub sends, byte for byte.
func TestHub503IsAnsweredNotUnreachable(t *testing.T) {
	const body = `{"error":{"code":"service_unavailable",` +
		`"message":"hermes: cannot reach http://127.0.0.1:59119: Get \"http://127.0.0.1:59119/api/sessions?limit=100\": dial tcp 127.0.0.1:59119: connect: connection refused",` +
		`"hint":"start it with: HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build --port 59119  (then check: curl -s http://127.0.0.1:59119/api/health)",` +
		`"command":"HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build --port 59119"}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()

	_, err := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"}).Sessions(context.Background())
	if err == nil {
		t.Fatal("Sessions succeeded, want the hub's 503")
	}
	if got := connStateOfErr(err); got != connFailed {
		t.Errorf("connStateOfErr(real 503) = %v, want failed (the hub answered)", got)
	}
	repair := repairHintOf(err)
	if repair.Command != "HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build --port 59119" {
		t.Errorf("repair command = %q, want the bare line", repair.Command)
	}
	// The same error must not be read as a connect problem anywhere else either:
	// the guidance for it would say "start the hub", and the hub is right there.
	if st := connStateOfErr(err); st.unavailable() {
		t.Error("the hub's 503 was treated as an unavailable channel")
	}
}
