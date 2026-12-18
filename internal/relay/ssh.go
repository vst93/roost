package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// SSHConfig describes a pure-Go SSH connection to a remote Unix socket or TCP port.
type SSHConfig struct {
	Host       string
	User       string
	Port       int
	RemoteAddr string // remote Unix socket path (e.g. /run/user/1000/herdr.sock) or host:port; empty resolves the default for RemoteKind
	// RemoteKind names the default far-side target when RemoteAddr is empty:
	// "herdr" (herdr's API socket), "herdr-core" (herdr-core's socket) or
	// "herdr-client" (herdr's terminal control socket, derived from the API
	// socket). The socket is resolved on the remote host the way the tool's
	// own discovery does, so a person does not have to type it.
	RemoteKind string
	// Auth chooses how the client proves who it is: "" or "agent" uses the
	// SSH agent and the keys in ~/.ssh; "key" reads KeyPath; "password" uses
	// Password. A source that names no method keeps the old behaviour, so a
	// stored source needs no migration.
	Auth string
	// KeyPath is the private key file for Auth "key". A leading ~ expands to
	// the home directory.
	KeyPath string
	// Password is the SSH password for Auth "password".
	Password string
	// KeyPassphrase decrypts KeyPath when the key is encrypted.
	KeyPassphrase string
}

// Errors a person can act on: they say what part of the SSH handshake failed
// without echoing the host, the user or any credential.
var (
	// ErrSSHAuth reports that the server refused the credentials or that no
	// usable method was configured.
	ErrSSHAuth = errors.New("ssh: authentication failed")
	// ErrSSHHostKey reports that the host key is missing from known_hosts or
	// does not match it.
	ErrSSHHostKey = errors.New("ssh: host key not trusted")
	// ErrSSHRemote reports that the far side's socket or service could not be
	// reached, so the source may need a different remote address or the remote
	// runtime may not be running.
	ErrSSHRemote = errors.New("ssh: remote target unreachable")
	// ErrSSHHandshake reports that the TCP connection was made but the SSH
	// handshake did not complete (wrong port, not an SSH server, unsupported
	// algorithm or a dropped connection).
	ErrSSHHandshake = errors.New("ssh: handshake failed")
)

