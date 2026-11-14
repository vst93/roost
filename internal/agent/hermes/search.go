package hermes

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// DefaultSearchLimit matches the CLI default.
const DefaultSearchLimit = 50

// messages_fts is an FTS5 external-content index over messages
// (content='messages_fts_src', content_rowid='id'), so rowid joins back to
// messages.id. Verified against Hermes 0.23.1 for the columns
// content/tool_name/tool_calls.
//
// Column indexes for snippet(): 0=content, 1=tool_name, 2=tool_calls. An
// assistant row can match on the tool_calls column with an empty content, so
// the first non-empty snippet across those columns is used.
const ftsSearchSQL = `
SELECT m.id, m.session_id, m.role,
       COALESCE(
         NULLIF(snippet(messages_fts, 0, '', '', '…', 12), ''),
         NULLIF(snippet(messages_fts, 2, '', '', '…', 12), ''),
         NULLIF(snippet(messages_fts, 1, '', '', '…', 12), ''),
         ''),
       m.timestamp
FROM messages_fts
JOIN messages m ON m.id = messages_fts.rowid
WHERE messages_fts MATCH ? AND m.active = 1
ORDER BY m.id DESC
LIMIT ?`

// Fallback for stores without a usable FTS index (or for query strings FTS5
// rejects as malformed). instr() is a literal match, so no escaping is needed.
const likeSearchSQL = `
SELECT id, session_id, role,
       CASE WHEN instr(COALESCE(content, ''), ?) > 0
            THEN substr(content, MAX(1, instr(content, ?) - 60), 200)
            ELSE substr(COALESCE(tool_calls, ''), MAX(1, instr(tool_calls, ?) - 60), 200)
       END,
       timestamp
FROM messages
WHERE (instr(COALESCE(content, ''), ?) > 0 OR instr(COALESCE(tool_calls, ''), ?) > 0)
  AND active = 1
ORDER BY id DESC
LIMIT ?`

// Search implements agent.Adapter. It prefers messages_fts and degrades to a
// literal scan when the index is absent or the query is not valid FTS syntax.
func (a *Adapter) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	if query == "" {
		return []proto.SearchHit{}, nil
	}
	limit := opt.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if a.hasFTS {
		hits, err := a.searchFTS(ctx, query, limit)
		if err == nil {
			return hits, nil
		}
		// Malformed FTS query (or a broken index): fall through to LIKE. Any
		// other DB failure is real and should surface.
		if !isFTSSyntaxError(err) {
			return nil, err
		}
	}
	return a.searchLike(ctx, query, limit)
}

func (a *Adapter) searchFTS(ctx context.Context, query string, limit int) ([]proto.SearchHit, error) {
	rows, err := a.db.QueryContext(ctx, ftsSearchSQL, query, limit)
	if err != nil {
		return nil, fmt.Errorf("hermes: search (fts): %w", err)
	}
	defer rows.Close()
	return scanHits(rows)
}

func (a *Adapter) searchLike(ctx context.Context, query string, limit int) ([]proto.SearchHit, error) {
	rows, err := a.db.QueryContext(ctx, likeSearchSQL, query, query, query, query, query, limit)
	if err != nil {
		return nil, fmt.Errorf("hermes: search (like): %w", err)
	}
	defer rows.Close()
	return scanHits(rows)
}

func scanHits(rows *sql.Rows) ([]proto.SearchHit, error) {
	out := make([]proto.SearchHit, 0, 16)
	for rows.Next() {
		var (
			h         proto.SearchHit
			snippet   sql.NullString
			timestamp float64
		)
		if err := rows.Scan(&h.MessageID, &h.SessionID, &h.Role, &snippet, &timestamp); err != nil {
			return nil, fmt.Errorf("hermes: search: scan: %w", err)
		}
		h.Snippet = nullString(snippet)
		h.Timestamp = floatToTime(timestamp)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("hermes: search: %w", err)
	}
	return out, nil
}

// isFTSSyntaxError reports whether err is SQLite/FTS5 rejecting the query text
// (as opposed to a real I/O or schema failure).
func isFTSSyntaxError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, needle := range []string{"fts5: syntax error", "malformed MATCH", "unable to use function MATCH", "no such table: messages_fts"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}
