package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// sshFixture is a minimal SSH server over a real Unix socket: it accepts one
// authentication method and forwards direct-streamlocal to a listener. It is
// the product's own client code that is under test; the server is the fixture.
type sshFixture struct {
	t        *testing.T
	user     string
	password string
	pubKey   ssh.PublicKey
	sock     string // remote socket the tunnel opens
	ln       net.Listener
	hostKey  ssh.Signer
	known    string
	// defaultSock is what the far side reports as its default socket for the
	// kind asked (HERDR_SOCKET_PATH, HC_SOCKET, ...).
	defaultSock string
	// discovery overrides the shell probe output when set, so a test can model
	// a host that reports several candidates or extra profile noise.
	discovery string
	// accepts and execs count authenticated connections and discovery shells,
	// so a test can assert that repeated dials share one connection and do not
	// re-probe the far side.
	accepts atomic.Int64
	execs   atomic.Int64
	// runShell executes an accepted exec request with the local sh, so a test
	// can exercise a real remote shell script rather than a canned answer.
	runShell bool
	// openDelay slows direct-streamlocal channel acceptance so a test can tell
	// a pre-opened channel from one that still has to pay channel setup.
	openDelay atomic.Int64
	// silentRequests accepts the server's global request channel without
	// replying, so keepalive probes time out instead of being answered.
	silentRequests atomic.Bool
}

func newSSHFixture(t *testing.T, user, password string, pub ssh.PublicKey) *sshFixture {
	t.Helper()
	f := &sshFixture{t: t, user: user, password: password, pubKey: pub}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f.hostKey, err = ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	// The far side: a Unix socket that answers a line and closes.
	dir := t.TempDir()
	f.sock = filepath.Join(dir, "herdr.sock")
	f.defaultSock = f.sock
	remote, err := net.Listen("unix", f.sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { remote.Close() })
	go func() {
		for {
			c, err := remote.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				buf := make([]byte, 16)
				n, _ := nc.Read(buf)
				_, _ = nc.Write(buf[:n])
			}(c)
		}
	}()

	f.ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.ln.Close() })
	// known_hosts written for this host, so the client can trust it.
	f.known = filepath.Join(dir, "known_hosts")
	host, port, _ := net.SplitHostPort(f.ln.Addr().String())
	line := knownHostsLine(host, port, f.hostKey.PublicKey())
	if err := os.WriteFile(f.known, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	go f.serve()
	return f
}

func knownHostsLine(host, port string, key ssh.PublicKey) string {
	if port != "22" {
		host = "[" + host + "]:" + port
	}
	return host + " " + key.Type() + " " + base64.StdEncoding.EncodeToString(key.Marshal())
}

// session answers the one shell command the client runs to resolve the far
// side's default socket: it echoes the fixture's default for the kind the
// script asks about.
func (f *sshFixture) session(ch ssh.NewChannel) {
	s, reqs, err := ch.Accept()
	if err != nil {
		return
	}
	defer s.Close()
	for req := range reqs {
		switch req.Type {
		case "exec":
			f.execs.Add(1)
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			if f.runShell {
				var payload struct{ Command string }
				_ = ssh.Unmarshal(req.Payload, &payload)
				cmd := exec.Command("sh", "-c", payload.Command)
				cmd.Stdin = s
				cmd.Stdout = s
				cmd.Stderr = s.Stderr()
				status := 0
				if err := cmd.Run(); err != nil {
					var exit *exec.ExitError
					if errors.As(err, &exit) {
						status = exit.ExitCode()
					} else {
						status = 1
					}
				}
				_ = s.CloseWrite()
				_, _ = s.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(status)}))
				return
			}
			// Anything the client asks resolves to the fixture's discovery
			// output (its default socket unless a test set another): the shell
			// snippet only runs on a real host.
			out := f.discovery
			if out == "" {
				out = f.defaultSock
			}
			if !strings.HasSuffix(out, "\n") {
				out += "\n"
			}
			_, _ = s.Write([]byte(out))
			_ = s.CloseWrite()
			_, _ = s.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			return
		case "env", "pty-req":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

func (f *sshFixture) serve() {
	for {
		nc, err := f.ln.Accept()
		if err != nil {
			return
		}
		f.accepts.Add(1)
		go f.handle(nc)
	}
}

