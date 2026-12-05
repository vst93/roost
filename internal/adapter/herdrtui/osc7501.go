package herdrtui

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// OSC7501Report is a decoded Program Status Protocol rev 0.4 report.
// An empty ID is the root record and controls the agent's main lifecycle.
type OSC7501Report struct {
	State    string
	ID       string
	Kind     string
	App      string
	Title    string
	Msg      string
	Progress int // 0-100, or -1 when indeterminate/not applicable.
}

var (
	errOSC7501NoState      = errors.New("osc7501: missing state")
	errOSC7501UnknownState = errors.New("osc7501: unknown state")
	errOSC7501Limit        = errors.New("osc7501: limit exceeded")
	errOSC7501InvalidID    = errors.New("osc7501: invalid id")
	errOSC7501InvalidText  = errors.New("osc7501: invalid text")
)

const (
	osc7501MaxSequence   = 4096
	osc7501MaxBody       = osc7501MaxSequence - len("\x1b]7501;") - 1
	osc7501MaxKeyLen     = 16
	osc7501MaxIDLen      = 128
	osc7501MaxIDLevels   = 8
	osc7501MaxSegmentLen = 32
	osc7501MaxTitleEnc   = 256
	osc7501MaxTitleDec   = 192
	osc7501MaxMsgEnc     = 2732
	osc7501MaxMsgDec     = 2048
)

// ParseOSC7501 parses the bytes between "7501;" and the OSC terminator.
// It follows the public OSC 7501 rev 0.4 field and size rules. Invalid reports
// are rejected as a whole so a malformed status cannot change the sidebar.
func ParseOSC7501(body []byte) (OSC7501Report, error) {
	if len(body) > osc7501MaxBody {
		return OSC7501Report{}, fmt.Errorf("%w: body is %d bytes", errOSC7501Limit, len(body))
	}
	r := OSC7501Report{Progress: -1}
	var kind, app string
	var progress []byte
	var hasProgress, hasApp bool
	for rest, more := body, true; more; {
		var pair []byte
		pair, rest, more = bytes.Cut(rest, []byte{':'})
		k, v, ok := bytes.Cut(pair, []byte{'='})
		if !ok {
			continue
		}
		k, v = bytes.TrimSpace(k), bytes.TrimSpace(v)
		if len(k) > osc7501MaxKeyLen || !osc7501Key(k) || !osc7501Value(v) {
			continue
		}
		var err error
		switch string(k) {
		case "state":
			r.State = string(v)
		case "id":
			r.ID = string(v)
			if !osc7501ValidID(r.ID) {
				err = fmt.Errorf("%w: %q", errOSC7501InvalidID, v)
			}
		case "kind":
			kind = string(v)
		case "progress":
			progress, hasProgress = v, true
		case "app":
			if len(v) > osc7501MaxSegmentLen {
				err = fmt.Errorf("%w: app is too long", errOSC7501Limit)
			}
			app, hasApp = string(v), true
		case "title":
			r.Title, err = osc7501DecodeText("title", v, osc7501MaxTitleEnc, osc7501MaxTitleDec)
		case "msg":
			r.Msg, err = osc7501DecodeText("msg", v, osc7501MaxMsgEnc, osc7501MaxMsgDec)
		}
		if err != nil {
			return OSC7501Report{}, err
		}
	}
	if r.State == "" {
		return OSC7501Report{}, errOSC7501NoState
	}
	switch r.State {
	case "idle", "working", "done", "blocked", "error", "clear":
	default:
		return OSC7501Report{}, fmt.Errorf("%w: %q", errOSC7501UnknownState, r.State)
	}
	if r.State == "blocked" && osc7501Kind(kind) {
		r.Kind = kind
	}
	if (r.State == "working" || r.State == "blocked") && hasProgress {
		r.Progress = osc7501Progress(progress)
	}
	if hasApp && osc7501ValidSegment(app) {
		r.App = app
	}
	return r, nil
}

func osc7501Key(k []byte) bool {
	if len(k) == 0 || len(k) > osc7501MaxKeyLen {
		return false
	}
	for _, c := range k {
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

func osc7501Value(v []byte) bool {
	for _, c := range v {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.ContainsRune("_.,+/=-", rune(c))) {
			return false
		}
	}
	return true
}

func osc7501ValidSegment(s string) bool {
	if s == "" || len(s) > osc7501MaxSegmentLen {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.ContainsRune("_.+-", c)) {
			return false
		}
	}
	return true
}

func osc7501ValidID(id string) bool {
	if id == "" || len(id) > osc7501MaxIDLen {
		return false
	}
	for level := 1; ; level++ {
		segment, rest, more := strings.Cut(id, "/")
		if level > osc7501MaxIDLevels || !osc7501ValidSegment(segment) {
			return false
		}
		if !more {
			return true
		}
		id = rest
	}
}

func osc7501Kind(kind string) bool {
	return kind == "permission" || kind == "question" || kind == "auth"
}

func osc7501Progress(s []byte) int {
	if len(s) == 0 || len(s) > 3 {
		return -1
	}
	n, err := strconv.Atoi(string(s))
	if err != nil || n > 100 {
		return -1
	}
	return n
}

