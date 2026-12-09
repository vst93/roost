package herdrtui

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Herdr 0.9.5 uses private protocol 22 on herdr-client.sock for terminal
// sessions. These message tags and fields are taken from its wire.rs and
// terminal_sessions.rs; the JSON-RPC pane.resize method changes split ratios
// and is not a terminal-grid resize.
const (
	terminalProtocolVersion  = 22
	terminalFrameLimit       = 32 << 20
	terminalHandshakeTimeout = 5 * time.Second
)

// terminalIdleTimeout bounds the wait for the next frame on the control stream.
// Herdr sends a frame for every screen change, and a pane that is quiet sends
// heartbeats; silence this long means the stream is dead even though the socket
// is still open. Without this, the drain loop never returns and close() — which
// waits on done — hangs with it.
//
// It is a variable so a test can shorten it.
var terminalIdleTimeout = 30 * time.Second

// ClientSocketPath follows Herdr's derive_client_socket_from_api_socket rule.
func ClientSocketPath(apiSocket string) (string, bool) {
	if apiSocket == "" || strings.Contains(apiSocket, "://") || !filepath.IsAbs(apiSocket) {
		return "", false
	}
	ext := filepath.Ext(apiSocket)
	stem := strings.TrimSuffix(apiSocket, ext)
	return stem + "-client.sock", true
}

type terminalControl struct {
	conn           net.Conn
	writeMu        sync.Mutex
	errMu          sync.Mutex
	err            error
	frameMu        sync.Mutex
	onFrame        func([]byte)
	onClose        func(error)
	onReport       func(OSC7501Report)
	scanner        OSC7501Scanner
	pending        [][]byte
	pendingReports []OSC7501Report
	ended          bool
	endErr         error
	done           chan struct{}
}

func openTerminalControl(ctx context.Context, dial func(context.Context) (net.Conn, error), target string, cols, rows, cellWidth, cellHeight int) (*terminalControl, error) {
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	fail := func(err error) (*terminalControl, error) {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(terminalHandshakeTimeout)); err != nil {
		return fail(err)
	}
	if err := writeTerminalFrame(conn, encodeTerminalHello(cols, rows, cellWidth, cellHeight)); err != nil {
		return fail(fmt.Errorf("herdr terminal hello: %w", err))
	}
	welcome, err := readTerminalFrame(conn)
	if err != nil {
		return fail(fmt.Errorf("herdr terminal welcome: %w", err))
	}
	if err := decodeTerminalWelcome(welcome); err != nil {
		return fail(err)
	}
	if err := writeTerminalFrame(conn, encodeControlTerminal(target)); err != nil {
		return fail(fmt.Errorf("herdr terminal control: %w", err))
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return fail(err)
	}
	if !stop() {
		return fail(ctx.Err())
	}
	c := &terminalControl{conn: conn, done: make(chan struct{})}
	go c.drain()
	return c, nil
}

func (c *terminalControl) drain() {
	defer close(c.done)
	var closeErr error
	defer func() {
		clean := c.scanner.Flush()
		if len(clean) > 0 {
			c.frameMu.Lock()
			onFrame := c.onFrame
			if onFrame == nil && len(c.pending) < 4 {
				c.pending = append(c.pending, append([]byte(nil), clean...))
			}
			c.frameMu.Unlock()
			if onFrame != nil {
				onFrame(clean)
			}
		}
		c.frameMu.Lock()
		c.ended, c.endErr = true, closeErr
		onClose := c.onClose
		c.frameMu.Unlock()
		if onClose != nil {
			onClose(closeErr)
		}
	}()
	for {
		// A control stream that stops sending is indistinguishable from one
		// that has nothing to say, unless it is asked to answer. The deadline
		// is what makes a half-open tunnel visible here.
		_ = c.conn.SetReadDeadline(time.Now().Add(terminalIdleTimeout))
		payload, err := readTerminalFrame(c.conn)
		if err != nil {
			if !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.EOF) {
				c.errMu.Lock()
				c.err = err
				c.errMu.Unlock()
				closeErr = err
			}
			return
		}
		data, closed, err := decodeTerminalServerFrame(payload)
		if err != nil {
			c.errMu.Lock()
			c.err = err
			c.errMu.Unlock()
			closeErr = err
			return
		}
		if len(data) > 0 {
			clean, reports := c.scanner.Feed(data)
			c.frameMu.Lock()
			onFrame, onReport := c.onFrame, c.onReport
			if onFrame == nil && len(c.pending) < 4 && len(clean) > 0 {
				c.pending = append(c.pending, append([]byte(nil), clean...))
			}
			if onReport == nil {
				c.pendingReports = append(c.pendingReports, reports...)
			}
			c.frameMu.Unlock()
			for _, report := range reports {
				if onReport != nil {
					onReport(report)
				}
			}
			if onFrame != nil && len(clean) > 0 {
				onFrame(clean)
			}
		}
		if closed {
			return
		}
	}
}

