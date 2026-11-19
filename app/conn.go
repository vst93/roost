package main

// The channel's verdict (M3-H6 §3): is there a service at that address, and does
// it accept us?
//
// Three of the answers are states a person acts on differently, and the main
// area says a different thing for each:
//
//	connOK            the service answered. The list is the list, even when it
//	                  is empty — "0 sessions" is then a fact, not a guess.
//	connUnauthorized  it answered 401/403: the service is up, the token is not
//	                  accepted. The guidance says so in its own sentence.
//	connUnreachable   nothing answered (refused, timed out, DNS): the guidance is
//	                  the command that starts the service, and a Retry.
//
// connFailed is the fourth answer, and it exists so the three above stay honest:
// the service answered something roost cannot use (a 500, a body that is not
// roost JSON, a refused request). That is not "connect to it" and it is not "the
// token" — it keeps its own sentence in the list's error line, exactly as before
// this milestone.
//
// Everything here is a decision about an answer, not an I/O call: the verdict is
// computed from a status code and a body (connStateOfStatus) or from an error a
// Source already returned (connStateOfErr). That is what makes it testable
// against an httptest server and a closed listener, with no real 9119 or 7799
// anywhere (conn_test.go).

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/i18n"
)

// connState is one channel's verdict.
type connState int

const (
	// connOK is "it answered". The list and the count may be shown.
	connOK connState = iota
	// connUnauthorized is "it answered, and refused the token".
	connUnauthorized
	// connUnreachable is "nothing answered at that address".
	connUnreachable
	// connFailed is "it answered, badly". Its own sentence stays on screen.
	connFailed
)

// unavailable reports whether the channel cannot be read at all, and therefore
// whether the main area shows the connect guidance instead of a list. Both
// "nothing is there" and "it will not take my token" are unusable channels; they
// differ in what the guidance says and in the header's suffix (channel.go's
// stateTag: "(offline)" vs "(token)"), not in whether the guidance shows.
func (st connState) unavailable() bool {
	return st == connUnauthorized || st == connUnreachable
}

// String is for test failure messages and logs, never for the screen: the
// window's words are main.go's constants.
func (st connState) String() string {
	switch st {
	case connOK:
		return "ok"
	case connUnauthorized:
		return "unauthorized"
	case connUnreachable:
		return "unreachable"
	case connFailed:
		return "failed"
	}
	return "unknown"
}

// connStateOfStatus is the verdict for one HTTP answer. body is what the answer
// said, as far as it was read; it matters for the services that report a missing
// token in the body rather than only in the status (Hermes answers 401 with
// {"error":"unauthenticated"} / {"error":"no_cookie"}, and a proxy in front of it
// may pass that through as a 403).
//
// 502/503/504 are connFailed on purpose: the thing that answered is a hub or a
// proxy, and it is telling roost why the agent behind it failed ("chat exited
// 1: …"). Turning that into "nothing is listening, start it" would replace a real
// cause with wrong advice.
func connStateOfStatus(status int, body []byte) connState {
	switch {
	case status >= 200 && status <= 299:
		return connOK
	case status == 401 || status == 403:
		return connUnauthorized
	case gatewayStatus(status):
		// M30-H13: a gateway status is an answer about the thing *behind* it, and
		// a hub quotes the agent's refusal verbatim in that body ("HTTP 401:
		// Unauthorized (body: {\"error\":\"unauthenticated\"})"). Matching words
		// here called that a rejected hub token and offered "Use the hub's token"
		// — a fix that cannot work, for a credential problem roost cannot even
		// see from the browser. The status decides.
		return connFailed
	case saysUnauthorized(body):
		return connUnauthorized
	}
	return connFailed
}

// unauthorizedWords are what a service says when the token, not the service, is
// the problem. They are matched case-insensitively against the body: a body that
// says "unauthenticated" is the token's fault whatever status carried it.
var unauthorizedWords = []string{
	"unauthenticated",
	"not authenticated",
	"unauthorized",
	"no_cookie",
	"invalid token",
	"missing token",
	"invalid bearer",
}

