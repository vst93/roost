package app

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// Phone terminals cannot load the desktop's native Ghostty view, so the
// phone keeps its own small screen model: ANSI frames and unwrapped snapshots
// are parsed into a real cell grid, laid out for the visible width and painted
// as monospace cells. When the pane width or the chosen font size changes, the
// grid is resized locally and the new cols/rows are sent to the runtime so the
// program re-renders for the phone instead of being squeezed as plain text.

const (
	phoneTermMinFont = 10
	phoneTermMaxFont = 20
)

type phoneColorKind uint8

const (
	phoneColorDefault phoneColorKind = iota
	phoneColorIndexed
	phoneColorRGB
)

type phoneColor struct {
	kind    phoneColorKind
	index   uint8
	r, g, b uint8
}

type phoneStyle struct {
	fg, bg phoneColor
	attrs  uint8
}

const (
	phoneAttrBold uint8 = 1 << iota
	phoneAttrDim
	phoneAttrItalic
	phoneAttrUnderline
	phoneAttrBlink
	phoneAttrReverse
	phoneAttrHidden
	phoneAttrStrike
)

type phoneCell struct {
	text  string
	fg    phoneColor
	bg    phoneColor
	attrs uint8
	// cont marks the second cell of a double-width glyph.
	cont bool
}

type phoneMetrics struct {
	font            ui.Font
	cellW, cellH    float32
	ascent, descent float32
}

type phoneResizeTarget struct {
	cols, rows, cellW, cellH int
}

type phoneGlyphKey struct {
	text   string
	family string
	size   float32
	weight int
	italic bool
}

var phoneMonoOnce sync.Once
var phoneMonoSelected string

// phoneMonospaceFamily picks a real fixed-width family. "monospace" alone is
// not resolved to a monospaced face on every host; probing M and i finds the
// first candidate whose advance is equal, so the grid stays aligned.
func phoneMonospaceFamilyPick() string {
	candidates := []string{
		"DejaVu Sans Mono", "Liberation Mono", "Noto Sans Mono", "Menlo", "SF Mono",
		"Droid Sans Mono", "Roboto Mono", "Consolas", "Courier New", "monospace",
	}
	for _, fam := range candidates {
		f := ui.Font{Family: fam, Size: 13}
		m, i := ui.Shape("M", f), ui.Shape("i", f)
		if len(m) == 0 || len(i) == 0 {
			continue
		}
		if m[0].Advance > 0 && math.Abs(float64(m[0].Advance-i[0].Advance)) < 0.01 {
			return fam
		}
	}
	return MonoCode
}

func phoneMonoFamily() string {
	phoneMonoOnce.Do(func() { phoneMonoSelected = phoneMonospaceFamilyPick() })
	return phoneMonoSelected
}

func phoneTermFontSize(size float32) float32 {
	if size == 0 {
		return FontCode
	}
	if size < phoneTermMinFont {
		return phoneTermMinFont
	}
	if size > phoneTermMaxFont {
		return phoneTermMaxFont
	}
	return size
}

func phoneMetricsFor(size float32) phoneMetrics {
	size = phoneTermFontSize(size)
	font := ui.Font{Family: phoneMonoFamily(), Size: size}
	m := font.Metrics()
	h := m.Ascent + m.Descent + m.LineGap
	if minH := size * 1.35; h < minH {
		h = minH
	}
	cellH := float32(math.Ceil(float64(h)))
	adv := size * .6
	if g := ui.Shape("M", font); len(g) > 0 && g[0].Advance > 0 {
		adv = g[0].Advance
	}
	cellW := float32(math.Ceil(float64(adv)))
	ascent := m.Ascent
	if descent := cellH - ascent; descent < m.Descent {
		ascent = cellH - m.Descent
	}
	return phoneMetrics{font: font, cellW: cellW, cellH: cellH, ascent: ascent, descent: m.Descent}
}

func phoneAnsiPalette(pal Palette) [16]style.Color {
	if pal.isLight() {
		return [16]style.Color{
			style.Hex("#000000"), style.Hex("#cd3131"), style.Hex("#00bc00"), style.Hex("#949800"),
			style.Hex("#0451a5"), style.Hex("#bc05bc"), style.Hex("#0598bc"), style.Hex("#555555"),
			style.Hex("#666666"), style.Hex("#cd3131"), style.Hex("#14ce14"), style.Hex("#b5ba00"),
			style.Hex("#0451a5"), style.Hex("#bc05bc"), style.Hex("#0598bc"), style.Hex("#a5a5a5"),
		}
	}
	return [16]style.Color{
		style.Hex("#000000"), style.Hex("#cd3131"), style.Hex("#0dbc79"), style.Hex("#e5e510"),
		style.Hex("#2472c8"), style.Hex("#bc3fbc"), style.Hex("#11a8cd"), style.Hex("#e5e5e5"),
		style.Hex("#666666"), style.Hex("#f14c4c"), style.Hex("#23d18b"), style.Hex("#f5f543"),
		style.Hex("#3b8eea"), style.Hex("#d670d6"), style.Hex("#29b8db"), style.Hex("#ffffff"),
	}
}

func phoneResolveColor(c phoneColor, ansi *[16]style.Color, fallback style.Color, bold bool) style.Color {
	switch c.kind {
	case phoneColorIndexed:
		idx := c.index
		if bold && idx < 8 {
			idx += 8
		}
		if int(idx) < len(ansi) {
			return ansi[idx]
		}
		if idx >= 232 {
			v := uint8(8 + 10*(idx-232))
			return style.RGB(v, v, v)
		}
		i := int(idx) - 16
		if i < 0 {
			return fallback
		}
		levels := [6]uint8{0, 95, 135, 175, 215, 255}
		return style.RGB(levels[i/36], levels[(i/6)%6], levels[i%6])
	case phoneColorRGB:
		return style.RGB(c.r, c.g, c.b)
	default:
		return fallback
	}
}

