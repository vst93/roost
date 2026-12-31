// Package store keeps what the person configured and what they typed, between
// runs.
//
// Two kinds of thing live here, and they are kept apart on purpose:
//
//   - Settings: sources, appearance, language. A JSON file in the app's data
//     directory, written whole and atomically, so a crash mid-write leaves the
//     old file rather than half of a new one.
//   - Secrets: tokens and passwords. The system keychain through mygo.Secrets,
//     never a file, and never in a log.
//   - Local state: drafts, queues, scroll positions, per source. In memory for
//     the run, and the drafts and queues persisted so a reply being typed when
//     the window closes is not lost.
package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"sync"

	"github.com/vst93/roost/internal/core"
)

// SidebarPreferences are the durable list choices for one inventory. The
// panel's open state and animation bookkeeping stay in memory; these values
// describe how the inventory should normally be presented on the next launch.
type SidebarPreferences struct {
	// Source is the old single-source choice, kept so a settings file written
	// before multi-select still opens on the source it was showing.
	Source core.SourceID `json:"source,omitempty"`
	// Sources is the multi-source choice; empty means every source.
	Sources []core.SourceID `json:"sources,omitempty"`
	// Host is the History module's chosen first-level host: empty/"local" for
	// this device, or remote:<connection-owner> for a remote connection.
	Host     string `json:"host,omitempty"`
	Query    string `json:"query,omitempty"`
	Filter   int    `json:"filter,omitempty"`
	Pinned   bool   `json:"pinned,omitempty"`
	Sort     int    `json:"sort,omitempty"`
	Location int    `json:"location,omitempty"`
	PaneType int    `json:"pane_type,omitempty"`
	Grouping int    `json:"grouping,omitempty"`
	// Origin keeps scheduled and machine-started sessions out of the list a
	// person browses. Zero is "people only", which is the default a fresh
	// install gets; a stored value overrides it.
	Origin int `json:"origin,omitempty"`
}

// HerdrGroupingPrefs is one herdr grouping view's saved order: Order names
// the groups in display order, Rows keeps the order inside each group keyed by
// the group's persistence key.
type HerdrGroupingPrefs struct {
	Order []string            `json:"order,omitempty"`
	Rows  map[string][]string `json:"rows,omitempty"`
}

