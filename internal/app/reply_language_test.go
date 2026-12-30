package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

func TestSpaceFormLoadsAndSavesReplyLanguage(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost || r.Method == http.MethodPatch {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies = append(bodies, string(b))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"space":{"id":"sp1","name":"demo","revision":2,"reply_language":"English"}}`))
			return
		}
		switch r.URL.Path {
		case "/v1/task-spaces", "/v1/task-spaces/sp1":
			_, _ = w.Write([]byte(`{"spaces":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[],"next":""}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	})
	ts := httptest.NewServer(api)
	defer ts.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(sst *store.Settings) {
		sst.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: ts.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", loaded: true, managing: true,
		spaces: []tasks.Space{{
			ID: "sp1", Name: "demo", BaseDir: t.TempDir(), TargetBranch: "main", Agent: "claude",
			Isolation: "direct", Delivery: "manual", AutoCommit: true, ReplyLanguage: "中文",
		}}}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("sp1")
	sf := a.tasks.sf
	if sf.ReplyLanguage != "中文" {
		t.Fatalf("loaded reply language = %q, want 中文", sf.ReplyLanguage)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.space.replyLanguage")) {
		t.Fatalf("reply language field missing; texts = %q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.space.replyLanguage")); !ok {
		t.Fatalf("reply language input missing; texts = %q", tt.Texts())
	}
	sf.replyLangSig.Set("English")
	tt.Frame()
	if sf.ReplyLanguage != "English" {
		t.Fatalf("reply language signal did not update form: %q", sf.ReplyLanguage)
	}
	a.saveSpace()
	waitForApp(t, a, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(bodies) > 0
	})
	mu.Lock()
	body := bodies[len(bodies)-1]
	mu.Unlock()
	if !strings.Contains(body, `"reply_language":"English"`) {
		t.Fatalf("saved space = %s, want reply_language", body)
	}
}
