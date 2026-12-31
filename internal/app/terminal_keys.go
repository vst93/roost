package app

// terminalKeyNames maps the bytes a terminal program reads for a key to the
// semantic key name a runtime without a raw byte transport understands. The
// plain keys are the legacy sequences; the modified ones are the sequences
// Ghostty encodes for Ctrl, Alt and Shift editing and navigation, so a chord
// that deletes a word or jumps over one reaches a semantic runtime the same
// way it reaches a raw one. The desktop and phone terminals share this table
// so both send the same key for the same chord.
var terminalKeyNames = map[string]string{
	"\r": "Enter", "\n": "Enter", "\t": "tab", "\x1b[Z": "shift+tab", "\x1b": "esc",
	"\x7f": "backspace", "\x08": "backspace",
	"\x1b[A": "up", "\x1b[B": "down", "\x1b[C": "right", "\x1b[D": "left",
	"\x1bOA": "up", "\x1bOB": "down", "\x1bOC": "right", "\x1bOD": "left",
	"\x1b[H": "home", "\x1b[F": "end", "\x1bOH": "home", "\x1bOF": "end",
	"\x1b[2~": "insert", "\x1b[3~": "delete",
	"\x1b[5~": "pageup", "\x1b[6~": "pagedown",
	"\x1bOP": "f1", "\x1bOQ": "f2", "\x1bOR": "f3", "\x1bOS": "f4",
	"\x1b[15~": "f5", "\x1b[17~": "f6", "\x1b[18~": "f7", "\x1b[19~": "f8",
	"\x1b[20~": "f9", "\x1b[21~": "f10", "\x1b[23~": "f11", "\x1b[24~": "f12",

	// Modified editing and navigation keys.
	"\x1b\x7f":  "alt+backspace",
	"\x1b[2;2~": "shift+insert", "\x1b[2;5~": "ctrl+insert",
	"\x1b[3;2~": "shift+delete", "\x1b[3;3~": "alt+delete", "\x1b[3;5~": "ctrl+delete",
	"\x1b[5;2~": "shift+pageup", "\x1b[6;2~": "shift+pagedown",
	"\x1b[5;5~": "ctrl+pageup", "\x1b[6;5~": "ctrl+pagedown",
	"\x1b[1;2H": "shift+home", "\x1b[1;2F": "shift+end",
	"\x1b[1;3H": "alt+home", "\x1b[1;3F": "alt+end",
	"\x1b[1;5H": "ctrl+home", "\x1b[1;5F": "ctrl+end",
	"\x1b[1;2A": "shift+up", "\x1b[1;2B": "shift+down",
	"\x1b[1;2C": "shift+right", "\x1b[1;2D": "shift+left",
	"\x1b[1;3A": "alt+up", "\x1b[1;3B": "alt+down",
	"\x1b[1;3C": "alt+right", "\x1b[1;3D": "alt+left",
	"\x1b[1;5A": "ctrl+up", "\x1b[1;5B": "ctrl+down",
	"\x1b[1;5C": "ctrl+right", "\x1b[1;5D": "ctrl+left",
	"\x1b[1;6A": "ctrl+shift+up", "\x1b[1;6B": "ctrl+shift+down",
	"\x1b[1;6C": "ctrl+shift+right", "\x1b[1;6D": "ctrl+shift+left",
}
