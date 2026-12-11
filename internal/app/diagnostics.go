package app

import (
	"encoding/json"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// commandFailure recognizes transcripts of errors, not prose that happens to
// mention an error. Ordinary fenced shell examples keep their code renderer.
func commandFailure(text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.ToLower(strings.TrimSpace(line))
		for _, prefix := range []string{
			"traceback (most recent call last):", "command failed:", "command failed with exit code ",
			"process exited with code ", "exit status ", "npm err! ", "npm error ", "error: failed to compile",
		} {
			if strings.HasPrefix(line, prefix) {
				return true
			}
		}
	}
	return false
}

func longDiagnostic(text string) bool {
	return len(text) > 1200 || strings.Count(strings.TrimRight(text, "\r\n"), "\n") >= 8
}

func (a *App) markdownDiagnostic(doc *parser.Document, index int) bool {
	block := doc.Block(index)
	if block.Parent != 0 || block.Kind != parser.Paragraph {
		return false
	}
	text := doc.Source()[block.Start:block.End]
	if !commandFailure(text) {
		return false
	}
	a.diagnosticView(text, longDiagnostic(text))
	return true
}

func (a *App) diagnosticView(text string, collapsible bool) {
	c := ui.Current()
	lines := strings.Count(strings.TrimRight(text, "\r\n"), "\n") + 1
	// TODO(mygo 1.0): .Background(a.pal.Code) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	box := ui.Column().Style(s.AlignSelf(s.Stretch), s.Background(a.pal.Code), s.Radius(RadiusCard), s.Overflow(s.Clip))
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	open := newLocal(func() bool { return false })
	box.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(Space4), s.Padding(Space4, Space8)).Children(func() {
			label := fmt.Sprintf("%s · %s", S("event.error"), fmt.Sprintf(S("event.lines"), lines))
			if collapsible {
				visible := *open
				if a.contentMode > 0 {
					visible = true
				} else if a.contentMode < 0 {
					visible = false
				}
				// TODO(mygo 1.0): .MinHeight(a.actionSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				b := ui.ButtonBase().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(a.actionSize()), s.Padding(0, Space4), s.Gap(Space8), s.Justify(s.Start), s.Radius(RadiusControl)).Label(label)
				// TODO(mygo 1.0): this handler changes a.contentMode, *open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				b.OnClick(func() {
					a.contentMode = 0
					*open = !visible
					a.list.HoldPlace()
				})
				b.Expanded(visible)
				b = withGlassMaterial(b, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
				b.Children(func() {
					name := "chevron-right"
					if *open {
						name = "chevron-down"
					}
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(icon(name)).Style(s.Width(12), s.Height(12), s.TextColor(a.pal.Blocked))
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(a.pal.Blocked), s.MaxLines(1))
				})
			} else {
				// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(a.pal.Blocked), s.Grow(1))
			}
			bareIconSquare("copy", S("action.copy"), a.actionSize()).OnClick(func() {
				c.WriteClipboard(text)
				a.toast(S("toast.copied"))
			})
		})
		visible := *open
		if a.contentMode > 0 {
			visible = true
		} else if a.contentMode < 0 {
			visible = false
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !collapsible || visible {
			// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
			_, h := windowSize(c)
			// TODO(mygo 1.0): .MaxHeight(min(float32(320), h*.4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.ScrollView().Style(s.MaxHeight(min(float32(320), h*.4)), s.Padding(Space4, Space12, Space12, Space12)).Children(func() {
				// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(text).Style(s.Font(MonoCode), s.FontSize(12), s.LineHeight(1.45), s.TextColor(a.pal.Text)).Selectable()
			})
		}
	})
}

// terminalResult recognizes a structured result with an exit code. Older or
// tool-specific envelopes keep their original text and all its fields.
func terminalResult(text string) (summary, output string, ok bool) {
	if !strings.HasPrefix(strings.TrimSpace(text), "{") {
		return "", "", false
	}
	var r struct {
		ExitCode *int   `json:"exit_code"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		Output   string `json:"output"`
	}
	if json.Unmarshal([]byte(text), &r) != nil || r.ExitCode == nil {
		return "", "", false
	}
	var parts []string
	for _, part := range []string{r.Output, r.Stdout, r.Stderr} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return "", "", false
	}
	return fmt.Sprintf(S("event.exitCode"), *r.ExitCode), strings.Join(parts, "\n"), true
}
