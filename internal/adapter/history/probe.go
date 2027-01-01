package history

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
)

// MatchFile reports whether path is a transcript this agent driver handles.
// Remote listings use the same rule the local file walk does instead of
// guessing from an extension.
func MatchFile(kind Kind, path string) bool {
	d := driverFor(kind)
	return d != nil && d.file != nil && d.file(path)
}

// IsCompressedPath reports whether path is a compressed transcript archive.
func IsCompressedPath(path string) bool { return isCompressedTranscript(path) }

// ProbeFile builds a history row from the head and tail of a remote file. It
// runs the same metadata, title, cwd and filtering rules as List does, so an
// SSH-backed history source matches a local source without copying whole
// transcripts just to show its rows.
func ProbeFile(ctx context.Context, kind Kind, path string, mod time.Time, head, tail []byte) (core.Session, bool) {
	d := driverFor(kind)
	if d == nil {
		return core.Session{}, false
	}
	s := core.Session{
		ID:       path,
		Title:    filepath.Base(path),
		Status:   core.StatusUnknown,
		Updated:  mod,
		Agent:    d.ID,
		ReadOnly: true,
	}
	cwd := ""
	switch kind {
	case Codex:
		if !codexAcceptData(head) {
			return core.Session{}, false
		}
		cwd = codexHeaderCwdData(head)
	case DSH:
		header, ok := dshHeaderData(head)
		if !ok || header.Version < 0 || header.Version > dshMaxSessionVersion || header.Subagent {
			return core.Session{}, false
		}
		cwd = header.Cwd
	case Claude:
		// Claude stores subagent transcripts in a nested subagents directory.
		if strings.Contains(filepath.ToSlash(path), "/subagents/") {
			return core.Session{}, false
		}
	}
	if kind == Claude {
		s.Title = strings.TrimSuffix(filepath.Base(filepath.Dir(path)), "-") + " / " + s.Title
	}
	s.Cwd = cwd
	meta := ReadMetadataTail(kind, tail)
	s.Model, s.Provider = meta.Model, meta.Provider
	s.ContextUsage = meta.Context
	if meta.TokenUsage != nil {
		u := UsageFromMetadata(kind, meta)
		s.TokenUsage = &u
	}
	if meta.Reasoning.Raw != "" || meta.Reasoning.Level != "" {
		s.ThinkingEffort, s.ThinkingRaw = meta.Reasoning.Level, meta.Reasoning.Raw
	}
	a := New(Config{Kind: kind})
	title := ""
	if kind == DSH {
		title = openingDSHTitleFrom(ctx, bytes.NewReader(head))
	} else {
		title = a.openingQuestionFrom(ctx, bytes.NewReader(head))
	}
	if title != "" {
		s.Title = title
	}
	return s, true
}

func dshHeaderData(head []byte) (dshHeader, bool) {
	sc := bufio.NewScanner(bytes.NewReader(head))
	sc.Buffer(make([]byte, 0, 16<<10), 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		return parseDSHHeader(line)
	}
	return dshHeader{}, false
}

func codexHeaderLineData(head []byte) []byte {
	sc := bufio.NewScanner(bytes.NewReader(head))
	sc.Buffer(make([]byte, 0, 8<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(string(sc.Bytes()))
		if line == "" {
			continue
		}
		return []byte(line)
	}
	return nil
}

func codexHeaderCwdData(head []byte) string {
	line := codexHeaderLineData(head)
	if len(line) == 0 {
		return ""
	}
	var row struct {
		Type    string `json:"type"`
		Payload struct {
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &row) != nil || row.Type != "session_meta" {
		return ""
	}
	return row.Payload.Cwd
}

func codexAcceptData(head []byte) bool {
	line := codexHeaderLineData(head)
	if len(line) == 0 {
		return true
	}
	var row struct {
		Type    string         `json:"type"`
		Payload map[string]any `json:"payload"`
	}
	if json.Unmarshal(line, &row) != nil || row.Type != "session_meta" || row.Payload == nil {
		return true
	}
	if threadSource, _ := row.Payload["thread_source"].(string); threadSource != "" {
		switch strings.ToLower(strings.TrimSpace(threadSource)) {
		case "user":
			return true
		case "subagent", "guardian_review", "memory_consolidation":
			return false
		}
	}
	if tag := codexUnionTag(row.Payload["source"]); tag == "internal" || tag == "subagent" {
		return false
	}
	return true
}
