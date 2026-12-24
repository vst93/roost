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
	// RemoteKind names the far-side target to discover when RemoteAddr is
	// empty: "herdr" (herdr's API socket), "herdr-core" (herdr-core's socket),
	// "herdr-client" (herdr's terminal control socket, derived from the API
	// socket) or "hermes" (Hermes' loopback HTTP address). Discovery probes
	// common defaults and environment variables on the remote host and tries
	// each candidate in order, so a person does not have to type an address.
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
	// KeyPassphrase decrypts KeyPath (or KeyData) when the key is encrypted.
	KeyPassphrase string
	// KeyData carries the private key itself, for a key imported into roost's
	// own storage (phones have no durable path outside the app sandbox). It
	// takes precedence over KeyPath when non-empty.
	KeyData []byte
	// Prewarm keeps a small pool of idle channels open to the remote target so
	// a burst of one-shot JSON-RPC requests does not spend a round trip per
	// request on channel setup. Only request/response callers should set it;
	// long-lived terminal streams would just leave unused channels waiting.
	Prewarm bool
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
// channel to RemoteAddr. The authenticated SSH connection is shared: channels
// opened for successive requests travel over one connection until it dies or
// sits idle, instead of paying a handshake per channel.
func DialSSHStdio(ctx context.Context, cfg SSHConfig) (net.Conn, error) {
	if err := checkSSHTarget(cfg); err != nil {
		return nil, err
	}
	if spare := takeSSHSpare(cfg); spare != nil {
		if cfg.Prewarm {
			go prewarmSSH(cfg)
		}
		return spare, nil
	}
	conn, err := dialSSHStdioOnce(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if cfg.Prewarm {
		go prewarmSSH(cfg)
	}
	return conn, nil
}

func checkSSHTarget(cfg SSHConfig) error {
	remote := strings.TrimSpace(cfg.RemoteAddr)
	host := strings.TrimSpace(cfg.Host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if host == "" || (remote == "" && strings.TrimSpace(cfg.RemoteKind) == "") {
		return fmt.Errorf("%w: host and remote target are required", ErrSSHHandshake)
	}
	if remote == "" {
		if _, ok := sshRemoteScript(strings.TrimSpace(cfg.RemoteKind)); !ok {
			return fmt.Errorf("%w: unknown remote target %q", ErrSSHRemote, strings.TrimSpace(cfg.RemoteKind))
		}
	}
	return nil
}

func dialSSHStdioOnce(ctx context.Context, cfg SSHConfig) (net.Conn, error) {
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return nil, err
		}
		stream, retry, err := dialSSHRemoteTarget(ctx, lease.client, cfg)
		if err == nil {
			attachSSHLease(stream, lease.release)
			return stream, nil
		}
		if retry && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		return nil, err
	}
	return nil, fmt.Errorf("%w: the SSH connection closed during the request", ErrSSHRemote)
}

// A Herdr JSON-RPC request opens its own channel because the API socket closes
// after one answer. Opening that channel costs a round trip before the request
// bytes can leave; keeping up to six already-open channels per target hides
// that round trip when the person moves between agents or panes and the window
// fires several reads at once (list, layout, screen, usage, detail and
// preview). Herdr closes a socket that sends no initial request within 5
// seconds, so each spare lives a little less than that and is released unused
// rather than lingering as a dead channel.
const (
	sshSpareTTL = 4 * time.Second
	sshSpareMax = 6
)

type sshSpareEntry struct {
	conn net.Conn
	at   time.Time
}

var sshSpares = struct {
	mu      sync.Mutex
	gen     uint64
	m       map[string][]sshSpareEntry
	opening map[string]int
}{m: map[string][]sshSpareEntry{}, opening: map[string]int{}}

func sshSpareKey(cfg SSHConfig) string {
	return sshConnKey(cfg) + "\x00" + strings.TrimSpace(cfg.RemoteKind) + "\x00" + strings.TrimSpace(cfg.RemoteAddr)
}

