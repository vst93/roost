package hub

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// rotate_test.go covers M15-H6: POST /api/v1/token/rotate. Everything here runs
// against httptest handlers with a frozen clock — a rotation window measured in
// seconds is exactly the kind of thing a wall-clock test gets wrong at 3 a.m.

// clock is a settable time for Options.Now.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock {
	return &clock{t: time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)}
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func TestRotateMintsTokenAndKeepsGrace(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	clk := newClock()
	var persisted []string
	s := newServer(t, f, Options{
		Token:      testToken,
		TokenGrace: time.Minute,
		Now:        clk.now,
		PersistToken: func(tok string) error {
			persisted = append(persisted, tok)
			return nil
		},
	})

	rec := request(t, s, http.MethodPost, "/api/v1/token/rotate", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	rot := decode[rotateResponse](t, rec)
	if len(rot.Token) != 64 {
		t.Fatalf("new token length = %d, want 64 hex chars", len(rot.Token))
	}
	if rot.Token == testToken {
		t.Fatal("rotation returned the same token")
	}
	if !rot.Persisted || rot.Note != "" {
		t.Errorf("persisted = %v note = %q, want true/empty", rot.Persisted, rot.Note)
	}
	if rot.GraceSeconds != 60 {
		t.Errorf("grace_seconds = %d, want 60", rot.GraceSeconds)
	}
	wantUntil := clk.now().Add(time.Minute).Format(time.RFC3339)
	if rot.PreviousValidUntil != wantUntil {
		t.Errorf("previous_valid_until = %q, want %q", rot.PreviousValidUntil, wantUntil)
	}
	if len(persisted) != 1 || persisted[0] != rot.Token {
		t.Fatalf("persisted = %v, want exactly the new token", persisted)
	}

	// The new token works immediately; the old one still works inside the
	// window, which is the whole point (a browser tab mid-request).
	for _, tok := range []string{rot.Token, testToken} {
		if rec := request(t, s, http.MethodGet, "/api/v1/sessions", tok, "", nil); rec.Code != http.StatusOK {
			t.Errorf("sessions with %s… = %d, want 200", tok[:6], rec.Code)
		}
	}

	// One second past the window the replaced token is gone.
	clk.advance(61 * time.Second)
	if rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("old token after grace = %d, want 401", rec.Code)
	}
	if rec := request(t, s, http.MethodGet, "/api/v1/sessions", rot.Token, "", nil); rec.Code != http.StatusOK {
		t.Errorf("current token after grace = %d, want 200", rec.Code)
	}
}

// A token riding its grace window can read but must not mint the next one:
// otherwise a leaked old token could keep itself alive forever.
func TestRotateRequiresTheCurrentToken(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	clk := newClock()
	var mu sync.Mutex
	calls := 0
	s := newServer(t, f, Options{
		Token:      testToken,
		TokenGrace: time.Hour,
		Now:        clk.now,
		PersistToken: func(string) error {
			mu.Lock()
			calls++
			mu.Unlock()
			return nil
		},
	})

	first := decode[rotateResponse](t, request(t, s, http.MethodPost, "/api/v1/token/rotate", testToken, "", nil))

	rec := request(t, s, http.MethodPost, "/api/v1/token/rotate", testToken, "", nil)
	wantStatus(t, rec, http.StatusUnauthorized)
	wantCode(t, rec, CodeUnauthorized)
	if !strings.Contains(decode[errorEnvelope](t, rec).Error.Message, "current token") {
		t.Errorf("message = %q, want it to name the current-token rule", rec.Body.String())
	}
	if calls != 1 {
		t.Errorf("persist calls = %d, want 1 (a refused rotation must not write)", calls)
	}
	// The refused attempt changed nothing.
	if rec := request(t, s, http.MethodGet, "/api/v1/sessions", first.Token, "", nil); rec.Code != http.StatusOK {
		t.Errorf("token from the accepted rotation = %d, want 200", rec.Code)
	}
	// And the current token can still rotate.
	if rec := request(t, s, http.MethodPost, "/api/v1/token/rotate", first.Token, "", nil); rec.Code != http.StatusOK {
		t.Errorf("rotate with the current token = %d, want 200", rec.Code)
	}
}

