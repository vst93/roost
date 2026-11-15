package hub

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/proto"
)

// --- a refused credential, explained (M30-H13) ---------------------------
//
// M26-H12 taught the CLI to tell the two 401s apart — "this instance wants a
// browser login, so there is no token for you to send" versus "the token you
// sent is wrong". A browser can only reach the agent through this hub, so until
// the hub forwards that sentence, Web and mobile users read the bare refusal.
//
// The contract these tests pin down:
//   - the backend's own words ride in the envelope's hint (never in the message,
//     which stays the adapter's error verbatim);
//   - an upstream 401 stays a 502, because 401 from *this* server already means
//     "your hub token was refused" and clients act on that;
//   - a backend with nothing to say produces the envelope it produced before,
//     byte for byte;
//   - with two agents mounted, the hint comes from the surface that failed.

// AuthHint makes fakeAdapter satisfy hub.AuthHinter. The hub is told about it
// through Backend.AuthHinter, which is what the "no hint" test leaves unset: a
// value that can explain is not the same as an endpoint that asks.
func (f *fakeAdapter) AuthHint(err error) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hintCalls++
	f.hintErrs = append(f.hintErrs, err)
	return f.authHint
}

func (f *fakeAdapter) hintCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hintCalls
}

func hintServer(t *testing.T, f *fakeAdapter, hint AuthHinter) *Server {
	t.Helper()
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, AuthHinter: hint}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	return s
}

func TestRefusedCredentialKeepsTheBackendsWords(t *testing.T) {
	refusal := errors.New(`HTTP 401: Unauthorized (body: {"error":"unauthenticated"})`)

	t.Run("the hint rides in hint, the message stays the adapter's", func(t *testing.T) {
		f := &fakeAdapter{listErr: refusal}
		const want = "this service wants an interactive login (auth_providers: basic) — start a second instance: HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --port 9120 --skip-build"
		f.authHint = want
		rec := request(t, hintServer(t, f, f), http.MethodGet, "/api/v1/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusBadGateway)

		body := decode[errorEnvelope](t, rec)
		if body.Error.Hint != want {
			t.Fatalf("hint = %q, want the backend's sentence", body.Error.Hint)
		}
		if body.Error.Message != refusal.Error() {
			t.Fatalf("message = %q, want the adapter error verbatim %q", body.Error.Message, refusal.Error())
		}
		if body.Error.Code != CodeUpstream {
			t.Fatalf("code = %q, want %q", body.Error.Code, CodeUpstream)
		}
	})

	t.Run("an upstream 401 is still a 502, not this server's 401", func(t *testing.T) {
		// 401 from the hub means "your hub token was refused" and the window
		// answers it with "Use the hub's token" (M18-H9). Reporting the agent's
		// 401 as the hub's would offer a fix that cannot work.
		f := &fakeAdapter{listErr: refusal}
		f.authHint = "the token was refused"
		rec := request(t, hintServer(t, f, f), http.MethodGet, "/api/v1/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusBadGateway)
	})

	t.Run("the hinter sees the adapter's own error", func(t *testing.T) {
		// The hint is only honest if it was computed from the real failure: a
		// hub that passed nil (or a re-wrapped copy that lost the HTTP status)
		// would get an answer about nothing.
		f := &fakeAdapter{listErr: refusal}
		f.authHint = "x"
		request(t, hintServer(t, f, f), http.MethodGet, "/api/v1/sessions", testToken, "", nil)
		f.mu.Lock()
		seen := f.hintErrs
		f.mu.Unlock()
		if len(seen) != 1 || !errors.Is(seen[0], refusal) {
			t.Fatalf("hinter errors = %v, want the adapter error", seen)
		}
	})

	t.Run("nothing to say keeps the envelope as it was", func(t *testing.T) {
		// An adapter that cannot tell the two 401s apart returns "". The body
		// must be byte-identical to the pre-M30-H13 one: no empty hint field.
		f := &fakeAdapter{listErr: refusal}
		rec := request(t, hintServer(t, f, f), http.MethodGet, "/api/v1/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusBadGateway)
		if got := rec.Body.String(); !strings.Contains(got, `"code":"`+CodeUpstream+`"`) || strings.Contains(got, `"hint"`) {
			t.Fatalf("body = %q, want no hint field", got)
		}
	})

	t.Run("a backend with no AuthHinter is never asked", func(t *testing.T) {
		f := &fakeAdapter{listErr: refusal}
		rec := request(t, hintServer(t, f, nil), http.MethodGet, "/api/v1/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusBadGateway)
		if strings.Contains(rec.Body.String(), "hint") {
			t.Fatalf("body = %q, want no hint", rec.Body.String())
		}
	})

	t.Run("errors the hub decides itself do not consult the backend", func(t *testing.T) {
		// 400/404 come from this server's own argument checks. Asking the agent
		// about them would be a needless round trip to the service.
		f := &fakeAdapter{}
		f.authHint = "should not be used"
		s := hintServer(t, f, f)
		request(t, s, http.MethodGet, "/api/v1/sessions?limit=zz", testToken, "", nil)
		request(t, s, http.MethodPost, "/api/v1/sessions", testToken, `{"text":""}`, nil)
		if n := f.hintCallCount(); n != 0 {
			t.Fatalf("the hinter was called %d times for requests that never reached the adapter", n)
		}
	})
}

func TestHintComesFromTheSurfaceThatFailed(t *testing.T) {
	// Two agents, two services, two different fixes. A hub that asked the
	// primary about a mounted agent's failure would hand the user the wrong
	// command (M19-H10's reason for keeping surfaces apart).
	primary := &fakeAdapter{
		sessions: []proto.Session{{ID: "a"}},
		listErr:  errors.New("HTTP 401: Unauthorized"),
		authHint: "primary says: start a token-mode hermes",
	}
	mounted := &fakeAdapter{
		sessions: []proto.Session{{ID: "b"}},
		listErr:  errors.New("HTTP 401: Unauthorized"),
		authHint: "mounted says: pass --hermes-token",
	}
	s, err := New(
		Backend{Sessions: primary, Transcript: primary, Sender: primary, AuthHinter: primary},
		Options{
			Token:       testToken,
			PrimaryName: "hermes",
			Agents: map[string]Backend{
				"herdr": {Sessions: mounted, Transcript: mounted, Sender: mounted, AuthHinter: mounted},
			},
		},
	)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}

	rec := request(t, s, http.MethodGet, "/api/v1/agents/herdr/sessions", testToken, "", nil)
	wantStatus(t, rec, http.StatusBadGateway)
	if got := decode[errorEnvelope](t, rec).Error.Hint; got != "mounted says: pass --hermes-token" {
		t.Fatalf("mounted hint = %q", got)
	}
	if n := primary.hintCallCount(); n != 0 {
		t.Fatalf("the primary agent was asked about a mounted agent's failure (%d calls)", n)
	}

	rec = request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil)
	wantStatus(t, rec, http.StatusBadGateway)
	if got := decode[errorEnvelope](t, rec).Error.Hint; got != "primary says: start a token-mode hermes" {
		t.Fatalf("primary hint = %q", got)
	}
}

// guard: the fake must satisfy the optional interface the hub type-asserts on.
var _ AuthHinter = (*fakeAdapter)(nil)
