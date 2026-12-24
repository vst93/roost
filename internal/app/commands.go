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

// commandSpec is one slash command's identity and prose, independent of the
// agent that offers it. The per-agent catalogs below pick which names an agent
// has and how choosing them behaves.
type commandSpec struct {
	name    string
	key     string
	aliases []string
}

var commandSpecs = []commandSpec{
	{name: "new", key: "new", aliases: []string{"new-chat"}},
	{name: "model", key: "model", aliases: []string{"models"}},
	{name: "thinking", key: "thinking", aliases: []string{"effort"}},
	{name: "compact", key: "compact", aliases: []string{"compress", "summarize"}},
	{name: "clear", key: "clear", aliases: []string{"reset"}},
	{name: "help", key: "help", aliases: []string{"?"}},
	{name: "review", key: "review"},
	{name: "init", key: "init"},
	{name: "plan", key: "plan"},
	{name: "goal", key: "goal"},
	{name: "status", key: "status", aliases: []string{"info"}},
	{name: "context", key: "context"},
	{name: "resume", key: "resume"},
	{name: "fork", key: "fork"},
	{name: "usage", key: "usage"},
	{name: "permissions", key: "permissions"},
	{name: "permission", key: "permissions", aliases: []string{"capability"}},
	{name: "skills", key: "skills", aliases: []string{"skill"}},
	{name: "mcp", key: "mcp", aliases: []string{"servers", "mcp-servers"}},
	{name: "diff", key: "diff"},
	{name: "rename", key: "rename"},
	{name: "tools", key: "tools"},
	{name: "settings", key: "settings"},
	{name: "scoped-models", key: "scoped-models"},
	{name: "export", key: "export"},
	{name: "import", key: "import"},
	{name: "share", key: "share"},
	{name: "bug", key: "bug"},
	{name: "copy", key: "copy"},
	{name: "name", key: "name"},
	{name: "session", key: "session"},
	{name: "changelog", key: "changelog"},
	{name: "hotkeys", key: "hotkeys"},
	{name: "clone", key: "clone"},
	{name: "tree", key: "tree"},
	{name: "trust", key: "trust"},
	{name: "login", key: "login"},
	{name: "logout", key: "logout"},
	{name: "reload", key: "reload"},
	{name: "debug", key: "debug"},
	{name: "quit", key: "quit"},
	{name: "exit", key: "exit"},
	{name: "archive", key: "archive"},
	{name: "delete", key: "delete"},
	{name: "ide", key: "ide"},
	{name: "keymap", key: "keymap"},
	{name: "vim", key: "vim"},
	{name: "experimental", key: "experimental"},
	{name: "approve", key: "approve"},
	{name: "memories", key: "memories"},
	{name: "app", key: "app"},
	{name: "raw", key: "raw"},
	{name: "mention", key: "mention"},
	{name: "title", key: "title"},
	{name: "statusline", key: "status-line"},
	{name: "theme", key: "theme"},
	{name: "pets", key: "pets"},
	{name: "plugins", key: "plugins"},
	{name: "feedback", key: "feedback"},
	{name: "ps", key: "ps"},
	{name: "stop", key: "stop"},
	{name: "personality", key: "personality"},
	{name: "subagents", key: "subagents"},
	{name: "agent", key: "agent"},
	{name: "side", key: "side"},
	{name: "config", key: "config"},
}

var commandSpecIndex = func() map[string]commandSpec {
	out := make(map[string]commandSpec, len(commandSpecs))
	for _, spec := range commandSpecs {
		out[spec.name] = spec
	}
	return out
}()

func specFor(name string) (commandSpec, bool) {
	spec, ok := commandSpecIndex[strings.ToLower(strings.TrimSpace(name))]
	return spec, ok
}

// agentDefaultMode is how an agent's own commands execute when neither the
// runtime reported a mode nor the curated catalog knows the command. Hermes has
// a command RPC (slash.exec), so its catalog runs through it rather than being
// typed into the composer.
func agentDefaultMode(agent string) string {
	if agentFamily(agent) == "hermes" {
		return core.CommandModeRun
	}
	return ""
}

// agentCommand is one row of an agent's curated catalog: the command name and
// the behavior when it is not the agent default (compose).
type agentCommand struct {
	name string
	mode string
}

