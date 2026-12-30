package herdrtui

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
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
//
// Remote herdr runs on Linux, so its socket is a POSIX path even when this
// client runs on Windows. Windows' filepath.IsAbs rejects a leading slash, so
// derive the path lexically: otherwise a Windows client finds the API socket
// but never the terminal control socket, leaving the remote terminal unable
// to take input or pointer events.
func ClientSocketPath(apiSocket string) (string, bool) {
	if apiSocket == "" || strings.Contains(apiSocket, "://") || !absoluteSocketPath(apiSocket) {
		return "", false
	}
	stem := strings.TrimSuffix(apiSocket, socketPathExt(apiSocket))
	return stem + "-client.sock", true
}

// absoluteSocketPath recognizes both POSIX paths and Windows drive/UNC paths
// on every host, because a remote target keeps its own path syntax.
func absoluteSocketPath(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) {
		return true
	}
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		c := p[0]
		return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
	}
	return false
}

// socketPathExt returns the extension of the final path component, whichever
// separator style the path uses.
func socketPathExt(p string) string {
	sep := strings.LastIndexAny(p, `\/`)
	dot := strings.LastIndexByte(p, '.')
	if dot <= sep {
		return ""
	}
	return p[dot:]
}

type terminalControl struct {
	conn           net.Conn
	writeMu        sync.Mutex
	errMu          sync.Mutex
	err            error
	frameMu        sync.Mutex
	onFrame        func([]byte)
	onClose        func(error)
	onMouse        func(bool)
	mouseMode      bool
	mouseKnown     bool
	onReport       func(OSC7501Report)
	scanner        OSC7501Scanner
	pending        [][]byte
	pendingReports []OSC7501Report
	// onClipboard receives OSC 52 clipboard writes the server forwards from
	// the pane's PTY, and pendingClipboard holds those that arrived before a
	// sink was attached (the first frame can precede SetTerminalClipboard).
	onClipboard      func(string)
	pendingClipboard []string
	ended            bool
	endErr           error
	done             chan struct{}
}

