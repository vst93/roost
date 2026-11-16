package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/codex"
	"github.com/vst93/roost/internal/hub"
)

// Keep the real capability declaration and record any attempted dispatch.
// Adding CapSend back must break both the advertised bit and the 501 guard.
type countedCodex struct {
	*codex.Adapter
	sends int
}

func (a *countedCodex) Send(context.Context, agent.SendRequest) (*agent.SendResult, error) {
	a.sends++
	return &agent.SendResult{}, nil
}

func TestCodexReadOnlyHub(t *testing.T) {
	a, err := codex.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Capabilities(); got != agent.CapList|agent.CapRead|agent.CapExpand {
		t.Errorf("codex capabilities = %s, want list,read,expand only", got)
	}
	if _, ok := any(a).(agent.Sender); ok {
		t.Error("Codex must not expose a Send method")
	}
	counted := &countedCodex{Adapter: a}
	b, _ := servedBackend(context.Background(), counted)
	s, err := hub.New(b, hub.Options{Token: "test", PrimaryName: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer test")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	t.Run("send false", func(t *testing.T) {
		w := request(http.MethodGet, "/api/v1/agents", "")
		var body struct {
			Agents []struct {
				Name string `json:"name"`
				Send *bool  `json:"send"`
			} `json:"agents"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || len(body.Agents) != 1 || body.Agents[0].Name != "codex" || body.Agents[0].Send == nil || *body.Agents[0].Send {
			t.Fatalf("read-only capability: %d %s", w.Code, w.Body)
		}
	})
	for _, path := range []string{"/api/v1/sessions", "/api/v1/sessions/existing/send"} {
		t.Run(path, func(t *testing.T) {
			w := request(http.MethodPost, path, `{"text":"hello"}`)
			if w.Code != http.StatusNotImplemented {
				t.Errorf("want 501, got %d %s", w.Code, w.Body)
			}
			if counted.sends != 0 {
				t.Errorf("read-only adapter called %d times", counted.sends)
			}
		})
	}
}

func TestCodexLocalSendRefused(t *testing.T) {
	// Open needs a sessions directory; use its parent as the temporary Codex home.
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	if err := os.Mkdir(filepath.Join(dir, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, target := range [][]string{{"--new"}, {"--id", "existing"}} {
		args := append([]string{"send", "--agent", "codex", "--text", "hello"}, target...)
		err := Run(args)
		if err == nil || !strings.Contains(err.Error(), "does not support send") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}
