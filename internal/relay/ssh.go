package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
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
	RemoteAddr string // remote Unix socket path (e.g. /run/user/1000/herdr.sock) or host:port
}

// DialSSHStdio dials an authenticated SSH session using pure Go (golang.org/x/crypto/ssh)
// without spawning an external process, and opens a direct-streamlocal (or direct-tcpip)
// channel to RemoteAddr.
func DialSSHStdio(ctx context.Context, cfg SSHConfig) (net.Conn, error) {
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.RemoteAddr) == "" {
		return nil, errors.New("ssh: host and remote socket are required")
	}
	port := cfg.Port
	if port <= 0 {
		port = 22
	}
	user := cfg.User
	if user == "" {
		user = os.Getenv("USER")
	}
	auths := sshAuthMethods()
	if len(auths) == 0 {
		return nil, errors.New("ssh: no SSH agent or private key available")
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
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(port))
	var d net.Dialer
	rawConn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, clientCfg)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	client := ssh.NewClient(c, chans, reqs)

	var stream net.Conn
	if strings.HasPrefix(cfg.RemoteAddr, "/") {
		// OpenSSH direct-streamlocal@openssh.com for remote Unix domain sockets.
		ch, reqs, err := client.OpenChannel("direct-streamlocal@openssh.com", ssh.Marshal(struct {
			SocketPath string
			Reserved1  string
			Reserved2  uint32
		}{SocketPath: cfg.RemoteAddr}))
		if err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("ssh streamlocal %s: %w", cfg.RemoteAddr, err)
		}
		go ssh.DiscardRequests(reqs)
		stream = &sshChannelConn{Channel: ch, client: client}
	} else {
		ch, err := client.Dial("tcp", cfg.RemoteAddr)
		if err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("ssh dial %s: %w", cfg.RemoteAddr, err)
		}
		stream = &sshNetConn{Conn: ch, client: client}
	}
	return stream, nil
}

func sshHostKeyCallback() (ssh.HostKeyCallback, error) {
	home, err := os.UserHomeDir()
	if err == nil {
		kh := filepath.Join(home, ".ssh", "known_hosts")
		if cb, err := knownhosts.New(kh); err == nil {
			return cb, nil
		}
	}
	return nil, errors.New("ssh: ~/.ssh/known_hosts not found or unreadable; refusing unverified host key")
}

func sshAuthMethods() []ssh.AuthMethod {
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
	// Fallback ephemeral key signer is never used for auth; keep methods explicit.
	_ = ed25519.PublicKeySize
	_ = rand.Reader
	return methods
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
