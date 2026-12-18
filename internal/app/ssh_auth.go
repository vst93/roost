package app

import (
	"strings"

	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
)

// sshSecrets are the SSH credentials that live in the system keychain (or, in
// the settings form, in memory until saved). The authentication method and key
// path are part of the saved source; the password and the key passphrase are
// not.
type sshSecrets struct {
	password      string
	keyPassphrase string
}

// sshConfigWith builds the tunnel description for src. remoteAddr is the
// socket or address on the far side of the tunnel; an empty remoteAddr with a
// remoteKind asks the host for the tool's default socket.
func sshConfigWith(src core.Source, remoteAddr, remoteKind string, secrets sshSecrets) relay.SSHConfig {
	return relay.SSHConfig{
		Host: src.SSHHost, User: src.SSHUser, Port: src.SSHPort, RemoteAddr: remoteAddr, RemoteKind: remoteKind,
		Auth: src.SSHAuth, KeyPath: src.SSHKeyPath,
		Password: secrets.password, KeyPassphrase: secrets.keyPassphrase,
	}
}

// remoteDefaultKind names the far-side default a source falls back to when it
// carries no explicit remote socket path: Hermes listens on loopback TCP and
// needs none, while herdr and herdr-core have their own socket discovery.
func remoteDefaultKind(kind core.SourceKind) string {
	switch kind {
	case core.KindHerdrTUI:
		return "herdr"
	case core.KindHerdrCore:
		return "herdr-core"
	}
	return ""
}

// sshTunnelTargets resolves the far-side addresses an SSH source dials: the
// API socket and, for herdr, the terminal control socket. An explicit socket
// in the source wins; otherwise the host's default is resolved when dialing.
func sshTunnelTargets(src core.Source) (remoteAddr, remoteKind, terminalAddr, terminalKind string) {
	remoteAddr = strings.TrimSpace(src.SSHRemoteAddr)
	if remoteAddr == "" {
		remoteAddr = strings.TrimSpace(src.Addr)
	}
	remoteKind = remoteDefaultKind(src.Kind)
	if src.Kind == core.KindHermes {
		if remoteAddr == "" {
			remoteAddr = "127.0.0.1:9119"
		}
		return remoteAddr, "", "", ""
	}
	if remoteAddr != "" {
		remoteKind = ""
	}
	if src.Kind == core.KindHerdrTUI {
		terminalKind = "herdr-client"
		if remoteAddr != "" {
			if socket, ok := herdrtui.ClientSocketPath(remoteAddr); ok {
				terminalAddr, terminalKind = socket, ""
			}
		}
	}
	return remoteAddr, remoteKind, terminalAddr, terminalKind
}

// sshAuthIndex maps the stored method to the form's segment index and back.
// The segment order matches remoteTransportChoices' style: agent, key, password.
var sshAuthMethods = []string{"agent", "key", "password"}

func sshAuthIndex(method string) int {
	switch method {
	case "key":
		return 1
	case "password":
		return 2
	}
	return 0
}

func sshAuthMethod(index int) string {
	if index >= 0 && index < len(sshAuthMethods) {
		return sshAuthMethods[index]
	}
	return "agent"
}