// DialSSHStdio dials an authenticated SSH session using pure Go (golang.org/x/crypto/ssh)
// without spawning an external process, and opens a direct-streamlocal (or direct-tcpip)
// channel to RemoteAddr.
func DialSSHStdio(ctx context.Context, cfg SSHConfig) (net.Conn, error) {
	remote := strings.TrimSpace(cfg.RemoteAddr)
	host := strings.TrimSpace(cfg.Host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if host == "" || (remote == "" && strings.TrimSpace(cfg.RemoteKind) == "") {
		return nil, fmt.Errorf("%w: host and remote target are required", ErrSSHHandshake)
	}
	port := cfg.Port
	if port <= 0 {
		port = 22
	}
	user := strings.TrimSpace(cfg.User)
	if user == "" {
		user = os.Getenv("USER")
		if user == "" {
			user = os.Getenv("USERNAME")
		}
	}
	auths, err := sshAuthMethods(cfg)
	if err != nil {
		return nil, err
	}
	if len(auths) == 0 {
		return nil, fmt.Errorf("%w: no SSH agent or private key available", ErrSSHAuth)
	}
	hostKeyCB, err := sshHostKeyCallback()
	if err != nil {
		return nil, err
	}
	clientCfg := &ssh.ClientConfig{
		User:            user,
		Auth:            auths,
		HostKeyCallback: hostKeyCB,
		Timeout:         10 * time.Second,
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	var d net.Dialer
	rawConn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, clientCfg)
	if err != nil {
		_ = rawConn.Close()
		return nil, classifySSHError(err)
	}
	client := ssh.NewClient(c, chans, reqs)
	if remote == "" {
		cached, ok := cachedSSHRemoteDefault(cfg)
		if !ok {
			resolved, err := resolveSSHRemoteAddr(client, cfg)
			if err != nil {
				_ = client.Close()
				return nil, err
			}
			rememberSSHRemoteDefault(cfg, resolved)
			cached = resolved
		}
		remote = cached
	}

	var stream net.Conn
	if strings.HasPrefix(remote, "/") {
		// OpenSSH direct-streamlocal@openssh.com for remote Unix domain sockets.
		ch, reqs, err := client.OpenChannel("direct-streamlocal@openssh.com", ssh.Marshal(struct {
			SocketPath string
			Reserved1  string
			Reserved2  uint32
		}{SocketPath: remote}))
		if err != nil {
			_ = client.Close()
			if strings.TrimSpace(cfg.RemoteAddr) == "" {
				forgetSSHRemoteDefault(cfg)
			}
			return nil, fmt.Errorf("%w: remote socket %s could not be opened: %v", ErrSSHRemote, remote, err)
		}
		go ssh.DiscardRequests(reqs)
		stream = &sshChannelConn{Channel: ch, client: client}
	} else {
		ch, err := client.Dial("tcp", remote)
		if err != nil {
			_ = client.Close()
			if strings.TrimSpace(cfg.RemoteAddr) == "" {
				forgetSSHRemoteDefault(cfg)
			}
			return nil, fmt.Errorf("%w: remote service %s could not be reached: %v", ErrSSHRemote, remote, err)
		}
		stream = &sshNetConn{Conn: ch, client: client}
	}
	return stream, nil
}

// resolveSSHRemoteAddr finds the default socket on the far side, the way the
// tool's own discovery does. A kind of "herdr-client" derives the terminal
// control socket from herdr's API socket.
func resolveSSHRemoteAddr(client *ssh.Client, cfg SSHConfig) (string, error) {
	kind := strings.TrimSpace(cfg.RemoteKind)
	script, ok := sshRemoteScript(kind)
	if !ok {
		return "", fmt.Errorf("%w: unknown remote target %q", ErrSSHRemote, kind)
	}
	out, err := runSSHScript(client, script)
	if err != nil {
		return "", fmt.Errorf("%w: the host did not report a default socket", ErrSSHRemote)
	}
	addr := strings.TrimSpace(out)
	if kind == "herdr-client" {
		addr = herdrClientSocketPath(addr)
	}
	if addr == "" {
		return "", fmt.Errorf("%w: the host reported no default socket", ErrSSHRemote)
	}
	return addr, nil
}

// sshRemoteDefaults caches what a host reported as its default socket, so a
// reconnecting adapter does not run a shell command on every dial. A dial that
// fails drops the entry, and the TTL drops it anyway: the far side's
// environment may have changed since.
var sshRemoteDefaults sync.Map // map[string]sshRemoteDefault

type sshRemoteDefault struct {
	at   time.Time
	addr string
}

const sshRemoteDefaultTTL = time.Minute

func sshRemoteDefaultKey(cfg SSHConfig) string {
	port := cfg.Port
	if port <= 0 {
		port = 22
	}
	return strings.TrimSpace(cfg.User) + "@" + strings.TrimSpace(cfg.Host) + ":" + strconv.Itoa(port) + "/" + strings.TrimSpace(cfg.RemoteKind)
}

func cachedSSHRemoteDefault(cfg SSHConfig) (string, bool) {
	v, ok := sshRemoteDefaults.Load(sshRemoteDefaultKey(cfg))
	if !ok {
		return "", false
	}
	d := v.(sshRemoteDefault)
	if time.Since(d.at) > sshRemoteDefaultTTL {
		return "", false
	}
	return d.addr, true
}

func rememberSSHRemoteDefault(cfg SSHConfig, addr string) {
	sshRemoteDefaults.Store(sshRemoteDefaultKey(cfg), sshRemoteDefault{at: time.Now(), addr: addr})
}

func forgetSSHRemoteDefault(cfg SSHConfig) {
	sshRemoteDefaults.Delete(sshRemoteDefaultKey(cfg))
}

// sshRemoteScript is the shell command that prints the default socket path on
// the far side, matching herdrtui.Discover and herdrcore.Discover. The snippet
// uses only double quotes, so wrapping it in single quotes for sh keeps it
// intact whatever the login shell is.
func sshRemoteScript(kind string) (string, bool) {
	const herdr = `if [ -n "$HERDR_SOCKET_PATH" ]; then printf %s "$HERDR_SOCKET_PATH"; elif [ -n "$HERDR_SOCKET" ]; then printf %s "$HERDR_SOCKET"; else d="${XDG_CONFIG_HOME:-$HOME/.config}/herdr"; if [ -n "$HERDR_SESSION" ]; then printf %s "$d/sessions/$HERDR_SESSION/herdr.sock"; else printf %s "$d/herdr.sock"; fi; fi`
	const herdrCore = `if [ -n "$HC_SOCKET" ]; then printf %s "$HC_SOCKET"; else d="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"; printf %s "$d/herdr-core/${HC_SESSION:-default}.sock"; fi`
	switch kind {
	case "herdr", "herdr-client":
		return herdr, true
	case "herdr-core":
		return herdrCore, true
	}
	return "", false
}

// runSSHScript runs a POSIX shell snippet on the far side and returns its
// output.
func runSSHScript(client *ssh.Client, script string) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	out, err := sess.Output("sh -c '" + script + "'")
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// sshHostKeyCallback verifies the host key against ~/.ssh/known_hosts and
// roost's own known_hosts file. A host that neither file records yet is
// trusted on first use and its key is written to roost's file, so later
// connections verify it; ~/.ssh is only ever read. A key that differs from a
// recorded one or is revoked is still refused.
func sshHostKeyCallback() (ssh.HostKeyCallback, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("%w: cannot locate the home directory", ErrSSHHostKey)
	}
	userPath := filepath.Join(home, ".ssh", "known_hosts")
	configDir, err := os.UserConfigDir()
	if err != nil {
		configDir = filepath.Join(home, ".config")
	}
	roostPath := filepath.Join(configDir, "roost", "known_hosts")
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		return verifyOrTrustSSHHostKey(userPath, roostPath, hostname, remote, key)
	}, nil
}