func (f *sshFixture) handle(nc net.Conn) {
	defer nc.Close()
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == f.user && string(pass) == f.password && f.password != "" {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == f.user && f.pubKey != nil && string(key.Marshal()) == string(f.pubKey.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	cfg.AddHostKey(f.hostKey)
	_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	go func() {
		for req := range reqs {
			if f.silentRequests.Load() {
				continue
			}
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}()
	for ch := range chans {
		// The far side's shell: report the default socket the way herdr's own
		// discovery does, for the script the client sends.
		if ch.ChannelType() == "session" {
			go f.session(ch)
			continue
		}
		if ch.ChannelType() != "direct-streamlocal@openssh.com" {
			_ = ch.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		if d := time.Duration(f.openDelay.Load()); d > 0 {
			time.Sleep(d)
		}
		var req struct {
			SocketPath string
			Reserved1  string
			Reserved2  uint32
		}
		if err := ssh.Unmarshal(ch.ExtraData(), &req); err != nil {
			_ = ch.Reject(ssh.ConnectionFailed, "bad request")
			continue
		}
		if req.SocketPath != f.sock {
			_ = ch.Reject(ssh.ConnectionFailed, "unknown socket")
			continue
		}
		upstream, err := net.Dial("unix", f.sock)
		if err != nil {
			_ = ch.Reject(ssh.ConnectionFailed, "no socket")
			continue
		}
		stream, chReqs, err := ch.Accept()
		if err != nil {
			upstream.Close()
			continue
		}
		go ssh.DiscardRequests(chReqs)
		go func() {
			defer upstream.Close()
			defer stream.Close()
			go func() { _, _ = io.Copy(stream, upstream) }()
			_, _ = io.Copy(upstream, stream)
		}()
	}
}

// roundTrip opens the tunnel and echoes one line through it.
func (f *sshFixture) roundTrip(t *testing.T, cfg SSHConfig) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := DialSSHStdio(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("hello")); err != nil {
		return err
	}
	buf := make([]byte, 5)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, err := conn.Read(buf)
	if err != nil {
		return err
	}
	if string(buf[:n]) != "hello" {
		return errors.New("echo mismatch")
	}
	return nil
}

// withKnownHosts points the client at the fixture's known_hosts for the
// duration of the test, through a temporary home.
func (f *sshFixture) withHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.known)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
}

func (f *sshFixture) config(auth string) SSHConfig {
	host, port, _ := net.SplitHostPort(f.ln.Addr().String())
	var p int
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	return SSHConfig{Host: host, User: f.user, Port: p, RemoteAddr: f.sock, Auth: auth}
}

// A remote herdr source over SSH used to have no way to authenticate beyond
// whatever the local agent happened to hold. Password and private-key logins
// are the two the settings page now offers, and both must reach the far socket.
func TestSSHPasswordAndKeyAuthentication(t *testing.T) {
	// A key pair for the fixture's public-key login, written as a key file.
	home := t.TempDir()
	keyPath := filepath.Join(home, "id_ed25519")
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, encodePrivateKey(t, block), 0o600); err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	f := newSSHFixture(t, "ubuntu", "s3cret", sshPub)
	f.withHome(t)

	t.Run("password", func(t *testing.T) {
		cfg := f.config("password")
		cfg.Password = "s3cret"
		if err := f.roundTrip(t, cfg); err != nil {
			t.Fatalf("password login failed: %v", err)
		}
	})
	t.Run("password rejected", func(t *testing.T) {
		cfg := f.config("password")
		cfg.Password = "wrong"
		err := f.roundTrip(t, cfg)
		if !errors.Is(err, ErrSSHAuth) {
			t.Fatalf("wrong password error = %v, want ErrSSHAuth", err)
		}
	})
	t.Run("key", func(t *testing.T) {
		cfg := f.config("key")
		cfg.KeyPath = keyPath
		if err := f.roundTrip(t, cfg); err != nil {
			t.Fatalf("key login failed: %v", err)
		}
	})
	t.Run("missing key path", func(t *testing.T) {
		cfg := f.config("key")
		if err := f.roundTrip(t, cfg); !errors.Is(err, ErrSSHAuth) {
			t.Fatalf("missing key path error = %v, want ErrSSHAuth", err)
		}
	})
}