func phoneRuneWidth(r rune) int {
	if r == 0 {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == 0x200d || (r >= 0xfe00 && r <= 0xfe0f) || (r >= 0x1f3fb && r <= 0x1f3ff) {
		return 0
	}
	switch {
	case r >= 0x1100 && (r <= 0x115f ||
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) ||
		(r >= 0x20000 && r <= 0x3fffd)):
		return 2
	}
	return 1
}

func phoneBlankCell() phoneCell { return phoneCell{} }

// phoneTerminal is the phone's terminal view: a parsed cell grid, rendered
// with monospace glyphs, that resizes the remote pane whenever its local cell
// dimensions change.
type phoneTerminal struct {
	app  *App
	cl   *client.Client
	t    *termPane
	key  core.SessionKey
	pane core.Session

	mu         sync.Mutex
	cols, rows int
	cells      [][]phoneCell
	curRow     int
	curCol     int
	savedRow   int
	savedCol   int
	scrollTop  int
	scrollBot  int
	autoWrap   bool
	curVisible bool
	curShape   int

	parseStyle phoneStyle
	pending    []byte

	pal          Palette
	fontSize     float32
	cursorStyle  string
	copyOnSelect bool
	widthLimit   int
	padX, padY   float32
	metrics      phoneMetrics
	glyphCache   map[phoneGlyphKey][]ui.Glyph

	boundsW, boundsH float32
	grid             ui.Element
	lastScreen       adapter.Screen
	plain            string
	ready            bool

	live      atomic.Bool
	closed    atomic.Bool
	canResize atomic.Bool
	pinch     float32

	resizeMu      sync.Mutex
	resizeBusy    bool
	resizePending *phoneResizeTarget
	resizeLast    *phoneResizeTarget
	resizeRetryAt time.Time
	repaintQueued atomic.Bool
}

func (a *App) newPhoneTerminal(t *termPane) *phoneTerminal {
	st := a.settings.Get()
	s := &phoneTerminal{
		app: a, cl: a.client, t: t, key: t.key, pane: t.pane,
		cols: 40, rows: 20,
		scrollBot: 20, autoWrap: true, curVisible: false,
		pal: a.pal, fontSize: phoneTermFontSize(st.TerminalFontSize), cursorStyle: st.TerminalCursor,
		copyOnSelect: st.TerminalCopyOnSelect, widthLimit: st.TerminalWidth,
		padX: phonePaddingClamp(st.TerminalPaddingX, 16), padY: phonePaddingClamp(st.TerminalPaddingY, 12),
		pinch: 1, glyphCache: map[phoneGlyphKey][]ui.Glyph{},
	}
	s.metrics = phoneMetricsFor(s.fontSize)
	s.cells = makePhoneGrid(s.cols, s.rows)
	s.lastScreen = t.screen
	s.loadSnapshotLocked(t.screen)
	conn, ok := a.client.Conn(t.key.Source)
	if ok {
		_, canResize := conn.Adapter.(adapter.TerminalResizer)
		s.canResize.Store(canResize && conn.Caps.Has(core.CapTerminal))
		if conn.Caps.Has(core.CapTerminal) {
			if _, live := conn.Adapter.(adapter.TerminalOutputSink); live {
				s.cl.SetTerminalOutput(t.pane, func(frame []byte) {
					if s.closed.Load() {
						return
					}
					s.mu.Lock()
					s.feedLocked(frame)
					s.mu.Unlock()
					if !s.live.Swap(true) {
						a.update(func() {
							if a.termLive(t) {
								a.refresh()
							}
						})
					}
					s.scheduleRepaint()
				}, func(err error) {
					if s.closed.Load() {
						return
					}
					s.live.Store(false)
					a.update(func() {
						if !a.termLive(t) || t.phone != s {
							return
						}
						if err != nil {
							t.resizeErr = err
						}
						a.refresh()
					})
				})
			}
		}
	}
	return s
}

func phonePaddingClamp(v, def float32) float32 {
	if v <= 0 {
		return def
	}
	if v > 32 {
		return 32
	}
	return v
}

func makePhoneGrid(cols, rows int) [][]phoneCell {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	grid := make([][]phoneCell, rows)
	for y := range grid {
		grid[y] = make([]phoneCell, cols)
	}
	return grid
}

func (s *phoneTerminal) resetGridLocked(cols, rows int) {
	s.parseStyle = phoneStyle{}
	s.pending = nil
	s.cols, s.rows = max(1, cols), max(1, rows)
	s.cells = makePhoneGrid(s.cols, s.rows)
	s.curRow, s.curCol = 0, 0
	s.savedRow, s.savedCol = 0, 0
	s.scrollTop, s.scrollBot = 0, s.rows-1
	s.autoWrap = true
	s.curShape = 0
	s.plain = ""
}

func (s *phoneTerminal) blankLocked() phoneCell { return phoneBlankCell() }

func (s *phoneTerminal) putCellLocked(row, col int, cell phoneCell) {
	if row < 0 || row >= s.rows || col < 0 || col >= s.cols {
		return
	}
	// Clear a wide glyph when overwriting either half of it.
	if old := s.cells[row][col]; old.cont && col > 0 {
		s.cells[row][col-1] = phoneBlankCell()
	}
	if col+1 < s.cols && s.cells[row][col+1].cont {
		s.cells[row][col+1] = phoneBlankCell()
	}
	s.cells[row][col] = cell
}

func (s *phoneTerminal) scrollUpLocked() {
	if s.rows <= 0 {
		return
	}
	top, bot := s.scrollTop, s.scrollBot
	if top < 0 || bot >= s.rows || top > bot {
		top, bot = 0, s.rows-1
	}
	copy(s.cells[top:bot], s.cells[top+1:bot+1])
	s.cells[bot] = make([]phoneCell, s.cols)
}

