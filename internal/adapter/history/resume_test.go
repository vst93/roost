package history

import (
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestSavedSessionUsesNativeMetadata(t *testing.T) {
	const uuid = "01a1a587-19e0-7452-9593-323db642c877"
	dir := t.TempDir()
	for _, tc := range []struct {
		kind Kind
		want core.SourceKind
		file string
		rows string
	}{
		{Pi, core.KindPi, "pi.jsonl", `{"type":"session","id":"` + uuid + `","cwd":"/tmp/project"}`},
		{Codex, core.KindCodex, "rollout.jsonl", `{"type":"session_meta","payload":{"id":"` + uuid + `","cwd":"/tmp/project"}}`},
		{Claude, core.KindClaude, uuid + ".jsonl", `{"type":"mode","sessionId":"` + uuid + `"}` + "\n" +
			`{"type":"user","sessionId":"` + uuid + `","cwd":"/tmp/project"}`},
		{DSH, core.KindDSH, "session.jsonl", `{"type":"session","version":4,"id":"` + uuid + `","cwd":"/tmp/project"}`},
	} {
		path := filepath.Join(dir, tc.file)
		write(t, path, tc.rows+"\n")
		got, err := New(Config{Kind: tc.kind}).SavedSession(t.Context(), path)
		if err != nil || got.Kind != tc.want || got.Path != path || got.ID != uuid || got.Cwd != "/tmp/project" {
			t.Errorf("%s: resume metadata = %+v, %v", tc.want, got, err)
		}
	}
	path := filepath.Join(dir, "malformed.jsonl")
	write(t, path, `{"type":"session_meta","payload":{"id":"--last"}}`)
	if _, err := New(Config{Kind: Codex}).SavedSession(t.Context(), path); err == nil {
		t.Fatal("invalid saved ID could open a different session")
	}
}
