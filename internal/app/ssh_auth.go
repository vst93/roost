package app

import (
	"net"
	"os"
	"path/filepath"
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
	// keyData is imported key material from the form (phones); a saved
	// imported key is read from the vault by the caller.
	keyData []byte
}

// sshConfigWith builds the tunnel description for src. remoteAddr is the
// socket or address on the far side of the tunnel; an empty remoteAddr with a
// remoteKind asks the host for the tool's default socket.
func sshConfigWith(src core.Source, remoteAddr, remoteKind string, secrets sshSecrets) relay.SSHConfig {
	return relay.SSHConfig{
		Host: src.SSHHost, User: src.SSHUser, Port: src.SSHPort, RemoteAddr: remoteAddr, RemoteKind: remoteKind,
		Auth: src.SSHAuth, KeyPath: src.SSHKeyPath,
		Password: secrets.password, KeyPassphrase: secrets.keyPassphrase, KeyData: secrets.keyData,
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
	case core.KindHermes:
		return "hermes"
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
		if remoteAddr != "" {
			remoteKind = ""
		}
		return remoteAddr, remoteKind, "", ""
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

// normalizeSSHTarget accepts the common ways an SSH target is written or
// pasted into the host field: "user@host", "host:port",
// "ssh://user@host:port" and a bracketed IPv6 address. Empty user and port
// fields are filled from the target; values already in those fields win.
func normalizeSSHTarget(hostInput, userInput, portInput string) (host, user, port string) {
	host = strings.TrimSpace(hostInput)
	user = strings.TrimSpace(userInput)
	port = strings.TrimSpace(portInput)
	if host == "" {
		return host, user, port
	}
	if len(host) > len("ssh://") && strings.EqualFold(host[:len("ssh://")], "ssh://") {
		host = strings.TrimSpace(host[len("ssh://"):])
		host = strings.TrimRight(host, "/")
	}
	if i := strings.LastIndex(host, "@"); i >= 0 {
		if user == "" {
			user = strings.TrimSpace(host[:i])
		}
		host = strings.TrimSpace(host[i+1:])
	}
	if host == "" {
		return host, user, port
	}
	if strings.HasPrefix(host, "[") {
		if h, p, err := net.SplitHostPort(host); err == nil {
			host = h
			if port == "" && p != "" {
				port = p
			}
		} else if strings.HasSuffix(host, "]") {
			host = strings.TrimSpace(host[1 : len(host)-1])
		}
	} else if strings.Count(host, ":") == 1 {
		if h, p, err := net.SplitHostPort(host); err == nil {
			host = h
			if port == "" && p != "" {
				port = p
			}
		}
	}
	return host, user, port
}

// validSSHHost rejects values that are not a single host name or IP address
// after normalizeSSHTarget has removed a scheme, user and port.
func validSSHHost(host string) bool {
	if host == "" {
		return false
	}
	return !strings.ContainsAny(host, " \t\r\n/\\@[]")
}

func validSSHUser(user string) bool {
	return user == "" || !strings.ContainsAny(user, " \t\r\n@/:")
}

// normalizeSSHFormSignals rewrites the visible SSH fields before a test or
// save, so pasting "ubuntu@dev.example.com:2222" fills the user and port
// fields the person sees rather than only changing what is dialed.
func (a *App) normalizeSSHFormSignals() {
	if a.form.transport.Peek() != 1 {
		return
	}
	host, user, port := normalizeSSHTarget(a.form.sshHost.Peek(), a.form.sshUser.Peek(), a.form.sshPort.Peek())
	if host != a.form.sshHost.Peek() {
		a.form.sshHost.Set(host)
	}
	if user != a.form.sshUser.Peek() {
		a.form.sshUser.Set(user)
	}
	if port != a.form.sshPort.Peek() {
		a.form.sshPort.Set(port)
	}
}

// expandSSHKeyPath resolves the ~ form stored key paths use to an absolute
// path for the picker and the preflight check.
func expandSSHKeyPath(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, p[1:]), nil
	}
	return p, nil
}
