package relay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// One authenticated SSH connection can carry many channels. A source that
// polls or answers request/response traffic over SSH (herdr opens a fresh
// stream channel per request, Hermes opens one per pooled HTTP connection)
// used to pay a full TCP dial, key exchange and authentication for every
// channel. Reusing one connection per host/credential pair is what OpenSSH's
// ControlMaster does and what keeps a remote source from looking like a storm
// of handshakes to the far side.
//
// The pool is deliberately small and tiered: a live client is reused while
// it has or recently had channels; when the last channel closes it lingers for
// a short idle window so the next poll reuses it, then it is closed. A client
// that dies is dropped on the spot and the next dial authenticates again.
const (
	// A remote source's reconciliation poll can relax to a minute while it has
	// a push stream, and a person may read for longer between switches. Keeping
	// the authenticated client for two minutes (with a keepalive every 15s) is
	// what avoids paying another TCP + key-exchange handshake on the next
	// switch, without making a dead link linger.
	sshClientIdleTTL    = 2 * time.Minute
	sshKeepAliveEvery   = 15 * time.Second
	sshKeepAliveTimeout = 5 * time.Second
)

type sshConnPool struct {
	mu      sync.Mutex
	entries map[string]*sshPoolEntry
}

type sshPoolEntry struct {
	key       string
	client    *ssh.Client
	refs      int
	idle      *time.Timer
	closed    bool
	ready     chan struct{}
	attempt   uint64
	lastErr   error
	recentRTT time.Duration
	hasRTT    bool
}

type sshLease struct {
	pool   *sshConnPool
	key    string
	entry  *sshPoolEntry
	client *ssh.Client
	once   sync.Once
}

func (l *sshLease) release() {
	l.once.Do(func() { l.pool.release(l.key, l.entry, l.client) })
}

// evict drops a client that failed at the transport level, so the retry does
// not open a channel on the same dead connection.
func (l *sshLease) evict() {
	l.once.Do(func() { l.pool.evict(l.key, l.entry, l.client) })
}

var sshPool = &sshConnPool{entries: map[string]*sshPoolEntry{}}