func (s *phoneTerminal) lineFeedLocked() {
	if s.curRow == s.rows-1 {
		s.scrollUpLocked()
		return
	}
	if s.curRow < s.rows-1 {
		s.curRow++
	}
}

func (s *phoneTerminal) putRuneLocked(r rune) {
	if s.cols <= 0 || s.rows <= 0 {
		return
	}
	w := phoneRuneWidth(r)
	cell := phoneCell{text: string(r), fg: s.parseStyle.fg, bg: s.parseStyle.bg, attrs: s.parseStyle.attrs}
	if w == 0 {
		// Combining mark: append to the previous cell, or the current one if
		// nothing precedes it.
		col := s.curCol - 1
		if col < 0 || col >= s.cols {
			col = min(max(s.curCol, 0), s.cols-1)
		}
		if col > 0 && s.cells[s.curRow][col].cont {
			col--
		}
		if cell.text != "" {
			s.cells[s.curRow][col].text += cell.text
		}
		return
	}
	if s.autoWrap && s.curCol > 0 && s.curCol+w > s.cols {
		s.curCol = 0
		s.lineFeedLocked()
	}
	if s.curCol >= s.cols {
		s.curCol = s.cols - 1
	}
	if w > 1 && s.curCol == s.cols-1 {
		// A wide glyph does not fit at the right edge.
		if s.autoWrap {
			s.curCol = 0
			s.lineFeedLocked()
		} else {
			s.curCol = s.cols - 1
			w = 1
		}
	}
	s.putCellLocked(s.curRow, s.curCol, cell)
	if w > 1 && s.curCol+1 < s.cols {
		s.putCellLocked(s.curRow, s.curCol+1, phoneCell{cont: true, fg: cell.fg, bg: cell.bg, attrs: cell.attrs})
	}
	s.curCol += w
	if s.curCol > s.cols {
		s.curCol = s.cols
	}
}

func (s *phoneTerminal) eraseLineLocked(mode int) {
	if s.curRow < 0 || s.curRow >= s.rows {
		return
	}
	from, to := 0, s.cols
	switch mode {
	case 0:
		from = min(max(s.curCol, 0), s.cols)
	case 1:
		to = min(max(s.curCol+1, 0), s.cols)
	default:
	}
	for x := from; x < to; x++ {
		s.cells[s.curRow][x] = phoneBlankCell()
	}
}

func (s *phoneTerminal) eraseDisplayLocked(mode int) {
	switch mode {
	case 2, 3:
		s.cells = makePhoneGrid(s.cols, s.rows)
	case 0:
		s.eraseLineLocked(0)
		for y := s.curRow + 1; y < s.rows; y++ {
			for x := range s.cells[y] {
				s.cells[y][x] = phoneBlankCell()
			}
		}
	case 1:
		for y := 0; y < s.curRow; y++ {
			for x := range s.cells[y] {
				s.cells[y][x] = phoneBlankCell()
			}
		}
		s.eraseLineLocked(1)
	}
}

// feedLocked consumes one live ANSI frame, retaining an incomplete escape or
// UTF-8 sequence for the next frame.
func (s *phoneTerminal) feedLocked(data []byte) {
	if len(data) == 0 {
		return
	}
	buf := data
	if len(s.pending) > 0 {
		buf = append(append([]byte(nil), s.pending...), data...)
		s.pending = nil
	}
	i := 0
	for i < len(buf) {
		c := buf[i]
		if c == 0x1b {
			n, ok := s.escapeLocked(buf[i:])
			if !ok {
				s.pending = append([]byte(nil), buf[i:]...)
				return
			}
			i += n
			continue
		}
		if c < 0x20 || c == 0x7f {
			s.controlLocked(c)
			i++
			continue
		}
		if !utf8.FullRune(buf[i:]) {
			s.pending = append([]byte(nil), buf[i:]...)
			return
		}
		r, n := utf8.DecodeRune(buf[i:])
		s.putRuneLocked(r)
		i += n
	}
}

func (s *phoneTerminal) controlLocked(c byte) {
	switch c {
	case '\r':
		s.curCol = 0
	case '\n', '\v', '\f':
		s.lineFeedLocked()
	case '\b':
		if s.curCol > 0 {
			s.curCol--
		}
	case '\t':
		next := ((s.curCol / 8) + 1) * 8
		if next >= s.cols {
			next = s.cols - 1
		}
		if next < s.curCol {
			next = s.curCol
		}
		s.curCol = next
	}
}

func (s *phoneTerminal) escapeLocked(data []byte) (int, bool) {
	if len(data) < 2 {
		return 0, false
	}
	switch data[1] {
	case '[':
		return s.csiLocked(data)
	case ']', 'P', '^', '_':
		for i := 2; i < len(data); i++ {
			if data[i] == 0x07 {
				return i + 1, true
			}
			if data[i] == 0x1b && i+1 < len(data) && data[i+1] == '\\' {
				return i + 2, true
			}
		}
		return 0, false
	case '(', ')', '*', '+':
		if len(data) < 3 {
			return 0, false
		}
		return 3, true
	case '7':
		s.savedRow, s.savedCol = s.curRow, s.curCol
		return 2, true
	case '8':
		s.curRow, s.curCol = s.savedRow, s.savedCol
		return 2, true
	case 'D':
		s.lineFeedLocked()
		return 2, true
	case 'E':
		s.curCol = 0
		s.lineFeedLocked()
		return 2, true
	case 'c':
		s.resetGridLocked(s.cols, s.rows)
		s.parseStyle = phoneStyle{}
		return 2, true
	default:
		return 2, true
	}
}