// Settings is the whole configuration file.
type Settings struct {
	Sources []core.Source `json:"sources"`
	// Access belongs to roost, not to the runtime's source contract. Missing
	// entries retain legacy manual-source behavior (enabled).
	Access map[core.SourceID]SourceAccess `json:"access,omitempty"`
	// Theme is "system", "dark" or "light".
	Theme string `json:"theme"`
	// Lang is "en" or "zh-Hans"; empty follows the system.
	Lang string `json:"lang"`
	// Notify turns desktop notifications on for blocked sessions.
	Notify bool `json:"notify"`
	// Active is the source chosen last, so the window opens where it was.
	Active core.SourceID `json:"active,omitempty"`
	// TerminalCursor is "bar", "underline" or "block"; empty defaults to "bar".
	TerminalCursor string `json:"terminal_cursor,omitempty"`
	// SplitPaneFocus selects how the focused pane of a split screen is
	// marked: SplitPaneFocusGlass is the liquid-glass highlight and
	// SplitPaneFocusBorder is the original accent outline. Empty means glass.
	SplitPaneFocus string `json:"split_pane_focus,omitempty"`
	// TerminalFontSize is the terminal font size in DIPs; 0 uses FontCode (13).
	TerminalFontSize float32 `json:"terminal_font_size,omitempty"`
	// TerminalCopyOnSelect copies a native terminal selection to the clipboard.
	// It defaults on for existing settings files as well as new installs.
	TerminalCopyOnSelect bool `json:"terminal_copy_on_select"`
	// ConfirmClose asks before closing a pane from the window. It defaults on
	// for existing settings files as well as new installs.
	ConfirmClose bool `json:"confirm_close"`
	// EnterSends swaps the composer's Enter chords: Enter sends and the
	// platform's modifier+Enter inserts a new line. It is off by default, so
	// Enter makes a new line and Ctrl/Cmd+Enter sends.
	EnterSends bool `json:"enter_sends,omitempty"`
	// TerminalPadding is the terminal's inner room around its cell grid. A
	// missing field in an older settings file defaults to 16 DIPs horizontally
	// and 12 vertically; an explicit zero is allowed and means no padding.
	TerminalPaddingX float32 `json:"terminal_padding_x"`
	TerminalPaddingY float32 `json:"terminal_padding_y"`
	// TerminalKeysCollapsed remembers whether the phone terminal's floating
	// key toolbar was left collapsed, so reopening the terminal keeps it out
	// of the way.
	TerminalKeysCollapsed bool `json:"terminal_keys_collapsed,omitempty"`
	// Sidebar stores durable filter and ordering choices by inventory name
	// (hermes, herdr, history). It is intentionally separate from local
	// drafts and reading positions: these are view preferences, not session data.
	Sidebar map[string]SidebarPreferences `json:"sidebar,omitempty"`
	// HerdrOrder is the local order of herdr panes, as the person dragged them.
	// Each entry is "source\x00pane_id". The runtime's own order is the fallback
	// for panes with no entry, and the order is never written back to herdr.
	HerdrOrder []string `json:"herdr_order,omitempty"`
	// HerdrGrouping keeps each herdr grouping view's own choices: the order of
	// its groups, and the order of the rows inside each group. A drag inside a
	// group only rewrites that group's rows, and a group drag only rewrites that
	// view's group order, so one view never disturbs another.
	HerdrGrouping map[string]HerdrGroupingPrefs `json:"herdr_grouping,omitempty"`
	// InventoryOrder is the display order of the sidebar modules (hermes,
	// herdr, history). Empty uses the default order. InventoryHidden lists
	// modules hidden from the top bar; at least one module always stays visible.
	InventoryOrder  []string `json:"inventory_order,omitempty"`
	InventoryHidden []string `json:"inventory_hidden,omitempty"`
	// TasksOff hides the Tasks entry and keeps its panel from opening, even
	// while the local or a remote service is running. Off by default, so Tasks
	// is shown.
	TasksOff bool `json:"tasks_off,omitempty"`
	// TasksBackground keeps the local Tasks service running after the window
	// closes, so queued and running tasks finish. It defaults on.
	TasksBackground bool `json:"tasks_background"`
	// HideLogo shows the roost wordmark in the sidebar header instead of the
	// brand tile. Off by default, so the logo is shown.
	HideLogo bool `json:"hide_logo,omitempty"`
	// SidebarWidth is the desktop sidebar width in DIPs. Zero uses the default.
	SidebarWidth float32 `json:"sidebar_width,omitempty"`
	// TasksDrawerWidth is the desktop task detail drawer width in DIPs. Zero
	// uses the default.
	TasksDrawerWidth float32 `json:"tasks_drawer_width,omitempty"`
	// TasksSpaceOrder and TasksAgentOrder keep the sidebar's dragged order of
	// task spaces and bots. Missing ids fall back to the server's order.
	TasksSpaceOrder []string `json:"tasks_space_order,omitempty"`
	TasksAgentOrder []string `json:"tasks_agent_order,omitempty"`
	// TasksSpacesCollapsed and TasksAgentsCollapsed remember whether the
	// sidebar's space and bot sections are folded away.
	TasksSpacesCollapsed bool `json:"tasks_spaces_collapsed,omitempty"`
	TasksAgentsCollapsed bool `json:"tasks_agents_collapsed,omitempty"`
	// TasksBoardColumns lists the board columns to show, by stage id. Empty
	// means every column, which is the default.
	TasksBoardColumns []string `json:"tasks_board_columns,omitempty"`
	// TasksSort is how task cards are ordered in the board and list: empty is
	// the default stage/queue order, otherwise "id", "created", "updated" or
	// "priority". TasksSortDir is "asc" or "desc" (empty means descending).
	TasksSort    string `json:"tasks_sort,omitempty"`
	TasksSortDir string `json:"tasks_sort_dir,omitempty"`
	// TokenPricing is the optional per-million-token price table used to show
	// estimated task costs. All zero hides cost everywhere.
	TokenPricing TokenPricing `json:"token_pricing,omitempty"`
	// WideChat expands the conversation reading column across the right pane.
	WideChat bool `json:"wide_chat,omitempty"`
	// ChatChanges shows the Git changed-files button and panel on the
	// conversation page. It defaults on for existing settings files as well as
	// new installs.
	ChatChanges bool `json:"chat_changes"`
	// ThinkingDisplay is how an agent's thinking rows show: empty/"" is
	// inline (each where it happened), "hidden" omits them, and "unified"
	// collects a turn's thinking into one collapsed block at the top of its
	// answer.
	ThinkingDisplay string `json:"thinking_display,omitempty"`
	// HistoryLimit is how many recent prompts the composer's history list
	// offers, 3 to 15. Zero is the default of 6, which is what fits above a
	// composer without the list becoming a panel.
	HistoryLimit int `json:"history_limit,omitempty"`
	// HistoryNewestFirst lists that history newest first, where the default runs
	// oldest first, in the order the prompts were sent and were read.
	HistoryNewestFirst bool `json:"history_newest_first,omitempty"`
	// RelayEnabled runs Roost's built-in authenticated relay server inside the desktop app.
	RelayEnabled bool   `json:"relay_enabled,omitempty"`
	RelayListen  string `json:"relay_listen,omitempty"`
	// PrimaryModifier is the main modifier of desktop shortcuts: "ctrl",
	// "super" or "alt". Empty uses the platform default: Ctrl on Windows and
	// Linux, Command (Super) on macOS.
	PrimaryModifier string `json:"primary_modifier,omitempty"`
	// Shortcuts holds per-command overrides keyed by action id, as Electron
	// style accelerators. An absent entry uses the action's default; an empty
	// string disables that shortcut.
	Shortcuts map[string]string `json:"shortcuts,omitempty"`
	// HerdrGuideSeen remembers that the first-run herdr guide was shown, so
	// later launches open straight into the window. The guide stays reachable
	// from Settings and the menu.
	HerdrGuideSeen bool `json:"herdr_guide_seen,omitempty"`
	// UpdateAutoCheck checks for a new version once a day after launch. It
	// defaults on for existing settings files as well as new installs.
	UpdateAutoCheck bool `json:"update_auto_check"`
	// UpdateMirror prefers GitHub mirrors for update checks and downloads.
	// Off means GitHub first, with mirrors as the automatic fallback.
	UpdateMirror bool `json:"update_mirror,omitempty"`
	// UpdateChannel is "" (follow the running build), "stable" (stable
	// releases only) or "preview" (offer pre-releases too).
	UpdateChannel string `json:"update_channel,omitempty"`
	// UpdateCheckedOn is the local date (YYYY-MM-DD) of the last update
	// check that ran, so automatic checks happen at most once a day.
	UpdateCheckedOn string `json:"update_checked_on,omitempty"`
	// UpdateNotifiedVersion is the version the last background check already
	// announced, so the same version is not toasted again every launch.
	UpdateNotifiedVersion string `json:"update_notified_version,omitempty"`
}

