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
	conn    net.Conn
	writeMu sync.Mutex
	errMu   sync.Mutex
	err     error
	done    chan struct{}
}

func openTerminalControl(ctx context.Context, dial func(context.Context) (net.Conn, error), target string, cols, rows, cellWidth, cellHeight int) (*terminalControl, error) {
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	timer := time.AfterFunc(terminalHandshakeTimeout, func() { _ = conn.Close() })
	defer timer.Stop()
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
	timer.Stop()
	c := &terminalControl{conn: conn, done: make(chan struct{})}
	go c.drain()
	return c, nil
}

func (c *terminalControl) drain() {
	defer close(c.done)
	for {
		_, err := readTerminalFrame(c.conn)
		if err != nil {
			if !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.EOF) {
				c.errMu.Lock()
				c.err = err
				c.errMu.Unlock()
			}
			return
		}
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
	err := writeTerminalFrame(c.conn, encodeTerminalResize(cols, rows, cellWidth, cellHeight))
	_ = c.conn.SetWriteDeadline(time.Time{})
	if err != nil {
		return err
	}
	return nil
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
	payload = append(payload, 0) // pixel_mouse: false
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
	return append(payload, 0) // pixel_mouse: false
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