// sshKnownHostsMu serialises the check-then-append on known_hosts, so two
// concurrent dials to a new host cannot race each other into a duplicate.
var sshKnownHostsMu sync.Mutex

func verifyOrTrustSSHHostKey(userPath, roostPath, hostname string, remote net.Addr, key ssh.PublicKey) error {
	sshKnownHostsMu.Lock()
	defer sshKnownHostsMu.Unlock()
	for _, path := range []string{userPath, roostPath} {
		check, err := knownhosts.New(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("%w: known_hosts is unreadable", ErrSSHHostKey)
		}
		err = check(hostname, remote, key)
		if err == nil {
			return nil
		}
		var keyErr *knownhosts.KeyError
		var revoked *knownhosts.RevokedError
		switch {
		case errors.As(err, &revoked):
			return fmt.Errorf("%w: host key is revoked", ErrSSHHostKey)
		case errors.As(err, &keyErr) && len(keyErr.Want) == 0:
			// Unknown in this file; a later file may still record it.
		default:
			return fmt.Errorf("%w: host key does not match the recorded one", ErrSSHHostKey)
		}
	}
	address := hostname
	if address == "" && remote != nil {
		address = remote.String()
	}
	if err := appendKnownHost(roostPath, address, key); err != nil {
		return fmt.Errorf("%w: could not record the host key", ErrSSHHostKey)
	}
	return nil
}

// appendKnownHost records key for address in roost's own known_hosts file,
// creating its directory with private permissions when it does not exist yet.
func appendKnownHost(path, address string, key ssh.PublicKey) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	line := knownhosts.Line([]string{address}, key) + "\n"
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 && data[len(data)-1] != '\n' {
		line = "\n" + line
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(line)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// classifySSHError turns the handshake errors a person can fix into the two
// sentinels the app classifies, keeping the original text for logs.
func classifySSHError(err error) error {
	if errors.Is(err, ErrSSHHostKey) || errors.Is(err, ErrSSHAuth) || errors.Is(err, ErrSSHRemote) {
		return err
	}
	var keyErr *knownhosts.KeyError
	var revoked *knownhosts.RevokedError
	switch {
	case errors.As(err, &keyErr):
		if len(keyErr.Want) == 0 {
			return fmt.Errorf("%w: host key is not in known_hosts", ErrSSHHostKey)
		}
		return fmt.Errorf("%w: host key does not match known_hosts", ErrSSHHostKey)
	case errors.As(err, &revoked):
		return fmt.Errorf("%w: host key is revoked", ErrSSHHostKey)
	case strings.Contains(err.Error(), "unable to authenticate"), strings.Contains(err.Error(), "no supported methods"), strings.Contains(err.Error(), "permission denied"):
		return fmt.Errorf("%w: the server refused the offered credentials", ErrSSHAuth)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return fmt.Errorf("%w: %v", ErrSSHHandshake, err)
}

// sshAuthMethods builds the methods of the configured authentication. An empty
// Auth keeps the agent-and-keys behaviour existing sources rely on.
func sshAuthMethods(cfg SSHConfig) ([]ssh.AuthMethod, error) {
	switch cfg.Auth {
	case "", "agent":
		methods := sshAgentAndDefaultKeys()
		if cfg.KeyPath != "" {
			signer, err := readSSHKey(cfg.KeyPath, cfg.KeyPassphrase)
			if err != nil {
				return nil, err
			}
			methods = append(methods, ssh.PublicKeys(signer))
		}
		return methods, nil
	case "key":
		if strings.TrimSpace(cfg.KeyPath) == "" {
			return nil, fmt.Errorf("%w: no private key path configured", ErrSSHAuth)
		}
		signer, err := readSSHKey(cfg.KeyPath, cfg.KeyPassphrase)
		if err != nil {
			return nil, err
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	case "password":
		if cfg.Password == "" {
			return nil, fmt.Errorf("%w: no password configured", ErrSSHAuth)
		}
		password := cfg.Password
		return []ssh.AuthMethod{
			ssh.Password(password),
			// Servers commonly offer keyboard-interactive for the same
			// password, so answer its prompts with it.
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = password
				}
				return answers, nil
			}),
		}, nil
	}
	return nil, fmt.Errorf("%w: unknown authentication method", ErrSSHAuth)
}