// saysUnauthorized reports whether an answer's body blames the credentials.
func saysUnauthorized(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	text := strings.ToLower(string(body))
	for _, word := range unauthorizedWords {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

// connStateOfErr is the verdict for a Source's error (nil is connOK).
//
// The typed errors come first, because they are what the adapters already say:
// internal/hermes wraps a refused dial in *UnreachableError and a 401 in
// *HTTPError, and source_http has its own pair (unreachableError,
// unauthorizedError). A string match on the message would make the decision
// depend on wording, which is why both pairs are types.
func connStateOfErr(err error) connState {
	if err == nil {
		return connOK
	}
	if hermesapi.IsUnauthorized(err) {
		return connUnauthorized
	}
	// A hermes answer with a gateway status is an answer, not a closed port.
	// internal/hermes.IsUnreachable (below) folds 502/503/504 into "nothing is
	// listening", which is the right advice for the CLI's one-line hint but the
	// wrong verdict for the window: connStateOfStatus calls the very same statuses
	// connFailed, so the direct channel and the hub channel would disagree about
	// one answer. The typed status wins over the coarser predicate.
	var he *hermesapi.HTTPError
	if errors.As(err, &he) && gatewayStatus(he.Status) {
		return connFailed
	}
	if hermesapi.IsUnreachable(err) {
		return connUnreachable
	}
	var ue *unreachableError
	if errors.As(err, &ue) {
		return connUnreachable
	}
	var ae *unauthorizedError
	if errors.As(err, &ae) {
		return connUnauthorized
	}
	// M148-F6: the hub answered 503, and its message quotes the transport error
	// it hit on the far side ("... dial tcp 127.0.0.1:59119: connect: connection
	// refused"). The string fallback below (isTransportFailure) matches that
	// quote and called the answer connUnreachable — so a real hub's 503 has never
	// reached the window as a 503: the main area said "Connect to a hub" and the
	// one actionable thing in the answer, the command that starts the missing
	// service, was never drawn. The type is the fact; the wording is the far
	// machine's. It is checked before the wording for exactly that reason.
	var ue2 *unavailableError
	if errors.As(err, &ue2) {
		return connFailed
	}
	// A deadline is "it did not answer", which is the guidance's business; a
	// cancel is the Cancel button and must not be read as a broken channel.
	if errors.Is(err, context.DeadlineExceeded) {
		return connUnreachable
	}
	if errors.Is(err, context.Canceled) {
		return connFailed
	}
	if isTransportFailure(err) {
		return connUnreachable
	}
	return connFailed
}

// gatewayStatus reports the statuses that mean "the thing that answered is a
// proxy or a hub, and what it fronts failed": 502, 503, 504. It is the same set
// connStateOfStatus refuses to call connUnreachable.
func gatewayStatus(status int) bool {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// isTransportFailure reports a failure below HTTP: no connection was made
// (refused, unreachable network, DNS) or the one made timed out. Anything else
// — a decode error, a 500 — is the service answering, so it stays connFailed.
func isTransportFailure(err error) bool {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"connection refused",
		"no such host",
		"network is unreachable",
		"no route to host",
		"i/o timeout",
		"connection reset by peer",
		"server misbehaving",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// repairHintOf is the fix for a channel that answered "the thing behind me is not
// running" (M148-F6): the hub said 503, its body names the cause, and — since
// this round — carries the bare command that starts the missing service.
//
// Only the hub's 503 has one. A 500 or a 502 is an answer whose cause is not a
// command (the adapter failed, the agent exited), and inventing "start it with …"
// for those would replace a real cause with wrong advice — the same mistake
// connStateOfStatus refuses to make by matching words in a gateway body. So the
// type decides, and everything else is empty.
func repairHintOf(err error) repairHint {
	var ue *unavailableError
	if !errors.As(err, &ue) {
		return repairHint{}
	}
	text := strings.TrimSpace(ue.message)
	if text == "" {
		text = i18n.S(i18n.KeyRepairAgentDown)
	}
	return repairHint{Text: text, Hint: strings.TrimSpace(ue.hint), Command: strings.TrimSpace(ue.command)}
}
