package history

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The agent stores are found the way the agents themselves find them: an
// explicit environment override first, then the standard home location.
// macOS and Linux share the ~/.claude, ~/.codex, ~/.pi and ~/.dsh layout;
// Windows uses the profile folder os.UserHomeDir returns, which is where
// Claude Code and the other CLIs keep their session stores.

func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" {
		return homeDir()
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home := homeDir(); home != "" {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func absoluteDirOverride(env, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(env)); v != "" {
		v = expandHome(v)
		if filepath.IsAbs(v) {
			return filepath.Clean(v)
		}
	}
	return fallback
}

func uniqueDirs(dirs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		dir = filepath.Clean(dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, dir)
	}
	return out
}

func claudeConfigDirs() []string {
	var dirs []string
	if v := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); v != "" {
		v = expandHome(v)
		if filepath.IsAbs(v) {
			dirs = append(dirs, filepath.Clean(v))
		}
	}
	if home := homeDir(); home != "" {
		dirs = append(dirs, filepath.Join(home, ".claude"))
	}
	return uniqueDirs(dirs)
}

func claudeRoots() []string {
	var roots []string
	for _, dir := range claudeConfigDirs() {
		if filepath.Base(dir) == "projects" {
			roots = append(roots, dir)
		} else {
			roots = append(roots, filepath.Join(dir, "projects"))
		}
	}
	return uniqueDirs(roots)
}

func codexRoots() []string {
	home := homeDir()
	def := ""
	if home != "" {
		def = filepath.Join(home, ".codex")
	}
	var homes []string
	if v := strings.TrimSpace(os.Getenv("CODEX_HOME")); v != "" {
		v = expandHome(v)
		if filepath.IsAbs(v) {
			homes = append(homes, filepath.Clean(v))
		}
	}
	if def != "" {
		homes = append(homes, def)
	}
	var roots []string
	for _, dir := range uniqueDirs(homes) {
		base := filepath.Base(dir)
		home := dir
		if base == "sessions" || base == "archived_sessions" {
			home = filepath.Dir(dir)
			roots = append(roots, dir)
		}
		roots = append(roots, filepath.Join(home, "sessions"), filepath.Join(home, "archived_sessions"))
	}
	return uniqueDirs(roots)
}

func piRoots() []string {
	dir := piAgentDir()
	if dir == "" {
		return nil
	}
	if filepath.Base(dir) == "sessions" {
		return []string{filepath.Clean(dir)}
	}
	return []string{filepath.Clean(filepath.Join(dir, "sessions"))}
}

// claudeProjectSlug matches Claude Code's project bucket name: every character
// that is not ASCII alphanumeric becomes a dash, with case preserved. The
// previous slash/dot/colon-only replacement missed underscores, spaces and
// other punctuation that Linux paths commonly carry.
func claudeProjectSlug(cwd string) string {
	cwd = strings.ReplaceAll(cwd, `\`, "/")
	if len(cwd) > 1 {
		cwd = strings.TrimRight(cwd, "/")
	}
	var b strings.Builder
	for _, r := range cwd {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// piProjectPrefix is Pi's session bucket prefix: `--` + the cwd without its
// leading separator, with separators and colons turned into dashes. The bucket
// itself appends `--`. The old `--` + full slug produced three leading dashes
// and never matched a real bucket on any platform.
func piProjectPrefix(cwd string) string {
	cwd = strings.ReplaceAll(cwd, `\`, "/")
	if len(cwd) > 1 {
		cwd = strings.TrimRight(cwd, "/")
	}
	cwd = strings.TrimLeft(cwd, "/")
	r := strings.NewReplacer("/", "-", `\`, "-", ":", "-")
	return "--" + r.Replace(cwd)
}

func claudeBucketMatches(name, encoded string) bool {
	if name == encoded {
		return true
	}
	const maxLen = 200
	return len(encoded) > maxLen && strings.HasPrefix(name, encoded[:maxLen]+"-")
}

// sameDirectory reports whether two working-directory strings name the same
// directory. The agent's own session header may carry Windows backslashes or
// a different drive/segment case than the pane's foreground_cwd, and comparing
// the raw strings made the resolver miss the session and fall back to a
// terminal screen.
func sameDirectory(a, b string) bool {
	normalize := func(p string) string {
		p = strings.TrimSpace(p)
		if p == "" {
			return ""
		}
		p = strings.ReplaceAll(p, `\`, "/")
		if len(p) > 1 {
			p = strings.TrimRight(p, "/")
		}
		if len(p) >= 2 && p[1] == ':' {
			p = strings.ToUpper(p[:1]) + p[1:]
		}
		return p
	}
	a, b = normalize(a), normalize(b)
	if a == "" || b == "" {
		return a == b
	}
	if runtime.GOOS == "windows" || looksLikeWindowsPath(a) || looksLikeWindowsPath(b) {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func looksLikeWindowsPath(p string) bool {
	return len(p) >= 2 && p[1] == ':'
}