// sshConnKey fingerprints the identity of an authenticated connection: host,
// port, user, method, credentials and the host-key trust store (which depends
// on the user's home and config directories). Secrets are hashed, never kept
// as map keys in the clear.
func sshConnKey(cfg SSHConfig) string {
	host := strings.ToLower(strings.TrimSpace(cfg.Host))
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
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
	auth := strings.TrimSpace(cfg.Auth)
	if auth == "" {
		auth = "agent"
	}
	home, _ := os.UserHomeDir()
	configDir, _ := os.UserConfigDir()
	h := sha256.New()
	for _, part := range []string{host, strconv.Itoa(port), user, auth, strings.TrimSpace(cfg.KeyPath), home, configDir} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	for _, secret := range [][]byte{[]byte(cfg.Password), []byte(cfg.KeyPassphrase), cfg.KeyData} {
		h.Write([]byte{1})
		h.Write(secret)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (p *sshConnPool) acquire(ctx context.Context, cfg SSHConfig) (*sshLease, bool, error) {
	key := sshConnKey(cfg)
	p.mu.Lock()
	e := p.entries[key]
	if e == nil {
		e = &sshPoolEntry{key: key}
		p.entries[key] = e
	}
	for {
		if e.client != nil && !e.closed {
			if e.idle != nil {
				e.idle.Stop()
				e.idle = nil
			}
			e.refs++
			client := e.client
			p.mu.Unlock()
			return &sshLease{pool: p, key: key, entry: e, client: client}, true, nil
		}
		if e.ready != nil {
			ch := e.ready
			attempt := e.attempt
			p.mu.Unlock()
			select {
			case <-ch:
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
			p.mu.Lock()
			if e.client == nil && e.attempt == attempt && e.lastErr != nil {
				err := e.lastErr
				p.mu.Unlock()
				return nil, false, err
			}
			continue
		}
		e.attempt++
		ch := make(chan struct{})
		e.ready = ch
		e.lastErr = nil
		p.mu.Unlock()

		client, err := dialSSHClient(ctx, cfg)
		p.mu.Lock()
		e.ready = nil
		e.lastErr = err
		if err == nil {
			e.client = client
			e.closed = false
			e.refs = 1
			if e.idle != nil {
				e.idle.Stop()
				e.idle = nil
			}
		} else {
			if p.entries[key] == e {
				delete(p.entries, key)
			}
		}
		p.mu.Unlock()
		close(ch)
		if err != nil {
			return nil, false, err
		}
		// Waiters that saw the successful attempt will pick the client up on
		// their next loop turn; this caller owns one reference.
		p.watch(key, e, client)
		return &sshLease{pool: p, key: key, entry: e, client: client}, false, nil
	}
}

func (p *sshConnPool) release(key string, e *sshPoolEntry, client *ssh.Client) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e.client != client {
		return
	}
	if e.refs > 0 {
		e.refs--
	}
	if e.refs > 0 {
		return
	}
	if e.idle != nil {
		e.idle.Stop()
	}
	e.idle = time.AfterFunc(sshClientIdleTTL, func() {
		p.mu.Lock()
		if e.client == client && e.refs == 0 && !e.closed && p.entries[key] == e {
			e.client = nil
			e.closed = true
			e.idle = nil
			p.mu.Unlock()
			_ = client.Close()
			return
		}
		p.mu.Unlock()
	})
}

func (p *sshConnPool) evict(key string, e *sshPoolEntry, client *ssh.Client) {
	p.mu.Lock()
	if e.client == client {
		e.client = nil
		e.closed = true
		e.refs = 0
		if e.idle != nil {
			e.idle.Stop()
			e.idle = nil
		}
		if p.entries[key] == e {
			delete(p.entries, key)
		}
	}
	p.mu.Unlock()
	_ = client.Close()
}

// watch drops the entry when the connection dies and runs an adaptive keepalive
// so a half-open link is noticed while the source is idle. On a shared
// connection a heartbeat every 15s or more is negligible next to a reconnect
// storm.
func (p *sshConnPool) watch(key string, e *sshPoolEntry, client *ssh.Client) {
	done := make(chan struct{})
	go func() {
		_ = client.Wait()
		close(done)
		p.mu.Lock()
		if e.client == client {
			e.client = nil
			e.closed = true
			e.refs = 0
			if e.idle != nil {
				e.idle.Stop()
				e.idle = nil
			}
			if p.entries[key] == e {
				delete(p.entries, key)
			}
		}
		p.mu.Unlock()
	}()
	go keepAliveSSH(p, key, e, client, done)
}

func (p *sshConnPool) recordRTT(key string, entry *sshPoolEntry, client *ssh.Client, rtt time.Duration) {
	if rtt < 0 {
		rtt = 0
	}
	p.mu.Lock()
	if entry != nil && p.entries[key] == entry && entry.client == client && !entry.closed {
		entry.recentRTT = rtt
		entry.hasRTT = true
	}
	p.mu.Unlock()
}

func (p *sshConnPool) entryRTT(entry *sshPoolEntry) (time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry == nil {
		return 0, false
	}
	return entry.recentRTT, entry.hasRTT
}

func keepAliveSSH(p *sshConnPool, key string, entry *sshPoolEntry, client *ssh.Client, done <-chan struct{}) {
	var state pingRTTState
	if rtt, ok := p.entryRTT(entry); ok {
		state.seed(rtt)
	}
	for {
		interval, timeout := pingParams(state, sshKeepAliveEvery, sshKeepAliveTimeout)
		t := time.NewTimer(interval)
		select {
		case <-done:
			t.Stop()
			return
		case <-t.C:
		}
		replied := make(chan error, 1)
		start := time.Now()
		go func() {
			_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
			replied <- err
		}()
		timer := time.NewTimer(timeout)
		select {
		case err := <-replied:
			timer.Stop()
			if err != nil {
				_ = client.Close()
				return
			}
			elapsed := time.Since(start)
			state.observe(elapsed)
			p.recordRTT(key, entry, client, elapsed)
		case <-timer.C:
			_ = client.Close()
			return
		case <-done:
			timer.Stop()
			return
		}
	}
}

// dialSSHClient performs one authenticated SSH handshake. It is only called
// through the pool.
func dialSSHClient(ctx context.Context, cfg SSHConfig) (*ssh.Client, error) {
	host := strings.TrimSpace(cfg.Host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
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
	// Bound the handshake itself: a listener that accepts TCP and never speaks
	// must not leave a dial goroutine parked forever.
	_ = rawConn.SetDeadline(time.Now().Add(10 * time.Second))
	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, clientCfg)
	if err != nil {
		_ = rawConn.Close()
		return nil, classifySSHError(err)
	}
	_ = rawConn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

// sshOpenMayBeDead reports whether a channel-open failure looks like the SSH
// connection itself went away rather than the far-side socket refusing us. A
// refused channel is an `*ssh.OpenChannelError` on a live connection.
func sshOpenMayBeDead(err error) bool {
	if err == nil {
		return false
	}
	var oce *ssh.OpenChannelError
	if errors.As(err, &oce) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return true
}
