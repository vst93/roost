package app

// cell is one character cell of the terminal grid: row from the top of the
// viewport, column from the left, both from zero. Shared by the desktop
// selection drag and the phone long-press selection, so it carries no build
// tag itself.
type cell struct {
	row, col int
}
