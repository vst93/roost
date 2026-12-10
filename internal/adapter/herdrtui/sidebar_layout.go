package herdrtui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
)

// herdrConfigPathEnv is what herdr itself reads to relocate its config.
const herdrConfigPathEnv = "HERDR_CONFIG_PATH"

// sidebarLayout is how herdr's own config says a sidebar row is built.
//
// herdr keeps two layouts and picks between them by what a row is: an agent row
// is drawn from `sidebar.agents.rows` (or that agent's own `rows_by_agent`
// override), and a space row — a workspace of plain terminals — from
// `sidebar.spaces.rows`. They are different vocabularies on purpose. An agent row
// can name the tab it runs in and the agent that runs there; a space row can name
// its git branch and how far it has drifted, which no agent row has an opinion
// about.
//
// A window that drew one shape for both would be showing its own idea of a row
// rather than the arrangement the person configured, and the arrangement is the
// point: someone who put the tab label second and the agent name third did so
// because that is the order they read in.
type sidebarLayout struct {
	// rows are the tokens of each line of an agent row, top to bottom.
	rows [][]sidebarToken
	// rowsByAgent overrides rows for one agent, keyed by herdr's own agent id.
	rowsByAgent map[string][][]sidebarToken
	// spaceRows are the tokens of each line of a terminal-only row.
	spaceRows [][]sidebarToken
	// rowGap is how many blank lines herdr leaves between rows.
	rowGap int
}

// sidebarToken is one field of a row, with the styling herdr lets a person put on
// it. The style is carried rather than applied: a token's colour belongs to the
// row renderer, and this package only says what the person asked for.
type sidebarToken struct {
	kind  string
	bold  bool
	dim   bool
	color string
}

// The token kinds, in herdr's own spelling.
const (
	tokenStateIcon   = "state_icon"
	tokenStateText   = "state_text"
	tokenWorkspace   = "workspace"
	tokenTab         = "tab"
	tokenPane        = "pane"
	tokenAgent       = "agent"
	tokenTitle       = "terminal_title"
	tokenTitlePlain  = "terminal_title_stripped"
	tokenBranch      = "branch"
	tokenGitStatus   = "git_status"
	tokenCustomStart = "$"
)

// defaultSidebarLayout is what herdr draws when its config says nothing. It is a
// copy of herdr's own default rather than an invention: a person who never opened
// their config still sees the arrangement the runtime would have given them.
func defaultSidebarLayout() sidebarLayout {
	agent := func(kinds ...string) []sidebarToken {
		out := make([]sidebarToken, len(kinds))
		for i, kind := range kinds {
			out[i].kind = kind
		}
		return out
	}
	return sidebarLayout{
		rows: [][]sidebarToken{
			agent(tokenStateIcon, tokenWorkspace, tokenTab),
			agent(tokenAgent),
		},
		spaceRows: [][]sidebarToken{
			agent(tokenStateIcon, tokenWorkspace),
			agent(tokenBranch, tokenGitStatus),
		},
	}
}

// rowsFor is the layout of one row: an agent's own override when herdr's config
// has one, the shared agent layout otherwise, and the space layout for a pane with
// no agent at all.
func (l sidebarLayout) rowsFor(agent string) [][]sidebarToken {
	if agent == "" {
		return l.spaceRows
	}
	if rows, ok := l.rowsByAgent[strings.ToLower(agent)]; ok {
		return rows
	}
	return l.rows
}

// sidebarConfigPath is where herdr keeps its config: the path it names in its own
// environment variable, or its config directory.
func sidebarConfigPath() string {
	if path := os.Getenv(herdrConfigPathEnv); path != "" {
		return path
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "herdr", "config.toml")
}

