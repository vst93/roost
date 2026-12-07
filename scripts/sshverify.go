//go:build ignore

// sshverify is the manual verification harness for docs/CONNECTION-RESEARCH.md.
// It drives roost's real production transport code over a real SSH connection:
// relay.DialSSHStdio (pure-Go SSH, direct-streamlocal), herdrtui.Adapter over
// that SSH channel, and the app's client. Nothing here is a mock — the only
// fixture is a small unix-socket server standing in for herdr on the far side.
//
// Run it with the sshd from /tmp/roost-ssh-verify listening on 127.0.0.1:2222:
//
//	go run sshverify.go
package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
)

const (
	socketPath = "/tmp/roost-ssh-verify/herdr.sock"
	sshPort    = 2222
)

func main() {
	os.Exit(run())
}

func run() int {
	// 1. A herdr-shaped JSON-RPC server on a unix socket, reached only through
	//    SSH: the harness never dials it locally.
	srv := newFakeHerdr(socketPath)
	defer srv.close()

	sshCfg := relay.SSHConfig{Host: "127.0.0.1", User: os.Getenv("USER"), Port: sshPort, RemoteAddr: socketPath}

	results := &results{}
	results.step("1. open a session over SSH", func() error { return openOverSSH(sshCfg, srv) })
	results.step("2. stream a reply over SSH", func() error { return streamOverSSH(sshCfg, srv) })
	results.step("3. a dropped SSH link reconnects", func() error { return reconnectOverSSH(sshCfg, srv) })
	results.step("4. a silent link is detected, not hung", func() error { return silentLinkDetected(sshCfg, srv) })
	results.step("5. terminal input typed before the stream is ready", func() error { return terminalInputHeld(sshCfg, srv) })
	return results.report()
}

type results struct {
	mu    sync.Mutex
	lines []string
	fails int
}

func (r *results) step(name string, fn func() error) {
	start := time.Now()
	err := fn()
	elapsed := time.Since(start).Round(time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.fails++
		r.lines = append(r.lines, fmt.Sprintf("FAIL  %-46s %8s  %v", name, elapsed, err))
		return
	}
	r.lines = append(r.lines, fmt.Sprintf("ok    %-46s %8s", name, elapsed))
}

func (r *results) report() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Println("roost · real SSH verification")
	fmt.Println("transport: relay.DialSSHStdio (pure-Go SSH, direct-streamlocal) -> unix socket")
	fmt.Println()
	for _, l := range r.lines {
		fmt.Println(l)
	}
	fmt.Println()
	if r.fails > 0 {
		fmt.Printf("%d step(s) failed\n", r.fails)
		return 1
	}
	fmt.Println("every step passed")
	return 0
}

// newSSHAdapter builds the production herdr adapter whose only transport is SSH.
func newSSHAdapter(cfg relay.SSHConfig) *herdrtui.Adapter {
	dial := func(ctx context.Context) (net.Conn, error) {
		return relay.DialSSHStdio(ctx, cfg)
	}
	return herdrtui.New(herdrtui.Config{Socket: cfg.RemoteAddr, Dial: dial, SourceID: "ssh-remote"})
}

// 1. A session list and its transcript, read through SSH.
func openOverSSH(cfg relay.SSHConfig, srv *fakeHerdr) error {
	a := newSSHAdapter(cfg)
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	start := time.Now()
	sessions, err := a.List(ctx)
	if err != nil {
		return fmt.Errorf("List over SSH: %w", err)
	}
	if len(sessions) == 0 {
		return fmt.Errorf("List over SSH returned no sessions")
	}
	listAt := time.Since(start)

	start = time.Now()
	page, err := a.TranscriptPage(ctx, sessions[0].ID, "", 200)
	if err != nil {
		return fmt.Errorf("TranscriptPage over SSH: %w", err)
	}
	readAt := time.Since(start)
	if len(page.Events) == 0 {
		return fmt.Errorf("the transcript over SSH was empty")
	}
	fmt.Printf("      list %v (%d sessions), transcript %v (%d events)\n",
		listAt.Round(time.Millisecond), len(sessions), readAt.Round(time.Millisecond), len(page.Events))
	return nil
}

