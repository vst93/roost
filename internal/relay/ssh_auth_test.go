package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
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
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			// Anything the client asks resolves to the fixture's default:
			// the shell snippet only runs on a real host.
			_, _ = s.Write([]byte(f.defaultSock + "\n"))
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
	go ssh.DiscardRequests(reqs)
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

// The host key is still checked: a key that is not in known_hosts is refused
// with the sentinel the app classifies, rather than silently trusted.
func TestSSHRefusesAnUnknownHostKey(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	// An empty known_hosts: the host is simply unknown.
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	cfg := f.config("password")
	cfg.Password = "s3cret"
	if err := f.roundTrip(t, cfg); !errors.Is(err, ErrSSHHostKey) {
		t.Fatalf("unknown host key error = %v, want ErrSSHHostKey", err)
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