func openTerminalControl(ctx context.Context, dial func(context.Context) (net.Conn, error), target string, cols, rows, cellWidth, cellHeight int) (*terminalControl, error) {
	// Some transports ignore the context while opening a channel on a half-open
	// link (SSH's OpenChannel has no context). Dial on its own goroutine so the
	// caller's deadline still ends the wait; a connection that arrives late is
	// closed rather than leaked into the caller's pane.
	type dialResult struct {
		conn net.Conn
		err  error
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dialed := make(chan dialResult, 1)
	go func() {
		c, err := dial(ctx)
		dialed <- dialResult{c, err}
	}()
	var conn net.Conn
	select {
	case r := <-dialed:
		if r.err != nil {
			return nil, r.err
		}
		conn = r.conn
	case <-ctx.Done():
		go func() {
			r := <-dialed
			if r.conn != nil {
				_ = r.conn.Close()
			}
		}()
		return nil, ctx.Err()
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
		frame, err := decodeTerminalServerFrame(payload)
		if err != nil {
			c.errMu.Lock()
			c.err = err
			c.errMu.Unlock()
			closeErr = err
			return
		}
		if frame.Clipboard != "" {
			c.frameMu.Lock()
			onClipboard := c.onClipboard
			if onClipboard == nil && len(c.pendingClipboard) < 8 {
				c.pendingClipboard = append(c.pendingClipboard, frame.Clipboard)
			}
			c.frameMu.Unlock()
			if onClipboard != nil {
				onClipboard(frame.Clipboard)
			}
		}
		if frame.HasMouse {
			// The pane's program took the mouse or let it go. This is the only
			// signal a client gets about it: the terminal bytes are already
			// rendered rows, so they never carry the program's mouse modes.
			c.frameMu.Lock()
			onMouse := c.onMouse
			c.mouseMode, c.mouseKnown = frame.Mouse, true
			c.frameMu.Unlock()
			if onMouse != nil {
				onMouse(frame.Mouse)
			}
		}
		if len(frame.Data) > 0 {
			clean, reports := c.scanner.Feed(frame.Data)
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
		if frame.Closed {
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
	onMouse, mouseMode, mouseKnown := c.onMouse, c.mouseMode, c.mouseKnown
	c.frameMu.Unlock()
	if onFrame != nil {
		for _, frame := range pending {
			onFrame(frame)
		}
	}
	// A sink that arrives after the pane's mouse mode did still learns it.
	if onFrame != nil && onMouse != nil && mouseKnown {
		onMouse(mouseMode)
	}
	if ended && onClose != nil {
		onClose(endErr)
	}
}

// setClipboard attaches the sink for the pane's OSC 52 clipboard writes and
// delivers any that arrived before it was attached.
func (c *terminalControl) setClipboard(onClipboard func(string)) {
	c.frameMu.Lock()
	c.onClipboard = onClipboard
	pending := append([]string(nil), c.pendingClipboard...)
	c.pendingClipboard = nil
	c.frameMu.Unlock()
	if onClipboard != nil {
		for _, text := range pending {
			onClipboard(text)
		}
	}
}

// setMouse attaches the sink for the pane's mouse mode, telling it the mode that
// is already known.
func (c *terminalControl) setMouse(onMouse func(bool)) {
	c.frameMu.Lock()
	c.onMouse = onMouse
	mouseMode, known := c.mouseMode, c.mouseKnown
	c.frameMu.Unlock()
	if onMouse != nil && known {
		onMouse(mouseMode)
	}
}

// decodeClipboardPayload decodes the base64 payload of a
// ServerMessage::Clipboard frame, which herdr encodes from the bytes the pane's
// program wrote through OSC 52.
func decodeClipboardPayload(data string) (string, error) {
	if data == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 {
		return "", nil
	}
	return string(raw), nil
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

// mouse forwards one pointer report. The pane's program decides whether it sees
// it: Herdr encodes the report for the mouse mode the program asked for, and
// drops it when the program asked for none, so a click that is meant for a
// selection here never reaches a shell as escape bytes.
func (c *terminalControl) mouse(ev TerminalMouseEvent) error {
	return c.write(encodeAttachMouse(ev))
}

// scroll forwards one wheel notch, for Herdr to route as the pane asks: to the
// program's mouse report, to the arrow keys of a full-screen program (mode
// 1007), or to Herdr's own scrollback.
func (c *terminalControl) scroll(up bool, lines, column, row, modifiers int) error {
	return c.write(encodeAttachScroll(up, lines, column, row, modifiers))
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

// pixelMouse asks Herdr to accept SGR pixel reports (mode 1016) from this
// client instead of cell reports. It stays false: the native terminal encodes
// cell coordinates, and a client that claims pixels sends reports Herdr rejects
// as invalid geometry and closes the connection over. Herdr's own client sends
// false here too.
const pixelMouse = 0

func encodeTerminalHello(cols, rows, cellWidth, cellHeight int) []byte {
	payload := appendBincodeVarint(nil, clientMessageTerminalHello)
	payload = appendBincodeVarint(payload, terminalProtocolVersion)
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(cols)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(rows)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalPixel(cellWidth)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalPixel(cellHeight)))
	return append(payload, pixelMouse)
}

func encodeControlTerminal(target string) []byte {
	payload := appendBincodeVarint(nil, clientMessageControlTerminal)
	payload = appendBincodeString(payload, target)
	return append(payload, 0) // takeover: false
}

func encodeTerminalResize(cols, rows, cellWidth, cellHeight int) []byte {
	payload := appendBincodeVarint(nil, clientMessageResize)
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(cols)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(rows)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalPixel(cellWidth)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalPixel(cellHeight)))
	return append(payload, pixelMouse)
}

func encodeTerminalInput(data []byte) []byte {
	payload := appendBincodeVarint(nil, clientMessageInput)
	payload = appendBincodeVarint(payload, uint64(len(data)))
	return append(payload, data...)
}

func encodeDetach() []byte { return appendBincodeVarint(nil, clientMessageDetach) }

// ClientMessage tags, from Herdr's protocol 22 wire.rs. The enum is frozen for
// endpoint generation 1, so these are constants of the protocol rather than of
// the order this file happens to write them in.
const (
	clientMessageTerminalHello   = 0
	clientMessageInput           = 1
	clientMessageResize          = 3
	clientMessageDetach          = 4
	clientMessageAttachScroll    = 6
	clientMessageControlTerminal = 8
	clientMessageAttachMouse     = 16
)

// ServerMessage tags, from the same wire.rs. They are the order of the enum,
// which protocol 22 froze.
const (
	serverMessageTerminal       = 1
	serverMessageServerShutdown = 3
	serverMessageClipboard      = 5
	serverMessageMouseCapture   = 8
)

// AttachScrollSource and AttachScrollDirection, as protocol 22 names them.
const (
	attachScrollWheel = 0
	attachScrollUp    = 0
	attachScrollDown  = 1
)

// ClientMouseKind variants, in wire order. The three button kinds carry a
// button field; Moved and the four wheel kinds do not.
const (
	mouseKindDown        = 0
	mouseKindUp          = 1
	mouseKindDrag        = 2
	mouseKindMoved       = 3
	mouseKindScrollUp    = 4
	mouseKindScrollDown  = 5
	mouseKindScrollLeft  = 6
	mouseKindScrollRight = 7
)

// ClientMouseButton variants, in wire order.
const (
	mouseButtonLeft   = 0
	mouseButtonRight  = 1
	mouseButtonMiddle = 2
)

// ClientMousePosition::Cell is variant 0. Pixels is 1 and is never sent: this
// client reports cells.
const mousePositionCell = 0

// TerminalMouseEvent is one pointer report for a controlled pane, in the shape
// Herdr's ClientMessage::AttachMouse carries.
type TerminalMouseEvent struct {
	Kind      int
	Button    int
	Column    int
	Row       int
	Modifiers int
}

// Mouse kinds, for a caller that builds an event.
const (
	MouseDown        = mouseKindDown
	MouseUp          = mouseKindUp
	MouseDrag        = mouseKindDrag
	MouseMoved       = mouseKindMoved
	MouseScrollUp    = mouseKindScrollUp
	MouseScrollDown  = mouseKindScrollDown
	MouseScrollLeft  = mouseKindScrollLeft
	MouseScrollRight = mouseKindScrollRight
)

// Mouse buttons, for a caller that builds an event.
const (
	MouseLeft   = mouseButtonLeft
	MouseRight  = mouseButtonRight
	MouseMiddle = mouseButtonMiddle
)

// encodeAttachMouse builds ClientMessage::AttachMouse for one cell.
func encodeAttachMouse(ev TerminalMouseEvent) []byte {
	payload := appendBincodeVarint(nil, clientMessageAttachMouse)
	payload = appendBincodeVarint(payload, uint64(ev.Kind))
	if carriesButton(ev.Kind) {
		payload = appendBincodeVarint(payload, uint64(ev.Button))
	}
	payload = appendBincodeVarint(payload, mousePositionCell)
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(ev.Column)))
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(ev.Row)))
	payload = append(payload, 0) // geometry: None
	payload = append(payload, byte(ev.Modifiers))
	return appendBincodeVarint(payload, 1) // lines
}

