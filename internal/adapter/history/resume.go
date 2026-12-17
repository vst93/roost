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
		var row savedRow
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			continue
		}
		d := driverFor(a.cfg.Kind)
		if d == nil || d.saved == nil {
			continue
		}
		if id, cwd, ok := d.saved(path, row); ok && id != "" {
			s.Kind, s.ID = d.SourceKind, id
			if cwd != "" {
				s.Cwd = cwd
				return s, nil
			}
			if d.Kind != Claude || filepath.IsAbs(cwd) {
				return s, nil
			}
		}
	}
	if s.ID != "" {
		return s, nil
	}
	return adapter.SavedSession{}, &adapter.NoSession{ID: id, Err: scanner.Err()}
}

func savedPi(_ string, row savedRow) (string, string, bool) {
	if row.Type != "session" || row.ID == "" {
		return "", "", false
	}
	return row.ID, row.Cwd, true
}

func savedClaude(path string, row savedRow) (string, string, bool) {
	// Early mode records carry the ID but no working directory. Use the
	// transcript's filename to avoid picking a different ID.
	base := filepath.Base(path)
	if !sessionUUID.MatchString(row.SessionID) || base != row.SessionID+".jsonl" {
		return "", "", false
	}
	if filepath.IsAbs(row.Cwd) {
		return row.SessionID, row.Cwd, true
	}
	return row.SessionID, "", false
}
