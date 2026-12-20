package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/relay"
)

func TestSourceFailureStructuredAndPrivate(t *testing.T) {
	old := i18n.Get()
	t.Cleanup(func() { i18n.Set(old) })
	// A marker, not a credential. Raw error text may contain anything; even
	// credential-looking error words must not override the structured type.
	marker := "ISOLATED_PRIVATE_ERROR_BODY"
	cases := []struct {
		name string
		err  error
		key  string
	}{
		{"401", &hermes.HTTPError{Status: 401, Body: marker}, "source.auth"},
		{"403", &hermes.HTTPError{Status: 403, Body: marker}, "source.denied"},
		{"503", fmt.Errorf("wrapped %w", &hermes.HTTPError{Status: 503, Detail: marker}), "source.server"},
		{"unknown_http", &hermes.HTTPError{Status: 418, Body: "authentication failed " + marker}, "source.unknown"},
		{"unknown_words", errors.New("401 unauthorized " + marker), "source.unknown"},
		{"network", &url.Error{Op: "Get", URL: "http://" + marker + "@127.0.0.1", Err: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}}, "source.unreachable"},
		{"deadline", &adapter.Unavailable{Addr: marker, Err: context.DeadlineExceeded}, "source.timeout"},
		{"path", &os.PathError{Op: "stat", Path: marker, Err: os.ErrNotExist}, "source.missing"},
		{"capability", &adapter.Unsupported{What: marker}, "source.unsupported"},
		{"unavailable_eof", &adapter.Unavailable{Addr: marker, Err: fmt.Errorf("eof %s", marker)}, "source.unreachable"},
		{"ssh_auth", fmt.Errorf("dial: %w: %s", relay.ErrSSHAuth, marker), "source.sshAuth"},
		{"ssh_host_key", fmt.Errorf("handshake: %w: %s", relay.ErrSSHHostKey, marker), "source.sshHostKey"},
		{"ssh_remote", fmt.Errorf("channel: %w: %s", relay.ErrSSHRemote, marker), "source.sshRemote"},
		{"ssh_handshake", fmt.Errorf("handshake: %w: %s", relay.ErrSSHHandshake, marker), "source.sshHandshake"},
		{"nil", nil, "source.unknown"},
	}
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, tc := range cases {
			t.Run(string(lang)+"/"+tc.name, func(t *testing.T) {
				title, hint := sourceFailure(tc.err)
				if !strings.HasPrefix(title, S(tc.key)) || hint != S(tc.key+"Hint") {
					t.Fatalf("classification: %q / %q", title, hint)
				}
				if strings.Contains(sourceErrorText(tc.err), marker) {
					t.Fatal("private error detail exposed")
				}
			})
		}
	}
}

func TestSSHErrorDetailNamesTheCauseWithoutLeakingRawText(t *testing.T) {
	old := i18n.Get()
	t.Cleanup(func() { i18n.Set(old) })
	marker := "ISOLATED_PRIVATE_ERROR_BODY"
	cases := []struct {
		name string
		err  error
		key  string
	}{
		{"auth needs passphrase", fmt.Errorf("dial: %w: the private key needs a passphrase", relay.ErrSSHAuth), "sshDetail.authNeedsPassphrase"},
		{"auth bad passphrase", fmt.Errorf("dial: %w: the private key could not be decrypted with that passphrase", relay.ErrSSHAuth), "sshDetail.authBadPassphrase"},
		{"auth refused", fmt.Errorf("dial: %w: the server refused the offered credentials", relay.ErrSSHAuth), "sshDetail.authRefused"},
		{"handshake reset", fmt.Errorf("%w: read tcp: connection reset by peer", relay.ErrSSHHandshake), "sshDetail.handshakeReset"},
		{"handshake eof", fmt.Errorf("%w: EOF", relay.ErrSSHHandshake), "sshDetail.handshakeEOF"},
		{"handshake algorithm", fmt.Errorf("%w: ssh: no common algorithm for host key", relay.ErrSSHHandshake), "sshDetail.handshakeAlgorithm"},
		{"host key mismatch", fmt.Errorf("%w: host key does not match the recorded one", relay.ErrSSHHostKey), "sshDetail.hostKeyMismatch"},
		{"remote no target", fmt.Errorf("%w: no remote target among [/tmp/x.sock]", relay.ErrSSHRemote), "sshDetail.remoteNoTarget"},
		{"remote socket failed", fmt.Errorf("%w: remote socket /tmp/x.sock could not be opened: rejected", relay.ErrSSHRemote), "sshDetail.remoteSocketFailed"},
	}
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, tc := range cases {
			t.Run(string(lang)+"/"+tc.name, func(t *testing.T) {
				got := sshErrorDetail(tc.err)
				if got != S(tc.key) {
					t.Fatalf("detail = %q, want %q", got, S(tc.key))
				}
				// The classified text may name the cause, never echo raw text.
				wrapped := fmt.Errorf("%s: %v", tc.err, marker)
				if strings.Contains(sshErrorDetail(wrapped), marker) || strings.Contains(sourceErrorText(wrapped), marker) {
					t.Fatal("raw error detail exposed")
				}
			})
		}
	}
}
