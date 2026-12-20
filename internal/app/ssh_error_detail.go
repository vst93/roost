package app

import (
	"context"
	"errors"
	"net"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/relay"
)

// sshErrorDetail returns a short, human-readable detail for an SSH failure,
// or "" when the error carries nothing more than the classified cause. It is
// shown under the hint in the source diagnostics and the offline state so a
// person can tell a wrong passphrase from a rejected key, a refused socket or a
// reset handshake without reading roost's source.
//
// Only whitelisted shapes are rendered: raw error text is never shown, because
// it can contain URLs, usernames or (in a proxy error) credentials. The marker
// test in source_diagnostics_test.go pins that.
func sshErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	var unavailable *adapter.Unavailable
	if errors.As(err, &unavailable) && unavailable.Err != nil {
		err = unavailable.Err
	}
	switch {
	case errors.Is(err, relay.ErrSSHHandshake):
		return detailForSSHHandshake(err)
	case errors.Is(err, relay.ErrSSHHostKey):
		return detailForSSHHostKey(err)
	case errors.Is(err, relay.ErrSSHRemote):
		return detailForSSHRemote(err)
	case errors.Is(err, relay.ErrSSHAuth):
		return detailForSSHAuth(err)
	}
	return ""
}

func detailForSSHHandshake(err error) string {
	var netErr net.Error
	msg := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return S("sshDetail.handshakeTimeout")
	case strings.Contains(msg, "connection reset"), strings.Contains(msg, "broken pipe"):
		return S("sshDetail.handshakeReset")
	case strings.Contains(msg, "no common algorithm"), strings.Contains(msg, "no matching"),
		strings.Contains(msg, "key exchange failed"), strings.Contains(msg, "handshake failed: ssh: no"):
		return S("sshDetail.handshakeAlgorithm")
	case strings.Contains(msg, "unable to authenticate"):
		return S("sshDetail.handshakeAuth")
	case strings.Contains(msg, "EOF"), strings.Contains(msg, "connection refused"):
		return S("sshDetail.handshakeEOF")
	}
	return ""
}

func detailForSSHHostKey(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "revoked"):
		return S("sshDetail.hostKeyRevoked")
	case strings.Contains(msg, "does not match"), strings.Contains(msg, "mismatch"):
		return S("sshDetail.hostKeyMismatch")
	case strings.Contains(msg, "unreadable"), strings.Contains(msg, "record"):
		return S("sshDetail.hostKeyUnreadable")
	}
	return ""
}

func detailForSSHRemote(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "no remote target"), strings.Contains(msg, "no candidate"):
		return S("sshDetail.remoteNoTarget")
	case strings.Contains(msg, "could not discover"), strings.Contains(msg, "discover"):
		return S("sshDetail.remoteDiscoveryFailed")
	case strings.Contains(msg, "rejected"), strings.Contains(msg, "connect failed"),
		strings.Contains(msg, "could not be opened"), strings.Contains(msg, "could not be reached"):
		return S("sshDetail.remoteSocketFailed")
	}
	return ""
}

func detailForSSHAuth(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "needs a passphrase"):
		return S("sshDetail.authNeedsPassphrase")
	case strings.Contains(msg, "could not be decrypted"):
		return S("sshDetail.authBadPassphrase")
	case strings.Contains(msg, "cannot read the private key file"), strings.Contains(msg, "private key path"):
		return S("sshDetail.authKeyFile")
	case strings.Contains(msg, "could not be read"), strings.Contains(msg, "unsupported"):
		return S("sshDetail.authKeyUnreadable")
	case strings.Contains(msg, "no SSH agent"), strings.Contains(msg, "no private key available"), strings.Contains(msg, "no private key configured"):
		return S("sshDetail.authNoCredentials")
	case strings.Contains(msg, "refused"), strings.Contains(msg, "permission denied"):
		return S("sshDetail.authRefused")
	}
	return ""
}