func cc(name string) agentCommand { return agentCommand{name: name} }
func rc(name string) agentCommand { return agentCommand{name: name, mode: core.CommandModeRun} }
func tc(name string) agentCommand {
	return agentCommand{name: name, mode: core.CommandModeTerminal}
}

// curatedCatalogs is the fallback vocabulary per agent family, taken from each
// CLI's own command list (Pi's interactive mode, Codex's verified command
// table, Claude Code's, and DSH's registered commands). A runtime that reports
// its own catalog replaces these agent rows; the curated rows supply
// descriptions, aliases and modes to what it reports. Terminal marks the
// commands that open a TUI screen the chat cannot draw, so choosing one hands
// the pane to the terminal instead of filling the composer.
var curatedCatalogs = map[string][]agentCommand{
	"pi": {
		tc("model"), tc("thinking"), tc("new"), cc("compact"), tc("resume"),
		tc("fork"), tc("clone"), tc("tree"), tc("session"), cc("name"),
		cc("export"), cc("import"), tc("share"), tc("copy"), cc("bug"),
		tc("changelog"), tc("hotkeys"), tc("settings"), tc("scoped-models"),
		tc("trust"), tc("login"), tc("logout"), tc("reload"), tc("debug"), tc("quit"),
	},
	"codex": {
		tc("model"), cc("ide"), tc("permissions"), tc("keymap"), cc("vim"),
		tc("experimental"), cc("approve"), tc("memories"), tc("skills"), cc("import"),
		cc("hooks"), tc("review"), tc("rename"), tc("new"), cc("archive"),
		cc("delete"), tc("resume"), cc("fork"), cc("app"), cc("init"),
		cc("compact"), cc("plan"), cc("goal"), cc("agent"), cc("side"),
		cc("copy"), cc("raw"), cc("diff"), cc("mention"), tc("status"),
		tc("usage"), tc("title"), tc("statusline"), tc("theme"), tc("pets"),
		cc("mcp"), tc("plugins"), cc("logout"), cc("exit"), tc("feedback"),
		cc("ps"), cc("stop"), cc("clear"), cc("personality"), tc("subagents"),
	},
	"claude": {
		cc("clear"), cc("compact"), cc("init"), cc("review"), tc("usage"),
		tc("status"), tc("config"), tc("help"), tc("resume"), tc("model"), tc("new"),
	},
	"hermes": {
		rc("new"), rc("model"), rc("compact"), rc("clear"), rc("help"),
		rc("review"), rc("plan"), rc("status"), rc("context"), rc("resume"),
		rc("usage"), rc("skills"), rc("mcp"),
	},
	"dsh": {
		tc("new"), tc("model"), cc("compact"), cc("plan"), cc("goal"),
		cc("permission"), cc("feedback"), cc("export"), cc("clear"), cc("help"), cc("status"),
	},
}

var defaultCatalog = []agentCommand{
	tc("new"), tc("model"), cc("compact"), cc("clear"), cc("help"), cc("status"), cc("context"),
}

func agentFamily(agent string) string {
	switch strings.ToLower(strings.TrimSpace(agent)) {
	case "pi", "pi-coding-agent", "pi coding agent":
		return "pi"
	case "codex", "openai-codex":
		return "codex"
	case "claude", "claude-code", "claude code":
		return "claude"
	case "hermes", "hermes-agent":
		return "hermes"
	case "dsh", "deepseek", "deepseek-harness":
		return "dsh"
	}
	return strings.ToLower(strings.TrimSpace(agent))
}

// curatedCommands builds the fallback catalog an agent offers when its runtime
// reports none. Host commands are added separately in commandCatalog.
func curatedCommands(agent string, caps core.Cap) []core.Command {
	entries, ok := curatedCatalogs[agentFamily(agent)]
	if !ok {
		entries = defaultCatalog
	}
	out := make([]core.Command, 0, len(entries))
	seen := map[string]bool{}
	for _, entry := range entries {
		spec, ok := specFor(entry.name)
		if !ok || seen[spec.name] {
			continue
		}
		seen[spec.name] = true
		mode := entry.mode
		if mode == "" {
			mode = core.CommandModeCompose
		}
		out = append(out, core.Command{
			Name:        spec.name,
			Description: S("command.desc." + spec.key),
			Aliases:     append([]string(nil), spec.aliases...),
			Mode:        mode,
			Origin:      core.CommandOriginAgent,
		})
	}
	return out
}

