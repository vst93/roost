package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// commandAliases maps a name a person may type to the canonical command for an
// agent. The same normalization T3 code and orca use: the menu searches both
// the canonical name and its aliases, and choosing a row inserts the name the
// runtime actually understands.
var commandAliases = map[string]string{
	"models":      "model",
	"compress":    "compact",
	"summarize":   "compact",
	"reset":       "clear",
	"new-chat":    "new",
	"info":        "status",
	"capability":  "permissions",
	"permission":  "permissions",
	"skill":       "skills",
	"servers":     "mcp",
	"mcp-servers": "mcp",
}

func normalizeCommandName(agent, name string) string {
	name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "/")))
	if canonical, ok := commandAliases[name]; ok {
		return canonical
	}
	return name
}

type commandSpec struct {
	name    string
	key     string
	aliases []string
}

var commonCommands = []commandSpec{
	{name: "new", key: "new", aliases: []string{"new-chat"}},
	{name: "model", key: "model", aliases: []string{"models"}},
	{name: "compact", key: "compact", aliases: []string{"compress", "summarize"}},
	{name: "clear", key: "clear", aliases: []string{"reset"}},
	{name: "help", key: "help", aliases: []string{"?"}},
	{name: "review", key: "review"},
	{name: "init", key: "init"},
	{name: "plan", key: "plan"},
	{name: "status", key: "status", aliases: []string{"info"}},
	{name: "context", key: "context"},
	{name: "resume", key: "resume"},
	{name: "fork", key: "fork"},
	{name: "usage", key: "usage"},
	{name: "permissions", key: "permissions", aliases: []string{"permission"}},
	{name: "skills", key: "skills", aliases: []string{"skill"}},
	{name: "mcp", key: "mcp", aliases: []string{"servers", "mcp-servers"}},
	{name: "diff", key: "diff"},
	{name: "rename", key: "rename"},
	{name: "goal", key: "goal"},
	{name: "tools", key: "tools"},
}

// curatedCommandNames is the fallback catalog per agent family. A runtime that
// reports its own catalog (ACP availableCommands, Hermes commands.catalog)
// adds to this; the curated list keeps the menu useful before a catalog is
// loaded and for terminal-backed agents that have no machine-readable one.
func curatedCommandNames(agent string) []string {
	switch strings.ToLower(strings.TrimSpace(agent)) {
	case "claude", "claude-code":
		return []string{"new", "model", "compact", "clear", "help", "review", "init", "plan", "status", "context", "resume", "usage", "permissions", "skills", "mcp", "diff", "rename"}
	case "codex", "openai-codex":
		return []string{"new", "model", "compact", "clear", "help", "review", "init", "plan", "goal", "status", "context", "resume", "fork", "usage", "permissions", "skills", "mcp", "diff", "rename"}
	case "pi", "pi-coding-agent":
		return []string{"new", "model", "compact", "clear", "help", "resume", "fork", "status", "context", "usage", "tools"}
	case "hermes", "hermes-agent":
		return []string{"new", "model", "compact", "clear", "help", "review", "plan", "status", "context", "resume", "usage", "skills", "mcp"}
	case "dsh", "deepseek", "deepseek-harness":
		return []string{"new", "model", "compact", "clear", "help", "status", "context", "resume", "usage"}
	default:
		return []string{"new", "model", "compact", "clear", "help", "status", "context"}
	}
}

func curatedCommands(agent string, caps core.Cap) []core.Command {
	want := map[string]bool{}
	for _, name := range curatedCommandNames(agent) {
		want[name] = true
	}
	if caps.Has(core.CapNew) {
		want["new"] = true
	}
	out := make([]core.Command, 0, len(want))
	for _, spec := range commonCommands {
		if !want[spec.name] {
			continue
		}
		out = append(out, core.Command{
			Name:        spec.name,
			Description: S("command.desc." + spec.key),
			Aliases:     append([]string(nil), spec.aliases...),
		})
	}
	return out
}

func mergeCommands(base, extra []core.Command) []core.Command {
	if len(extra) == 0 {
		return base
	}
	index := make(map[string]int, len(base))
	for i, cmd := range base {
		index[strings.ToLower(cmd.Name)] = i
	}
	for _, cmd := range extra {
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cmd.Name), "/"))
		if name == "" {
			continue
		}
		cmd.Name = name
		if i, ok := index[name]; ok {
			if cmd.Description != "" {
				base[i].Description = cmd.Description
			}
			if cmd.ArgumentHint != "" {
				base[i].ArgumentHint = cmd.ArgumentHint
			}
			if cmd.Kind != "" {
				base[i].Kind = cmd.Kind
			}
			if len(cmd.Aliases) > 0 {
				base[i].Aliases = appendUnique(base[i].Aliases, cmd.Aliases...)
			}
			continue
		}
		index[name] = len(base)
		base = append(base, cmd)
	}
	return base
}