func phoneCSIParam(body string, i, def int) int {
	parts := strings.Split(body, ";")
	if i < 0 || i >= len(parts) || parts[i] == "" {
		return def
	}
	n, err := strconv.Atoi(parts[i])
	if err != nil || n < 0 {
		return def
	}
	return n
}

func (s *phoneTerminal) csiLocked(data []byte) (int, bool) {
	for i := 2; i < len(data); i++ {
		if data[i] >= 0x40 && data[i] <= 0x7e {
			body := string(data[2:i])
			s.dispatchCSI(body, data[i])
			return i + 1, true
		}
	}
	return 0, false
}

func (s *phoneTerminal) dispatchCSI(body string, final byte) {
	private := byte(0)
	if len(body) > 0 && (body[0] == '?' || body[0] == '>' || body[0] == '!') {
		private = body[0]
		body = body[1:]
	}
	body = strings.TrimRight(body, " ")
	switch final {
	case 'm':
		if private == 0 {
			s.applySGR(body)
		}
	case 'H', 'f':
		row := phoneCSIParam(body, 0, 1) - 1
		col := phoneCSIParam(body, 1, 1) - 1
		s.curRow = min(max(row, 0), s.rows-1)
		s.curCol = min(max(col, 0), s.cols-1)
	case 'A':
		s.curRow = max(0, s.curRow-phoneCSIParam(body, 0, 1))
	case 'B':
		s.curRow = min(s.rows-1, s.curRow+phoneCSIParam(body, 0, 1))
	case 'C':
		s.curCol = min(s.cols-1, s.curCol+phoneCSIParam(body, 0, 1))
	case 'D':
		s.curCol = max(0, s.curCol-phoneCSIParam(body, 0, 1))
	case 'E':
		s.curRow = min(s.rows-1, s.curRow+phoneCSIParam(body, 0, 1))
		s.curCol = 0
	case 'F':
		s.curRow = max(0, s.curRow-phoneCSIParam(body, 0, 1))
		s.curCol = 0
	case 'G', '`':
		s.curCol = min(max(phoneCSIParam(body, 0, 1)-1, 0), s.cols-1)
	case 'd':
		s.curRow = min(max(phoneCSIParam(body, 0, 1)-1, 0), s.rows-1)
	case 'J':
		s.eraseDisplayLocked(phoneCSIParam(body, 0, 0))
	case 'K':
		s.eraseLineLocked(phoneCSIParam(body, 0, 0))
	case 'X':
		for x := s.curCol; x < min(s.cols, s.curCol+phoneCSIParam(body, 0, 1)); x++ {
			s.cells[s.curRow][x] = phoneBlankCell()
		}
	case 'P':
		n := min(max(phoneCSIParam(body, 0, 1), 1), s.cols-s.curCol)
		row := s.cells[s.curRow]
		copy(row[s.curCol:], row[s.curCol+n:])
		for x := s.cols - n; x < s.cols; x++ {
			row[x] = phoneBlankCell()
		}
	case 'h', 'l':
		on := final == 'h'
		if private == '?' {
			for _, part := range strings.Split(body, ";") {
				mode, _ := strconv.Atoi(part)
				switch mode {
				case 7:
					s.autoWrap = on
				case 25:
					s.curVisible = on
				}
			}
		}
	case 's':
		s.savedRow, s.savedCol = s.curRow, s.curCol
	case 'u':
		s.curRow, s.curCol = min(s.savedRow, s.rows-1), min(s.savedCol, s.cols-1)
	case 'q':
		if n, err := strconv.Atoi(strings.TrimSpace(body)); err == nil {
			s.curShape = n
		}
	case 'r':
		top := phoneCSIParam(body, 0, 1) - 1
		bot := phoneCSIParam(body, 1, s.rows) - 1
		top, bot = max(0, min(top, s.rows-1)), max(0, min(bot, s.rows-1))
		if top <= bot {
			s.scrollTop, s.scrollBot = top, bot
		}
	}
}

func phoneSGRColor(params []string) (phoneColor, int) {
	if len(params) == 0 {
		return phoneColor{}, 0
	}
	switch params[0] {
	case "5":
		if len(params) < 2 {
			return phoneColor{kind: phoneColorIndexed}, len(params)
		}
		n, _ := strconv.Atoi(params[1])
		return phoneColor{kind: phoneColorIndexed, index: uint8(max(0, min(n, 255)))}, 2
	case "2":
		// 38;2;r;g;b or 38:2::r:g:b
		vals := params[1:]
		if len(vals) >= 3 {
			if vals[0] == "" && len(vals) >= 4 {
				vals = vals[1:]
			}
			r, _ := strconv.Atoi(vals[0])
			g, _ := strconv.Atoi(vals[1])
			b, _ := strconv.Atoi(vals[2])
			clamp := func(v int) uint8 {
				return uint8(max(0, min(v, 255)))
			}
			return phoneColor{kind: phoneColorRGB, r: clamp(r), g: clamp(g), b: clamp(b)}, 1 + min(len(vals), 4)
		}
	}
	return phoneColor{}, 0
}