// agentCommandsFromReported turns what a runtime advertised into catalog rows.
// The reported names are authoritative for the agent; the curated list fills
// descriptions, aliases and modes only where the runtime left them out, so a
// command the agent does not have never appears beside the ones it has.
func agentCommandsFromReported(agent string, reported []core.Command) []core.Command {
	curated := curatedCommands(agent, 0)
	known := make(map[string]core.Command, len(curated))
	for _, cmd := range curated {
		known[strings.ToLower(cmd.Name)] = cmd
	}
	out := make([]core.Command, 0, len(reported))
	seen := map[string]bool{}
	for _, r := range reported {
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.Name), "/"))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		cmd := core.Command{
			Name:         name,
			Origin:       core.CommandOriginAgent,
			Kind:         r.Kind,
			Mode:         r.Mode,
			Description:  r.Description,
			ArgumentHint: r.ArgumentHint,
			Aliases:      append([]string(nil), r.Aliases...),
		}
		if cur, ok := known[name]; ok {
			if cmd.Description == "" {
				cmd.Description = cur.Description
			}
			if cmd.ArgumentHint == "" {
				cmd.ArgumentHint = cur.ArgumentHint
			}
			if cmd.Mode == "" {
				cmd.Mode = cur.Mode
			}
			cmd.Aliases = appendUnique(cmd.Aliases, cur.Aliases...)
		}
		if cmd.Kind == "skill" {
			cmd.Origin = core.CommandOriginSkill
		}
		if cmd.Mode == "" {
			if cmd.Mode = agentDefaultMode(agent); cmd.Mode == "" {
				cmd.Mode = core.CommandModeCompose
			}
		}
		out = append(out, cmd)
	}
	return out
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

// reportedCommands is the catalog the session's runtime advertised, if any.
func (a *App) reportedCommands(k core.SessionKey, s core.Session) []core.Command {
	if cached := a.commandCache[k]; len(cached) > 0 {
		return cached
	}
	if len(s.CommandDetails) > 0 {
		return s.CommandDetails
	}
	if len(s.Commands) > 0 {
		out := make([]core.Command, 0, len(s.Commands))
		for _, name := range s.Commands {
			if name != "" {
				out = append(out, core.Command{Name: name})
			}
		}
		return out
	}
	return nil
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

// hostCommands are the commands the window runs itself, with the interaction
// mode that says so. They lead the catalog and take their name over an agent
// command of the same name: a model picker the window can drive hides the
// terminal's, the way orca's host-owned rows do.
func (a *App) hostCommands(k core.SessionKey, s core.Session) []core.Command {
	var out []core.Command
	if a.modelManager(k) {
		out = append(out, core.Command{
			Name: "model", Description: S("command.desc.model"), Aliases: []string{"models"},
			Mode: core.CommandModePicker, Origin: core.CommandOriginHost,
		})
	}
	if a.effortManager(k) {
		out = append(out, core.Command{
			Name: "thinking", Description: S("command.desc.thinking"), Aliases: []string{"effort"},
			Mode: core.CommandModePicker, Origin: core.CommandOriginHost,
		})
	}
	if a.capsOf(k).Has(core.CapNew) || a.canCloneSession(s) {
		out = append(out, core.Command{
			Name: "new", Description: S("command.desc.new"), Aliases: []string{"new-chat"},
			Mode: core.CommandModePicker, Origin: core.CommandOriginHost,
		})
	}
	return out
}

// commandCatalog is the session's whole slash menu: host commands first, then
// the agent's own rows (its reported catalog when there is one, else the
// curated list for its agent).
func (a *App) commandCatalog(k core.SessionKey) []core.Command {
	session, _ := a.client.Session(k)
	host := a.hostCommands(k, session)
	hostNames := map[string]bool{}
	for _, cmd := range host {
		hostNames[strings.ToLower(cmd.Name)] = true
		for _, alias := range cmd.Aliases {
			hostNames[strings.ToLower(alias)] = true
		}
	}
	var agentRows []core.Command
	if reported := a.reportedCommands(k, session); len(reported) > 0 {
		agentRows = agentCommandsFromReported(session.Agent, reported)
	} else {
		agentRows = curatedCommands(session.Agent, a.capsOf(k))
	}
	// A terminal-mode row means "hand this to the agent's own TUI and show
	// it". A structured runtime runs its commands through its command entry:
	// Hermes slash.exec, ACP prompt commands. When the connection can run
	// commands, agent rows execute in place instead of being typed into the
	// composer; otherwise a terminal-mode row stays compose.
	if session.Runtime != "tui" {
		if a.canRunCommands(k) {
			for i := range agentRows {
				if agentRows[i].Mode == core.CommandModeCompose || agentRows[i].Mode == core.CommandModeTerminal {
					agentRows[i].Mode = core.CommandModeRun
				}
			}
		} else {
			for i := range agentRows {
				if agentRows[i].Mode == core.CommandModeTerminal {
					agentRows[i].Mode = core.CommandModeCompose
				}
			}
		}
	}
	out := make([]core.Command, 0, len(host)+len(agentRows))
	out = append(out, host...)
	for _, cmd := range agentRows {
		name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(cmd.Name, "/")))
		if name == "" || hostNames[name] {
			continue
		}
		cmd.Name = name
		cmd.Origin = commandGroupOf(cmd)
		if cmd.Mode == "" {
			cmd.Mode = core.CommandModeCompose
		}
		aliases := make([]string, 0, len(cmd.Aliases))
		for _, alias := range cmd.Aliases {
			alias = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(alias, "/")))
			if alias == "" || alias == name || hostNames[alias] {
				continue
			}
			aliases = appendUnique(aliases, alias)
		}
		cmd.Aliases = aliases
		out = append(out, cmd)
	}
	return out
}

