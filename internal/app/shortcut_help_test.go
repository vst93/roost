package app

import (
	"context"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestShortcutHelpCatalogPlatformsAndTranslations(t *testing.T) {
	defer i18n.Set(i18n.EN)
	for _, lang := range // no headless async UI race
	// Focus only the guide and window shortcut handler, no background runtime.
	[]i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, goos := range []string{"linux", "windows", "darwin"} {
			ids := map[string]bool{}
			for _, e := range shortcutEntries(goos) {
				if ids[e.id] {
					t.Fatal("duplicate action", e.id)
				}
				ids[e.id] = true
				for _, key := range []string{e.label, e.hint, "help." + e.group} {
					if S(key) == key || strings.Contains(S(key), "%d") {
						t.Fatal("untranslated/unformatted guide entry", key)
					}
				}
				if goos == "darwin" && (strings.Contains(e.keys, "Ctrl") || strings.Contains(e.keys, "Alt+")) {
					t.Fatal("wrong mac chord", e)
				}
				if goos != "darwin" && strings.Contains(e.keys, "Cmd") {
					t.Fatal("wrong desktop chord", e)
				}
				if (e.id == "submit" || e.id == "newline" || e.id == "escape" || e.id == "result") && e.action {
					t.Fatal("mutating/reference chord made executable")
				}
			}
			got := filteredShortcuts(goos, "SHIFT+D")
			if len(got) != 1 || got[0].id != "drafts" {
				t.Fatal("key filter", got)
			}
			if len(filteredShortcuts(goos, "no-such-command")) != 0 {
				t.Fatal("label filter")
			}
		}
	}
}

// With Enter-to-send on, the guide swaps the submit and newline chords, and on
// macOS it names Cmd rather than Ctrl.
func TestShortcutHelpFollowsEnterSendSetting(t *testing.T) {
	defer i18n.Set(i18n.EN)
	i18n.Set(i18n.EN)
	for _, tc := range []struct {
		goos       string
		enterSends bool
		submitKeys string
		newlineKey string
	}{
		{"linux", false, "Ctrl+Enter", "Enter / Shift+Enter"},
		{"linux", true, "Enter", "Ctrl+Enter / Shift+Enter"},
		{"darwin", false, "Cmd+Enter", "Enter / Shift+Enter"},
		{"darwin", true, "Enter", "Cmd+Enter / Shift+Enter"},
	} {
		got := map[string]shortcutEntry{}
		for _, e := range shortcutEntriesFor(tc.goos, tc.enterSends) {
			got[e.id] = e
		}
		if got["submit"].keys != tc.submitKeys || got["newline"].keys != tc.newlineKey {
			t.Errorf("%s enterSends=%v: submit=%q newline=%q", tc.goos, tc.enterSends, got["submit"].keys, got["newline"].keys)
		}
		for _, id := range []string{"submit", "newline"} {
			if S(got[id].hint) == got[id].hint {
				t.Errorf("%s: hint %q is untranslated", tc.goos, got[id].hint)
			}
		}
	}
}