// 2. A streaming reply: the runtime pushes frames, the client folds them in.
func streamOverSSH(cfg relay.SSHConfig, srv *fakeHerdr) error {
	a := newSSHAdapter(cfg)
	defer a.Close()

	c := client.New()
	defer c.Close()
	c.Add(context.Background(), core.Source{ID: "ssh-remote", Kind: core.KindHerdrTUI, Name: "remote"}, func(core.Source) (adapter.Adapter, error) {
		return a, nil
	})

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if conn, ok := c.Conn("ssh-remote"); ok && conn.State == client.StateConnected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if conn, ok := c.Conn("ssh-remote"); !ok || conn.State != client.StateConnected {
		return fmt.Errorf("the SSH source never reached connected")
	}

	// The pane the fixture lists is p1; a streamed reply shows up on its screen,
	// which is what a pane without a session file reads as.
	key := core.SessionKey{Source: "ssh-remote", ID: "p1"}
	start := time.Now()
	srv.stream("p1", 12, 25*time.Millisecond)

	var got int
	for time.Now().Before(start.Add(20 * time.Second)) {
		page, err := c.TranscriptPage(context.Background(), key, "", 200)
		if err == nil {
			got = countFrames(page.Events)
			if got >= 12 {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got < 12 {
		page, _ := c.TranscriptPage(context.Background(), key, "", 200)
		return fmt.Errorf("only %d of 12 streamed frames arrived over SSH (transcript: %s)", got, summarize(page.Events))
	}
	fmt.Printf("      12 streamed frames read back in %v\n", time.Since(start).Round(time.Millisecond))
	return nil
}

// summarize renders a transcript for a failure message.
func summarize(events []core.Event) string {
	parts := make([]string, 0, len(events))
	for _, e := range events {
		text := e.Text
		if len(text) > 60 {
			text = text[:60] + "…"
		}
		parts = append(parts, fmt.Sprintf("%s/%s=%q", e.Kind, e.Role, text))
	}
	return strings.Join(parts, " | ")
}

// countFrames counts the streamed lines visible in a transcript.
func countFrames(events []core.Event) int {
	n := 0
	for _, e := range events {
		for i := 0; i < 12; i++ {
			if strings.Contains(e.Text, fmt.Sprintf("frame %d", i)) {
				n++
			}
		}
	}
	return n
}

// 3. The SSH link drops; the client must reconnect on its own and be usable.
func reconnectOverSSH(cfg relay.SSHConfig, srv *fakeHerdr) error {
	a := newSSHAdapter(cfg)
	defer a.Close()
	c := client.New()
	defer c.Close()
	c.Add(context.Background(), core.Source{ID: "ssh-remote", Kind: core.KindHerdrTUI, Name: "remote"}, func(core.Source) (adapter.Adapter, error) {
		return a, nil
	})

	if err := waitState(c, client.StateConnected, 20*time.Second); err != nil {
		return err
	}
	// Kill every established SSH session on the fixture's side: the client's
	// channels die with them, which is what a dropped link looks like.
	srv.dropConnections()
	if err := waitState(c, client.StateReconnecting, 15*time.Second); err != nil {
		return err
	}
	reconnectedAt := time.Now()
	if err := waitState(c, client.StateConnected, 30*time.Second); err != nil {
		return err
	}
	fmt.Printf("      reconnected %v after the drop\n", time.Since(reconnectedAt).Round(time.Millisecond))

	page, err := c.TranscriptPage(context.Background(), core.SessionKey{Source: "ssh-remote", ID: "p1"}, "", 200)
	if err != nil {
		return fmt.Errorf("the reconnected source could not read: %w", err)
	}
	if len(page.Events) == 0 {
		return fmt.Errorf("the reconnected source read an empty transcript")
	}
	return nil
}

// 4. A link that stops answering must be reported, not waited on forever.
func silentLinkDetected(cfg relay.SSHConfig, srv *fakeHerdr) error {
	a := newSSHAdapter(cfg)
	defer a.Close()
	ctx := context.Background()
	if _, err := a.List(ctx); err != nil {
		return fmt.Errorf("List before the stall: %w", err)
	}
	// The runtime accepts the connection and then answers nothing: the channel
	// is open and dead, which is the case the old code blocked on forever.
	srv.goSilent()
	defer srv.wake()

	start := time.Now()
	done := make(chan error, 1)
	go func() {
		cctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		_, err := a.List(cctx)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			return fmt.Errorf("a silent runtime answered a request")
		}
		elapsed := time.Since(start)
		if elapsed > 35*time.Second {
			return fmt.Errorf("the silent runtime was only reported after %v", elapsed.Round(time.Millisecond))
		}
		fmt.Printf("      silent runtime reported after %v: %v\n", elapsed.Round(time.Millisecond), firstLine(err))
		return nil
	case <-time.After(40 * time.Second):
		return fmt.Errorf("a silent runtime kept the request blocked for 40s")
	}
}

// 5. Bytes typed before the control stream opens are held, then delivered.
func terminalInputHeld(cfg relay.SSHConfig, srv *fakeHerdr) error {
	// The terminal control stream is a separate SSH channel to the -client
	// socket, which this fixture does not implement; what is verified here is
	// the holding behaviour over a real SSH dial that is not yet writable.
	terminalCfg := cfg
	terminalCfg.RemoteAddr = srv.clientSocket
	a := herdrtui.New(herdrtui.Config{
		Socket: cfg.RemoteAddr,
		Dial: func(ctx context.Context) (net.Conn, error) {
			return relay.DialSSHStdio(ctx, cfg)
		},
		TerminalDial: func(ctx context.Context) (net.Conn, error) {
			return relay.DialSSHStdio(ctx, terminalCfg)
		},
		SourceID: "ssh-remote",
	})
	defer a.Close()

	session := core.Session{ID: "p1"}
	// Typed before the terminal stream exists, exactly as a person does: the
	// handshake is a round trip behind the keystroke that opened the terminal.
	start := time.Now()
	for _, b := range []byte("ls\r") {
		if err := a.SendTerminalBytes(context.Background(), session, []byte{b}); err != nil {
			return fmt.Errorf("a keystroke was refused while the stream was closed: %w", err)
		}
	}
	held := time.Since(start)
	if held > 2*time.Second {
		return fmt.Errorf("holding 3 keystrokes took %v", held.Round(time.Millisecond))
	}

	// The stream opens; the held bytes must arrive, in order, over SSH.
	if err := a.ResizeTerminal(context.Background(), session, 100, 30, 9, 18); err != nil {
		return fmt.Errorf("opening the terminal control stream over SSH: %w", err)
	}
	var got []byte
	deadline := time.After(10 * time.Second)
	for len(got) < 3 {
		select {
		case frame := <-srv.termFrames:
			got = append(got, frame...)
		case <-deadline:
			return fmt.Errorf("only %q of \"ls\\r\" arrived after the stream opened", got)
		}
	}
	if string(got[:3]) != "ls\r" {
		return fmt.Errorf("held input arrived as %q, want %q", got[:3], "ls\r")
	}
	fmt.Printf("      3 keystrokes held %v, delivered in order over SSH\n", held.Round(time.Microsecond))
	return nil
}

func waitState(c *client.Client, want client.State, within time.Duration) error {
	deadline := time.Now().Add(within)
	seen := client.State("")
	for time.Now().Before(deadline) {
		if conn, ok := c.Conn("ssh-remote"); ok {
			seen = conn.State
			if conn.State == want {
				return nil
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("the source never reached %q (last seen %q)", want, seen)
}

func firstLine(err error) string {
	s := err.Error()
	for i, r := range s {
		if r == '\n' {
			return s[:i]
		}
	}
	return s
}

// fakeHerdr is a herdr-shaped JSON-RPC server on a unix socket. It implements
// exactly the methods the adapter calls, so the SSH transport is exercised
// against the real request shapes.
type fakeHerdr struct {
	path         string
	ln           net.Listener
	clientSocket string
	termLn       net.Listener
	termFrames   chan []byte

	mu         sync.Mutex
	conns      []net.Conn
	silent     bool
	streamed   int
	events     []core.Event
	screenText string
}

func newFakeHerdr(path string) *fakeHerdr {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		panic(err)
	}
	f := &fakeHerdr{path: path, ln: ln, events: seedEvents(), termFrames: make(chan []byte, 64), screenText: "$ ls\nREADME.md"}
	f.startTerminal(path + "-client.sock")
	go f.serve()
	return f
}

// startTerminal runs the versioned terminal-control handshake on the client
// socket, so the adapter's real terminal path is exercised over SSH.
func (f *fakeHerdr) startTerminal(socket string) {
	_ = os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		panic(err)
	}
	f.clientSocket = socket
	f.termLn = ln
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serveTerminal(c)
		}
	}()
}

func (f *fakeHerdr) serveTerminal(c net.Conn) {
	defer c.Close()
	if _, err := readFrame(c); err != nil {
		return
	}
	// Welcome: tag 0, version 22, encoding 1 (TerminalAnsi), no error.
	welcome := appendBincode([]byte{0}, 22)
	welcome = appendBincode(welcome, 1)
	welcome = append(welcome, 0)
	if err := writeFrame(c, welcome); err != nil {
		return
	}
	for {
		payload, err := readFrame(c)
		if err != nil {
			return
		}
		r := bincodeReader{data: payload}
		tag, err := r.varint()
		if err != nil {
			return
		}
		if tag == 1 { // ClientMessage::Input
			n, err := r.varint()
			if err != nil || n > uint64(len(payload)-r.at) {
				return
			}
			f.termFrames <- append([]byte(nil), payload[r.at:r.at+int(n)]...)
		}
	}
}

// readFrame and writeFrame are herdr's terminal framing: u32 length, then bytes.
func readFrame(r io.Reader) ([]byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(h[:])
	buf := make([]byte, int(n))
	_, err := io.ReadFull(r, buf)
	return buf, err
}

func writeFrame(w io.Writer, payload []byte) error {
	var h [4]byte
	binary.LittleEndian.PutUint32(h[:], uint32(len(payload)))
	if _, err := w.Write(h[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func appendBincode(dst []byte, n uint64) []byte {
	if n < 251 {
		return append(dst, byte(n))
	}
	return append(dst, 251, byte(n), byte(n>>8))
}

type bincodeReader struct {
	data []byte
	at   int
}

func (r *bincodeReader) varint() (uint64, error) {
	if r.at >= len(r.data) {
		return 0, io.ErrUnexpectedEOF
	}
	b := r.data[r.at]
	r.at++
	switch b {
	case 251:
		if r.at+2 > len(r.data) {
			return 0, io.ErrUnexpectedEOF
		}
		v := uint64(binary.LittleEndian.Uint16(r.data[r.at:]))
		r.at += 2
		return v, nil
	case 252:
		if r.at+4 > len(r.data) {
			return 0, io.ErrUnexpectedEOF
		}
		v := uint64(binary.LittleEndian.Uint32(r.data[r.at:]))
		r.at += 4
		return v, nil
	case 253:
		if r.at+8 > len(r.data) {
			return 0, io.ErrUnexpectedEOF
		}
		v := binary.LittleEndian.Uint64(r.data[r.at:])
		r.at += 8
		return v, nil
	}
	return uint64(b), nil
}

func (f *fakeHerdr) serve() {
	for {
		c, err := f.ln.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conns = append(f.conns, c)
		silent := f.silent
		f.mu.Unlock()
		if silent {
			continue
		}
		go f.handle(c)
	}
}

func (f *fakeHerdr) handle(c net.Conn) {
	defer c.Close()
	rd := bufio.NewReader(c)
	for {
		line, err := rd.ReadBytes('\n')
		if err != nil {
			return
		}
		var req struct {
			ID     string          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(line, &req) != nil {
			continue
		}
		// A runtime that goes quiet stops answering the requests it already
		// accepted, which is the half-open case: the channel is open, the peer
		// is not there.
		for {
			f.mu.Lock()
			silent := f.silent
			f.mu.Unlock()
			if !silent {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		result := f.answer(req.Method, req.Params)
		out, _ := json.Marshal(map[string]any{"id": req.ID, "result": result})
		if _, err := c.Write(append(out, '\n')); err != nil {
			return
		}
	}
}

func (f *fakeHerdr) answer(method string, raw json.RawMessage) any {
	switch method {
	case "pane.list":
		return map[string]any{"panes": []map[string]any{{
			"pane_id": "p1", "workspace_id": "w1", "tab_id": "t1", "terminal_id": "term1",
			"agent": "pi", "agent_status": "working", "terminal_title": "remote session",
			"cwd": "/home/tar", "agent_session": map[string]any{"kind": "file", "value": ""},
		}}}
	case "workspace.list":
		return map[string]any{"workspaces": []map[string]any{{"workspace_id": "w1", "label": "main", "number": 1}}}
	case "tab.list":
		return map[string]any{"tabs": []map[string]any{{"tab_id": "t1", "label": "agent", "number": 1}}}
	case "agent.read":
		f.mu.Lock()
		defer f.mu.Unlock()
		return map[string]any{"events": f.events, "has_more": false}
	case "pane.read":
		// The adapter reads a nested object and rejects a screen whose identity
		// does not match the pane it asked about, so the pane id comes from the
		// request rather than being assumed.
		paneID := "p1"
		var params struct {
			PaneID string `json:"pane_id"`
		}
		if json.Unmarshal(raw, &params) == nil && params.PaneID != "" {
			paneID = params.PaneID
		}
		f.mu.Lock()
		text := f.screenText
		f.mu.Unlock()
		return map[string]any{"read": map[string]any{
			"pane_id": paneID, "workspace_id": "w1", "tab_id": "t1",
			"text": text, "format": "text", "truncated": false,
		}}
	default:
		return map[string]any{}
	}
}

// stream appends n assistant messages to the fixture, which the client reads
// back through the same SSH connection.
func (f *fakeHerdr) stream(session string, n int, every time.Duration) {
	for i := 0; i < n; i++ {
		f.mu.Lock()
		line := fmt.Sprintf("frame %d", i)
		f.events = append(f.events, core.Event{
			ID:        fmt.Sprintf("stream-%d", i),
			Kind:      core.EventMessage,
			Role:      "assistant",
			Text:      line,
			Streaming: i < n-1,
			At:        time.Now(),
		})
		// herdr's transcript for a pane without a session file is the screen, so
		// a streamed reply shows up there: that is the path being verified.
		f.screenText += "\n" + line
		f.mu.Unlock()
		time.Sleep(every)
	}
}

func (f *fakeHerdr) goSilent() {
	f.mu.Lock()
	f.silent = true
	f.mu.Unlock()
}

func (f *fakeHerdr) wake() {
	f.mu.Lock()
	f.silent = false
	f.mu.Unlock()
}

func (f *fakeHerdr) dropConnections() {
	f.mu.Lock()
	conns := f.conns
	f.conns = nil
	f.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (f *fakeHerdr) close() {
	if f.termLn != nil {
		_ = f.termLn.Close()
		_ = os.Remove(f.clientSocket)
	}
	_ = f.ln.Close()
	f.dropConnections()
	_ = os.Remove(f.path)
}

func seedEvents() []core.Event {
	now := time.Now()
	return []core.Event{
		{ID: "e1", Kind: core.EventMessage, Role: "user", Text: "read the README", At: now.Add(-2 * time.Minute)},
		{ID: "e2", Kind: core.EventMessage, Role: "assistant", Text: "here it is", At: now.Add(-time.Minute)},
	}
}

var _ = atomic.Bool{}