func (s *phoneTerminal) applySGR(body string) {
	if body == "" {
		s.parseStyle = phoneStyle{}
		return
	}
	parts := strings.Split(body, ";")
	for i := 0; i < len(parts); i++ {
		tok := parts[i]
		if strings.Contains(tok, ":") {
			sub := strings.Split(tok, ":")
			if len(sub) > 0 {
				base, _ := strconv.Atoi(sub[0])
				if base == 38 || base == 48 {
					c, _ := phoneSGRColor(sub[1:])
					if base == 38 {
						s.parseStyle.fg = c
					} else {
						s.parseStyle.bg = c
					}
					continue
				}
			}
			tok = sub[0]
		}
		n, err := strconv.Atoi(tok)
		if err != nil {
			continue
		}
		switch {
		case n == 0:
			s.parseStyle = phoneStyle{}
		case n == 1:
			s.parseStyle.attrs |= phoneAttrBold
		case n == 2:
			s.parseStyle.attrs |= phoneAttrDim
		case n == 3:
			s.parseStyle.attrs |= phoneAttrItalic
		case n == 4:
			s.parseStyle.attrs |= phoneAttrUnderline
		case n == 5 || n == 6:
			s.parseStyle.attrs |= phoneAttrBlink
		case n == 7:
			s.parseStyle.attrs |= phoneAttrReverse
		case n == 8:
			s.parseStyle.attrs |= phoneAttrHidden
		case n == 9:
			s.parseStyle.attrs |= phoneAttrStrike
		case n == 22:
			s.parseStyle.attrs &^= phoneAttrBold | phoneAttrDim
		case n == 23:
			s.parseStyle.attrs &^= phoneAttrItalic
		case n == 24:
			s.parseStyle.attrs &^= phoneAttrUnderline
		case n == 25:
			s.parseStyle.attrs &^= phoneAttrBlink
		case n == 27:
			s.parseStyle.attrs &^= phoneAttrReverse
		case n == 28:
			s.parseStyle.attrs &^= phoneAttrHidden
		case n == 29:
			s.parseStyle.attrs &^= phoneAttrStrike
		case n >= 30 && n <= 37:
			s.parseStyle.fg = phoneColor{kind: phoneColorIndexed, index: uint8(n - 30)}
		case n == 39:
			s.parseStyle.fg = phoneColor{}
		case n >= 40 && n <= 47:
			s.parseStyle.bg = phoneColor{kind: phoneColorIndexed, index: uint8(n - 40)}
		case n == 49:
			s.parseStyle.bg = phoneColor{}
		case n >= 90 && n <= 97:
			s.parseStyle.fg = phoneColor{kind: phoneColorIndexed, index: uint8(n - 90 + 8)}
		case n >= 100 && n <= 107:
			s.parseStyle.bg = phoneColor{kind: phoneColorIndexed, index: uint8(n - 100 + 8)}
		case n == 38 || n == 48:
			if i+1 >= len(parts) {
				continue
			}
			c, used := phoneSGRColor(parts[i+1:])
			if n == 38 {
				s.parseStyle.fg = c
			} else {
				s.parseStyle.bg = c
			}
			if used > 0 {
				i += used
			}
		}
	}
}