func (c *terminalControl) setReport(onReport func(OSC7501Report)) {
	c.frameMu.Lock()
	c.onReport = onReport
	pending := append([]OSC7501Report(nil), c.pendingReports...)
	c.pendingReports = nil
	c.frameMu.Unlock()
	if onReport != nil {
		for _, report := range pending {
			onReport(report)
		}
	}
}

func (c *terminalControl) setFrame(onFrame func([]byte), onClose func(error)) {
	c.frameMu.Lock()
	c.onFrame, c.onClose = onFrame, onClose
	pending := append([][]byte(nil), c.pending...)
	c.pending = nil
	ended, endErr := c.ended, c.endErr
	c.frameMu.Unlock()
	if onFrame != nil {
		for _, frame := range pending {
			onFrame(frame)
		}
	}
	if ended && onClose != nil {
		onClose(endErr)
	}
}

func (c *terminalControl) healthy() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *terminalControl) resize(cols, rows, cellWidth, cellHeight int) error {
	if cols <= 0 || rows <= 0 {
		return errors.New("herdr terminal resize requires positive columns and rows")
	}
	return c.write(encodeTerminalResize(cols, rows, cellWidth, cellHeight))
}

// input forwards an already encoded terminal event. The server applies the
// event to the controlled pane and decides whether the pane has mouse capture.
func (c *terminalControl) input(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return c.write(encodeTerminalInput(data))
}

func (c *terminalControl) write(payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if !c.healthy() {
		c.errMu.Lock()
		err := c.err
		c.errMu.Unlock()
		if err == nil {
			err = io.EOF
		}
		return err
	}
	if err := c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	err := writeTerminalFrame(c.conn, payload)
	_ = c.conn.SetWriteDeadline(time.Time{})
	return err
}

func (c *terminalControl) close() {
	if c == nil || c.conn == nil {
		return
	}
	c.writeMu.Lock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
	_ = writeTerminalFrame(c.conn, encodeDetach())
	_ = c.conn.Close()
	c.writeMu.Unlock()
	<-c.done
}

func encodeTerminalHello(cols, rows, cellWidth, cellHeight int) []byte {
	payload := appendBincodeVarint(nil, 0) // ClientMessage::TerminalHello
	payload = appendBincodeVarint(payload, terminalProtocolVersion)
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(cols)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(rows)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalPixel(cellWidth)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalPixel(cellHeight)))
	payload = append(payload, 1) // pixel_mouse: true; enables xterm mode 1016 coordinates
	return payload
}

func encodeControlTerminal(target string) []byte {
	payload := appendBincodeVarint(nil, 8) // ClientMessage::ControlTerminal
	payload = appendBincodeString(payload, target)
	return append(payload, 0) // takeover: false
}

func encodeTerminalResize(cols, rows, cellWidth, cellHeight int) []byte {
	payload := appendBincodeVarint(nil, 3) // ClientMessage::Resize
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(cols)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(rows)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalPixel(cellWidth)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalPixel(cellHeight)))
	return append(payload, 1) // pixel_mouse: true; enables xterm mode 1016 coordinates
}

func encodeTerminalInput(data []byte) []byte {
	payload := appendBincodeVarint(nil, 1) // ClientMessage::Input
	payload = appendBincodeVarint(payload, uint64(len(data)))
	return append(payload, data...)
}

func encodeDetach() []byte { return appendBincodeVarint(nil, 4) }

func clampTerminalDimension(n int) uint16 {
	return uint16(min(max(n, 1), math.MaxUint16))
}

func clampTerminalPixel(n int) uint32 {
	return uint32(min(max(n, 0), math.MaxUint32))
}

func appendBincodeString(dst []byte, s string) []byte {
	dst = appendBincodeVarint(dst, uint64(len(s)))
	return append(dst, s...)
}

// Bincode's standard configuration uses a marker byte for values that do not
// fit in one byte: 251 + u16, 252 + u32, 253 + u64 (all little-endian).
func appendBincodeVarint(dst []byte, n uint64) []byte {
	switch {
	case n < 251:
		return append(dst, byte(n))
	case n <= math.MaxUint16:
		dst = append(dst, 251)
		return binary.LittleEndian.AppendUint16(dst, uint16(n))
	case n <= math.MaxUint32:
		dst = append(dst, 252)
		return binary.LittleEndian.AppendUint32(dst, uint32(n))
	default:
		dst = append(dst, 253)
		return binary.LittleEndian.AppendUint64(dst, n)
	}
}

