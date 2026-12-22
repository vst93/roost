package herdrtui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter"
)

var sgr = regexp.MustCompile(`\x1b\[[0-9:;]*m`)

func (a *Adapter) ReadScreen(ctx context.Context, paneID string) (adapter.Screen, error) {
	if screen, ok := a.cachedScreenFor(paneID, true); ok {
		return screen, nil
	}
	return a.ReadScreenFresh(ctx, paneID)
}

// ReadScreenFresh reads the pane even when a cached screen is still inside its
// revisit window. The terminal's snapshot polling and post-input refresh use
// this so an echo is not hidden by the switch cache.
func (a *Adapter) ReadScreenFresh(ctx context.Context, paneID string) (adapter.Screen, error) {
	screen, err := a.readSnapshot(ctx, paneID, true)
	if err == nil {
		a.rememberScreen(paneID, true, screen)
	}
	return screen, err
}

// screenCacheKey keeps the ANSI screen and the plain transcript snapshot in
// separate slots: they are different queries and one must not answer the other.
func screenCacheKey(paneID string, styled bool) string {
	if styled {
		return paneID
	}
	return paneID + "\x00plain"
}

func (a *Adapter) cachedScreenFor(paneID string, styled bool) (adapter.Screen, bool) {
	a.screenMu.Lock()
	defer a.screenMu.Unlock()
	entry, ok := a.screens[screenCacheKey(paneID, styled)]
	if !ok || time.Since(entry.at) >= screenCacheTTL {
		return adapter.Screen{}, false
	}
	return entry.screen, true
}

func (a *Adapter) rememberScreen(paneID string, styled bool, screen adapter.Screen) {
	a.screenMu.Lock()
	if a.screens == nil {
		a.screens = map[string]cachedScreen{}
	}
	a.screens[screenCacheKey(paneID, styled)] = cachedScreen{screen: screen, at: time.Now()}
	a.screenMu.Unlock()
}

func (a *Adapter) forgetScreen(paneID string) {
	a.screenMu.Lock()
	delete(a.screens, paneID)
	delete(a.screens, screenCacheKey(paneID, false))
	a.screenMu.Unlock()
}

func (a *Adapter) invalidateScreenCache() {
	a.screenMu.Lock()
	a.screens = nil
	a.screenMu.Unlock()
}

func (a *Adapter) readSnapshot(ctx context.Context, paneID string, styled bool) (adapter.Screen, error) {
	p, err := a.rpc()
	if err != nil {
		return adapter.Screen{}, err
	}
	var res struct {
		Read struct {
			Format    string `json:"format"`
			Text      string `json:"text"`
			PaneID    string `json:"pane_id"`
			Workspace string `json:"workspace_id"`
			Tab       string `json:"tab_id"`
			Truncated bool   `json:"truncated"`
		} `json:"read"`
	}
	params := map[string]any{"pane_id": paneID, "source": "recent"}
	if styled {
		params["source"], params["format"], params["strip_ansi"], params["lines"] = "recent_unwrapped", "ansi", false, 400
	}
	err = p.call(ctx, "pane.read", params, &res)
	if methodUnavailable(err) {
		panes, err := listPanes(ctx, p)
		if err != nil {
			return adapter.Screen{}, err
		}
		workspace := ""
		for _, pane := range panes {
			if pane.PaneID == paneID {
				workspace = pane.WorkspaceID
				break
			}
		}
		if workspace == "" {
			return adapter.Screen{}, &adapter.NoSession{ID: paneID}
		}
		if err := p.call(ctx, "agent.read", map[string]any{"target": paneID, "source": "recent"}, &res); err != nil {
			return adapter.Screen{}, err
		}
		panes, err = listPanes(ctx, p)
		if err != nil {
			return adapter.Screen{}, err
		}
		for _, pane := range panes {
			if pane.PaneID == paneID && pane.WorkspaceID == workspace {
				res.Read.Workspace, res.Read.Tab = workspace, pane.TabID
				break
			}
		}
	} else if err != nil {
		return adapter.Screen{}, err
	}
	if res.Read.PaneID != paneID || res.Read.Workspace == "" {
		return adapter.Screen{}, fmt.Errorf("screen identity changed for pane %q", paneID)
	}
	screen := adapter.Screen{Target: paneID, Workspace: res.Read.Workspace, Tab: res.Read.Tab, Text: res.Read.Text, Truncated: res.Read.Truncated}
	if res.Read.Format == "ansi" {
		scanner := OSC7501Scanner{}
		clean, reports := scanner.Feed([]byte(screen.Text))
		clean = append(clean, scanner.Flush()...)
		for _, report := range reports {
			a.handleOSC7501(paneID, report)
		}
		screen.ANSI = string(clean)
		screen.Text = strings.ReplaceAll(sgr.ReplaceAllString(string(clean), ""), "\r\n", "\n")
	}
	return screen, nil
}

// conversationRegion cuts a pane's TUI chrome off a screen capture.
//
// A pane without a session file is read as its screen, and a TUI's screen is
// not all conversation: the last lines are the composer box and the status bar,
// drawn with rules. Shown as a transcript they read as an agent that ended its
// reply with a row of dashes, which is exactly how they looked.
//
// The cut is conservative. It only looks at the last screenful, it only starts
// from a line that is chrome — a drawn rule, a spinner line, the status bar with
// its up/down counters, or a blank — and it stops as soon as a line is anything
// else. A rule in the middle of a long conversation is therefore content and
// survives, while the box around the input and the bar under it do not.
func conversationRegion(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	limit := max(0, len(lines)-16)
	end := len(lines)
	for i := len(lines) - 1; i >= limit; i-- {
		if isChromeRule(lines[i]) || isStatusLine(lines[i]) {
			end = i
			continue
		}
		if strings.TrimSpace(lines[i]) == "" {
			// A blank above chrome stays only if real content follows it.
			continue
		}
		break
	}
	for end > 0 && (isChromeRule(lines[end-1]) || isStatusLine(lines[end-1]) || strings.TrimSpace(lines[end-1]) == "") {
		end--
	}
	return strings.Join(lines[:end], "\n")
}

// isChromeRule reports whether a line is a drawn rule: mostly horizontal-line
// characters and spaces, long enough not to be a table cell or a bullet.
func isChromeRule(line string) bool {
	rule, other := 0, 0
	for _, r := range line {
		switch r {
		case ' ', '\t':
		case '─', '━', '═', '╌', '┄', '⎯', '-', '_', '┬', '┴', '┼':
			rule++
		default:
			other++
		}
	}
	return rule >= 20 && other <= 12
}

// isStatusLine reports whether a line is part of a TUI's own status furniture:
// a spinner with a state word, the token counters, or the working-directory
// line that sits above the counters.
func isStatusLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	if strings.ContainsAny(trimmed, "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏") {
		return true
	}
	if strings.Contains(trimmed, "↑") && strings.Contains(trimmed, "↓") {
		return true
	}
	// The status bar's directory line: "~/workspace/roost (main)".
	if strings.HasPrefix(trimmed, "~/") && strings.HasSuffix(trimmed, ")") {
		return true
	}
	return false
}