func commandGroupOf(cmd core.Command) string {
	switch cmd.Origin {
	case core.CommandOriginHost, core.CommandOriginSkill:
		return cmd.Origin
	}
	if cmd.Kind == "skill" {
		return core.CommandOriginSkill
	}
	return core.CommandOriginAgent
}

func commandOriginRank(origin string) int {
	switch origin {
	case core.CommandOriginHost:
		return 0
	case core.CommandOriginSkill:
		return 2
	}
	return 1
}

func (a *App) canRunCommands(k core.SessionKey) bool {
	conn, ok := a.client.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return false
	}
	_, ok = conn.Adapter.(adapter.CommandRunner)
	return ok
}

// lookupCommand resolves a typed command by its name or one of its aliases in
// the session's own catalog.
func (a *App) lookupCommand(k core.SessionKey, name string) (core.Command, bool) {
	name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "/")))
	if name == "" {
		return core.Command{}, false
	}
	for _, cmd := range a.commandCatalog(k) {
		if strings.EqualFold(cmd.Name, name) {
			return cmd, true
		}
		for _, alias := range cmd.Aliases {
			if strings.EqualFold(alias, name) {
				return cmd, true
			}
		}
	}
	return core.Command{}, false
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
		oi, oj := commandOriginRank(commandGroupOf(out[i].cmd)), commandOriginRank(commandGroupOf(out[j].cmd))
		if oi != oj {
			return oi < oj
		}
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
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s;", cmd.Name, cmd.Description, cmd.ArgumentHint, cmd.Mode, commandGroupOf(cmd))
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
		ui.ScrollView().Style(style.MaxHeight(280), style.Width(style.Fill), style.Padding(Space4, 0)).Children(func() {
			ui.Column().Style(style.Gap(0), style.Width(style.Fill)).Children(func() {
				lastGroup := ""
				for i, cmd := range items {
					group := commandGroupOf(cmd)
					if group != lastGroup {
						top := Space4
						if lastGroup != "" {
							top = Space8
						}
						lastGroup = group
						ui.Text(S("command.group."+group)).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(a.pal.Text3), style.Padding(top, Space8, Space4, Space8)).Role(ui.RoleText).Unselectable()
					}
					a.commandMenuRow(k, cmd, i, i == index)
				}
			})
		})
	})
}

func commandModeTag(mode string) string {
	switch mode {
	case core.CommandModePicker:
		return S("command.mode.picker")
	case core.CommandModeTerminal:
		return S("command.mode.terminal")
	case core.CommandModeRun:
		return S("command.mode.run")
	}
	return ""
}

