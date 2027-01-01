package history

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/vst93/roost/internal/core"
)

// DSH (DeepSeek Harness) stores sessions as:
//
//	$DSH_HOME/sessions/<encoded-cwd>/<session-id>/session(.vN)?.jsonl(.zstd)?
//
// Newer generations add a version to the filename; the highest version in one
// session directory is the canonical log, with compressed preferred on a tie.
// A session file starts with a `session` header and then event records with
// `type`, `time` and `data`. Subagent sessions carry origin=subagent or a
// positive delegationDepth and are not listed as conversations.
const dshMaxSessionVersion = 4

var dshSessionPattern = regexp.MustCompile(`(?i)^session(?:\.v(\d+))?\.jsonl(?:\.zstd?)?$`)

type dshFileDescriptor struct {
	version    int
	compressed bool
}

func parseDSHSessionFileName(name string) (dshFileDescriptor, bool) {
	m := dshSessionPattern.FindStringSubmatch(name)
	if m == nil {
		return dshFileDescriptor{}, false
	}
	version := 0
	if m[1] != "" {
		n, err := strconv.Atoi(m[1])
		if err != nil || n < 0 {
			return dshFileDescriptor{}, false
		}
		version = n
	}
	return dshFileDescriptor{version: version, compressed: strings.HasSuffix(strings.ToLower(name), ".zstd") || strings.HasSuffix(strings.ToLower(name), ".zst")}, true
}

func dshHome() string {
	if v := strings.TrimSpace(os.Getenv("DSH_HOME")); v != "" {
		if expanded := expandHome(v); expanded != "" {
			return filepath.Clean(expanded)
		}
	}
	home := homeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".dsh")
}

func dshRoots() []string {
	home := dshHome()
	if home == "" {
		return nil
	}
	if filepath.Base(home) == "sessions" {
		return []string{home}
	}
	return []string{filepath.Join(home, "sessions")}
}

func dshSessionFile(path string) bool {
	_, ok := parseDSHSessionFileName(filepath.Base(path))
	return ok
}

// canonicalDSH picks the highest generation per session directory; on a tie
// the newer file wins, and compressed wins an exact mtime tie.
func canonicalDSH(files []historyCandidate) []historyCandidate {
	type best struct {
		file historyCandidate
		desc dshFileDescriptor
	}
	byDir := map[string]best{}
	for _, f := range files {
		desc, ok := parseDSHSessionFileName(filepath.Base(f.path))
		if !ok {
			continue
		}
		dir := filepath.Dir(f.path)
		cur, exists := byDir[dir]
		if !exists || desc.version > cur.desc.version ||
			desc.version == cur.desc.version && (f.mod.After(cur.file.mod) ||
				f.mod.Equal(cur.file.mod) && desc.compressed && !cur.desc.compressed) {
			byDir[dir] = best{file: f, desc: desc}
		}
	}
	out := make([]historyCandidate, 0, len(byDir))
	for _, b := range byDir {
		out = append(out, b.file)
	}
	return out
}

type dshHeader struct {
	Version         int
	ID              string
	Cwd             string
	Subagent        bool
	CreatedAtMillis int64
}

func parseDSHHeader(line []byte) (dshHeader, bool) {
	line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
	var row struct {
		Type            string  `json:"type"`
		Version         float64 `json:"version"`
		ID              string  `json:"id"`
		Cwd             string  `json:"cwd"`
		Origin          string  `json:"origin"`
		DelegationDepth float64 `json:"delegationDepth"`
		CreatedAt       float64 `json:"createdAt"`
	}
	if json.Unmarshal(line, &row) != nil || row.Type != "session" {
		return dshHeader{}, false
	}
	return dshHeader{
		Version:         int(row.Version),
		ID:              row.ID,
		Cwd:             row.Cwd,
		Subagent:        strings.EqualFold(row.Origin, "subagent") || row.DelegationDepth > 0,
		CreatedAtMillis: int64(row.CreatedAt),
	}, true
}

