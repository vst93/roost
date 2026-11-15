package hub

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// TokenEnv is the environment variable consulted after the explicit flags.
const TokenEnv = "ROOST_TOKEN"

// tokenRelPath is where a generated token lives, relative to the user config
// dir (~/.config on Linux, ~/Library/Application Support on macOS, %AppData% on
// Windows — os.UserConfigDir decides).
const tokenRelPath = "roost/token"

// Token is a resolved bearer token plus a human-readable note about where it
// came from. The note never contains the token itself: it is printed to stderr
// at startup so the operator can find or rotate it, and logs get shared.
type Token struct {
	Value  string
	Source string // e.g. "--token", "file /home/u/.config/roost/token", "env ROOST_TOKEN"
	Path   string // token file path, when the token came from (or went to) a file
	// Generated is true when this run created the file.
	Generated bool
}

// ResolveToken implements the documented precedence:
//
//	--token  >  --token-file  >  $ROOST_TOKEN  >  ~/.config/roost/token
//
// The last step reuses an existing non-empty file (so a restart does not
// invalidate paired clients) and otherwise generates 32 random bytes and writes
// them with 0600 inside a 0700 directory.
func ResolveToken(explicit, filePath string) (Token, error) {
	if explicit != "" {
		return Token{Value: explicit, Source: "--token"}, nil
	}
	if filePath != "" {
		path, err := expandPath(filePath)
		if err != nil {
			return Token{}, err
		}
		value, err := readTokenFile(path)
		if err != nil {
			return Token{}, fmt.Errorf("token file: %w", err)
		}
		return Token{Value: value, Source: "file " + path, Path: path}, nil
	}
	if env := strings.TrimSpace(os.Getenv(TokenEnv)); env != "" {
		return Token{Value: env, Source: "env " + TokenEnv}, nil
	}

	path, err := DefaultTokenPath()
	if err != nil {
		return Token{}, err
	}
	if value, err := readTokenFile(path); err == nil {
		return Token{Value: value, Source: "file " + path, Path: path}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Token{}, err
	}

	value, err := NewToken()
	if err != nil {
		return Token{}, err
	}
	if err := WriteTokenFile(path, value); err != nil {
		return Token{}, err
	}
	return Token{Value: value, Source: "generated file " + path, Path: path, Generated: true}, nil
}

// DefaultTokenPath is ~/.config/roost/token (via os.UserConfigDir).
func DefaultTokenPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate config dir: %w", err)
	}
	return filepath.Join(dir, filepath.FromSlash(tokenRelPath)), nil
}

func expandPath(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("expand %q: %w", path, err)
		}
		path = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("expand %q: %w", path, err)
	}
	return abs, nil
}

// readTokenFile reads a token, trimming the trailing newline an editor adds.
func readTokenFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return value, nil
}

// PermWarning reports a token file that is readable by someone else. It is a
// warning, not an error: refusing to start over a chmod would be worse than
// saying so out loud.
func PermWarning(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Sprintf("%s has mode %04o; want 0600 (chmod 600 %s)", path, info.Mode().Perm(), path)
	}
	return ""
}

// WriteTokenFile is exported because `serve` wires it into a rotation hook
// (Options.PersistToken): a rotated token has to survive a restart, otherwise
// every client would be re-paired for nothing.
func WriteTokenFile(path, value string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create token dir %s: %w", dir, err)
	}
	// MkdirAll does not fix an existing directory's mode.
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("chmod token dir %s: %w", dir, err)
	}
	// Write-then-rename so a reader never sees a half-written token.
	tmp, err := os.CreateTemp(dir, ".token-*")
	if err != nil {
		return fmt.Errorf("create token file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod token file: %w", err)
	}
	if _, err := tmp.WriteString(value + "\n"); err != nil {
		tmp.Close()
		return fmt.Errorf("write token file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("install token file %s: %w", path, err)
	}
	return nil
}

// NewToken returns 32 random bytes as hex (64 chars). It is exported because a
// rotation mints the replacement inside the hub and only then hands it to the
// persistence hook.
func NewToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
