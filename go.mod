module github.com/vst93/roost

go 1.27.3

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/charmbracelet/ultraviolet v0.0.0-20261216112014-4a8c41abade1
	github.com/charmbracelet/x/vt v0.1.2
	github.com/coder/websocket v1.8.15
	github.com/egoist/mygo v1.0.0-beta.15
	github.com/kayrus/putty v1.0.5
	github.com/klauspost/compress v1.18.6
	github.com/youmark/pkcs8 v0.0.0-20240726163527-a2c0da244d78
	golang.org/x/crypto v0.57.0
	golang.org/x/image v0.46.0
	modernc.org/sqlite v1.63.0
)

require (
	github.com/ProtonMail/go-crypto v1.4.1 // indirect
	github.com/charmbracelet/colorprofile v0.4.3 // indirect
	github.com/charmbracelet/x/ansi v0.11.9 // indirect
	github.com/charmbracelet/x/exp/ordered v0.1.0 // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/charmbracelet/x/termios v0.1.1 // indirect
	github.com/charmbracelet/x/windows v0.2.2 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/cloudflare/circl v1.6.2 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/ebitengine/purego v0.11.1 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/mattn/go-runewidth v0.0.30 // indirect
	github.com/muesli/cancelreader v0.2.2 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/ulikunitz/xz v0.5.15 // indirect
	github.com/xo/terminfo v1.0.0 // indirect
	go.digitalxero.dev/rpm v0.3.4 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)

tool github.com/egoist/mygo/cmd/mygo

// Use the vst93 patch line with the retained-view IME fixes (composition,
// voice input, deletion across rebuilt views), phone keyboard tap/back
// handling, and Android WeType voice-input composition preservation, otherwise
// mobile keyboards repeat text or stay open. The latest tag also re-shows the
// keyboard when a focused text client (the terminal) is tapped again and
// avoids duplicating rewritten text in document-less terminal clients. The
// latest tag also focuses a text field and raises the keyboard only as a
// finger's tap lifts, so a swipe from a field does not pop the keyboard, and
// gives read-only inputs, standalone Selectable texts and Selectable
// containers touch selection handles, hold-to-drag and the system edit menu.
replace github.com/egoist/mygo => github.com/vst93/mygo v1.0.0-beta.15-bili.7