// pruneSSHSparesLocked drops expired channels from one key's list. The caller
// closes the returned connections after unlocking so a slow Close cannot hold
// the spare map.
func pruneSSHSparesLocked(key string) []net.Conn {
	list := sshSpares.m[key]
	now := time.Now()
	var expired []net.Conn
	keep := list[:0]
	for _, entry := range list {
		if now.Sub(entry.at) > sshSpareTTL {
			expired = append(expired, entry.conn)
			continue
		}
		keep = append(keep, entry)
	}
	if len(keep) == 0 {
		delete(sshSpares.m, key)
	} else {
		sshSpares.m[key] = keep
	}
	return expired
}

func closeConns(conns []net.Conn) {
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func takeSSHSpare(cfg SSHConfig) net.Conn {
	key := sshSpareKey(cfg)
	sshSpares.mu.Lock()
	expired := pruneSSHSparesLocked(key)
	list := sshSpares.m[key]
	var chosen net.Conn
	if n := len(list); n > 0 {
		chosen = list[n-1].conn
		list = list[:n-1]
		if len(list) == 0 {
			delete(sshSpares.m, key)
		} else {
			sshSpares.m[key] = list
		}
	}
	sshSpares.mu.Unlock()
	closeConns(expired)
	return chosen
}

// prewarmSSH fills the target's spare channels up to sshSpareMax. The first
// fill for an auto-discovered target is kept to one channel so discovery runs
// once and its answer is cached before the remaining channels open in
// parallel.
func prewarmSSH(cfg SSHConfig) {
	key := sshSpareKey(cfg)
	sshSpares.mu.Lock()
	expired := pruneSSHSparesLocked(key)
	need := sshSpareMax - len(sshSpares.m[key]) - sshSpares.opening[key]
	if need <= 0 {
		sshSpares.mu.Unlock()
		closeConns(expired)
		return
	}
	discovering := strings.TrimSpace(cfg.RemoteAddr) == ""
	if discovering {
		if _, ok := cachedSSHRemoteDefault(cfg); !ok && need > 1 {
			need = 1
		}
	}
	sshSpares.opening[key] += need
	gen := sshSpares.gen
	sshSpares.mu.Unlock()
	closeConns(expired)
	for i := 0; i < need; i++ {
		go prewarmOneSSH(cfg, key, gen)
	}
}

func prewarmOneSSH(cfg SSHConfig, key string, gen uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	conn, err := dialSSHStdioOnce(ctx, cfg)
	cancel()

	sshSpares.mu.Lock()
	if sshSpares.opening[key] > 0 {
		sshSpares.opening[key]--
	}
	if sshSpares.opening[key] == 0 {
		delete(sshSpares.opening, key)
	}
	expired := pruneSSHSparesLocked(key)
	if err != nil || sshSpares.gen != gen {
		sshSpares.mu.Unlock()
		closeConns(expired)
		if conn != nil {
			_ = conn.Close()
		}
		return
	}
	list := sshSpares.m[key]
	if len(list) >= sshSpareMax {
		sshSpares.mu.Unlock()
		closeConns(expired)
		_ = conn.Close()
		return
	}
	sshSpares.m[key] = append(list, sshSpareEntry{conn: conn, at: time.Now()})
	needMore := len(sshSpares.m[key]) < sshSpareMax
	sshSpares.mu.Unlock()
	closeConns(expired)
	time.AfterFunc(sshSpareTTL, func() {
		sshSpares.mu.Lock()
		list := sshSpares.m[key]
		removed := false
		keep := list[:0]
		for _, entry := range list {
			if entry.conn == conn {
				removed = true
				continue
			}
			keep = append(keep, entry)
		}
		if len(keep) == 0 {
			delete(sshSpares.m, key)
		} else {
			sshSpares.m[key] = keep
		}
		sshSpares.mu.Unlock()
		if removed {
			_ = conn.Close()
		}
	})
	// A single discovery fill leaves room for the rest now that the target is
	// cached. Filling on success only avoids spinning on a failed host.
	if needMore {
		prewarmSSH(cfg)
	}
}

// dropSSHSparesForConn closes idle spare channels belonging to an evicted SSH
// connection so the next dial cannot hand out a channel on the dead client.
func dropSSHSparesForConn(connKey string) {
	prefix := connKey + "\x00"
	var closeList []net.Conn
	sshSpares.mu.Lock()
	for key, list := range sshSpares.m {
		if strings.HasPrefix(key, prefix) {
			for _, entry := range list {
				closeList = append(closeList, entry.conn)
			}
			delete(sshSpares.m, key)
		}
	}
	sshSpares.mu.Unlock()
	closeConns(closeList)
}

// clearSSHSpares is used by tests to close any idle prewarmed channels.
func clearSSHSpares() {
	sshSpares.mu.Lock()
	sshSpares.gen++
	entries := sshSpares.m
	sshSpares.m = map[string][]sshSpareEntry{}
	sshSpares.opening = map[string]int{}
	sshSpares.mu.Unlock()
	for _, list := range entries {
		for _, entry := range list {
			_ = entry.conn.Close()
		}
	}
}

// ValidateSSHConnections probes every pooled SSH connection with a keepalive
// and drops the ones that do not answer within timeout. A non-positive timeout
// sizes each probe from that connection's recent RTT (clamped to 1.5s..8s,
// 1.5s without a measurement). A phone that slept or lost Wi-Fi can wake
// holding a half-open TCP connection that will not report an error until a
// request deadline expires; probing first turns that into a fresh handshake
// instead of a stalled switch. Healthy clients answer in one round trip and
// stay pooled.
func ValidateSSHConnections(ctx context.Context, timeout time.Duration) {
	adaptive := timeout <= 0
	type probe struct {
		key    string
		entry  *sshPoolEntry
		client *ssh.Client
	}
	var probes []probe
	sshPool.mu.Lock()
	for key, entry := range sshPool.entries {
		if entry.client != nil && !entry.closed {
			probes = append(probes, probe{key: key, entry: entry, client: entry.client})
		}
	}
	sshPool.mu.Unlock()
	if len(probes) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, p := range probes {
		wg.Add(1)
		go func(p probe) {
			defer wg.Done()
			probeTimeout := timeout
			if adaptive {
				rtt, ok := sshPool.entryRTT(p.entry)
				probeTimeout = resumeProbeTimeoutFor(rtt, ok)
			}
			replied := make(chan error, 1)
			go func() {
				_, _, err := p.client.SendRequest("keepalive@openssh.com", true, nil)
				replied <- err
			}()
			start := time.Now()
			timer := time.NewTimer(probeTimeout)
			defer timer.Stop()
			select {
			case err := <-replied:
				elapsed := time.Since(start)
				if err != nil {
					sshPool.evict(p.key, p.entry, p.client)
					dropSSHSparesForConn(p.key)
				} else {
					sshPool.recordRTT(p.key, p.entry, p.client, elapsed)
				}
			case <-timer.C:
				sshPool.evict(p.key, p.entry, p.client)
				dropSSHSparesForConn(p.key)
			case <-ctx.Done():
			}
		}(p)
	}
	wg.Wait()
}

// attachSSHLease hands channel ownership to the returned net.Conn, so closing
// the stream releases the shared connection without tearing it down.
func attachSSHLease(conn net.Conn, release func()) {
	switch c := conn.(type) {
	case *sshChannelConn:
		c.release = release
	case *sshNetConn:
		c.release = release
	}
}

// dialSSHRemoteTarget resolves and opens one remote target over an
// authenticated client. It returns retry=true only when the connection itself
// looks dead, so the caller can replace it once.
func dialSSHRemoteTarget(ctx context.Context, client *ssh.Client, cfg SSHConfig) (conn net.Conn, retry bool, err error) {
	remote := strings.TrimSpace(cfg.RemoteAddr)
	if remote != "" {
		// An explicit address is used as given: the person chose it.
		stream, err := openSSHRemoteTarget(client, remote)
		if err != nil {
			return nil, sshOpenMayBeDead(err), err
		}
		return stream, false, nil
	}
	// Auto mode: try the cached winner first, then the cached candidate list or
	// ask the remote host for all plausible targets and try each in order.
	if cached, ok := cachedSSHRemoteDefault(cfg); ok {
		if stream, err := openSSHRemoteTarget(client, cached); err == nil {
			rememberSSHRemoteDefault(cfg, cached)
			return stream, false, nil
		} else if sshOpenMayBeDead(err) {
			return nil, true, err
		}
		forgetSSHRemoteDefault(cfg)
	}
	candidates, err := resolveSSHRemoteAddrs(client, cfg)
	if err != nil {
		return nil, sshOpenMayBeDead(err), err
	}
	var tried []string
	var lastErr error
	for _, addr := range candidates {
		stream, err := openSSHRemoteTarget(client, addr)
		if err == nil {
			rememberSSHRemoteDefault(cfg, addr)
			return stream, false, nil
		}
		if sshOpenMayBeDead(err) {
			return nil, true, err
		}
		tried = append(tried, addr)
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no candidate was reachable")
	}
	return nil, false, fmt.Errorf("%w: no remote target among [%s]: %v", ErrSSHRemote, strings.Join(tried, ", "), lastErr)
}

// openSSHRemoteTarget opens one remote Unix socket or TCP address on an
// already-authenticated SSH client. A failed attempt leaves the client usable
// for the next candidate.
func openSSHRemoteTarget(client *ssh.Client, remote string) (net.Conn, error) {
	if strings.HasPrefix(remote, "/") {
		// OpenSSH direct-streamlocal@openssh.com for remote Unix domain sockets.
		ch, reqs, err := client.OpenChannel("direct-streamlocal@openssh.com", ssh.Marshal(struct {
			SocketPath string
			Reserved1  string
			Reserved2  uint32
		}{SocketPath: remote}))
		if err != nil {
			return nil, fmt.Errorf("%w: remote socket %s could not be opened: %w", ErrSSHRemote, remote, err)
		}
		go ssh.DiscardRequests(reqs)
		return &sshChannelConn{Channel: ch}, nil
	}
	ch, err := client.Dial("tcp", remote)
	if err != nil {
		return nil, fmt.Errorf("%w: remote service %s could not be reached: %w", ErrSSHRemote, remote, err)
	}
	return &sshNetConn{Conn: ch}, nil
}

// resolveSSHRemoteAddrs asks the remote host for every plausible target of
// kind, in preference order. A kind of "herdr-client" derives the terminal
// control socket from each herdr API socket candidate.
func resolveSSHRemoteAddrs(client *ssh.Client, cfg SSHConfig) ([]string, error) {
	kind := strings.TrimSpace(cfg.RemoteKind)
	script, ok := sshRemoteScript(kind)
	if !ok {
		return nil, fmt.Errorf("%w: unknown remote target %q", ErrSSHRemote, kind)
	}
	out, err := runSSHScript(client, script)
	if err != nil {
		return nil, fmt.Errorf("%w: could not discover the remote target: %w", ErrSSHRemote, err)
	}
	addrs := parseSSHRemoteCandidates(kind, out)
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: the host reported no remote target", ErrSSHRemote)
	}
	return addrs, nil
}