func appendUnique(dst []string, extra ...string) []string {
	seen := map[string]bool{}
	for _, v := range dst {
		seen[strings.ToLower(v)] = true
	}
	for _, v := range extra {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		dst = append(dst, v)
	}
	return dst
}

func (a *App) fetchCommands(k core.SessionKey) {
	conn, ok := a.client.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return
	}
	if _, ok := conn.Adapter.(adapter.CommandLister); !ok {
		return
	}
	if a.commandFetch == nil {
		a.commandFetch = map[core.SessionKey]bool{}
	}
	if a.commandFetch[k] {
		return
	}
	session, ok := a.client.Session(k)
	if !ok {
		return
	}
	a.commandFetch[k] = true
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		commands, err := cl.Commands(ctx, session)
		if err != nil {
			return
		}
		a.update(func() {
			if a.client != cl {
				return
			}
			if a.commandCache == nil {
				a.commandCache = map[core.SessionKey][]core.Command{}
			}
			a.commandCache[k] = commands
			a.refresh()
		})
	}()
}

func (a *App) commandCatalog(k core.SessionKey) []core.Command {
	session, _ := a.client.Session(k)
	base := curatedCommands(session.Agent, a.capsOf(k))
	if len(session.CommandDetails) > 0 {
		base = mergeCommands(base, session.CommandDetails)
	} else if len(session.Commands) > 0 {
		extra := make([]core.Command, 0, len(session.Commands))
		for _, name := range session.Commands {
			extra = append(extra, core.Command{Name: name})
		}
		base = mergeCommands(base, extra)
	}
	if cached := a.commandCache[k]; len(cached) > 0 {
		base = mergeCommands(base, cached)
	}
	// Every menu row is normalized once, so an alias reported by a runtime
	// still finds its canonical row.
	for i := range base {
		base[i].Name = normalizeCommandName(session.Agent, base[i].Name)
		aliases := make([]string, 0, len(base[i].Aliases))
		for _, alias := range base[i].Aliases {
			alias = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(alias), "/"))
			if alias != "" && alias != base[i].Name {
				aliases = append(aliases, alias)
			}
		}
		base[i].Aliases = appendUnique(nil, aliases...)
	}
	return base
}

func filterCommands(commands []core.Command, query string) []core.Command {
	query = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(query, "/")))
	if query == "" {
		return commands
	}
	type ranked struct {
		cmd  core.Command
		rank int
		pos  int
	}
	var out []ranked
	for i, cmd := range commands {
		name := strings.ToLower(cmd.Name)
		rank := -1
		switch {
		case name == query:
			rank = 0
		case strings.HasPrefix(name, query):
			rank = 1
		default:
			for _, alias := range cmd.Aliases {
				if strings.HasPrefix(strings.ToLower(alias), query) {
					rank = 1
					break
				}
			}
			if rank < 0 && strings.Contains(name, query) {
				rank = 2
			}
			if rank < 0 && strings.Contains(strings.ToLower(cmd.Description), query) {
				rank = 3
			}
		}
		if rank >= 0 {
			out = append(out, ranked{cmd: cmd, rank: rank, pos: i})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rank != out[j].rank {
			return out[i].rank < out[j].rank
		}
		return out[i].pos < out[j].pos
	})
	const limit = 12
	if len(out) > limit {
		out = out[:limit]
	}
	result := make([]core.Command, len(out))
	for i, r := range out {
		result[i] = r.cmd
	}
	return result
}

type commandMenuKey struct {
	active bool
	query  string
	items  string
	index  int
}

func commandItemsSignature(items []core.Command) string {
	var b strings.Builder
	for _, cmd := range items {
		fmt.Fprintf(&b, "%s|%s|%s;", cmd.Name, cmd.Description, cmd.ArgumentHint)
	}
	return b.String()
}

func (a *App) slashMenuState(k core.SessionKey, text string) (active bool, query string, items []core.Command) {
	if !a.hasSel.Get() || a.selected.Get() != k || a.termOpen.Get() || a.terminalOnly() {
		return false, "", nil
	}
	if !a.capsOf(k).Has(core.CapSend) {
		return false, "", nil
	}
	trimmed := strings.TrimLeft(text, " \t\r\n")
	if !strings.HasPrefix(trimmed, "/") || strings.ContainsAny(trimmed, " \t\r\n") {
		return false, "", nil
	}
	if a.commandSuppressed != "" && a.commandSuppressed == text {
		return false, "", nil
	}
	query = strings.ToLower(strings.TrimPrefix(trimmed, "/"))
	items = filterCommands(a.commandCatalog(k), query)
	return true, query, items
}