// loadSnapshotLocked renders an unwrapped ANSI snapshot into the visible grid.
// Lines longer than the phone are wrapped here, and only the bottom screenful
// is kept so a phone shows the prompt rather than the oldest history rows.
func (s *phoneTerminal) loadSnapshotLocked(screen adapter.Screen) {
	s.resetGridLocked(s.cols, s.rows)
	s.lastScreen = screen
	text := screen.ANSI
	if text == "" {
		text = screen.Text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	// The snapshot stream is a row dump, not live terminal output: cursor
	// positioning is unnecessary, but styles and text still are.
	all := make([][]phoneCell, 0, max(s.rows*2, 16))
	row := make([]phoneCell, 0, s.cols)
	col := 0
	flush := func() {
		trim := len(row)
		for trim > 0 && row[trim-1].text == "" && !row[trim-1].cont && row[trim-1].bg.kind == phoneColorDefault && row[trim-1].attrs&(phoneAttrUnderline|phoneAttrStrike|phoneAttrReverse) == 0 {
			trim--
		}
		line := make([]phoneCell, s.cols)
		copy(line, row[:min(trim, s.cols)])
		all = append(all, line)
		row = row[:0]
		col = 0
	}
	put := func(r rune) {
		w := phoneRuneWidth(r)
		if w == 0 {
			if col > 0 && col <= len(row) {
				row[col-1].text += string(r)
			}
			return
		}
		if col+w > s.cols {
			flush()
		}
		cell := phoneCell{text: string(r), fg: s.parseStyle.fg, bg: s.parseStyle.bg, attrs: s.parseStyle.attrs}
		row = append(row, cell)
		col++
		if w > 1 && col < s.cols {
			row = append(row, phoneCell{cont: true, fg: cell.fg, bg: cell.bg, attrs: cell.attrs})
			col++
		}
	}
	i := 0
	for i < len(text) {
		if text[i] == 0x1b {
			// Parse only the sequences that matter for a snapshot: SGR and
			// cursor-column/clear resets that show up in captured rows.
			if i+1 < len(text) && text[i+1] == '[' {
				end := i + 2
				for end < len(text) && !(text[end] >= 0x40 && text[end] <= 0x7e) {
					end++
				}
				if end < len(text) {
					body := text[i+2 : end]
					final := text[end]
					switch final {
					case 'm':
						s.applySGR(body)
					case 'K':
						if phoneCSIParam(body, 0, 0) == 2 {
							for k := range row {
								row[k] = phoneBlankCell()
							}
							col = 0
						}
					case 'J':
						if phoneCSIParam(body, 0, 0) == 2 {
							all = all[:0]
							row = row[:0]
							col = 0
						}
					case 'G':
						col = 0
					}
					i = end + 1
					continue
				}
			} else if i+1 < len(text) && text[i+1] == ']' {
				end := i + 2
				for end < len(text) && text[end] != 0x07 && !(text[end] == 0x1b && end+1 < len(text) && text[end+1] == '\\') {
					end++
				}
				if end < len(text) {
					if text[end] == 0x07 {
						i = end + 1
					} else {
						i = end + 2
					}
					continue
				}
			}
			i += 2
			continue
		}
		c := text[i]
		if c == '\n' {
			flush()
			i++
			continue
		}
		if c < 0x20 || c == 0x7f {
			switch c {
			case '\t':
				next := ((col / 8) + 1) * 8
				for col < min(next, s.cols) {
					put(' ')
				}
			case '\b':
				if col > 0 {
					col--
				}
			}
			i++
			continue
		}
		if !utf8.FullRuneInString(text[i:]) {
			break
		}
		r, n := utf8.DecodeRuneInString(text[i:])
		put(r)
		i += n
	}
	if len(row) > 0 {
		flush()
	}
	start := 0
	if len(all) > s.rows {
		start = len(all) - s.rows
	}
	top := 0
	if len(all) < s.rows {
		// A short screen is top-aligned like a terminal; a full scrollback is
		// bottom-aligned so the newest prompt is visible.
		top = 0
	}
	for y := 0; y < s.rows && start+y < len(all); y++ {
		copy(s.cells[top+y], all[start+y])
	}
	s.curRow, s.curCol = 0, 0
	s.curVisible = false
	s.plain = s.plainTextLocked()
}

func (s *phoneTerminal) plainTextLocked() string {
	rows := make([]string, 0, s.rows)
	for _, row := range s.cells {
		var b strings.Builder
		for _, c := range row {
			if c.cont {
				continue
			}
			if c.text == "" {
				b.WriteByte(' ')
			} else {
				b.WriteString(c.text)
			}
		}
		line := strings.TrimRight(b.String(), " ")
		if line != "" || len(rows) > 0 {
			rows = append(rows, line)
		}
	}
	for len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	return strings.Join(rows, "\n")
}

func (s *phoneTerminal) scheduleRepaint() {
	if s.repaintQueued.Swap(true) {
		return
	}
	s.app.update(func() {
		s.repaintQueued.Store(false)
		if s.grid.Valid() {
			s.grid.Repaint()
		}
	})
}

// applyLook applies the appearance settings without rebuilding the terminal.
// A changed font size or cell metric is picked up by the next layout and asks
// the remote pane to resize, so zooming really re-renders the program.
func (s *phoneTerminal) applyLook(pal Palette, cursorStyle string, fontSize float32, copyOnSelect bool) {
	s.mu.Lock()
	changed := s.pal != pal || s.cursorStyle != cursorStyle || s.copyOnSelect != copyOnSelect
	s.pal, s.cursorStyle, s.copyOnSelect = pal, cursorStyle, copyOnSelect
	fontSize = phoneTermFontSize(fontSize)
	if s.fontSize != fontSize {
		s.fontSize = fontSize
		s.metrics = phoneMetricsFor(fontSize)
		s.glyphCache = map[phoneGlyphKey][]ui.Glyph{}
		changed = true
	}
	if s.app != nil && s.app.settings != nil {
		st := s.app.settings.Get()
		w := st.TerminalWidth
		px, py := phonePaddingClamp(st.TerminalPaddingX, 16), phonePaddingClamp(st.TerminalPaddingY, 12)
		if s.widthLimit != w || s.padX != px || s.padY != py {
			s.widthLimit, s.padX, s.padY = w, px, py
			changed = true
		}
	}
	s.mu.Unlock()
	if changed {
		if s.grid.Valid() {
			s.grid.Repaint()
		}
	}
}

func (s *phoneTerminal) paddingMatches(x, y float32) bool { return true }
func (s *phoneTerminal) Close() {
	if s == nil || s.closed.Swap(true) {
		return
	}
	s.live.Store(false)
	if s.cl != nil {
		s.cl.ReleaseTerminal(s.pane)
	}
}

// noteSize takes the pane's latest snapshot. While no live stream is attached
// it re-parses that snapshot into the current cell grid, which is what makes a
// width/font change redraw even before the runtime answers a resize.
func (s *phoneTerminal) noteSize(t *termPane) {
	if s == nil || t == nil || s.closed.Load() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastScreen == t.screen {
		return
	}
	s.lastScreen = t.screen
	if !s.live.Load() {
		s.loadSnapshotLocked(t.screen)
		if s.grid.Valid() {
			s.grid.Repaint()
		}
	}
}

func (s *phoneTerminal) layoutLocked(width, height float32, t *termPane) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	if s.metrics.cellW <= 0 || s.metrics.cellH <= 0 {
		s.metrics = phoneMetricsFor(s.fontSize)
	}
	availW := width - 2*s.padX
	availH := height - 2*s.padY
	if availW < s.metrics.cellW {
		availW = s.metrics.cellW
	}
	if availH < s.metrics.cellH {
		availH = s.metrics.cellH
	}
	cols := max(1, int(availW/s.metrics.cellW))
	if s.widthLimit > 0 && cols > s.widthLimit {
		cols = s.widthLimit
	}
	rows := max(1, int(availH/s.metrics.cellH))
	if cols == s.cols && rows == s.rows {
		return false
	}
	s.cols, s.rows = cols, rows
	s.scrollTop, s.scrollBot = 0, rows-1
	s.curRow, s.curCol = min(s.curRow, rows-1), min(s.curCol, cols-1)
	if t != nil && !s.live.Load() {
		s.loadSnapshotLocked(t.screen)
	} else {
		// Resize the local grid as an immediate preview; the runtime's full
		// frame after resize will replace it.
		old := s.cells
		next := makePhoneGrid(cols, rows)
		for y := 0; y < min(rows, len(old)); y++ {
			copy(next[y], old[y][:min(cols, len(old[y]))])
		}
		s.cells = next
		s.plain = s.plainTextLocked()
	}
	s.queueResizeLocked(cols, rows)
	return true
}