func readDSHHeader(path string) (dshHeader, bool) {
	f, err := openTranscript(path)
	if err != nil {
		return dshHeader{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(bufio.NewReader(f))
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

func dshAccept(_ context.Context, path string) bool {
	header, ok := readDSHHeader(path)
	if !ok {
		return false
	}
	return header.Version >= 0 && header.Version <= dshMaxSessionVersion && !header.Subagent
}

func dshHeaderCwd(path string) string {
	if h, ok := readDSHHeader(path); ok {
		return h.Cwd
	}
	return ""
}

// dshEncodedCwdBucket mirrors DSH's projectKey(cwd): separators collapse to a
// dash, other characters become ~XXXX UTF-16 units, and the bucket is wrapped
// in --…-- (truncated to 251 code units).
func dshEncodedCwdBucket(cwd string) string {
	if cwd == "" {
		return ""
	}
	var b strings.Builder
	separatorRun := false
	for _, unit := range utf16.Encode([]rune(cwd)) {
		ch := rune(unit)
		if ch == '/' || ch == '\\' || ch == ':' {
			if !separatorRun {
				b.WriteByte('-')
			}
			separatorRun = true
			continue
		}
		if ch != '~' && ((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '_' || ch == '-') {
			b.WriteRune(ch)
			separatorRun = false
			continue
		}
		fmt.Fprintf(&b, "~%04X", unit)
		separatorRun = false
	}
	slug := strings.TrimLeft(b.String(), "-")
	if slug == "" {
		slug = "root"
	}
	if len(slug) > 251 {
		slug = slug[:251]
	}
	return "--" + slug + "--"
}

func canonicalDSHLogInDir(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var files []historyCandidate
	for _, e := range entries {
		if e.IsDir() || !dshSessionFile(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		st, err := e.Info()
		if err != nil || st.IsDir() {
			continue
		}
		files = append(files, historyCandidate{path: path, mod: st.ModTime(), size: st.Size()})
	}
	if len(files) == 0 {
		return ""
	}
	chosen := canonicalDSH(files)
	if len(chosen) == 0 {
		return ""
	}
	return chosen[0].path
}

func newestDSHInBucket(root, cwd string) string {
	bucket := filepath.Join(root, dshEncodedCwdBucket(cwd))
	entries, err := os.ReadDir(bucket)
	if err != nil {
		return ""
	}
	var best string
	var bestMod time.Time
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := canonicalDSHLogInDir(filepath.Join(bucket, e.Name()))
		if path == "" {
			continue
		}
		st, err := os.Stat(path)
		if err != nil {
			continue
		}
		if best == "" || st.ModTime().After(bestMod) {
			best, bestMod = path, st.ModTime()
		}
	}
	return best
}

func resolveDSH(id, cwd string) string {
	roots := dshRoots()
	if id != "" {
		if cwd != "" {
			for _, root := range roots {
				if path := canonicalDSHLogInDir(filepath.Join(root, dshEncodedCwdBucket(cwd), id)); path != "" {
					return path
				}
			}
		}
		var best string
		var bestMod time.Time
		for _, root := range roots {
			entries, err := os.ReadDir(root)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() || e.Name() == dshEncodedCwdBucket(cwd) {
					continue
				}
				path := canonicalDSHLogInDir(filepath.Join(root, e.Name(), id))
				if path == "" {
					continue
				}
				st, err := os.Stat(path)
				if err != nil {
					continue
				}
				if best == "" || st.ModTime().After(bestMod) {
					best, bestMod = path, st.ModTime()
				}
			}
		}
		if best != "" {
			return best
		}
	}
	if cwd != "" {
		for _, root := range roots {
			if path := newestDSHInBucket(root, cwd); path != "" {
				return path
			}
		}
	}
	return ""
}

func savedDSH(_ string, row savedRow) (string, string, bool) {
	if row.Type != "session" || row.ID == "" {
		return "", "", false
	}
	if row.Version < 0 || row.Version > dshMaxSessionVersion || strings.EqualFold(row.Origin, "subagent") || row.DelegationDepth > 0 {
		return "", "", false
	}
	return row.ID, row.Cwd, true
}

// dshContentText flattens DSH's content: a string or text/output_text blocks
// (and input_text for user prompts).
func dshContentText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, item := range x {
			switch b := item.(type) {
			case string:
				parts = append(parts, b)
			case map[string]any:
				typ, _ := b["type"].(string)
				if (typ == "text" || typ == "output_text" || typ == "input_text") && b["text"] != nil {
					if s, ok := b["text"].(string); ok {
						parts = append(parts, s)
					}
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func dshRecordID(row, data map[string]any, fallback string) string {
	if id := firstNonEmptyString(jsonText(data["id"])); id != "" {
		return id
	}
	if msg, _ := data["message"].(map[string]any); msg != nil {
		if id := firstNonEmptyString(jsonText(msg["id"])); id != "" {
			return id
		}
	}
	if seq := jsonCount(row["seq"]); seq > 0 {
		return "dsh-seq-" + strconv.FormatInt(seq, 10)
	}
	return fallback
}

func mapDSH(row map[string]any, n int) []core.Event {
	typ, _ := row["type"].(string)
	if typ == "session" || typ == "session/title" {
		return nil
	}
	data, _ := row["data"].(map[string]any)
	if data == nil {
		return nil
	}
	id := dshRecordID(row, data, fmt.Sprintf("l%d", n))
	at := timestamp(row)
	if at.IsZero() {
		at = timestamp(data)
	}
	switch typ {
	case "user/message":
		if source, _ := data["source"].(map[string]any); source != nil {
			if kind, _ := source["kind"].(string); kind != "" && kind != "user" {
				return nil
			}
		}
		text := dshContentText(data["content"])
		atts := attachmentsFromContent(data["content"])
		if !hasTextOrAttachments(text, atts) {
			return nil
		}
		return []core.Event{{ID: id, Kind: core.EventMessage, Role: core.RoleUser, Text: text, At: at, Attachments: atts}}
	case "assistant/message":
		msg, _ := data["message"].(map[string]any)
		if msg == nil {
			return nil
		}
		var out []core.Event
		text := dshContentText(msg["content"])
		atts := attachmentsFromContent(msg["content"])
		if hasTextOrAttachments(text, atts) {
			event := core.Event{ID: id, Kind: core.EventMessage, Role: core.RoleAssistant, Text: text, At: at, Attachments: atts}
			if source, _ := msg["source"].(map[string]any); source != nil {
				event.Provider, _ = source["provider"].(string)
				event.Model, _ = source["model"].(string)
			}
			if usage, _ := data["usage"].(map[string]any); usage != nil {
				event.Tokens = dshUsageTokens(usage)
				if event.Tokens != nil {
					cost := usageReportedCost(data, msg, usage)
					event.Tokens.CostUSD, event.Tokens.CostEstimated = cost.USD, cost.Estimated
					priceTokens(DSH, event.Model, event.Provider, event.Tokens)
				}
			}
			out = append(out, event)
		}
		if errText := firstNonEmptyString(errorMessageText(data["error"]), errorMessageText(msg["error"])); errText != "" {
			out = append(out, historyError(id+"-error", errText, at))
		}
		return out
	case "step/end", "turn/end":
		reason, _ := data["reason"].(map[string]any)
		kind, _ := reason["kind"].(string)
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "error", "failed", "failure", "aborted", "cancelled":
			text := firstNonEmptyString(errorMessageText(reason["message"]), errorMessageText(reason["error"]), errorMessageText(reason["detail"]))
			if text == "" {
				text = kind
			}
			return []core.Event{historyError(id+"-error", text, at)}
		}
	case "error":
		text := firstNonEmptyString(errorMessageText(data["error"]), errorMessageText(data))
		if text != "" {
			return []core.Event{historyError(id, text, at)}
		}
	case "tool/call":
		callID, _ := data["callId"].(string)
		name, _ := data["name"].(string)
		if callID == "" || name == "" {
			return nil
		}
		input := jsonText(data["arguments"])
		event := historyTool(name, input)
		event.ID, event.At, event.ToolCallID = id, at, callID
		return []core.Event{event}
	case "tool/result":
		msg, _ := data["message"].(map[string]any)
		if msg == nil {
			return nil
		}
		callID, _ := msg["toolCallId"].(string)
		if callID == "" {
			return nil
		}
		failed, _ := msg["isError"].(bool)
		result := historyResult(id, callID, dshContentText(msg["content"]), at, failed)
		result.Attachments = attachmentsFromContent(msg["content"])
		return []core.Event{result}
	}
	return nil
}

func dshUsageTokens(usage map[string]any) *core.Tokens {
	in := firstPositiveCount(usage["inputTokens"], usage["input_tokens"])
	out := firstPositiveCount(usage["outputTokens"], usage["output_tokens"])
	cacheRead := firstPositiveCount(usage["cacheReadTokens"], usage["cachedInputTokens"], usage["cache_read_input_tokens"])
	cacheWrite := firstPositiveCount(usage["cacheWriteTokens"], usage["cache_creation_input_tokens"])
	reasoning := firstPositiveCount(usage["reasoningTokens"], usage["reasoning_tokens"], usage["reasoningOutputTokens"],
		usage["reasoning_output_tokens"], usage["reasoning"])
	if reasoning == 0 {
		reasoning = usageReasoning(usage)
	}
	return usageTokens(in, cacheRead, cacheWrite, out, reasoning)
}

func firstPositiveCount(vals ...any) int64 {
	for _, v := range vals {
		if n := jsonCount(v); n > 0 {
			return n
		}
	}
	return 0
}

func scanDSHMetadata(sc *bufio.Scanner) Metadata {
	var meta Metadata
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"assistant/message"`)) {
			continue
		}
		var row struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		if json.Unmarshal(line, &row) != nil || row.Type != "assistant/message" || row.Data == nil {
			continue
		}
		msg, _ := row.Data["message"].(map[string]any)
		if msg != nil {
			if source, _ := msg["source"].(map[string]any); source != nil {
				if model, _ := source["model"].(string); model != "" {
					meta.Model = model
				}
				if provider, _ := source["provider"].(string); provider != "" {
					meta.Provider = provider
				}
			}
		}
		if usage, _ := row.Data["usage"].(map[string]any); usage != nil {
			tokens := dshUsageTokens(usage)
			used := firstPositiveCount(usage["totalTokens"], usage["total_tokens"])
			if used == 0 && tokens != nil {
				used = int64(tokens.In + tokens.Out)
			}
			if tokens != nil {
				cost := usageReportedCost(row.Data, msg, usage)
				tokens.CostUSD, tokens.CostEstimated = cost.USD, cost.Estimated
			}
			meta.Tokens = tokens
			window := firstPositiveCount(usage["modelContextWindow"], usage["model_context_window"], usage["contextWindow"], usage["context_window"])
			if used > 0 && window > 0 {
				meta.Context = &core.ContextUsage{Used: used, Size: window}
			}
		}
	}
	return meta
}

// openingDSHTitle reads DSH's own session title (non-fallback preferred), then
// falls back to the first direct user prompt.
func openingDSHTitle(ctx context.Context, path string) string {
	f, err := openTranscript(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	return openingDSHTitleFrom(ctx, f)
}

// openingDSHTitleFrom is openingDSHTitle over an already-read prefix, so a
// remote listing can title a session without mirroring the whole file.
func openingDSHTitleFrom(ctx context.Context, r io.Reader) string {
	const limit = 512 << 10
	sc := bufio.NewScanner(io.LimitReader(r, limit))
	sc.Buffer(make([]byte, 0, 16<<10), 1<<20)
	var title, fallback string
	for sc.Scan() {
		if ctx.Err() != nil {
			return ""
		}
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"session/title"`)) && !bytes.Contains(line, []byte(`"user/message"`)) {
			continue
		}
		var row struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		if json.Unmarshal(line, &row) != nil || row.Data == nil {
			continue
		}
		switch row.Type {
		case "session/title":
			text, _ := row.Data["title"].(string)
			if strings.TrimSpace(text) == "" {
				continue
			}
			title = core.TrimTitle(strings.Join(strings.Fields(text), " "), questionTitleRunes)
			if source, _ := row.Data["source"].(map[string]any); source != nil {
				if kind, _ := source["kind"].(string); kind == "fallback" {
					if fallback == "" {
						fallback = title
					}
					title = ""
				}
			}
			if title != "" {
				return title
			}
		case "user/message":
			if source, _ := row.Data["source"].(map[string]any); source != nil {
				if kind, _ := source["kind"].(string); kind != "" && kind != "user" {
					continue
				}
			}
			if q := openingQuestionText(dshContentText(row.Data["content"])); q != "" {
				if fallback != "" {
					return fallback
				}
				return q
			}
		}
	}
	if title != "" {
		return title
	}
	return fallback
}