// carriesButton reports whether a mouse kind carries a button in its wire
// shape, which is what tells the encoder where the button field is.
func carriesButton(kind int) bool {
	return kind == mouseKindDown || kind == mouseKindUp || kind == mouseKindDrag
}

// encodeAttachScroll builds ClientMessage::AttachScroll: one wheel notch.
//
// A wheel notch is not a mouse report. Herdr decides what it means for this
// pane — the program's mouse report, the arrow keys of a full-screen program
// (mode 1007), or Herdr's own scrollback — and no client can know which.
func encodeAttachScroll(up bool, lines, column, row, modifiers int) []byte {
	payload := appendBincodeVarint(nil, clientMessageAttachScroll)
	payload = appendBincodeVarint(payload, attachScrollWheel)
	direction := attachScrollDown
	if up {
		direction = attachScrollUp
	}
	payload = appendBincodeVarint(payload, uint64(direction))
	payload = appendBincodeVarint(payload, uint64(min(max(lines, 1), math.MaxUint16)))
	payload = append(payload, 1) // column: Some
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(column)))
	payload = append(payload, 1) // row: Some
	payload = appendBincodeVarint(payload, uint64(clampTerminalDimension(row)))
	return append(payload, byte(modifiers))
}

func clampTerminalDimension(n int) uint16 {
	return uint16(min(max(n, 1), math.MaxUint16))
}

