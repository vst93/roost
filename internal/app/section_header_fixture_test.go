package app

import (
	"context"

	"github.com/vst93/roost/internal/core"
)

// sectionHeaderFixture is the list the user's screenshot shows: four terminals and
// two conversations in one herdr source, so the two section headings sit above
// a realistic number of rows instead of above one.
type sectionHeaderFixture struct{}

func (sectionHeaderFixture) Caps() core.Cap { return core.CapList | core.CapRead }
func (sectionHeaderFixture) Close() error   { return nil }
func (sectionHeaderFixture) List(context.Context) ([]core.Session, error) {
	pane := func(id, title, ws, tab string, order int, terminalOnly bool) core.Session {
		return core.Session{
			ID: id, Title: title, Status: core.StatusIdle, Runtime: "tui",
			Workspace: ws, WorkspaceLabel: "roost", Tab: tab, TabLabel: tab,
			TabOrder: order, TerminalID: "t" + id, TerminalOnly: terminalOnly,
		}
	}
	return []core.Session{
		pane("p1", "v@vdeMacBook-Pro:~", "w1", "~", 1, true),
		pane("p2", "tar-cachyos-v: roost", "w1", "TTM", 2, true),
		pane("p3", "go tool mygo dev", "w1", "roost", 3, true),
		pane("p4", "v@vdeMacBook-Pro:~/Code/goProgram/r...", "w1", "roost", 4, true),
		pane("p5", "π - yq", "w1", "yq", 5, false),
		pane("p6", "π - GroupBot", "w1", "roost", 6, false),
	}, nil
}
func (sectionHeaderFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
