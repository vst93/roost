package history

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

var sessionUUID = regexp.MustCompile(`^[[:xdigit:]]{8}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{12}$`)

// SavedSession reads the agent's own resume metadata on demand. Listing or
// refreshing history doesn't need to open every transcript for this metadata.
func (a *Adapter) SavedSession(ctx context.Context, id string) (adapter.SavedSession, error) {
	path, err := filepath.Abs(id)
	if err != nil {
		return adapter.SavedSession{}, err
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return adapter.SavedSession{}, &adapter.NoSession{ID: id, Err: err}
	}
	f, err := os.Open(path)
	if err != nil {
		return adapter.SavedSession{}, err
	}
	defer f.Close()

	s := adapter.SavedSession{Path: path}
	scanner := bufio.NewScanner(io.LimitReader(f, 8<<20))
	scanner.Buffer(make([]byte, 0, 32<<10), 8<<20)
	for range 64 {
		if err := ctx.Err(); err != nil {
			return adapter.SavedSession{}, err
		}
		if !scanner.Scan() {
			break
		}
		var row struct {
			Type, ID, SessionID, Cwd string
			Payload                  struct {
				ID        string `json:"id"`
				SessionID string `json:"session_id"`
				Cwd       string `json:"cwd"`
			}
		}
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			continue
		}
		switch a.cfg.Kind {
		case Pi:
			if row.Type == "session" && row.ID != "" {
				s.Kind, s.ID, s.Cwd = core.KindPi, row.ID, row.Cwd
				return s, nil
			}
		case Codex:
			if row.Type != "session_meta" {
				continue
			}
			id := row.Payload.ID
			if id == "" {
				id = row.Payload.SessionID
			}
			if sessionUUID.MatchString(id) {
				s.Kind, s.ID, s.Cwd = core.KindCodex, id, row.Payload.Cwd
				return s, nil
			}
		case Claude:
			// Early mode records carry the ID but no working directory. Use
			// the transcript's filename to avoid picking a different ID.
			base := filepath.Base(path)
			if sessionUUID.MatchString(row.SessionID) && base == row.SessionID+".jsonl" {
				s.Kind, s.ID = core.KindClaude, row.SessionID
				if filepath.IsAbs(row.Cwd) {
					s.Cwd = row.Cwd
					return s, nil
				}
			}
		}
	}
	if s.ID != "" {
		return s, nil
	}
	return adapter.SavedSession{}, &adapter.NoSession{ID: id, Err: scanner.Err()}
}
