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
	lines := strings.Count(strings.TrimRight(text, "\r\n"), "\n") + 1
	box := ui.Column().Style(s.AlignSelf(s.Stretch), s.Background(a.pal.Code), s.Radius(RadiusCard), s.BorderWidth(1), s.BorderColor(a.pal.Blocked.Alpha(.30)), s.Overflow(s.Clip))
	// The box is folded by its own button, so the fold is a signal: a
	// component's body runs once, and a plain value would never fold.
	open := ui.NewSignal(false)
	box.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(Space4), s.Padding(Space4, Space8)).Children(func() {
			label := fmt.Sprintf("%s · %s", S("event.error"), fmt.Sprintf(S("event.lines"), lines))
			if collapsible {
				b := ui.ButtonBase().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(a.actionSize()), s.Padding(0, Space4), s.Gap(Space8), s.Justify(s.Start), s.Radius(RadiusControl)).Label(label)
				b.OnClick(func() {
					a.contentMode = 0
					open.Set(!open.Peek())
					a.holdPlace()
				})
				// What the button says about the fold follows it, as a
				// binding: the box is made once and the chevron turns.
				b.Expanded(func() bool {
					v := open.Get()
					if a.contentMode > 0 {
						v = true
					} else if a.contentMode < 0 {
						v = false
					}
					return v
				})
				b = withGlassMaterial(b, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
				b.Children(func() {
					ui.Dynamic(func() {
						open.Get()
						name := "chevron-right"
						if open.Peek() || a.contentMode > 0 {
							name = "chevron-down"
						}
						ui.Icon(icon(name)).Style(s.Width(12), s.Height(12), s.TextColor(a.pal.Blocked))
						ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(a.pal.Blocked), s.MaxLines(1))
					})
				})
			} else {
				ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(a.pal.Blocked), s.Grow(1))
			}
			bareIconSquare("copy", S("action.copy"), a.actionSize()).OnClick(func() {
				if err := a.writeClipboard(text); err != nil {
					a.toastErr(err.Error())
					return
				}
				a.toast(S("toast.copied"))
			})
		})
		ui.Dynamic(func() {
			a.rev.Get()
			visible := open.Get()
			if a.contentMode > 0 {
				visible = true
			} else if a.contentMode < 0 {
				visible = false
			}
			if collapsible && !visible {
				return
			}
			_, h := windowSize()
			ui.ScrollView().Style(s.MaxHeight(min(float32(320), h*.4)), s.Padding(Space4, Space12, Space12, Space12)).Children(func() {
				ui.Text(text).Style(s.Font(MonoCode), s.FontSize(12), s.LineHeight(1.45), s.TextColor(a.pal.Text)).Selectable()
			})
		})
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
