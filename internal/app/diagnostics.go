package app

import (
	"encoding/json"
	"fmt"
	"strings"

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

func (a *App) markdownDiagnostic(c *ui.Context, doc *parser.Document, index int) bool {
	block := doc.Block(index)
	if block.Parent != 0 || block.Kind != parser.Paragraph {
		return false
	}
	text := doc.Source()[block.Start:block.End]
	if !commandFailure(text) {
		return false
	}
	a.diagnosticView(c, text, longDiagnostic(text))
	return true
}

func (a *App) diagnosticView(c *ui.Context, text string, collapsible bool) {
	lines := strings.Count(strings.TrimRight(text, "\r\n"), "\n") + 1
	box := ui.Column(c).AlignSelf(ui.Stretch).Background(a.pal.Code).Radius(RadiusCard).Clip()
	open := ui.Local(box, "diagnostic-open", func() bool { return false })
	box.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(Space4).Padding(Space4, Space8).Children(func() {
			label := fmt.Sprintf("%s · %s", S("event.error"), fmt.Sprintf(S("event.lines"), lines))
			if collapsible {
				visible := *open
				if a.contentMode > 0 {
					visible = true
				} else if a.contentMode < 0 {
					visible = false
				}
				b := ui.ButtonBase(c).Grow(1).MinWidth(0).MinHeight(a.actionSize()).Padding(0, Space4).
					Gap(Space8).Justify(ui.Start).Label(label).Radius(RadiusControl)
				if b.Clicked() {
					a.contentMode = 0
					*open = !visible
					a.list.HoldPlace()
				}
				b.Expanded(visible)
				if b.Hovered() || b.Pressed() {
					b.Material(a.pal.controlGlassHover())
				} else {
					b.Material(a.pal.controlGlass())
				}
				b.Children(func() {
					name := "chevron-right"
					if *open {
						name = "chevron-down"
					}
					ui.Icon(c, icon(name)).Size(12, 12).TextColor(a.pal.Blocked)
					ui.Text(c, label).FontSize(12).Bold().TextColor(a.pal.Blocked).MaxLines(1)
				})
			} else {
				ui.Text(c, label).FontSize(12).Bold().TextColor(a.pal.Blocked).Grow(1)
			}
			if b := bareIconSquare(c, "copy", S("action.copy"), a.actionSize()); b.Clicked() {
				c.WriteClipboard(text)
				a.toast(S("toast.copied"))
			}
		})
		visible := *open
		if a.contentMode > 0 {
			visible = true
		} else if a.contentMode < 0 {
			visible = false
		}
		if !collapsible || visible {
			_, h := c.Size()
			ui.Scroll(c).MaxHeight(min(float32(320), h*.4)).Padding(Space4, Space12, Space12, Space12).Children(func() {
				ui.Text(c, text).Font(MonoCode).FontSize(12).LineHeight(1.45).TextColor(a.pal.Text).Wrap().Selectable()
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