// SplitPaneFocus choices, stored in Settings.SplitPaneFocus.
const (
	SplitPaneFocusGlass  = "glass"
	SplitPaneFocusBorder = "border"
)

// TokenPricing holds prices in USD per million tokens for each billed bucket.
// Input excludes cache tokens; Output includes reasoning, matching TokenUsage.
type TokenPricing struct {
	Input      float64 `json:"input,omitempty"`
	Output     float64 `json:"output,omitempty"`
	CacheRead  float64 `json:"cache_read,omitempty"`
	CacheWrite float64 `json:"cache_write,omitempty"`
}

// Configured reports whether any price is set.
func (p TokenPricing) Configured() bool {
	return p.Input > 0 || p.Output > 0 || p.CacheRead > 0 || p.CacheWrite > 0
}

// Cost estimates the price of a token total from the configured prices, and
// reports false when no price is configured.
func (p TokenPricing) Cost(u core.TokenUsage) (float64, bool) {
	if !p.Configured() {
		return 0, false
	}
	cost := (float64(u.Input)*p.Input + float64(u.Output)*p.Output +
		float64(u.CacheRead)*p.CacheRead + float64(u.CacheWrite)*p.CacheWrite) / 1e6
	return cost, true
}

type SourceAccess struct {
	Local    bool `json:"local,omitempty"`
	Disabled bool `json:"disabled,omitempty"`
}

func (s Settings) Enabled(id core.SourceID) bool { return !s.Access[id].Disabled }