func (a *App) commandMenuKey(k core.SessionKey) commandMenuKey {
	active, query, items := a.slashMenuState(k, a.composer.Get())
	if !active {
		return commandMenuKey{}
	}
	index := a.commandIndex
	if len(items) > 0 {
		index = ((index % len(items)) + len(items)) % len(items)
	}
	return commandMenuKey{active: true, query: query, items: commandItemsSignature(items), index: index}
}

func (a *App) commandMenuView(k core.SessionKey) {
	active, _, items := a.slashMenuState(k, a.composer.Peek())
	if !active {
		return
	}
	index := a.commandIndex
	if len(items) > 0 {
		index = ((index % len(items)) + len(items)) % len(items)
	}
	panel := ui.Column().Key("composer-commands").Style(style.Width(style.Fill), style.Padding(Space4), style.Gap(0), style.Radius(RadiusPanel), style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: Space16, Spread: 0, Color: a.pal.Shadow.Alpha(.18)})).Material(a.pal.glassSurface(.70, .66)).Role(ui.RoleListBox).Label(S("command.menu"))
	panel.Children(func() {
		if len(items) == 0 {
			ui.Text(S("command.noMatch")).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.Padding(Space8, Space12))
			return
		}
		ui.ScrollView().Style(style.MaxHeight(220), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Gap(0), style.Width(style.Fill)).Children(func() {
				for i, cmd := range items {
					a.commandMenuRow(k, cmd, i, i == index)
				}
			})
		})
	})
}

func (a *App) commandMenuRow(k core.SessionKey, cmd core.Command, index int, selected bool) {
	desc := cmd.Description
	label := "/" + cmd.Name
	if desc != "" {
		label += " — " + desc
	}
	row := ui.Row().Key("cmd-"+cmd.Name).Style(style.Width(style.Fill), style.MinHeight(32), style.Padding(0, Space12), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label).Tooltip(label)
	if selected {
		row.Style(style.Background(a.pal.Selected))
	}
	row.Children(func() {
		ui.Text("/"+cmd.Name).Style(style.Font(MonoCode), style.FontSize(12), style.TextColor(a.pal.Text), style.NoShrink(true))
		if desc != "" {
			ui.Text(desc).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
		}
		if cmd.ArgumentHint != "" {
			ui.Text(cmd.ArgumentHint).Style(style.Font(MonoCode), style.FontSize(11), style.TextColor(a.pal.Text3), style.NoShrink(true))
		}
	})
	row.OnClick(func() { a.applyCommand(k, cmd) })
}

func (a *App) applyCommand(k core.SessionKey, cmd core.Command) {
	if !a.hasSel.Get() || a.selected.Get() != k {
		return
	}
	text := "/" + cmd.Name + " "
	a.composer.Set(text)
	a.commandIndex = 0
	a.commandSuppressed = ""
	a.saveDraft()
	a.composerFocus.Set(true)
	a.refresh()
}

// composerCommandKey handles the slash menu before the editor sees Up, Down,
// Tab, Enter or Escape. Returning true consumes the key.
func (a *App) composerCommandKey(k core.SessionKey, key ui.TextKey) bool {
	if composerSubmit(key.Key, key.Mods) {
		return false
	}
	text := key.Text()
	active, _, items := a.slashMenuState(k, text)
	if !active {
		return false
	}
	switch {
	case (key.Key == ui.KeyDown || key.Key == ui.KeyUp) && key.Mods == 0:
		if len(items) == 0 {
			return true
		}
		step := 1
		if key.Key == ui.KeyUp {
			step = -1
		}
		a.commandIndex = ((a.commandIndex+step)%len(items) + len(items)) % len(items)
		a.refresh()
		return true
	case (key.Key == ui.KeyTab || key.Key == ui.KeyEnter) && key.Mods == 0:
		if len(items) == 0 {
			return false
		}
		idx := ((a.commandIndex % len(items)) + len(items)) % len(items)
		cmd := items[idx]
		next := "/" + cmd.Name + " "
		key.SetText(next)
		a.commandIndex = 0
		a.commandSuppressed = ""
		a.saveDraft()
		a.refresh()
		return true
	case key.Key == ui.KeyEscape && key.Mods == 0:
		a.commandSuppressed = text
		a.refresh()
		return true
	}
	return false
}