// A host that is not recorded in known_hosts yet is trusted on first use: the
// key is written to roost's own known_hosts, so the next connection verifies
// it, and the user's ~/.ssh is left untouched.
func TestSSHTrustsUnknownHostKeyOnFirstUse(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	host, port, _ := net.SplitHostPort(f.ln.Addr().String())
	wantLine := knownHostsLine(host, port, f.hostKey.PublicKey()) + "\n"
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, path string)
	}{
		{"empty known_hosts", func(t *testing.T, path string) {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"no known_hosts file", func(t *testing.T, path string) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			configDir, err := os.UserConfigDir()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(configDir, "roost", "known_hosts")
			tc.setup(t, path)
			cfg := f.config("password")
			cfg.Password = "s3cret"
			if err := f.roundTrip(t, cfg); err != nil {
				t.Fatalf("first connection to an unknown host failed: %v", err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("host key was not recorded: %v", err)
			}
			if string(data) != wantLine {
				t.Fatalf("known_hosts = %q, want %q", data, wantLine)
			}
			if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
				t.Fatalf("known_hosts mode = %v, want private", info.Mode().Perm())
			}
			if _, err := os.Stat(filepath.Join(home, ".ssh")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("first-use trust touched ~/.ssh (err %v)", err)
			}
			if err := f.roundTrip(t, cfg); err != nil {
				t.Fatalf("second connection after recording the key failed: %v", err)
			}
			if again, err := os.ReadFile(path); err != nil || string(again) != string(data) {
				t.Fatalf("second connection rewrote known_hosts: %q (err %v)", again, err)
			}
		})
	}
}

