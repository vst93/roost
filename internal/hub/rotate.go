package hub

import (
	"crypto/subtle"
	"net/http"
	"sync"
	"time"
)

// Token rotation (M15-H6).
//
// A hub is meant to stay up: it holds the agent connection a phone or a browser
// is paired with. Before this, the only way to replace a leaked token was to
// restart `roostd serve`, which drops every SSE stream and forces a re-pair.
//
// Rotation keeps two tokens alive for a bounded window instead: the freshly
// minted one, and the one it replaced for TokenGrace. Clients that were mid-poll
// get to finish; a client that never picks up the new token simply stays locked
// out once the window closes. Two rules keep the window from becoming a second
// door:
//
//   - only the *current* token can rotate. A token in its grace period can read
//     (so a running turn is not cut off) but cannot mint its successor; a
//     leaked old token therefore cannot keep itself alive.
//   - persistence happens before the swap. If the token file cannot be written,
//     nothing changes and the caller gets a 500 saying so — a rotate that only
//     lives in memory would break every client on the next restart.

// DefaultRotateGrace is how long the replaced token keeps working. Five minutes
// is long enough for a browser tab to finish a request and short enough that a
// leaked token is not a lasting credential.
const DefaultRotateGrace = 5 * time.Minute

// tokenRing is the accepted-token set: current plus, inside the grace window,
// the previous one. It is the only mutable piece of auth state, so it owns its
// own lock; ServeHTTP reads it on every request.
type tokenRing struct {
	mu     sync.RWMutex
	cur    string
	prev   string
	prevTo time.Time // zero means "no grace token"
}

func newTokenRing(current string) *tokenRing { return &tokenRing{cur: current} }

// check reports whether got is accepted now, and whether it is the current
// token. Both comparisons always run, in constant time, so the response time
// does not reveal which token matched (or that the grace token exists).
func (t *tokenRing) check(got string, now time.Time) (ok, isCurrent bool) {
	t.mu.RLock()
	cur, prev, prevTo := t.cur, t.prev, t.prevTo
	t.mu.RUnlock()
	if prevTo.IsZero() || !now.Before(prevTo) {
		prev = ""
	}
	curOK := subtle.ConstantTimeCompare([]byte(got), []byte(cur)) == 1
	prevOK := false
	if prev != "" {
		prevOK = subtle.ConstantTimeCompare([]byte(got), []byte(prev)) == 1
	}
	return curOK || prevOK, curOK
}

// rotate makes next the current token and keeps the old one until now+grace. It
// returns the end of the grace window (zero when grace is off).
func (t *tokenRing) rotate(next string, now time.Time, grace time.Duration) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	old := t.cur
	t.cur = next
	if grace <= 0 || old == "" || old == next {
		t.prev, t.prevTo = "", time.Time{}
		return time.Time{}
	}
	t.prev, t.prevTo = old, now.Add(grace)
	return t.prevTo
}

// rotateResponse is the body of POST /api/v1/token/rotate. It is the one
// response that must never be cached: Cache-Control is set by the handler.
type rotateResponse struct {
	Token string `json:"token"`
	// PreviousValidUntil is when the replaced token stops working (RFC 3339).
	// Absent when rotation had no grace window to grant.
	PreviousValidUntil string `json:"previous_valid_until,omitempty"`
	// GraceSeconds is the same window as a number, for a client that would
	// rather compute than parse.
	GraceSeconds int `json:"grace_seconds"`
	// Persisted says whether the new token was written where a restart will
	// find it. false is honest, not an error: a hub started with --token has
	// no file to write.
	Persisted bool `json:"persisted"`
	// Note explains a false Persisted, or is empty.
	Note string `json:"note,omitempty"`
}

// handleRotate mints a new bearer token. Authentication already happened
// (ServeHTTP); this is the stricter check that the caller presented the current
// token rather than one riding its grace window.
func (s *Server) handleRotate(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	got := bearerToken(r.Header.Get("Authorization"))
	if _, isCurrent := s.tokens.check(got, now); !isCurrent {
		w.Header().Set("WWW-Authenticate", `Bearer realm="roost"`)
		writeError(w, http.StatusUnauthorized, CodeUnauthorized,
			"rotation requires the current token; the previous token only stays valid for reads until its grace period ends")
		return
	}

	next, err := NewToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternal, "token rotation failed: "+oneLine(err.Error()))
		return
	}
	persisted := false
	if s.persistToken != nil {
		if err := s.persistToken(next); err != nil {
			// Persistence is part of the swap: a token that only exists in this
			// process would be replaced by the old one on the next start, and
			// the client that just stored it would be locked out.
			writeError(w, http.StatusInternalServerError, CodeInternal,
				"token rotation failed, the current token is unchanged: "+oneLine(err.Error()))
			return
		}
		persisted = true
	}
	until := s.tokens.rotate(next, now, s.tokenGrace)

	resp := rotateResponse{
		Token:        next,
		GraceSeconds: int(s.tokenGrace / time.Second),
		Persisted:    persisted,
	}
	if !until.IsZero() {
		resp.PreviousValidUntil = until.UTC().Format(time.RFC3339)
	}
	if !persisted {
		resp.Note = "no token file to write (hub started with --token or ROOST_TOKEN): the new token is only valid until this process restarts"
	}
	if s.logf != nil {
		s.logf("token rotated (persisted=%t, previous valid until %s)", persisted, orNever(until))
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}

func orNever(t time.Time) string {
	if t.IsZero() {
		return "never (no grace)"
	}
	return t.UTC().Format(time.RFC3339)
}