func clampTerminalPixel(n int) uint32 {
	if n <= 0 {
		return 0
	}
	if uint64(n) > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(n)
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

// terminalServerFrame is one message of the control stream, decoded.
type terminalServerFrame struct {
	// Data is the ANSI bytes of a ServerMessage::Terminal frame, empty for the
	// control messages that carry no output.
	Data []byte
	// Mouse reports whether the pane's program takes the mouse, when the frame
	// says so. Herdr sends ServerMessage::MouseCapture for the controlled pane
	// whenever that answer changes.
	Mouse    bool
	HasMouse bool
	// Clipboard is the decoded text of a ServerMessage::Clipboard (an OSC 52
	// write from the pane's program). Empty when the frame carries none.
	Clipboard string
	// Closed is a ServerMessage::ServerShutdown.
	Closed bool
}

// decodeTerminalServerFrame decodes one message of the control stream.
//
// Herdr sends more than terminal bytes on this stream, and two of the others
// matter to a client that forwards pointer input: MouseCapture says whether the
// controlled pane's program takes the mouse, and DirectTerminalKeyboardProtocol
// says which keyboard protocol it asked for. The rest — graphics, notifications,
// endpoint traffic — is consumed here so the native terminal reader never
// mistakes it for text.
func decodeTerminalServerFrame(payload []byte) (terminalServerFrame, error) {
	r := bincodeReader{data: payload}
	tag, err := r.varint()
	if err != nil {
		return terminalServerFrame{}, fmt.Errorf("herdr terminal server message: %w", err)
	}
	switch tag {
	case serverMessageTerminal:
		if _, err := r.varint(); err != nil { // sequence
			return terminalServerFrame{}, err
		}
		if _, err := r.varint(); err != nil { // width
			return terminalServerFrame{}, err
		}
		if _, err := r.varint(); err != nil { // height
			return terminalServerFrame{}, err
		}
		if _, err := r.byte(); err != nil { // full
			return terminalServerFrame{}, err
		}
		n, err := r.varint()
		if err != nil || n > uint64(len(payload)-r.at) {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return terminalServerFrame{}, err
		}
		data := append([]byte(nil), payload[r.at:r.at+int(n)]...)
		r.at += int(n)
		if r.at != len(payload) {
			return terminalServerFrame{}, errors.New("herdr terminal frame has trailing bytes")
		}
		return terminalServerFrame{Data: data}, nil
	case serverMessageClipboard:
		// ServerMessage::Clipboard { data: String } — base64 of the text the
		// pane's program wrote through OSC 52. The server has already decoded
		// the escape sequence; this string is the payload to decode.
		n, err := r.varint()
		if err != nil || n > uint64(len(payload)-r.at) {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return terminalServerFrame{}, err
		}
		encoded := string(payload[r.at : r.at+int(n)])
		r.at += int(n)
		if r.at != len(payload) {
			return terminalServerFrame{}, errors.New("herdr clipboard frame has trailing bytes")
		}
		text, err := decodeClipboardPayload(encoded)
		if err != nil {
			// An invalid payload is not a copy; keep the stream alive and
			// drop the write, as herdr's own client does.
			return terminalServerFrame{}, nil
		}
		return terminalServerFrame{Clipboard: text}, nil
	case serverMessageMouseCapture:
		enabled, err := r.byte()
		if err != nil {
			return terminalServerFrame{}, err
		}
		if _, err := r.byte(); err != nil { // sgr_pixels: this client sends cells
			return terminalServerFrame{}, err
		}
		return terminalServerFrame{Mouse: enabled == 1, HasMouse: true}, nil
	case serverMessageServerShutdown:
		return terminalServerFrame{Closed: true}, nil
	default:
		// Graphics, notifications, keyboard protocol and endpoint traffic do
		// not affect the terminal's text or its pointer handling.
		return terminalServerFrame{}, nil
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