func osc7501DecodeText(key string, encoded []byte, maxEncoded, maxDecoded int) (string, error) {
	if len(encoded) > maxEncoded {
		return "", fmt.Errorf("%w: %s is too long", errOSC7501Limit, key)
	}
	enc := base64.RawStdEncoding
	if bytes.HasSuffix(encoded, []byte{'='}) {
		enc = base64.StdEncoding
	}
	raw := make([]byte, enc.DecodedLen(len(encoded)))
	n, err := enc.Decode(raw, encoded)
	if err != nil {
		return "", fmt.Errorf("%w: %s is not valid base64", errOSC7501InvalidText, key)
	}
	raw = raw[:n]
	if len(raw) > maxDecoded || !utf8.Valid(raw) {
		return "", fmt.Errorf("%w: invalid %s", errOSC7501InvalidText, key)
	}
	for _, c := range string(raw) {
		if c < 0x20 || c == 0x7f || (c >= 0x80 && c <= 0x9f) {
			return "", fmt.Errorf("%w: %s contains a control character", errOSC7501InvalidText, key)
		}
	}
	return string(raw), nil
}

type osc7501ScanState uint8

const (
	osc7501Ground osc7501ScanState = iota
	osc7501Esc
	osc7501OSC
	osc7501OSCEsc
)

// OSC7501Scanner strips complete OSC 7501 reports and queries from a stream.
// It retains framing state across Feed calls, so ANSI frames may split at any
// byte. Malformed or unknown 7501 records are still removed from terminal text;
// only valid reports are returned.
type OSC7501Scanner struct {
	state   osc7501ScanState
	matched bool
	n       int
	buf     []byte
	held    []byte
}

// Feed returns terminal bytes with OSC 7501 controls removed and the valid
// reports found in this chunk.
func (s *OSC7501Scanner) Feed(p []byte) (clean []byte, reports []OSC7501Report) {
	if s.state == osc7501Ground && len(s.held) == 0 && !bytes.Contains(p, []byte("\x1b]")) && (len(p) == 0 || p[len(p)-1] != 0x1b) {
		return p, nil
	}
	clean = make([]byte, 0, len(p)+len(s.held))
	for _, c := range p {
		var report *OSC7501Report
		clean, report = s.step(clean, c)
		if report != nil {
			reports = append(reports, *report)
		}
	}
	return clean, reports
}

// Flush releases an unterminated sequence as ordinary bytes and resets the
// scanner. A complete control sequence is already removed by Feed.
func (s *OSC7501Scanner) Flush() []byte {
	out := append([]byte(nil), s.held...)
	*s = OSC7501Scanner{}
	return out
}

func (s *OSC7501Scanner) step(out []byte, c byte) ([]byte, *OSC7501Report) {
	switch s.state {
	case osc7501Ground:
		if c == 0x1b {
			s.state = osc7501Esc
			s.held = append(s.held[:0], c)
		} else {
			out = append(out, c)
		}
	case osc7501Esc:
		switch c {
		case ']':
			s.held = append(s.held, c)
			s.buf = s.buf[:0]
			s.state, s.matched, s.n = osc7501OSC, true, 0
		case 0x1b:
			out = append(out, s.held...)
			s.held = append(s.held[:0], c)
		default:
			out = append(out, s.held...)
			out = append(out, c)
			s.held = s.held[:0]
			s.state = osc7501Ground
		}
	case osc7501OSC:
		switch c {
		case 0x07:
			return s.finish(out, 1)
		case 0x1b:
			s.held = append(s.held, c)
			s.state = osc7501OSCEsc
		case 0x18, 0x1a:
			out = append(out, s.held...)
			out = append(out, c)
			s.held = s.held[:0]
			s.state = osc7501Ground
		default:
			if !s.matched {
				out = append(out, c)
				return out, nil
			}
			if s.n < len("7501;") && c != "7501;"[s.n] {
				s.matched = false
				out = append(out, s.held...)
				s.held = s.held[:0]
				out = append(out, c)
				return out, nil
			}
			s.buf = append(s.buf, c)
			s.n++
			s.held = append(s.held, c)
			if 2+s.n+1 > osc7501MaxSequence {
				s.matched = false
				out = append(out, s.held...)
				s.held = s.held[:0]
				s.state = osc7501Ground
			}
		}
	case osc7501OSCEsc:
		switch c {
		case '\\':
			return s.finish(out, 2)
		case ']':
			out = append(out, s.held[:len(s.held)-1]...)
			s.held = append(s.held[:0], 0x1b, ']')
			s.buf = s.buf[:0]
			s.state, s.matched, s.n = osc7501OSC, true, 0
		case 0x1b:
			out = append(out, s.held...)
			s.held = append(s.held[:0], c)
			s.state = osc7501Esc
		default:
			out = append(out, s.held...)
			out = append(out, c)
			s.held = s.held[:0]
			s.state = osc7501Ground
		}
	}
	return out, nil
}

func (s *OSC7501Scanner) finish(out []byte, terminatorLen int) ([]byte, *OSC7501Report) {
	s.state = osc7501Ground
	if !s.matched || s.n < len("7501;") || 2+s.n+terminatorLen > osc7501MaxSequence {
		out = append(out, s.held...)
		if terminatorLen == 1 {
			out = append(out, 0x07)
		} else {
			// The first ESC of ST is already held by the OSC state machine.
			out = append(out, '\\')
		}
		s.held = s.held[:0]
		return out, nil
	}
	body := s.buf[len("7501;"):]
	s.held = s.held[:0]
	if string(body) == "?" {
		return out, nil
	}
	r, err := ParseOSC7501(body)
	if err != nil {
		return out, nil
	}
	return out, &r
}