func TestShortcutHelpReadOnlyModalAndSettingsPreservation(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	k := core.SessionKey{Source: "removed", ID: "same"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.composer.Set("UNSAVED EDITOR")
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "OLD"
		s.Queue = []string{"UNKNOWN"}
		s.QueuePaused = true
		s.QueueSending = true
		s.QueueWait = true
	}); err != nil {
		t.Fatal(err)
	}
	before := a.local.All()
	a.openShortcutHelp()
	p := a.shortcutPanel
	for _, id := range []string{"submit", "Send", "resumeQueue", "create", "approve", "anything"} {
		a.runShortcutAction(p, id)
	}
	a.send()
	a.navigateConversation(-1)
	if a.shortcutPanel != p || a.selected.Get() != k || a.composer.Get() != "UNSAVED EDITOR" || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("guide caused mutation")
	}
	a.closeShortcutHelp()
	a.runShortcutAction(p, "drafts")
	if a.drafts != nil {
		t.Fatal("stale owner ran action")
	}
	a.screen.Set(ScreenSettings)
	a.form.name.Set("UNSAVED SOURCE NAME")
	a.openShortcutHelp()
	p = a.shortcutPanel
	a.runShortcutAction(p, "drafts")
	if a.shortcutPanel != p || a.form.name.Get() != "UNSAVED SOURCE NAME" || a.drafts != nil || a.shortcutUnavailable("drafts") != "help.returnChat" {
		t.Fatal("settings editor discarded")
	}
	a.closeShortcutHelp()
	if a.screen.Get() != ScreenSettings || a.form.name.Get() != "UNSAVED SOURCE NAME" {
		t.Fatal("dismiss changed settings")
	}
}
func TestShortcutHelpAvailabilityActionsAndGuards(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	if a.shortcutUnavailable("find") != "help.selectConversation" || a.shortcutUnavailable("back") != "help.noVisit" || a.shortcutUnavailable("needs") != "sidebar.noNeeds" {
		t.Fatal("missing reason")
	}
	missing := core.SessionKey{Source: "gone", ID: "one"}
	a.navigation.record(missing)
	a.navigation.record(core.SessionKey{Source: "B", ID: "two"})
	if a.shortcutUnavailable("back") != "help.targetMissing" {
		t.Fatal("missing historical target not explained")
	}
	for _, set := range []func(){func() {
		a.requestPanel = &requestPanel{}
	}, func() {
		a.confirm.open = true
	}, func() {
		a.localRecovery = true
	}, func() {
		a.drafts = &draftPanel{}
	}, func() {
		a.queues = &queueOverview{}
	}, func() {
		a.queueDetail = &queueDetailState{}
	}} {
		set()
		a.openShortcutHelp()
		if a.shortcutPanel != nil {
			t.Fatal("guide stacked over existing modal")
		}
		a.requestPanel = nil
		a.confirm.open = false
		a.localRecovery = false
		a.drafts = nil
		a.queues = nil
		a.queueDetail = nil
	}
	a.openShortcutHelp()
	p := a.shortcutPanel
	a.runShortcutAction(p, "drafts")
	if a.shortcutPanel != nil || a.drafts == nil {
		t.Fatal("draft destination did not replace guide")
	}
	a.closeDrafts()
	a.openShortcutHelp()
	a.runShortcutAction(a.shortcutPanel, "queues")
	if a.queues == nil || a.shortcutPanel != nil {
		t.Fatal("queue destination")
	}
	a.closeQueues()
	a.openShortcutHelp()
	a.focusSidebarSearchPending = false
	a.runShortcutAction(a.shortcutPanel, "search")
	if !a.focusSidebarSearchPending || a.shortcutPanel != nil {
		t.Fatal("search destination")
	}
}
func TestShortcutHelpNavigationStillSavesDraft(t *testing.T) {
	a := navigationTestApp(t)
	ctx, cancel := context.WithCancel(a.ctx)
	a.ctx = ctx
	cancel()
	first := core.SessionKey{Source: "A", ID: "recent"}
	second := core.SessionKey{Source: "B", ID: "recent"}
	a.selected.Set(second)
	a.hasSel.Set(true)
	a.composer.Set("UNSAVED B")
	a.local.Update(second, func(s *store.SessionLocal) {
		s.Draft = "OLD B"
	})
	a.navigation.record(first)
	a.navigation.record(second)
	file := a.local.Path()
	os.Rename(file, file+".saved")
	os.Mkdir(file, 0700)
	a.openShortcutHelp()
	a.runShortcutAction(a.shortcutPanel, "back")
	if a.selected.Get() != second || a.composer.Get() != "UNSAVED B" || a.navigation.at != 1 {
		t.Fatal("command bypassed draft guard")
	}
	os.Remove(file)
	os.Rename(file+".saved", file)
	a.openShortcutHelp()
	a.runShortcutAction(a.shortcutPanel, "back")
	if a.selected.Get() != first || a.local.Get(second).Draft != "UNSAVED B" || a.navigation.at != 0 {
		t.Fatal("navigation target/draft mismatch")
	}
}
func TestShortcutHelpF1EscapeAndNoFilterSubmit(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	tt := ui.NewTester(func() {
		a.shortcuts()
		a.shortcutHelpView()
	}, 520, 460)
	tt.Frame()
	tt.Key(0, ui.KeyF1)
	tt.Frame()
	if a.shortcutPanel == nil || !tt.HasText(S("help.title")) {
		t.Fatal("F1 did not open")
	}
	p := a.shortcutPanel
	p.query.Set("Shift+D")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if a.shortcutPanel != p || a.drafts != nil {
		t.Fatal("filter submitted navigation")
	}
	tt.Key(ui.Ctrl, ui.KeyK)
	tt.Frame()
	if a.focusSidebarSearchPending {
		t.Fatal("background shortcut leaked")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.shortcutPanel != nil {
		t.Fatal("Escape did not close")
	}
}
func TestShortcutHelpStaleActionAndExternalNavigation(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	k := core.SessionKey{Source: "gone", ID: "same"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.composer.Set("CURRENT")
	a.openShortcutHelp()
	p := a.shortcutPanel
	a.confirm.open = true
	a.runShortcutAction(p, "drafts")
	if a.drafts != nil || a.shortcutPanel != p {
		t.Fatal("action crossed a newly opened confirmation")
	}
	a.confirm.open = false
	a.open(k)
	if a.shortcutPanel != nil {
		t.Fatal("external session selection left guide active")
	}
	a.runShortcutAction(p, "queues")
	if a.queues != nil || a.composer.Get() != "CURRENT" {
		t.Fatal("stale panel navigated")
	}
	a.openShortcutHelp()
	p = a.shortcutPanel
	a.screen.Set(ScreenSettings)
	a.form.name.Set("RETAIN")
	a.runShortcutAction(p, "needs")
	if a.form.name.Get() != "RETAIN" || a.shortcutPanel != p {
		t.Fatal("changed context was not checked")
	}
}