func writeTerminalFrame(w io.Writer, payload []byte) error {
	if len(payload) > terminalFrameLimit {
		return fmt.Errorf("herdr terminal frame too large: %d bytes", len(payload))
	}
	var header [4]byte
	binary.LittleEndian.PutUint32(header[:], uint32(len(payload)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func readTerminalFrame(r io.Reader) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(header[:])
	if n > terminalFrameLimit {
		return nil, fmt.Errorf("herdr terminal frame exceeds limit: %d bytes", n)
	}
	payload := make([]byte, int(n))
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// decodeTerminalServerFrame extracts the ANSI bytes from ServerMessage::Terminal.
// Herdr sends graphics and shutdown messages on the same stream; they are
// consumed here so the native terminal reader never mistakes them for text.
func decodeTerminalServerFrame(payload []byte) ([]byte, bool, error) {
	r := bincodeReader{data: payload}
	tag, err := r.varint()
	if err != nil {
		return nil, false, fmt.Errorf("herdr terminal server message: %w", err)
	}
	switch tag {
	case 1: // ServerMessage::Terminal(TerminalFrame)
		if _, err := r.varint(); err != nil { // sequence
			return nil, false, err
		}
		if _, err := r.varint(); err != nil { // width
			return nil, false, err
		}
		if _, err := r.varint(); err != nil { // height
			return nil, false, err
		}
		if _, err := r.byte(); err != nil { // full
			return nil, false, err
		}
		n, err := r.varint()
		if err != nil || n > uint64(len(payload)-r.at) {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return nil, false, err
		}
		data := append([]byte(nil), payload[r.at:r.at+int(n)]...)
		r.at += int(n)
		if r.at != len(payload) {
			return nil, false, errors.New("herdr terminal frame has trailing bytes")
		}
		return data, false, nil
	case 2: // Graphics: native UI does not display Kitty assets.
		return nil, false, nil
	case 3: // ServerMessage::ServerShutdown
		return nil, true, nil
	default:
		// Notifications and future server messages do not affect terminal text.
		return nil, false, nil
	}
}

func decodeTerminalWelcome(payload []byte) error {
	r := bincodeReader{data: payload}
	tag, err := r.varint()
	if err != nil {
		return fmt.Errorf("herdr terminal welcome: %w", err)
	}
	if tag != 0 { // ServerMessage::Welcome
		return fmt.Errorf("herdr terminal welcome has unexpected message tag %d", tag)
	}
	version, err := r.varint()
	if err != nil {
		return fmt.Errorf("herdr terminal welcome version: %w", err)
	}
	encoding, err := r.varint()
	if err != nil {
		return fmt.Errorf("herdr terminal welcome encoding: %w", err)
	}
	if version != terminalProtocolVersion {
		return fmt.Errorf("herdr terminal protocol %d is incompatible with supported version %d", version, terminalProtocolVersion)
	}
	if encoding != 1 { // RenderEncoding::TerminalAnsi
		return fmt.Errorf("herdr terminal server selected unsupported encoding %d", encoding)
	}
	hasError, err := r.byte()
	if err != nil {
		return fmt.Errorf("herdr terminal welcome status: %w", err)
	}
	if hasError == 1 {
		n, err := r.varint()
		if err != nil || n > uint64(len(payload)-r.at) {
			return errors.New("herdr terminal welcome contains an invalid error")
		}
		message := string(payload[r.at : r.at+int(n)])
		r.at += int(n)
		return fmt.Errorf("herdr terminal handshake rejected: %s", message)
	}
	if hasError != 0 || r.at != len(payload) {
		return errors.New("herdr terminal welcome is malformed")
	}
	return nil
}

type bincodeReader struct {
	data []byte
	at   int
}

func (r *bincodeReader) byte() (byte, error) {
	if r.at >= len(r.data) {
		return 0, io.ErrUnexpectedEOF
	}
	b := r.data[r.at]
	r.at++
	return b, nil
}

func (r *bincodeReader) varint() (uint64, error) {
	first, err := r.byte()
	if err != nil {
		return 0, err
	}
	switch first {
	case 251:
		var b [2]byte
		if err := r.read(b[:]); err != nil {
			return 0, err
		}
		return uint64(binary.LittleEndian.Uint16(b[:])), nil
	case 252:
		var b [4]byte
		if err := r.read(b[:]); err != nil {
			return 0, err
		}
		return uint64(binary.LittleEndian.Uint32(b[:])), nil
	case 253:
		var b [8]byte
		if err := r.read(b[:]); err != nil {
			return 0, err
		}
		return binary.LittleEndian.Uint64(b[:]), nil
	case 254, 255:
		return 0, errors.New("unsupported bincode integer marker")
	default:
		return uint64(first), nil
	}
}

func (r *bincodeReader) read(dst []byte) error {
	if len(dst) > len(r.data)-r.at {
		return io.ErrUnexpectedEOF
	}
	copy(dst, r.data[r.at:r.at+len(dst)])
	r.at += len(dst)
	return nil
}