// readSidebarLayout reads herdr's sidebar layout from its config file.
//
// It reads the file rather than asking the runtime, because the runtime does not
// serve its config over the API: `tab.list` and `pane.list` say what exists, not
// how the person asked for it to be drawn. The file is small and the read is
// cached, so a missing or malformed file costs one failed open and never a
// connection.
//
// Every failure is the default layout. A config this window cannot parse is a
// config whose intent it cannot know, and guessing at half of it would draw rows
// nobody asked for.
func readSidebarLayout(path string) sidebarLayout {
	layout := defaultSidebarLayout()
	if path == "" {
		return layout
	}
	var raw struct {
		Sidebar struct {
			Agents struct {
				Rows        [][]any            `toml:"rows"`
				RowsByAgent map[string][][]any `toml:"rows_by_agent"`
				RowGap      *int               `toml:"row_gap"`
			} `toml:"agents"`
			Spaces struct {
				Rows   [][]any `toml:"rows"`
				RowGap *int    `toml:"row_gap"`
			} `toml:"spaces"`
		} `toml:"sidebar"`
		// herdr also accepts `ui.sidebar`, which is where the setting lived
		// before it was given a section of its own.
		UI struct {
			Sidebar struct {
				Agents struct {
					Rows        [][]any            `toml:"rows"`
					RowsByAgent map[string][][]any `toml:"rows_by_agent"`
					RowGap      *int               `toml:"row_gap"`
				} `toml:"agents"`
				Spaces struct {
					Rows   [][]any `toml:"rows"`
					RowGap *int    `toml:"row_gap"`
				} `toml:"spaces"`
			} `toml:"sidebar"`
		} `toml:"ui"`
	}
	if _, err := toml.DecodeFile(path, &raw); err != nil {
		return layout
	}
	agents := raw.Sidebar.Agents
	spaces := raw.Sidebar.Spaces
	if len(raw.UI.Sidebar.Agents.Rows) > 0 {
		agents = raw.UI.Sidebar.Agents
		spaces = raw.UI.Sidebar.Spaces
	}
	if rows := parseSidebarRows(agents.Rows); len(rows) > 0 {
		layout.rows = rows
	}
	if len(agents.RowsByAgent) > 0 {
		layout.rowsByAgent = map[string][][]sidebarToken{}
		for agent, rows := range agents.RowsByAgent {
			if parsed := parseSidebarRows(rows); len(parsed) > 0 {
				layout.rowsByAgent[strings.ToLower(agent)] = parsed
			}
		}
	}
	if rows := parseSidebarRows(spaces.Rows); len(rows) > 0 {
		layout.spaceRows = rows
	}
	if agents.RowGap != nil {
		layout.rowGap = *agents.RowGap
	}
	return layout
}

// parseSidebarRows turns the config's rows into tokens, dropping the ones this
// window has no value for.
//
// A token can be written as a bare name or as a table with a name and a style, so
// both shapes are accepted. An unknown name is dropped rather than kept as text: it
// is a token another version of herdr knows, and printing "$foo" in its place would
// be showing the config file instead of the row.
func parseSidebarRows(raw [][]any) [][]sidebarToken {
	var out [][]sidebarToken
	for _, row := range raw {
		var tokens []sidebarToken
		for _, entry := range row {
			if token, ok := parseSidebarToken(entry); ok {
				tokens = append(tokens, token)
			}
		}
		if len(tokens) > 0 {
			out = append(out, tokens)
		}
	}
	return out
}

// parseSidebarToken reads one entry: a bare token name, or a table naming it with
// an fg colour, bold and dim.
func parseSidebarToken(entry any) (sidebarToken, bool) {
	switch value := entry.(type) {
	case string:
		if kind, ok := knownToken(value); ok {
			return sidebarToken{kind: kind}, true
		}
	case map[string]any:
		name, _ := value["token"].(string)
		kind, ok := knownToken(name)
		if !ok {
			return sidebarToken{}, false
		}
		token := sidebarToken{kind: kind}
		if color, ok := value["fg"].(string); ok {
			token.color = color
		}
		if bold, ok := value["bold"].(bool); ok {
			token.bold = bold
		}
		if dim, ok := value["dim"].(bool); ok {
			token.dim = dim
		}
		return token, true
	}
	return sidebarToken{}, false
}

// knownToken is herdr's vocabulary of row fields, and whether this window can fill
// one in.
//
// The two lists are the same list: a token is known when this window has a value
// for it, and the ones it cannot fill are the ones it must drop. A custom token
// ("$name") is the person's own metadata, reported by whatever set it.
func knownToken(name string) (string, bool) {
	switch name {
	case tokenStateIcon, tokenStateText, tokenWorkspace, tokenTab, tokenPane,
		tokenAgent, tokenTitle, tokenTitlePlain, tokenBranch, tokenGitStatus:
		return name, true
	}
	if strings.HasPrefix(name, tokenCustomStart) && len(name) > 1 {
		return name, true
	}
	return "", false
}

// sidebarLayoutCache keeps the parsed config between lists.
//
// A layout is read once per process and re-read when the file's modification time
// changes, so editing the config and asking herdr to reload it shows up here too
// without this window watching the filesystem.
var sidebarLayoutCache struct {
	sync.Mutex
	path    string
	modTime int64
	size    int64
	layout  sidebarLayout
}

// cachedSidebarLayout is readSidebarLayout with the file's mtime as the cache key.
func cachedSidebarLayout() sidebarLayout {
	path := sidebarConfigPath()
	info, err := os.Stat(path)
	if err != nil {
		return defaultSidebarLayout()
	}
	sidebarLayoutCache.Lock()
	defer sidebarLayoutCache.Unlock()
	if sidebarLayoutCache.path == path &&
		sidebarLayoutCache.modTime == info.ModTime().UnixNano() &&
		sidebarLayoutCache.size == info.Size() {
		return sidebarLayoutCache.layout
	}
	layout := readSidebarLayout(path)
	sidebarLayoutCache.path, sidebarLayoutCache.modTime = path, info.ModTime().UnixNano()
	sidebarLayoutCache.size, sidebarLayoutCache.layout = info.Size(), layout
	return layout
}
