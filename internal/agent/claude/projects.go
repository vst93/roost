package claude

// projects/ is where Claude Code's CLI (2.x) writes one file per session:
//
//	projects/<slug>/<sessionId>.jsonl
//
// The slug is the working directory with its separators flattened
// ("-home-tar-workspace-roost"), which is a presentation detail roost never
// decodes: the file is found by its session id, and the cwd comes from the
// record's own "cwd" field. That is also why a session listed from
// history.jsonl becomes readable here: both sides key on the same uuid.
//
// The walk is bounded on purpose. A machine may have thousands of project
// directories, and List must stay one pass with no cache: roost reads what it
// can see and skips a directory it cannot open, rather than failing the whole
// listing over one unreadable tree.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	projectsSubdir = "projects"

	// maxProjectDirs / maxProjectFiles bound one walk. They are far above any
	// real ~/.claude (hundreds of files) and only exist so a pathological tree
	// cannot turn one List into minutes of I/O.
	maxProjectDirs  = 512
	maxProjectFiles = 4096
)

// Where a session file was found. These are also the Session.Source words, and
// the order they are joined in (joinSources) is fixed so "history+projects"
// reads the same way every run.
const (
	sourceTranscripts = "transcript"
	sourceProjects    = "projects"
)

// sessionFile is one jsonl file roost may read a session from.
type sessionFile struct {
	id   string    // session id (the file name without .jsonl)
	path string    // absolute path to the file
	kind string    // sourceTranscripts or sourceProjects
	mod  time.Time // file mtime: the ordering key before anything is parsed
}

// forEachSessionFile enumerates every session file without decoding anything:
// transcripts/*.jsonl first, then projects/<slug>/*.jsonl one level down.
// Cancellation and the caps stop the walk; nothing else is fatal.
func (a *Adapter) forEachSessionFile(ctx context.Context, fn func(sessionFile)) {
	files, dirs := 0, 0

	if entries, err := os.ReadDir(a.transcripts); err == nil {
		for _, e := range entries {
			if files >= maxProjectFiles {
				return
			}
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			id := strings.TrimSuffix(e.Name(), ".jsonl")
			if !safeID(id) {
				continue // a name roost could never read back: not a session
			}
			info, err := e.Info()
			if err != nil {
				continue // vanished between ReadDir and Info
			}
			fn(sessionFile{id: id, path: filepath.Join(a.transcripts, e.Name()), kind: sourceTranscripts, mod: info.ModTime()})
			files++
		}
	}

	slugs, err := os.ReadDir(a.projects)
	if err != nil {
		return // no projects/ on this machine: not an error
	}
	for _, slug := range slugs {
		if err := ctx.Err(); err != nil {
			return
		}
		if !slug.IsDir() || dirs >= maxProjectDirs || files >= maxProjectFiles {
			continue
		}
		dirs++
		dir := filepath.Join(a.projects, slug.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // unreadable tree: the rest of the listing still shows
		}
		for _, e := range entries {
			if files >= maxProjectFiles {
				return
			}
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			id := strings.TrimSuffix(e.Name(), ".jsonl")
			if !safeID(id) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			fn(sessionFile{id: id, path: filepath.Join(dir, e.Name()), kind: sourceProjects, mod: info.ModTime()})
			files++
		}
	}
}

// sessionFiles is forEachSessionFile collected, one entry per id: when both a
// transcripts/ file and a projects/ file exist for one session (Claude Code
// moved the same uuid between the two layouts), the newest file wins.
func (a *Adapter) sessionFiles(ctx context.Context) []sessionFile {
	byID := make(map[string]sessionFile)
	a.forEachSessionFile(ctx, func(f sessionFile) {
		if prev, ok := byID[f.id]; ok {
			// transcripts/ wins a tie: it is the layout roost has read longest,
			// and a file with the same bytes does not change the rendering.
			if f.mod.After(prev.mod) {
				byID[f.id] = f
			}
			return
		}
		byID[f.id] = f
	})
	out := make([]sessionFile, 0, len(byID))
	for _, f := range byID {
		out = append(out, f)
	}
	return out
}

// resolve finds one session id's file. The id is checked with safeID first: it
// comes from the wire, so the read must never leave the two trees roost owns.
func (a *Adapter) resolve(id string) (sessionFile, bool) {
	if !safeID(id) {
		return sessionFile{}, false
	}
	if info, err := os.Stat(filepath.Join(a.transcripts, id+".jsonl")); err == nil && !info.IsDir() {
		return sessionFile{id: id, path: filepath.Join(a.transcripts, id+".jsonl"), kind: sourceTranscripts, mod: info.ModTime()}, true
	}
	// projects/<slug>/<id>.jsonl, one level down, without decoding the slug.
	slugs, err := os.ReadDir(a.projects)
	if err != nil {
		return sessionFile{}, false
	}
	for i, slug := range slugs {
		if i >= maxProjectDirs {
			break
		}
		if !slug.IsDir() {
			continue
		}
		path := filepath.Join(a.projects, slug.Name(), id+".jsonl")
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		return sessionFile{id: id, path: path, kind: sourceProjects, mod: info.ModTime()}, true
	}
	return sessionFile{}, false
}

// joinSources renders the places a row was seen in a fixed order. The zero case
// cannot happen (every row comes from somewhere) and would join to "".
func joinSources(labels ...string) string {
	seen := make(map[string]bool, len(labels))
	for _, l := range labels {
		if l == "" {
			continue
		}
		// Split an already-joined value so merging twice is idempotent.
		for _, part := range strings.Split(l, "+") {
			seen[part] = true
		}
	}
	out := make([]string, 0, len(seen))
	for _, l := range []string{"history", sourceTranscripts, sourceProjects} {
		if seen[l] {
			out = append(out, l)
		}
	}
	return strings.Join(out, "+")
}
