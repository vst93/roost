//go:build !android && !ios && !js

package app

import (
	"github.com/egoist/mygo/plugins/terminal"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Keep the desktop-only native terminal dependency out of mobile packages.
// Original runtime snapshots do not depend on this auxiliary shell.
type auxiliaryTerminal = terminal.Terminal

// newAuxiliaryTerminal opens the local shell the same way a runtime pane is
// shown: the same theme, font, cursor, padding and copy-on-select setting, and
// a copy that goes through roost's clipboard path and says it happened.
func (a *App) newAuxiliaryTerminal(dir string) (*auxiliaryTerminal, error) {
	st := a.shortcutSettings()
	cursorKind, _ := terminalCursorOption(st.TerminalCursor)
	copyOnSelect := terminal.CopyOnSelectNone
	if st.TerminalCopyOnSelect {
		copyOnSelect = terminal.CopyOnSelectClipboard
	}
	return terminal.New(terminal.Options{
		Dir:   dir,
		Theme: terminalPalette(a.pal), MinimumContrast: 4.5,
		Font: terminal.Font{Size: terminalFontSize(st.TerminalFontSize)}, Cursor: cursorKind,
		CopyOnSelect: copyOnSelect, Padding: terminalPadding(st.TerminalPaddingX, st.TerminalPaddingY),
		OnCopy: func(text string, by terminal.CopySource) {
			if by == terminal.CopyProgram {
				a.update(func() { _ = a.copyTerminalText(text) })
				return
			}
			_ = a.copyTerminalText(text)
		},
	})
}

func (a *App) auxiliaryTerminalView(t *auxiliaryTerminal) {
	view := terminal.View(t).Style(style.Grow(1)).Label(S("terminal.grid")).Description(S("terminal.keyboardHint")).FocusRing(true).AutoFocus()
	if a == nil {
		return
	}
	view.OnKey(func(k ui.KeyEvent) bool {
		if terminalOwnsKey(k.Mods, k.Key) || k.Mods&ui.Super != 0 {
			return false
		}
		return a.handleShortcutKey(k.Mods, k.Key)
	})
}