func (s *phoneTerminal) queueResizeLocked(cols, rows int) {
	if !s.canResize.Load() || s.closed.Load() {
		return
	}
	target := phoneResizeTarget{
		cols: cols, rows: rows,
		cellW: max(1, int(math.Round(float64(s.metrics.cellW)))),
		cellH: max(1, int(math.Round(float64(s.metrics.cellH)))),
	}
	s.resizeMu.Lock()
	if s.resizeLast != nil && *s.resizeLast == target {
		s.resizeMu.Unlock()
		return
	}
	s.resizeLast = &target
	s.resizePending = &target
	if s.resizeBusy {
		s.resizeMu.Unlock()
		return
	}
	s.resizeBusy = true
	s.resizeMu.Unlock()
	go s.resizeLoop()
}

func (s *phoneTerminal) resizeLoop() {
	for {
		s.resizeMu.Lock()
		target := s.resizePending
		s.resizePending = nil
		if target == nil || s.closed.Load() || !s.canResize.Load() || s.cl == nil {
			s.resizeBusy = false
			s.resizeMu.Unlock()
			return
		}
		s.resizeMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := s.cl.ResizeTerminal(ctx, s.pane, target.cols, target.rows, target.cellW, target.cellH)
		cancel()
		if s.closed.Load() {
			s.resizeMu.Lock()
			s.resizeBusy = false
			s.resizeMu.Unlock()
			return
		}
		s.app.update(func() {
			if s.closed.Load() {
				return
			}
			t := s.t
			if t == nil || t.phone != s || !s.app.termLive(t) {
				return
			}
			t.resizeErr = err
			if err != nil {
				s.resizeMu.Lock()
				s.resizeRetryAt = time.Now().Add(time.Second)
				s.resizeMu.Unlock()
				var unsupported *adapter.Unsupported
				if errors.As(err, &unsupported) {
					s.canResize.Store(false)
				}
				return
			}
			if !s.live.Load() {
				s.app.readTerminalPane(t)
			}
			if s.grid.Valid() {
				s.grid.Repaint()
			}
		})
		if err != nil {
			s.resizeMu.Lock()
			s.resizeBusy = false
			s.resizeMu.Unlock()
			return
		}
	}
}

func (s *phoneTerminal) retryResizeIfDue() {
	s.resizeMu.Lock()
	if s.resizeRetryAt.IsZero() || time.Now().Before(s.resizeRetryAt) {
		s.resizeMu.Unlock()
		return
	}
	target := s.resizeLast
	s.resizeRetryAt = time.Time{}
	if target != nil && !s.resizeBusy && s.canResize.Load() && !s.closed.Load() {
		cp := *target
		s.resizePending = &cp
		s.resizeBusy = true
		s.resizeMu.Unlock()
		go s.resizeLoop()
		return
	}
	s.resizeMu.Unlock()
}

func (s *phoneTerminal) draw(t *termPane, pal Palette, cursorStyle string, fontSize float32, copyOnSelect, ready bool) bool {
	if s == nil || s.closed.Load() {
		return false
	}
	s.applyLook(pal, cursorStyle, fontSize, copyOnSelect)
	s.mu.Lock()
	s.ready = ready
	s.mu.Unlock()
	s.retryResizeIfDue()
	box := ui.Box().Key("terminal-phone-grid").Style(
		style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Overflow(style.Clip),
	).Label(S("terminal.grid")).Role(ui.RoleLog)
	box.OnClick(func() {
		// Tapping the terminal hands the keyboard to its line editor, the way
		// a terminal app raises the keyboard from the grid.
		if s.t != nil && s.t.inputEl != nil && s.t.inputEl.Valid() {
			s.t.inputEl.Focus()
		}
	})
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		s.paint(t, p, r)
	})
	if s.app != nil && s.app.phone() {
		box.OnPinch(func(pn ui.Pinch) {
			s.app.phoneTerminalPinch(s, pn.Scale)
		})
	}
	s.grid = box
	if s.app != nil && s.app.settings != nil {
		s.mu.Lock()
		desc := s.plain
		s.mu.Unlock()
		if desc != "" {
			box.Description(desc)
		}
	}
	return ready
}