// A key that differs from the one recorded is still refused: first use trusts
// an unknown host, not a changed identity, whether the record lives in the
// user's known_hosts or roost's.
func TestSSHRefusesAMismatchedHostKey(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, err := ssh.NewPublicKey(otherPriv.Public())
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(f.ln.Addr().String())
	existing := knownHostsLine(host, port, otherPub) + "\n"
	for _, where := range []string{"user known_hosts", "roost known_hosts"} {
		t.Run(where, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			var path string
			if where == "user known_hosts" {
				path = filepath.Join(home, ".ssh", "known_hosts")
			} else {
				configDir, err := os.UserConfigDir()
				if err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(configDir, "roost", "known_hosts")
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := f.config("password")
			cfg.Password = "s3cret"
			if err := f.roundTrip(t, cfg); !errors.Is(err, ErrSSHHostKey) {
				t.Fatalf("mismatched host key error = %v, want ErrSSHHostKey", err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != existing {
				t.Fatalf("known_hosts changed after a mismatch: %q (err %v)", data, err)
			}
		})
	}
}

// A key file that needs a passphrase fails with a message that says so, and
// succeeds when the passphrase is supplied.
func TestSSHKeyPassphrase(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("keypass"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, encodePrivateKey(t, block), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSSHKey(path, ""); !errors.Is(err, ErrSSHAuth) {
		t.Fatalf("encrypted key without passphrase = %v, want ErrSSHAuth", err)
	}
	signer, err := readSSHKey(path, "keypass")
	if err != nil || signer == nil {
		t.Fatalf("encrypted key with passphrase: %v", err)
	}
}

// encodePrivateKey encodes the PEM block ssh.MarshalPrivateKey returns, which
// is what an id_ed25519 file on disk holds.
func encodePrivateKey(t *testing.T, block *pem.Block) []byte {
	t.Helper()
	return pem.EncodeToMemory(block)
}

// A source with no remote socket path asks the host for the tool's own default
// and reaches it, instead of making a person type a path the host already
// knows. The fixture answers the shell probe with its own socket.
func TestSSHResolvesTheRemoteDefaultSocket(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	for _, kind := range []string{"herdr", "herdr-core"} {
		t.Run(kind, func(t *testing.T) {
			cfg := f.config("password")
			cfg.Password = "s3cret"
			cfg.RemoteAddr = ""
			cfg.RemoteKind = kind
			if err := f.roundTrip(t, cfg); err != nil {
				t.Fatalf("default socket tunnel failed: %v", err)
			}
		})
	}
	// herdr-client derives the terminal control socket from the API socket, so
	// the fixture's "herdr.sock" becomes "herdr-client.sock": the fixture only
	// forwards herdr.sock, which proves the derived name was asked for.
	t.Run("herdr-client derives the client socket", func(t *testing.T) {
		cfg := f.config("password")
		cfg.Password = "s3cret"
		cfg.RemoteAddr = ""
		cfg.RemoteKind = "herdr-client"
		err := f.roundTrip(t, cfg)
		if err == nil {
			t.Fatal("herdr-client reached the API socket; it should have derived -client.sock")
		}
		if errors.Is(err, ErrSSHAuth) || errors.Is(err, ErrSSHHostKey) {
			t.Fatalf("herdr-client failed before opening the channel: %v", err)
		}
		if !errors.Is(err, ErrSSHRemote) {
			t.Fatalf("a missing remote socket error = %v, want ErrSSHRemote", err)
		}
	})
	// An explicit path that does not exist on the host is an unreachable
	// remote target, not an unknown error.
	t.Run("missing explicit socket", func(t *testing.T) {
		cfg := f.config("password")
		cfg.Password = "s3cret"
		cfg.RemoteAddr = filepath.Join(t.TempDir(), "missing.sock")
		cfg.RemoteKind = ""
		if err := f.roundTrip(t, cfg); !errors.Is(err, ErrSSHRemote) {
			t.Fatalf("missing explicit socket error = %v, want ErrSSHRemote", err)
		}
	})
	// An unknown target names what is wrong rather than guessing a path.
	t.Run("unknown target", func(t *testing.T) {
		cfg := f.config("password")
		cfg.Password = "s3cret"
		cfg.RemoteAddr = ""
		cfg.RemoteKind = "nope"
		if err := f.roundTrip(t, cfg); !errors.Is(err, ErrSSHRemote) {
			t.Fatalf("unknown remote target error = %v, want ErrSSHRemote", err)
		}
	})
}

// An explicit remote socket path still wins over the host's default: an older
// source with a custom path keeps dialing exactly where it says.
func TestSSHExplicitSocketWinsOverDefault(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	cfg := f.config("password")
	cfg.Password = "s3cret"
	cfg.RemoteKind = "herdr"
	if err := f.roundTrip(t, cfg); err != nil {
		t.Fatalf("explicit socket failed: %v", err)
	}
}

// Handshake failures that are not authentication or host-key problems carry
// their own sentinel, so a wrong port or a non-SSH server is not shown as an
// unknown error.
func TestSSHClassifiesHandshakeErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"eof", fmt.Errorf("ssh: handshake failed: %w", io.EOF), ErrSSHHandshake},
		{"not ssh", errors.New("ssh: first packet should be SSH-identification"), ErrSSHHandshake},
		{"auth text", errors.New("ssh: unable to authenticate, attempted methods [none publickey]"), ErrSSHAuth},
		{"revoked", &knownhosts.RevokedError{}, ErrSSHHostKey},
		{"host key preserved", fmt.Errorf("handshake: %w", ErrSSHHostKey), ErrSSHHostKey},
		{"remote preserved", fmt.Errorf("channel: %w", ErrSSHRemote), ErrSSHRemote},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifySSHError(tc.err); !errors.Is(got, tc.want) {
				t.Fatalf("classifySSHError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
	cfg := SSHConfig{}
	if _, err := DialSSHStdio(context.Background(), cfg); !errors.Is(err, ErrSSHHandshake) {
		t.Fatalf("incomplete config error = %v, want ErrSSHHandshake", err)
	}
}

// The remote probe reports candidates in preference order; a host whose first
// candidate is absent still connects when a later one works, and stray lines
// from a login profile are ignored.
func TestSSHAutoDiscoveryTriesCandidates(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	missing := filepath.Join(t.TempDir(), "missing.sock")
	f.discovery = "Welcome to the server\n" + missing + "\n" + f.sock + "\n"
	cfg := f.config("password")
	cfg.Password = "s3cret"
	cfg.RemoteAddr = ""
	cfg.RemoteKind = "herdr"
	if err := f.roundTrip(t, cfg); err != nil {
		t.Fatalf("auto discovery did not fall through to the second candidate: %v", err)
	}
	// An explicit address is never silently replaced by auto discovery.
	cfg.RemoteAddr = missing
	cfg.RemoteKind = ""
	if err := f.roundTrip(t, cfg); !errors.Is(err, ErrSSHRemote) {
		t.Fatalf("explicit missing socket error = %v, want ErrSSHRemote", err)
	}
}

// parseSSHRemoteCandidates keeps only lines that look like the target kind and
// de-duplicates them in order; herdr-client derives each sibling socket.
func TestParseSSHRemoteCandidates(t *testing.T) {
	herdrOut := "welcome\r\n/home/u/.config/herdr/herdr.sock\r\n\n/tmp/herdr-1/herdr.sock\n/home/u/.config/herdr/herdr.sock\nnot-a-path\n"
	got := parseSSHRemoteCandidates("herdr", herdrOut)
	want := []string{"/home/u/.config/herdr/herdr.sock", "/tmp/herdr-1/herdr.sock"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("herdr candidates = %v, want %v", got, want)
	}
	got = parseSSHRemoteCandidates("herdr-client", "/run/herdr.sock\n/run/herdr-client.sock\n")
	want = []string{"/run/herdr-client.sock", "/run/herdr-client-client.sock"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("herdr-client candidates = %v, want %v", got, want)
	}
	// Remote Linux paths must derive the same way on every client OS, including
	// Windows where filepath.IsAbs would reject the leading slash.
	for _, tc := range []struct{ api, want string }{
		{"/run/herdr.sock", "/run/herdr-client.sock"},
		{`C:\Users\u\AppData\Roaming\herdr\herdr.sock`, `C:\Users\u\AppData\Roaming\herdr\herdr-client.sock`},
		{`\\server\share\herdr.sock`, `\\server\share\herdr-client.sock`},
	} {
		if got := herdrClientSocketPath(tc.api); got != tc.want {
			t.Fatalf("herdrClientSocketPath(%q) = %q, want %q", tc.api, got, tc.want)
		}
	}
	for _, bad := range []string{"", "http://relay", "relative.sock", "C:relative.sock"} {
		if got := herdrClientSocketPath(bad); got != "" {
			t.Fatalf("herdrClientSocketPath(%q) = %q, want empty", bad, got)
		}
	}
	got = parseSSHRemoteCandidates("hermes", "banner\n127.0.0.1:9119\n[::1]:9119\n127.0.0.1:9119\nbad\n")
	want = []string{"127.0.0.1:9119", "[::1]:9119"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hermes candidates = %v, want %v", got, want)
	}
	// Every script must be safe to wrap in single quotes on the remote side
	// and must always exit 0 so a missing optional directory is not a probe error.
	for _, kind := range []string{"herdr", "herdr-client", "herdr-core", "hermes"} {
		script, ok := sshRemoteScript(kind)
		if !ok || script == "" {
			t.Fatalf("no discovery script for %s", kind)
		}
		if strings.Contains(script, "'") {
			t.Fatalf("the %s discovery script contains a single quote, which breaks sh -c wrapping", kind)
		}
		if !strings.HasSuffix(strings.TrimSpace(script), "exit 0") {
			t.Fatalf("the %s discovery script does not end with exit 0", kind)
		}
	}
}

// Two channels opened for the same host share the one authenticated SSH
// connection: a herdr RPC or a Hermes HTTP connection must not pay a full
// handshake per channel (the OpenSSH ControlMaster idea).
func TestSSHReusesTheAuthenticatedConnectionAcrossDials(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	cfg := f.config("password")
	cfg.Password = "s3cret"
	for i := 0; i < 3; i++ {
		if err := f.roundTrip(t, cfg); err != nil {
			t.Fatalf("dial %d: %v", i+1, err)
		}
	}
	if got := f.accepts.Load(); got != 1 {
		t.Fatalf("accepted %d SSH connection(s) for three channels, want 1", got)
	}
}

// Concurrent dials for one target coalesce into a single handshake rather than
// starting several at once.
func TestSSHConcurrentDialsShareOneHandshake(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	cfg := f.config("password")
	cfg.Password = "s3cret"
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- f.roundTrip(t, cfg)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent round trip: %v", err)
		}
	}
	if got := f.accepts.Load(); got != 1 {
		t.Fatalf("accepted %d SSH connection(s) for concurrent dials, want 1", got)
	}
}

// Auto-discovery runs its shell probe once; later dials reuse the resolved
// socket without starting another shell on the far side.
func TestSSHAutoDiscoveryProbesOnceAndReusesTheResult(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	cfg := f.config("password")
	cfg.Password = "s3cret"
	cfg.RemoteAddr = ""
	cfg.RemoteKind = "herdr"
	for i := 0; i < 3; i++ {
		if err := f.roundTrip(t, cfg); err != nil {
			t.Fatalf("dial %d: %v", i+1, err)
		}
	}
	if got := f.execs.Load(); got != 1 {
		t.Fatalf("discovery shell ran %d time(s), want 1", got)
	}
	if got := f.accepts.Load(); got != 1 {
		t.Fatalf("accepted %d SSH connection(s), want 1", got)
	}
}

// Herdr opens one channel per JSON-RPC request because its API socket closes
// after each answer. With Prewarm, the next channel is already open, so a
// switch pays only the request round trip rather than channel setup plus the
// request.
func TestSSHPrewarmsTheNextRPCChannel(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	defer clearSSHSpares()
	const openDelay = 250 * time.Millisecond
	f.openDelay.Store(int64(openDelay))
	cfg := f.config("password")
	cfg.Password = "s3cret"
	cfg.Prewarm = true
	if err := f.roundTrip(t, cfg); err != nil {
		t.Fatalf("first dial: %v", err)
	}
	key := sshSpareKey(cfg)
	deadline := time.Now().Add(3 * time.Second)
	for {
		sshSpares.mu.Lock()
		ready := len(sshSpares.m[key]) >= sshSpareMax
		sshSpares.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("prewarmed channels never became ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	start := time.Now()
	if err := f.roundTrip(t, cfg); err != nil {
		t.Fatalf("second dial: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= openDelay/2 {
		t.Fatalf("second dial took %v; it waited for channel setup instead of using the prewarmed channel", elapsed)
	}
}

// A switch can fire several JSON-RPC reads at once (layout, screen, usage,
// list). The spare pool feeds that burst without each channel paying its own
// open round trip.
func TestSSHPrewarmsAConcurrentRPCBurst(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	defer clearSSHSpares()
	const openDelay = 250 * time.Millisecond
	f.openDelay.Store(int64(openDelay))
	cfg := f.config("password")
	cfg.Password = "s3cret"
	cfg.Prewarm = true
	if err := f.roundTrip(t, cfg); err != nil {
		t.Fatalf("first dial: %v", err)
	}
	key := sshSpareKey(cfg)
	deadline := time.Now().Add(4 * time.Second)
	for {
		sshSpares.mu.Lock()
		ready := len(sshSpares.m[key]) >= sshSpareMax
		sshSpares.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("prewarmed channels never became ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	var wg sync.WaitGroup
	errs := make(chan error, sshSpareMax)
	for i := 0; i < sshSpareMax; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			if err := f.roundTrip(t, cfg); err != nil {
				errs <- err
				return
			}
			if elapsed := time.Since(start); elapsed >= openDelay/2 {
				errs <- fmt.Errorf("burst dial waited %v for channel setup", elapsed)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

// A stale pooled connection is evicted by the resume probe so the refresh
// that follows opens a fresh SSH connection instead of stalling on a half-open
// link.
func TestSSHResumeProbeEvictsAnUnresponsiveConnection(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	defer clearSSHSpares()
	cfg := f.config("password")
	cfg.Password = "s3cret"
	if err := f.roundTrip(t, cfg); err != nil {
		t.Fatalf("first dial: %v", err)
	}
	if got := f.accepts.Load(); got != 1 {
		t.Fatalf("accepted %d SSH connections, want 1", got)
	}
	f.silentRequests.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ValidateSSHConnections(ctx, 120*time.Millisecond)
	if err := f.roundTrip(t, cfg); err != nil {
		t.Fatalf("redial after probe: %v", err)
	}
	if got := f.accepts.Load(); got != 2 {
		t.Fatalf("accepted %d SSH connections after probe, want 2 (probe should evict the silent link)", got)
	}
}

// FetchSSHFile reads a real remote file through the remote sh script: the
// metadata header, the body at an offset, and a missing file mapped to
// fs.ErrNotExist rather than a generic transport failure.
func TestFetchSSHFileStreamsAndResumes(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	f.runShell = true
	cfg := f.config("password")
	cfg.Password = "s3cret"
	dir := t.TempDir()
	path := filepath.Join(dir, "session file's.jsonl")
	content := []byte("line one\nline two\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var first bytes.Buffer
	size, mod, _, err := FetchSSHFile(ctx, cfg, path, 0, "", &first)
	if err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	if size != int64(len(content)) || mod == 0 || !bytes.Equal(first.Bytes(), content) {
		t.Fatalf("first fetch = size %d mod %d body %q", size, mod, first.String())
	}
	prefix := sha256.Sum256(content)
	prefixHex := hex.EncodeToString(prefix[:])
	var second bytes.Buffer
	size, _, remotePrefix, err := FetchSSHFile(ctx, cfg, path, int64(len(content)), prefixHex, &second)
	if err != nil {
		t.Fatalf("offset fetch: %v", err)
	}
	if size != int64(len(content)) || second.Len() != 0 || remotePrefix != prefixHex {
		t.Fatalf("offset fetch = size %d prefix %q body %q, want no body and matching prefix", size, remotePrefix, second.String())
	}
	if err := os.WriteFile(path, append(content, []byte("line three\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	var third bytes.Buffer
	size, _, remotePrefix, err = FetchSSHFile(ctx, cfg, path, int64(len(content)), prefixHex, &third)
	if err != nil {
		t.Fatalf("append fetch: %v", err)
	}
	if size != int64(len(content)+len("line three\n")) || third.String() != "line three\n" || remotePrefix != prefixHex {
		t.Fatalf("append fetch = size %d prefix %q body %q", size, remotePrefix, third.String())
	}
	var missing bytes.Buffer
	if _, _, _, err := FetchSSHFile(ctx, cfg, filepath.Join(dir, "absent.jsonl"), 0, "", &missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file error = %v, want os.ErrNotExist", err)
	}
}

// FetchSSHBranch walks up from a pane's directory on the far side, follows a
// worktree's gitdir pointer, and reports a detached HEAD as its short hash. A
// directory outside a repository is an ordinary no-branch answer.
func TestFetchSSHBranchReadsRepositoryAndWorktree(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	f.runShell = true
	cfg := f.config("password")
	cfg.Password = "s3cret"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repo := t.TempDir()
	gitDir := filepath.Join(repo, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/feature/remote\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(repo, "internal", "app")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if branch, ok, err := FetchSSHBranch(ctx, cfg, sub); err != nil || !ok || branch != "feature/remote" {
		t.Fatalf("nested branch = %q, %v, %v; want feature/remote", branch, ok, err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("0123456789abcdef\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if branch, ok, err := FetchSSHBranch(ctx, cfg, repo); err != nil || !ok || branch != "0123456" {
		t.Fatalf("detached branch = %q, %v, %v; want 0123456", branch, ok, err)
	}

	worktree := t.TempDir()
	realGit := filepath.Join(worktree, "real-git")
	if err := os.MkdirAll(realGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realGit, "HEAD"), []byte("ref: refs/heads/wt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: "+realGit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if branch, ok, err := FetchSSHBranch(ctx, cfg, worktree); err != nil || !ok || branch != "wt" {
		t.Fatalf("worktree branch = %q, %v, %v; want wt", branch, ok, err)
	}

	if branch, ok, err := FetchSSHBranch(ctx, cfg, t.TempDir()); err != nil || ok || branch != "" {
		t.Fatalf("non-repository = %q, %v, %v; want no branch and no error", branch, ok, err)
	}
}

// FetchSSHFileTail returns only the end of a remote file plus its full size
// and mtime, which is what a remote pane's metadata reader needs.
func TestFetchSSHFileTailReadsLastBytes(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	f.runShell = true
	cfg := f.config("password")
	cfg.Password = "s3cret"
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	content := []byte("0123456789abcdefghij")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var tail bytes.Buffer
	size, mod, err := FetchSSHFileTail(ctx, cfg, path, 8, &tail)
	if err != nil {
		t.Fatalf("tail fetch: %v", err)
	}
	if size != int64(len(content)) || mod == 0 || tail.String() != "cdefghij" {
		t.Fatalf("tail = size %d mod %d body %q", size, mod, tail.String())
	}
	var missing bytes.Buffer
	if _, _, err := FetchSSHFileTail(ctx, cfg, filepath.Join(dir, "absent.jsonl"), 8, &missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file error = %v, want os.ErrNotExist", err)
	}
}