func cloneSettings(s Settings) Settings {
	s.Sources = append([]core.Source(nil), s.Sources...)
	if s.Access != nil {
		m := make(map[core.SourceID]SourceAccess, len(s.Access))
		for k, v := range s.Access {
			m[k] = v
		}
		s.Access = m
	}
	if s.Sidebar != nil {
		m := make(map[string]SidebarPreferences, len(s.Sidebar))
		for k, v := range s.Sidebar {
			m[k] = v
		}
		s.Sidebar = m
	}
	s.InventoryOrder = append([]string(nil), s.InventoryOrder...)
	s.InventoryHidden = append([]string(nil), s.InventoryHidden...)
	s.TasksSpaceOrder = append([]string(nil), s.TasksSpaceOrder...)
	s.TasksAgentOrder = append([]string(nil), s.TasksAgentOrder...)
	s.TasksBoardColumns = append([]string(nil), s.TasksBoardColumns...)
	if s.Shortcuts != nil {
		m := make(map[string]string, len(s.Shortcuts))
		for k, v := range s.Shortcuts {
			m[k] = v
		}
		s.Shortcuts = m
	}
	s.HerdrOrder = append([]string(nil), s.HerdrOrder...)
	if s.HerdrGrouping != nil {
		m := make(map[string]HerdrGroupingPrefs, len(s.HerdrGrouping))
		for k, v := range s.HerdrGrouping {
			prefs := HerdrGroupingPrefs{Order: append([]string(nil), v.Order...)}
			if v.Rows != nil {
				prefs.Rows = make(map[string][]string, len(v.Rows))
				for rk, rv := range v.Rows {
					prefs.Rows[rk] = append([]string(nil), rv...)
				}
			}
			m[k] = prefs
		}
		s.HerdrGrouping = m
	}
	return s
}

// Defaults is the configuration a fresh install starts from: roost is dark
// unless the person asks otherwise, which is the look the interface is drawn
// for.
func Defaults() Settings {
	return Settings{
		Theme:                "dark",
		Notify:               true,
		TerminalCopyOnSelect: true,
		ConfirmClose:         true,
		TerminalPaddingX:     16,
		TerminalPaddingY:     12,
		SplitPaneFocus:       SplitPaneFocusGlass,
		UpdateAutoCheck:      true,
		TasksBackground:      true,
		ChatChanges:          true,
	}
}

// unmarshalSettings keeps newly added terminal preferences safe for settings
// files written by older Roost versions. In particular, an omitted copy-on-select
// field means the new default, while an explicit false remains respected.
func unmarshalSettings(data []byte, s *Settings) error {
	type plain Settings
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*s = Settings(decoded)
	if _, ok := fields["terminal_copy_on_select"]; !ok {
		s.TerminalCopyOnSelect = true
	}
	if _, ok := fields["confirm_close"]; !ok {
		s.ConfirmClose = true
	}
	if _, ok := fields["tasks_background"]; !ok {
		s.TasksBackground = true
	}
	if _, ok := fields["update_auto_check"]; !ok {
		s.UpdateAutoCheck = true
	}
	if _, ok := fields["chat_changes"]; !ok {
		s.ChatChanges = true
	}
	if _, ok := fields["split_pane_focus"]; !ok || s.SplitPaneFocus == "" {
		s.SplitPaneFocus = SplitPaneFocusGlass
	}
	if _, ok := fields["terminal_padding_x"]; !ok {
		s.TerminalPaddingX = 16
	}
	if _, ok := fields["terminal_padding_y"]; !ok {
		s.TerminalPaddingY = 12
	}
	return nil
}

// File is the settings file, with the write safety a settings file needs.
type File struct {
	mu   sync.Mutex
	path string
	cur  Settings
	// err is the last read failure, kept so a corrupt file is never silently
	// overwritten by the next save.
	err error
}

// Open reads the settings file at dir/settings.json. A missing file is not an
// error: it yields the defaults. A corrupt file is an error, and the caller is
// expected to tell the person rather than overwrite what they wrote.
func Open(dir string) (*File, error) {
	f := &File{path: filepath.Join(dir, "settings.json"), cur: Defaults()}
	data, err := readData(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		f.err = err
		return f, err
	}
	var s Settings
	if err := unmarshalSettings(data, &s); err != nil {
		f.err = err
		return f, err
	}
	if s.Theme == "" {
		s.Theme = "dark"
	}
	f.cur = s
	return f, nil
}

// Path is where the file lives, for the settings screen to show.
func (f *File) Path() string { return f.path }

// Err reports the read failure, if the file could not be read or parsed.
func (f *File) Err() error { return f.err }

// Get returns a copy of the current settings.
func (f *File) Get() Settings {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneSettings(f.cur)
}

// Save writes the settings atomically: a temporary file in the same directory,
// then a rename. It refuses to write when the file it read was corrupt, so a
// typo in a hand-edited file is never destroyed by the app's next save.
func (f *File) Save(s Settings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := writeData(f.path, append(data, '\n')); err != nil {
		return err
	}
	f.cur = cloneSettings(s)
	return nil
}

// Set replaces the settings in memory and on disk.
func (f *File) Set(s Settings) error { return f.Save(s) }

// Update changes the settings with fn and saves them.
func (f *File) Update(fn func(*Settings)) error {
	s := f.Get()
	fn(&s)
	return f.Save(s)
}