func (a *App) commandMenuRow(k core.SessionKey, cmd core.Command, index int, selected bool) {
	desc := cmd.Description
	tag := commandModeTag(cmd.Mode)
	label := "/" + cmd.Name
	if desc != "" {
		label += " — " + desc
	}
	if tag != "" {
		label += " (" + tag + ")"
	}
	row := ui.Row().Key("cmd-"+cmd.Name).Style(style.Width(style.Fill), style.MinHeight(a.tapSize(36)), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl)).Focusable().Role(ui.RoleButton).Label(label).Tooltip(label)
	row = a.popoverItem(row, false, selected)
	row.Children(func() {
		ui.Text("/"+cmd.Name).Style(style.Font(MonoCode), style.FontSize(12), style.FontWeight(style.Medium), style.TextColor(a.pal.Text), style.NoShrink(true))
		if desc != "" {
			ui.Text(desc).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
		}
		if cmd.ArgumentHint != "" {
			ui.Text(cmd.ArgumentHint).Style(style.Font(MonoCode), style.FontSize(11), style.TextColor(a.pal.Text3), style.NoShrink(true))
		}
		if tag != "" {
			ui.Row().Style(style.Padding(Space4, Space8), style.Radius(RadiusPill), style.Background(a.pal.fieldFill()), style.NoShrink(true)).Children(func() {
				ui.Text(tag).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.NoShrink(true))
			})
		}
	})
	row.OnClick(func() { a.applyCommand(k, cmd) })
}

func (a *App) clearComposerCommand(k core.SessionKey) {
	a.composer.Set("")
	a.commandIndex = 0
	a.commandSuppressed = ""
	a.saveDraft()
	a.refresh()
}

func (a *App) insertCommand(k core.SessionKey, cmd core.Command) {
	a.composer.Set("/" + cmd.Name + " ")
	a.commandIndex = 0
	a.commandSuppressed = ""
	a.saveDraft()
	a.composerFocus.Set(true)
	a.refresh()
}

// applyCommand is what choosing a menu row does, by the command's mode:
// Compose fills the composer, Picker opens its window panel, Terminal hands
// the command to the agent's own TUI and shows the terminal.
func (a *App) applyCommand(k core.SessionKey, cmd core.Command) {
	if !a.hasSel.Get() || a.selected.Get() != k {
		return
	}
	switch cmd.Mode {
	case core.CommandModePicker:
		if a.runPickerCommand(k, cmd, "", "") {
			return
		}
	case core.CommandModeTerminal:
		if a.runRuntimeCommand(k, cmd.Name, "", "", true) {
			a.clearComposerCommand(k)
			return
		}
	case core.CommandModeRun:
		if a.runRuntimeCommand(k, cmd.Name, "", "", false) {
			a.clearComposerCommand(k)
			return
		}
	}
	a.insertCommand(k, cmd)
}

// composerCommandKey handles the slash menu before the editor sees Up, Down,
// Tab, Enter or Escape. Returning true consumes the key.
func (a *App) composerCommandKey(k core.SessionKey, key ui.TextKey) bool {
	if a.composerSubmitChord(key.Key, key.Mods) {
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
	case key.Key == ui.KeyTab && key.Mods == 0:
		if len(items) == 0 {
			return false
		}
		idx := ((a.commandIndex % len(items)) + len(items)) % len(items)
		cmd := items[idx]
		key.SetText("/" + cmd.Name + " ")
		a.commandIndex = 0
		a.commandSuppressed = ""
		a.saveDraft()
		a.refresh()
		return true
	case key.Key == ui.KeyEnter && key.Mods == 0:
		if len(items) == 0 {
			return false
		}
		idx := ((a.commandIndex % len(items)) + len(items)) % len(items)
		cmd := items[idx]
		if cmd.Mode == core.CommandModeCompose {
			key.SetText("/" + cmd.Name + " ")
			a.commandIndex = 0
			a.commandSuppressed = ""
			a.saveDraft()
			a.refresh()
			return true
		}
		a.applyCommand(k, cmd)
		return true
	case key.Key == ui.KeyEscape && key.Mods == 0:
		a.commandSuppressed = text
		a.refresh()
		return true
	}
	return false
}
