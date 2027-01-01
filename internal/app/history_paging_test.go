package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

func TestRemoteHistoryLoadMoreRowLoadsNextPage(t *testing.T) {
	all := make([]core.Session, 31)
	for i := range all {
		all[i] = core.Session{
			ID:       fmt.Sprintf("/remote/s%02d.jsonl", i),
			Title:    fmt.Sprintf("Saved conversation %02d", 30-i),
			Agent:    "pi",
			ReadOnly: true,
			Updated:  time.Unix(int64(1000-i), 0),
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/history/list" {
			http.NotFound(w, r)
			return
		}
		page := all
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if limit, err := strconv.Atoi(raw); err == nil && limit > 0 && len(page) > limit {
				page = page[:limit]
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sessions": page, "total": len(all)})
	}))
	defer srv.Close()

	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	a.settings.Update(func(s *store.Settings) {
		s.Sources = []core.Source{{ID: "edge", Kind: core.KindHermes, Name: "Edge", Remote: true, Transport: "relay-http", Addr: srv.URL, ConnectionID: "c1"}}
	})
	a.setInventory(inventoryHistory)
	srcID := core.SourceID("remote-history-c1")
	waitForApp(t, a, func() bool { return len(a.client.SessionsOf(srcID)) == 30 })

	tt := ui.NewTester(a.View, 1240, 3000)
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, i18n.S("history.loadMore"))
	if !ok || btn.Disabled {
		t.Fatalf("load more button missing or disabled: %v", tt.Texts())
	}
	if err := tt.Click(i18n.S("history.loadMore")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool { return len(a.client.SessionsOf(srcID)) == 31 })
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, i18n.S("history.loadMore")); ok {
		t.Fatalf("load more button stayed after the last page: %v", tt.Texts())
	}
	if !tt.HasText("Saved conversation 00") {
		t.Fatalf("oldest conversation did not appear after load more: %v", tt.Texts())
	}
}