// Persistence is part of the swap: if the new token cannot be written, the old
// one stays current and the caller is told, instead of the client storing a
// token that dies at the next restart.
func TestRotatePersistFailureKeepsTheOldToken(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	s := newServer(t, f, Options{
		Token: testToken,
		PersistToken: func(string) error {
			return errors.New("disk full")
		},
	})

	rec := request(t, s, http.MethodPost, "/api/v1/token/rotate", testToken, "", nil)
	wantStatus(t, rec, http.StatusInternalServerError)
	wantCode(t, rec, CodeInternal)
	if !strings.Contains(decode[errorEnvelope](t, rec).Error.Message, "disk full") {
		t.Errorf("message lost the cause: %s", rec.Body.String())
	}
	if rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil); rec.Code != http.StatusOK {
		t.Errorf("old token after a failed rotation = %d, want 200", rec.Code)
	}
}

// A hub started with --token has no file to write. It still rotates in memory,
// and says so rather than claiming persistence it does not have.
func TestRotateWithoutPersisterSaysSo(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	s := newServer(t, f, Options{Token: testToken})

	rot := decode[rotateResponse](t, request(t, s, http.MethodPost, "/api/v1/token/rotate", testToken, "", nil))
	if rot.Persisted {
		t.Error("persisted = true without a persistence hook")
	}
	if !strings.Contains(rot.Note, "restart") {
		t.Errorf("note = %q, want it to mention the restart", rot.Note)
	}
	if rec := request(t, s, http.MethodGet, "/api/v1/sessions", rot.Token, "", nil); rec.Code != http.StatusOK {
		t.Errorf("in-memory token = %d, want 200", rec.Code)
	}
}

// --rotate-grace 0 means the old token dies with the response.
func TestRotateGraceOff(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	s := newServer(t, f, Options{Token: testToken, TokenGrace: -1, Now: newClock().now})

	rot := decode[rotateResponse](t, request(t, s, http.MethodPost, "/api/v1/token/rotate", testToken, "", nil))
	if rot.PreviousValidUntil != "" {
		t.Errorf("previous_valid_until = %q, want empty", rot.PreviousValidUntil)
	}
	if rot.GraceSeconds != 0 {
		t.Errorf("grace_seconds = %d, want 0", rot.GraceSeconds)
	}
	if rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("old token with grace off = %d, want 401", rec.Code)
	}
	if rec := request(t, s, http.MethodGet, "/api/v1/sessions", rot.Token, "", nil); rec.Code != http.StatusOK {
		t.Errorf("new token = %d, want 200", rec.Code)
	}
}

// The endpoint obeys the same door rules as everything else: GET is a 405, no
// token is a 401, and ?token= is still an SSE-only affordance.
func TestRotateAuthAndMethod(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	s := newServer(t, f, Options{Token: testToken})

	if rec := request(t, s, http.MethodGet, "/api/v1/token/rotate", testToken, "", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET rotate = %d, want 405", rec.Code)
	}
	if allow := request(t, s, http.MethodGet, "/api/v1/token/rotate", testToken, "", nil).Header().Get("Allow"); allow != "POST" {
		t.Errorf("Allow = %q, want POST", allow)
	}
	rec := request(t, s, http.MethodPost, "/api/v1/token/rotate", "", "", nil)
	wantStatus(t, rec, http.StatusUnauthorized)
	wantCode(t, rec, CodeUnauthorized)
	if rec := request(t, s, http.MethodPost, "/api/v1/token/rotate?token="+testToken, "", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("rotate via ?token= = %d, want 401 (query tokens are SSE only)", rec.Code)
	}
}

// Rotation is a write to shared auth state while requests read it; this is the
// shape that races if tokenRing ever forgets its lock. Run with -race.
func TestRotateConcurrentReads(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	s := newServer(t, f, Options{Token: testToken, TokenGrace: time.Hour})

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil)
				if rec.Code != http.StatusOK && rec.Code != http.StatusUnauthorized {
					t.Errorf("unexpected status %d", rec.Code)
					return
				}
			}
		}()
	}
	tok := testToken
	for i := 0; i < 50; i++ {
		rec := request(t, s, http.MethodPost, "/api/v1/token/rotate", tok, "", nil)
		if rec.Code != http.StatusOK {
			t.Errorf("rotate %d = %d", i, rec.Code)
			break
		}
		tok = decode[rotateResponse](t, rec).Token
	}
	close(stop)
	wg.Wait()
}