func (s *phoneTerminal) paint(t *termPane, p *ui.Painter, r ui.Rect) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.boundsW != r.W || s.boundsH != r.H {
		s.boundsW, s.boundsH = r.W, r.H
	}
	if s.layoutLocked(r.W, r.H, t) {
		s.plain = s.plainTextLocked()
	}
	if s.metrics.cellW <= 0 || s.metrics.cellH <= 0 || s.cols <= 0 || s.rows <= 0 {
		return
	}
	x0 := r.X + s.padX
	y0 := r.Y + s.padY
	cellW, cellH := s.metrics.cellW, s.metrics.cellH
	ansi := phoneAnsiPalette(s.pal)
	defaultFG := s.pal.Text
	defaultBG := s.pal.Panel
	cursorRow, cursorCol := s.curRow, s.curCol
	cursorVisible := s.curVisible && s.ready && cursorRow >= 0 && cursorRow < s.rows && cursorCol >= 0 && cursorCol < s.cols
	if cursorVisible && !p.ReduceMotion() {
		const blink = 530 * time.Millisecond
		phase := p.Now().UnixNano() % int64(2*blink)
		if phase >= int64(blink) {
			cursorVisible = false
		}
		p.RepaintAfter(time.Duration(int64(2*blink) - phase))
	}
	shape := s.cursorStyle
	if s.curShape != 0 {
		switch s.curShape {
		case 1, 2:
			shape = "block"
		case 3, 4:
			shape = "underline"
		case 5, 6:
			shape = "bar"
		}
	}

	// Backgrounds are merged into runs of the same effective colour so a
	// full-width selection/background does not show seams between cells.
	for y := 0; y < s.rows; y++ {
		runStart := -1
		runBG := style.Transparent
		flush := func(x int) {
			if runStart >= 0 && runBG.A > 0 {
				p.Fill(ui.Rect{X: x0 + float32(runStart)*cellW, Y: y0 + float32(y)*cellH, W: float32(x-runStart) * cellW, H: cellH}, runBG, 0)
			}
			runStart = -1
			runBG = style.Transparent
		}
		for x := 0; x < s.cols; x++ {
			cell := s.cells[y][x]
			if cell.cont {
				continue
			}
			bg := style.Transparent
			if cell.bg.kind != phoneColorDefault {
				bg = phoneResolveColor(cell.bg, &ansi, defaultBG, false)
			}
			if cell.attrs&phoneAttrReverse != 0 {
				fg := phoneResolveColor(cell.fg, &ansi, defaultFG, cell.attrs&phoneAttrBold != 0)
				bg = fg
			}
			if cursorVisible && shape == "block" && y == cursorRow && x == cursorCol {
				bg = s.pal.Accent
			}
			if bg != runBG {
				flush(x)
				if bg.A > 0 {
					runStart = x
					runBG = bg
				}
			}
		}
		flush(s.cols)
	}

	// Glyphs and text decorations.
	baseline := y0 + (cellH-(s.metrics.ascent+s.metrics.descent))/2 + s.metrics.ascent
	for y := 0; y < s.rows; y++ {
		for x := 0; x < s.cols; x++ {
			cell := s.cells[y][x]
			if cell.cont || cell.text == "" || cell.attrs&phoneAttrHidden != 0 {
				continue
			}
			fg := phoneResolveColor(cell.fg, &ansi, defaultFG, cell.attrs&phoneAttrBold != 0)
			bg := phoneResolveColor(cell.bg, &ansi, defaultBG, false)
			if cell.attrs&phoneAttrReverse != 0 {
				fg, bg = bg, fg
			}
			weight := 400
			if cell.attrs&phoneAttrBold != 0 {
				weight = 650
			}
			italic := cell.attrs&phoneAttrItalic != 0
			if cell.attrs&phoneAttrDim != 0 {
				fg = fg.Mix(bg, .35)
			}
			isCursor := cursorVisible && y == cursorRow && x == cursorCol
			if isCursor && shape == "block" {
				fg = s.pal.OnAccent
			}
			glyphs := s.glyphsLocked(cell.text, weight, italic)
			cx := x0 + float32(x)*cellW
			cy := y0 + float32(y)*cellH
			if len(glyphs) > 0 {
				p.Glyphs(glyphs, cx, baseline+float32(y)*cellH, fg)
			}
			if cell.attrs&phoneAttrUnderline != 0 {
				p.Fill(ui.Rect{X: cx, Y: cy + cellH - 2, W: cellW, H: 1}, fg, 0)
			}
			if cell.attrs&phoneAttrStrike != 0 {
				p.Fill(ui.Rect{X: cx, Y: cy + cellH*.55, W: cellW, H: 1}, fg, 0)
			}
		}
	}
	if cursorVisible {
		cx := x0 + float32(cursorCol)*cellW
		cy := y0 + float32(cursorRow)*cellH
		switch shape {
		case "underline":
			p.Fill(ui.Rect{X: cx, Y: cy + cellH - 2, W: cellW, H: 2}, s.pal.Accent, 1)
		case "bar":
			p.Fill(ui.Rect{X: cx, Y: cy + 1, W: 2, H: max(cellH-2, 1)}, s.pal.Accent, 1)
		}
	}
}

func (s *phoneTerminal) glyphsLocked(text string, weight int, italic bool) []ui.Glyph {
	key := phoneGlyphKey{text: text, family: s.metrics.font.Family, size: s.metrics.font.Size, weight: weight, italic: italic}
	if g, ok := s.glyphCache[key]; ok {
		return g
	}
	f := s.metrics.font
	f.Weight = weight
	f.Italic = italic
	g := ui.Shape(text, f)
	if len(s.glyphCache) > 4096 {
		s.glyphCache = map[phoneGlyphKey][]ui.Glyph{}
	}
	s.glyphCache[key] = g
	return g
}

func (a *App) phoneTerminalPinch(s *phoneTerminal, scale float32) {
	if s == nil || scale <= 0 || scale == 1 || a.settings == nil {
		return
	}
	s.mu.Lock()
	if s.pinch <= 0 {
		s.pinch = 1
	}
	s.pinch *= scale
	delta := 0
	const step = 1.12
	for s.pinch >= step {
		s.pinch /= step
		delta++
	}
	for s.pinch <= 1/step {
		s.pinch *= step
		delta--
	}
	s.mu.Unlock()
	if delta != 0 {
		a.stepTerminalFont(delta)
	}
}

func (a *App) stepTerminalFont(delta int) {
	if a.settings == nil || delta == 0 {
		return
	}
	cur := phoneTermFontSize(a.settings.Get().TerminalFontSize)
	next := phoneTermFontSize(cur + float32(delta))
	if next == cur {
		return
	}
	a.setSettings(func(st *store.Settings) {
		st.TerminalFontSize = next
	})
}

func (a *App) resetTerminalWidth() {
	if a.settings == nil || a.settings.Get().TerminalWidth == 0 {
		return
	}
	a.setSettings(func(st *store.Settings) {
		st.TerminalWidth = 0
	})
}

// phoneTerminalMenu adds the terminal-page zoom and width controls. They write
// the same settings the terminal settings page edits, so a pinch, a menu item
// and the settings page all resize the real grid instead of scaling a bitmap.
func (a *App) phoneTerminalMenu(m *ui.Menu) {
	m.Separator()
	m.Item(S("terminal.smallerText")).OnClick(func() { a.stepTerminalFont(-1) })
	m.Item(S("terminal.largerText")).OnClick(func() { a.stepTerminalFont(1) })
	if a.settings != nil && a.settings.Get().TerminalWidth != 0 {
		m.Item(S("terminal.widthFit")).OnClick(func() { a.resetTerminalWidth() })
	}
}