// parseSSHRemoteCandidates reads one candidate per line, ignoring stray lines
// a login profile may print on stdout and de-duplicating while keeping order.
func parseSSHRemoteCandidates(kind, out string) []string {
	var addrs []string
	seen := map[string]bool{}
	socket := kind != "hermes"
	for _, line := range strings.Split(out, "\n") {
		addr := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if addr == "" {
			continue
		}
		if socket {
			if !strings.HasPrefix(addr, "/") {
				continue
			}
			if kind == "herdr-client" {
				derived := herdrClientSocketPath(addr)
				if derived == "" {
					continue
				}
				addr = derived
			}
		} else if _, _, err := net.SplitHostPort(addr); err != nil {
			continue
		}
		if seen[addr] {
			continue
		}
		seen[addr] = true
		addrs = append(addrs, addr)
	}
	return addrs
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

// sshRemoteDefaultTTL is how long a discovered default socket is trusted
// before the remote shell is asked again. A cached target that stops working
// is forgotten at once, so a longer window costs nothing while the far side is
// stable and avoids running a shell probe on every poll over SSH.
const sshRemoteDefaultTTL = 10 * time.Minute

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

// sshRemoteScript is the shell command that prints candidate targets on the
// far side, one per line, in preference order. It only prints paths that look
// like defaults or existing sockets, and always exits 0 so a missing optional
// directory never reads as a failed probe. The snippet uses only double
// quotes, so wrapping it in single quotes for sh keeps it intact whatever the
// login shell is.
func sshRemoteScript(kind string) (string, bool) {
	const herdr = `p() { [ -n "$1" ] && printf "%s\n" "$1"; }
show() { [ -n "$1" ] || return 0; [ -S "$1" ] && printf "%s\n" "$1"; return 0; }
p "$HERDR_SOCKET_PATH"
p "$HERDR_SOCKET"
c="$XDG_CONFIG_HOME"
if [ -z "$c" ] && [ -n "$HOME" ]; then c="$HOME/.config"; fi
s="$HERDR_SESSION"
uid=$(id -u 2>/dev/null)
hc="$HOME/.config"
for d in "$c/herdr" "$hc/herdr" "$HOME/Library/Application Support/herdr"; do
  [ -n "$d" ] || continue
  if [ -n "$s" ]; then show "$d/sessions/$s/herdr.sock"; fi
  show "$d/herdr.sock"
  for f in "$d"/sessions/*/herdr.sock "$d"/*.sock; do
    [ -S "$f" ] && printf "%s\n" "$f"
  done
done
for r in "$XDG_RUNTIME_DIR" "${HOME:+$HOME/.cache}" /tmp; do
  [ -n "$r" ] || continue
  show "$r/herdr.sock"
  show "$r/herdr/herdr.sock"
  for f in "$r"/herdr-*.sock "$r"/herdr/*.sock "$r"/herdr-*/herdr.sock; do
    [ -S "$f" ] && printf "%s\n" "$f"
  done
done
if [ -n "$uid" ]; then
  r="/run/user/$uid"
  show "$r/herdr.sock"
  show "$r/herdr/herdr.sock"
  for f in "$r"/herdr-*.sock "$r"/herdr/*.sock "$r"/herdr-*/herdr.sock; do
    [ -S "$f" ] && printf "%s\n" "$f"
  done
fi
if [ -n "$c" ]; then p "$c/herdr/herdr.sock"; fi
if [ -n "$c" ] && [ -n "$s" ]; then p "$c/herdr/sessions/$s/herdr.sock"; fi
if [ -n "$hc" ]; then p "$hc/herdr/herdr.sock"; fi
if [ -n "$uid" ]; then p "/run/user/$uid/herdr.sock"; fi
if [ -n "$XDG_RUNTIME_DIR" ]; then p "$XDG_RUNTIME_DIR/herdr.sock"; fi
exit 0`
	const herdrCore = `p() { [ -n "$1" ] && printf "%s\n" "$1"; }
show() { [ -n "$1" ] || return 0; [ -S "$1" ] && printf "%s\n" "$1"; return 0; }
p "$HC_SOCKET"
session="$HC_SESSION"
[ -n "$session" ] || session=default
uid=$(id -u 2>/dev/null)
rt="$XDG_RUNTIME_DIR"
if [ -n "$rt" ]; then
  show "$rt/herdr-core/$session.sock"
  for f in "$rt"/herdr-core/*.sock; do [ -S "$f" ] && printf "%s\n" "$f"; done
fi
if [ -n "$uid" ]; then
  r="/run/user/$uid"
  show "$r/herdr-core/$session.sock"
  for f in "$r"/herdr-core/*.sock; do [ -S "$f" ] && printf "%s\n" "$f"; done
fi
for r in /tmp "$HOME/.local/state" "$HOME/.config"; do
  [ -n "$r" ] || continue
  show "$r/herdr-core/$session.sock"
  for f in "$r"/herdr-core/*.sock; do [ -S "$f" ] && printf "%s\n" "$f"; done
done
if [ -n "$rt" ]; then p "$rt/herdr-core/$session.sock"; fi
if [ -n "$uid" ]; then p "/run/user/$uid/herdr-core/$session.sock"; fi
p "/tmp/herdr-core/$session.sock"
if [ -n "$HOME" ]; then p "$HOME/.local/state/herdr-core/$session.sock"; fi
exit 0`
	const hermes = `p() { [ -n "$1" ] && printf "%s\n" "$1"; }
h="$HERMES_DASHBOARD_HOST"
[ -n "$h" ] || h="$HERMES_HOST"
port="$HERMES_DASHBOARD_PORT"
[ -n "$port" ] || port="$HERMES_PORT"
if [ -n "$h" ] || [ -n "$port" ]; then
  [ -n "$h" ] || h=127.0.0.1
  [ -n "$port" ] || port=9119
  p "$h:$port"
fi
p "127.0.0.1:9119"
p "localhost:9119"
p "[::1]:9119"
exit 0`
	switch kind {
	case "herdr", "herdr-client":
		return herdr, true
	case "herdr-core":
		return herdrCore, true
	case "hermes":
		return hermes, true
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
	// "ssh: handshake failed: ..." is the library's own wrapper. Keeping its
	// text under our sentinel preserves the concrete cause (connection reset,
	// no common algorithm, ...) instead of only the generic sentinel.
	if errors.Is(err, ErrSSHHandshake) {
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

// sshConfigKeySigner loads the private key of a "key" configuration from its
// imported bytes when present, else from its file path.
func sshConfigKeySigner(cfg SSHConfig) (ssh.Signer, error) {
	if len(cfg.KeyData) > 0 {
		return readSSHKeyData(cfg.KeyData, cfg.KeyPassphrase)
	}
	if strings.TrimSpace(cfg.KeyPath) == "" {
		return nil, fmt.Errorf("%w: no private key configured", ErrSSHAuth)
	}
	return readSSHKey(cfg.KeyPath, cfg.KeyPassphrase)
}

// sshAuthMethods builds the methods of the configured authentication. An empty
// Auth keeps the agent-and-keys behaviour existing sources rely on.
func sshAuthMethods(cfg SSHConfig) ([]ssh.AuthMethod, error) {
	switch cfg.Auth {
	case "", "agent":
		methods := sshAgentAndDefaultKeys()
		if cfg.KeyPath != "" || len(cfg.KeyData) > 0 {
			signer, err := sshConfigKeySigner(cfg)
			if err != nil {
				return nil, err
			}
			methods = append(methods, ssh.PublicKeys(signer))
		}
		return methods, nil
	case "key":
		signer, err := sshConfigKeySigner(cfg)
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

// readSSHKey loads a private key file, expanding ~ and decrypting it with
// the passphrase when one is needed. Failures name the reason, never the key.
func readSSHKey(path, passphrase string) (ssh.Signer, error) {
	resolved, err := expandHome(strings.TrimSpace(path))
	if err != nil {
		return nil, fmt.Errorf("%w: the private key path is not valid", ErrSSHAuth)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read the private key file", ErrSSHAuth)
	}
	return readSSHKeyData(data, passphrase)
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
	release func()
	once    sync.Once
	dl      deadlineSet
}

func (c *sshChannelConn) Close() error {
	var err error
	c.once.Do(func() {
		err = c.Channel.Close()
		if c.release != nil {
			c.release()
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
	release func()
	once    sync.Once
}

func (c *sshNetConn) Close() error {
	var err error
	c.once.Do(func() {
		err = c.Conn.Close()
		if c.release != nil {
			c.release()
		}
	})
	return err
}

var _ io.ReadWriteCloser = (*sshChannelConn)(nil)
