package app

import (
	"bytes"
	"encoding/base64"
	"strings"

	"github.com/egoist/mygo/ui"
)

// writeClipboard puts text on the clipboard through the window's own host,
// which is the same clipboard the view's paste path reads. The native module
// needs App.Run's loop, and a tester's clipboard is the view's, not that
// module's: going through the view context keeps one clipboard for copy, paste,
// and tests, and never parks a copy on a native loop that is not running.
func (a *App) writeClipboard(text string) error {
	if text == "" {
		return nil
	}
	if c := a.viewCtx.Load(); c != nil {
		c.Clipboard().SetText(text)
		return nil
	}
	ui.Current().Clipboard().SetText(text)
	return nil
}

// terminalClipboardText decodes an OSC 52 clipboard payload. The data is
// base64 (RFC 4648 standard, as terminals and herdr write it); an invalid or
// empty payload is not a copy. A Kitty protocol payload (OSC 5522) is not an
// OSC 52 write and is refused here so it can never overwrite the clipboard with
// a status string.
func terminalClipboardText(data string) (string, bool) {
	data = strings.TrimSpace(data)
	if data == "" || strings.ContainsAny(data, " \t\r\n") {
		return "", false
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) == 0 {
		return "", false
	}
	text := string(raw)
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	return text, true
}

// copyTerminalText is one path for every terminal copy: an OSC 52 write from a
// program, a selection, the header button. The clipboard write goes through the
// same host as the rest of the window, and the toast says it happened once.
func (a *App) copyTerminalText(text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	err := a.writeClipboard(text)
	if err != nil {
		return err
	}
	a.noteTerminalCopy(text)
	return nil
}

// osc52Scanner strips complete OSC 52 clipboard-write sequences out of a
// stream that is about to be fed to the local terminal emulator. The emulator
// itself refuses those writes (NoClipboardWrite), so leaving them in would only
// ask it to reject a copy the pane already made. Everything that is not an OSC
// 52 write is passed through unchanged, and a sequence split across frames is
// held until its terminator arrives.
//
// The common case is a frame with no OSC at all (rendered rows use CSI, not
// OSC, for style and cursor movement), so Feed returns the slice untouched when
// it holds neither an OSC introducer nor a held sequence. That keeps the
// per-frame cost of the copy path at one scan and no allocation.
type osc52Scanner struct {
	state osc52State
	buf   []byte
}

type osc52State uint8

const (
	osc52Ground osc52State = iota
	osc52Esc
	osc52OSC
	osc52OSCEsc
)

// osc52MaxPayload bounds an OSC this scanner will buffer. Clipboard writes are
// small; a title or progress sequence that long is passed through as-is.
const osc52MaxPayload = 1 << 20

// Feed returns the bytes with OSC 52 writes removed and the decoded texts of
// complete writes found in this chunk.
func (s *osc52Scanner) Feed(p []byte) (clean []byte, texts []string) {
	if s.state == osc52Ground && len(s.buf) == 0 {
		if bytes.Index(p, []byte("\x1b]")) < 0 && (len(p) == 0 || p[len(p)-1] != 0x1b) {
			return p, nil
		}
	}
	clean = make([]byte, 0, len(p))
	for _, c := range p {
		var text *string
		clean, text = s.step(clean, c)
		if text != nil {
			texts = append(texts, *text)
		}
	}
	return clean, texts
}

func (s *osc52Scanner) step(out []byte, c byte) ([]byte, *string) {
	switch s.state {
	case osc52Ground:
		if c == 0x1b {
			s.state = osc52Esc
			s.buf = append(s.buf[:0], c)
		} else {
			out = append(out, c)
		}
	case osc52Esc:
		switch c {
		case ']':
			s.state = osc52OSC
			s.buf = append(s.buf, c)
		case 0x1b:
			s.buf = append(s.buf[:0], c)
		default:
			// A bare ESC that starts no OSC: pass it and the byte through.
			out = append(out, s.buf...)
			out = append(out, c)
			s.state, s.buf = osc52Ground, s.buf[:0]
		}
	case osc52OSC:
		switch c {
		case 0x07:
			s.buf = append(s.buf, c)
			out, text := s.finish(out)
			return out, text
		case 0x1b:
			s.state = osc52OSCEsc
			s.buf = append(s.buf, c)
		default:
			s.buf = append(s.buf, c)
			if len(s.buf) > osc52MaxPayload {
				out = append(out, s.buf...)
				s.state, s.buf = osc52Ground, s.buf[:0]
			}
		}
	case osc52OSCEsc:
		s.buf = append(s.buf, c)
		if c == '\\' {
			out, text := s.finish(out)
			return out, text
		}
		s.state = osc52OSC
	}
	return out, nil
}

// finish decodes the buffered OSC. An OSC that is not an OSC 52 clipboard
// write is appended to out unchanged; an OSC 52 write yields its decoded text
// and emits nothing.
func (s *osc52Scanner) finish(out []byte) ([]byte, *string) {
	body := string(s.buf)
	s.state, s.buf = osc52Ground, s.buf[:0]
	if len(body) < 3 {
		return append(out, body...), nil
	}
	inner := body[2:]
	inner = strings.TrimSuffix(inner, "\x07")
	inner = strings.TrimSuffix(inner, "\x1b\\")
	kind, rest, ok := strings.Cut(inner, ";")
	if !ok || kind != "52" {
		return append(out, body...), nil
	}
	_, data, ok := strings.Cut(rest, ";")
	if !ok {
		return append(out, body...), nil
	}
	text, ok := terminalClipboardText(data)
	if !ok {
		return append(out, body...), nil
	}
	return out, &text
}

// decodeTerminalClipboard validates a payload from a runtime's clipboard
// message. Herdr's ServerMessage::Clipboard carries base64 of the bytes the
// pane's program wrote through OSC 52; the adapter decodes it to the raw text
// before it reaches the app. The app still checks that the text is usable, so
// an empty or control-laden payload never overwrites the clipboard.
func decodeTerminalClipboard(data string) (string, bool) {
	if data == "" || strings.TrimSpace(data) == "" || strings.ContainsAny(data, "\x00\x07\x1b") {
		return "", false
	}
	return data, true
}

// noteTerminalCopy says a copy happened.
//
// A terminal's clipboard is written by a drag that looks like nothing but a
// selection, and by a click on a context menu that closes behind it. Without a
// word, a person has no way to tell a copy from a selection they abandoned — so
// every copy says so, whichever of the three caused it.
//
// An empty copy is silent. Some programs write the clipboard with an empty
// string to clear it (OSC 52), and a toast for that would report a copy nobody
// made.
func (a *App) noteTerminalCopy(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	a.toast(S("toast.copied"))
}