func sshAgentAndDefaultKeys() []ssh.AuthMethod {
	var methods []ssh.AuthMethod
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if nc, err := net.DialTimeout("unix", sock, 2*time.Second); err == nil {
			ag := agent.NewClient(nc)
			methods = append(methods, ssh.PublicKeysCallback(ag.Signers))
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			data, err := os.ReadFile(filepath.Join(home, ".ssh", name))
			if err != nil {
				continue
			}
			if signer, err := ssh.ParsePrivateKey(data); err == nil {
				methods = append(methods, ssh.PublicKeys(signer))
			}
		}
	}
	return methods
}

// readSSHKey loads a private key, expanding ~ and decrypting it with the
// passphrase when one is needed. Failures name the reason, never the key.
func readSSHKey(path, passphrase string) (ssh.Signer, error) {
	resolved, err := expandHome(strings.TrimSpace(path))
	if err != nil {
		return nil, fmt.Errorf("%w: the private key path is not valid", ErrSSHAuth)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read the private key file", ErrSSHAuth)
	}
	if passphrase != "" {
		signer, err := ssh.ParsePrivateKeyWithPassphrase(data, []byte(passphrase))
		if err != nil {
			return nil, fmt.Errorf("%w: the private key could not be decrypted with that passphrase", ErrSSHAuth)
		}
		return signer, nil
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return nil, fmt.Errorf("%w: the private key needs a passphrase", ErrSSHAuth)
		}
		return nil, fmt.Errorf("%w: the private key could not be read", ErrSSHAuth)
	}
	return signer, nil
}

// expandHome resolves a leading ~ or ~/ against the home directory.
func expandHome(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, path[1:]), nil
	}
	return path, nil
}

type sshChannelConn struct {
	ssh.Channel
	client *ssh.Client
	once   sync.Once
	dl     deadlineSet
}

func (c *sshChannelConn) Close() error {
	var err error
	c.once.Do(func() {
		err = c.Channel.Close()
		if c.client != nil {
			_ = c.client.Close()
		}
	})
	return err
}

func (c *sshChannelConn) LocalAddr() net.Addr  { return &net.UnixAddr{Name: "ssh-local", Net: "unix"} }
func (c *sshChannelConn) RemoteAddr() net.Addr { return &net.UnixAddr{Name: "ssh-remote", Net: "unix"} }

// An SSH channel cannot interrupt a read, so a deadline is enforced by closing
// the channel: that unblocks the reader, and the error it reports is the
// timeout the caller set rather than an unexplained close.
func (c *sshChannelConn) Read(p []byte) (int, error) {
	var n int
	err := runWithDeadline(c.dl.readAt(), c.interrupt, func() error {
		var readErr error
		n, readErr = c.Channel.Read(p)
		return readErr
	})
	return n, err
}

func (c *sshChannelConn) Write(p []byte) (int, error) {
	var n int
	err := runWithDeadline(c.dl.writeAt(), c.interrupt, func() error {
		var writeErr error
		n, writeErr = c.Channel.Write(p)
		return writeErr
	})
	return n, err
}

func (c *sshChannelConn) interrupt() { _ = c.Close() }

func (c *sshChannelConn) SetDeadline(t time.Time) error {
	c.dl.setDeadline(t)
	return nil
}

func (c *sshChannelConn) SetReadDeadline(t time.Time) error {
	c.dl.setReadDeadline(t)
	return nil
}

func (c *sshChannelConn) SetWriteDeadline(t time.Time) error {
	c.dl.setWriteDeadline(t)
	return nil
}

type sshNetConn struct {
	net.Conn
	client *ssh.Client
	once   sync.Once
}

func (c *sshNetConn) Close() error {
	var err error
	c.once.Do(func() {
		err = c.Conn.Close()
		_ = c.client.Close()
	})
	return err
}

var _ io.ReadWriteCloser = (*sshChannelConn)(nil)
