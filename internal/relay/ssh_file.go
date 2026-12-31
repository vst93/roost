package relay

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

// ReadSSHFile reads a small remote file over the shared SSH connection. A
// leading ~/ expands to the remote home directory. Files over 256KB are
// rejected so a mistaken path cannot flood the client.
func ReadSSHFile(ctx context.Context, cfg SSHConfig, path string) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return nil, err
		}
		data, err := readSSHFileOnce(ctx, lease.client, path)
		if err == nil {
			lease.release()
			return data, nil
		}
		var exit *ssh.ExitError
		if !errors.As(err, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("%w: %s", fs.ErrNotExist, path)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: reading %s: %v", ErrSSHRemote, path, err)
	}
	return nil, fmt.Errorf("%w: reading %s", ErrSSHRemote, path)
}

const sshReadFileMax = 256 << 10

const sshReadFileScript = `p="$1"; case "$p" in "~/"*) p="$HOME/${p#\~/}";; esac; cat -- "$p"`

func sshReadFileCommand(path string) string {
	return "sh -c " + shellQuote(sshReadFileScript) + " sh " + shellQuote(path)
}

func readSSHFileOnce(ctx context.Context, client *ssh.Client, path string) ([]byte, error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()
	stdout, err := sess.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := sess.Start(sshReadFileCommand(path)); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(stdout, sshReadFileMax+1))
	if err != nil {
		_ = sess.Wait()
		return nil, err
	}
	if len(data) > sshReadFileMax {
		_ = sess.Wait()
		return nil, fmt.Errorf("file exceeds %d bytes", sshReadFileMax)
	}
	if err := sess.Wait(); err != nil {
		return nil, err
	}
	return data, nil
}

// FetchSSHFile streams a file from the far side over the shared SSH
// connection. offset is the number of bytes the caller already has: the
// returned size and mod describe the whole remote file, and only the bytes
// after offset are written to dst. A caller mirroring a session file therefore
// pays for the transcript once and then only for what the agent appended.
//
// The remote path is passed as a positional argument to sh, never spliced
// into the script, so a path with spaces or punctuation cannot inject a
// command. The script uses only POSIX tools and prints its metadata on the
// first line; the rest is the file bytes.
func FetchSSHFile(ctx context.Context, cfg SSHConfig, path string, offset int64, prefixHash string, dst io.Writer) (size, mod int64, remotePrefix string, err error) {
	return FetchSSHFileKnown(ctx, cfg, path, offset, prefixHash, -1, dst)
}

// FetchSSHFileKnown is FetchSSHFile with the mtime the caller last saw. When the
// far side still reports that same mtime and size, it answers from the metadata
// without hashing the whole prefix; a changed mtime or size hashes as before so
// a rewritten file is still caught.
func FetchSSHFileKnown(ctx context.Context, cfg SSHConfig, path string, offset int64, prefixHash string, knownMod int64, dst io.Writer) (size, mod int64, remotePrefix string, err error) {
	if offset < 0 {
		offset = 0
	}
	if offset == 0 {
		prefixHash = ""
	}
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return 0, 0, "", err
		}
		size, mod, remotePrefix, written, err := fetchSSHFileOnce(ctx, lease.client, path, offset, prefixHash, knownMod, dst)
		if err == nil {
			lease.release()
			return size, mod, remotePrefix, nil
		}
		var exit *ssh.ExitError
		if !written && !errors.As(err, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if errors.As(err, &exit) {
			switch exit.ExitStatus() {
			case 2:
				return 0, 0, "", fmt.Errorf("%w: %s", fs.ErrNotExist, path)
			case 3:
				return 0, 0, "", fmt.Errorf("%w: %s", fs.ErrPermission, path)
			}
		}
		if ctx.Err() != nil {
			return 0, 0, "", ctx.Err()
		}
		return 0, 0, "", fmt.Errorf("%w: reading %s: %v", ErrSSHRemote, path, err)
	}
	return 0, 0, "", fmt.Errorf("%w: reading %s", ErrSSHRemote, path)
}

// FetchSSHBranch reads the branch checked out in dir on the far side, walking
// up to the repository's .git directory (or following a worktree's gitdir
// pointer) the same way the local reader does. found is false when dir is not
// inside a repository or has no readable HEAD; that is an ordinary answer, not
// an error.
func FetchSSHBranch(ctx context.Context, cfg SSHConfig, dir string) (branch string, found bool, err error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", false, nil
	}
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return "", false, err
		}
		head, found, err := fetchSSHBranchOnce(ctx, lease.client, dir)
		if err == nil {
			lease.release()
			if !found {
				return "", false, nil
			}
			branch, ok := branchFromHead(head)
			return branch, ok, nil
		}
		var exit *ssh.ExitError
		if !errors.As(err, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if errors.As(err, &exit) && exit.ExitStatus() == 2 {
			return "", false, nil
		}
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", false, fmt.Errorf("%w: reading branch in %s: %v", ErrSSHRemote, dir, err)
	}
	return "", false, fmt.Errorf("%w: reading branch in %s", ErrSSHRemote, dir)
}

// sshBranchScript prints the contents of the repository HEAD found at or above
// dir. It uses only POSIX tools; dir is passed as a positional argument, never
// spliced into the script. Exit 2 means "no repository or no HEAD", which the
// caller reports as no branch rather than as a transport failure.
const sshBranchScript = `d="$1"
[ -n "$d" ] || exit 2
while :; do
  g="$d/.git"
  if [ -d "$g" ]; then
    h="$g/HEAD"
    [ -r "$h" ] || exit 2
    cat "$h" || exit 2
    exit 0
  fi
  if [ -f "$g" ]; then
    IFS= read -r line < "$g" || exit 2
    case "$line" in
      gitdir:*)
        gd=${line#gitdir:}
        gd=$(printf '%s' "$gd" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
        [ -n "$gd" ] || exit 2
        case "$gd" in
          /*) ;;
          *) gd="$d/$gd" ;;
        esac
        h="$gd/HEAD"
        [ -r "$h" ] || exit 2
        cat "$h" || exit 2
        exit 0
        ;;
    esac
    exit 2
  fi
  p=$(dirname "$d") || exit 2
  [ "$p" = "$d" ] && exit 2
  d="$p"
done`

func sshBranchCommand(dir string) string {
	return "sh -c " + shellQuote(sshBranchScript) + " sh " + shellQuote(dir)
}

func fetchSSHBranchOnce(ctx context.Context, client *ssh.Client, dir string) (head []byte, found bool, err error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, false, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()
	out, err := sess.Output(sshBranchCommand(dir))
	if err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 2 {
			return nil, false, nil
		}
		return nil, false, err
	}
	return out, true, nil
}

// branchFromHead turns a HEAD file's contents into the branch name, or a short
// commit hash for a detached HEAD.
func branchFromHead(data []byte) (string, bool) {
	ref := strings.TrimSpace(string(data))
	const prefix = "ref: refs/heads/"
	if !strings.HasPrefix(ref, prefix) {
		if strings.HasPrefix(ref, "ref: ") {
			return "", false
		}
		if len(ref) >= 7 {
			return ref[:7], true
		}
		return "", false
	}
	branch := strings.TrimPrefix(ref, prefix)
	return branch, branch != ""
}

const sshFileScript = `p="$1"; off="$2"; want="$3"; known="$4"
[ -f "$p" ] || exit 2
[ -r "$p" ] || exit 3
s=$(wc -c < "$p") || exit 4
m=$(stat -c %Y "$p" 2>/dev/null || stat -f %m "$p" 2>/dev/null || echo 0)
h="-"
if [ "$off" -gt 0 ] && [ -n "$want" ] && [ "$s" -ge "$off" ]; then
  if [ "$s" = "$off" ] && [ -n "$known" ] && [ "$known" != "-1" ] && [ "$m" = "$known" ]; then
    h="$want"
  elif command -v sha256sum >/dev/null 2>&1; then
    h=$(head -c "$off" "$p" | sha256sum | cut -d " " -f 1)
  elif command -v shasum >/dev/null 2>&1; then
    h=$(head -c "$off" "$p" | shasum -a 256 | cut -d " " -f 1)
  fi
fi
gz="-"
if command -v gzip >/dev/null 2>&1; then gz="gz"; fi
printf '%s %s %s %s\n' "$s" "$m" "$h" "$gz" || exit 5
if [ "$s" -gt "$off" ]; then
  if [ "$gz" = "gz" ]; then
    tail -c "+$((off+1))" "$p" | gzip -c || exit 6
  else
    tail -c "+$((off+1))" "$p" || exit 6
  fi
fi
exit 0`

func sshFileCommand(path string, offset int64, prefixHash string, knownMod int64) string {
	return "sh -c " + shellQuote(sshFileScript) + " sh " + shellQuote(path) + " " + strconv.FormatInt(offset, 10) + " " + shellQuote(prefixHash) + " " + strconv.FormatInt(knownMod, 10)
}

// shellQuote wraps a value in single quotes for a POSIX shell, escaping each
// embedded quote so the value stays one literal argument.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// fetchSSHFileOnce runs one file read on client. written reports whether body
// bytes reached dst, so a dead pooled connection may only be retried before the
// copy starts; retrying after a partial copy would duplicate data.
func fetchSSHFileOnce(ctx context.Context, client *ssh.Client, path string, offset int64, prefixHash string, knownMod int64, dst io.Writer) (size, mod int64, remotePrefix string, written bool, err error) {
	sess, err := client.NewSession()
	if err != nil {
		return 0, 0, "", false, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()

	stdout, err := sess.StdoutPipe()
	if err != nil {
		return 0, 0, "", false, err
	}
	if err := sess.Start(sshFileCommand(path, offset, prefixHash, knownMod)); err != nil {
		return 0, 0, "", false, err
	}
	rd := bufio.NewReaderSize(stdout, 32<<10)
	line, err := rd.ReadString('\n')
	if err != nil {
		if waitErr := sess.Wait(); waitErr != nil {
			return 0, 0, "", false, waitErr
		}
		return 0, 0, "", false, err
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || len(fields) > 4 {
		if waitErr := sess.Wait(); waitErr != nil {
			return 0, 0, "", false, waitErr
		}
		return 0, 0, "", false, fmt.Errorf("unexpected header %q", line)
	}
	size, err = strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		_ = sess.Wait()
		return 0, 0, "", false, fmt.Errorf("unexpected size %q", fields[0])
	}
	mod, err = strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		_ = sess.Wait()
		return 0, 0, "", false, fmt.Errorf("unexpected mtime %q", fields[1])
	}
	remotePrefix = "-"
	if len(fields) >= 3 {
		remotePrefix = fields[2]
	}
	compressed := false
	if len(fields) == 4 {
		switch fields[3] {
		case "gz":
			compressed = true
		case "-":
		default:
			_ = sess.Wait()
			return 0, 0, "", false, fmt.Errorf("unexpected header %q", line)
		}
	}
	if size > offset {
		var body io.Reader = rd
		var zr *gzip.Reader
		if compressed {
			zr, err = gzip.NewReader(rd)
			if err != nil {
				_ = sess.Wait()
				return 0, 0, remotePrefix, false, err
			}
			defer zr.Close()
			body = zr
		}
		if _, err := io.Copy(dst, body); err != nil {
			_ = sess.Wait()
			return 0, 0, remotePrefix, true, err
		}
		written = true
	} else if _, err := io.Copy(io.Discard, rd); err != nil {
		_ = sess.Wait()
		return 0, 0, remotePrefix, false, err
	}
	if err := sess.Wait(); err != nil {
		return 0, 0, remotePrefix, written, err
	}
	return size, mod, remotePrefix, written, nil
}

// FetchSSHFileTail reads the last maxBytes of a remote file together with the
// file's full size and mtime. It lets a remote pane read the metadata at the
// tail of its agent's session file without transferring a long transcript.
func FetchSSHFileTail(ctx context.Context, cfg SSHConfig, path string, maxBytes int64, dst io.Writer) (size, mod int64, err error) {
	if maxBytes <= 0 {
		maxBytes = 512 << 10
	}
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return 0, 0, err
		}
		size, mod, written, err := fetchSSHFileTailOnce(ctx, lease.client, path, maxBytes, dst)
		if err == nil {
			lease.release()
			return size, mod, nil
		}
		var exit *ssh.ExitError
		if !written && !errors.As(err, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if errors.As(err, &exit) {
			switch exit.ExitStatus() {
			case 2:
				return 0, 0, fmt.Errorf("%w: %s", fs.ErrNotExist, path)
			case 3:
				return 0, 0, fmt.Errorf("%w: %s", fs.ErrPermission, path)
			}
		}
		if ctx.Err() != nil {
			return 0, 0, ctx.Err()
		}
		return 0, 0, fmt.Errorf("%w: reading %s: %v", ErrSSHRemote, path, err)
	}
	return 0, 0, fmt.Errorf("%w: reading %s", ErrSSHRemote, path)
}

const sshFileTailScript = `p="$1"; n="$2"
[ -f "$p" ] || exit 2
[ -r "$p" ] || exit 3
s=$(wc -c < "$p") || exit 4
m=$(stat -c %Y "$p" 2>/dev/null || stat -f %m "$p" 2>/dev/null || echo 0)
gz="-"
if command -v gzip >/dev/null 2>&1; then gz="gz"; fi
printf '%s %s %s\n' "$s" "$m" "$gz" || exit 5
if [ "$s" -gt "$n" ]; then
  if [ "$gz" = "gz" ]; then
    tail -c "$n" "$p" | gzip -c || exit 6
  else
    tail -c "$n" "$p" || exit 6
  fi
elif [ "$s" -gt 0 ]; then
  if [ "$gz" = "gz" ]; then
    cat "$p" | gzip -c || exit 6
  else
    cat "$p" || exit 6
  fi
fi
exit 0`

func sshFileTailCommand(path string, maxBytes int64) string {
	return "sh -c " + shellQuote(sshFileTailScript) + " sh " + shellQuote(path) + " " + strconv.FormatInt(maxBytes, 10)
}

func fetchSSHFileTailOnce(ctx context.Context, client *ssh.Client, path string, maxBytes int64, dst io.Writer) (size, mod int64, written bool, err error) {
	sess, err := client.NewSession()
	if err != nil {
		return 0, 0, false, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()

	stdout, err := sess.StdoutPipe()
	if err != nil {
		return 0, 0, false, err
	}
	if err := sess.Start(sshFileTailCommand(path, maxBytes)); err != nil {
		return 0, 0, false, err
	}
	rd := bufio.NewReaderSize(stdout, 32<<10)
	line, err := rd.ReadString('\n')
	if err != nil {
		if waitErr := sess.Wait(); waitErr != nil {
			return 0, 0, false, waitErr
		}
		return 0, 0, false, err
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || len(fields) > 3 {
		if waitErr := sess.Wait(); waitErr != nil {
			return 0, 0, false, waitErr
		}
		return 0, 0, false, fmt.Errorf("unexpected header %q", line)
	}
	size, err = strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		_ = sess.Wait()
		return 0, 0, false, fmt.Errorf("unexpected size %q", fields[0])
	}
	mod, err = strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		_ = sess.Wait()
		return 0, 0, false, fmt.Errorf("unexpected mtime %q", fields[1])
	}
	compressed := false
	if len(fields) == 3 {
		switch fields[2] {
		case "gz":
			compressed = true
		case "-":
		default:
			_ = sess.Wait()
			return 0, 0, false, fmt.Errorf("unexpected header %q", line)
		}
	}
	body := io.Reader(rd)
	if compressed && size > 0 {
		zr, err := gzip.NewReader(rd)
		if err != nil {
			_ = sess.Wait()
			return 0, 0, false, err
		}
		defer zr.Close()
		body = zr
	}
	if _, err := io.Copy(dst, body); err != nil {
		_ = sess.Wait()
		return 0, 0, true, err
	}
	if err := sess.Wait(); err != nil {
		return 0, 0, true, err
	}
	return size, mod, false, nil
}

// ResolveSSHSessionFile finds the session file an agent on the far host keeps
// for an id or a working directory: herdr reports either a path or the agent's
// own session id, and a remote pane with only an id could not read its route,
// context or transcript without this. It runs one POSIX script and answers the
// newest matching file, or ok=false when none exists or the directory is not
// a repository-less ordinary answer.
func ResolveSSHSessionFile(ctx context.Context, cfg SSHConfig, agent, id, cwd string) (path string, ok bool, err error) {
	agent = strings.ToLower(strings.TrimSpace(agent))
	if agent == "" {
		return "", false, nil
	}
	script := sshResolveSessionScript
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return "", false, err
		}
		out, found, err := fetchSSHResolveOnce(ctx, lease.client, script, agent, id, cwd)
		if err == nil {
			lease.release()
			return out, found, nil
		}
		var exit *ssh.ExitError
		if !errors.As(err, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if errors.As(err, &exit) && exit.ExitStatus() == 2 {
			return "", false, nil
		}
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", false, fmt.Errorf("%w: resolving session %s: %v", ErrSSHRemote, id, err)
	}
	return "", false, fmt.Errorf("%w: resolving session %s", ErrSSHRemote, id)
}

const sshResolveSessionScript = `agent="$1"; id="$2"; cwd="$3"
newest() {
  for d in "$@"; do
    [ -d "$d" ] || continue
    find "$d" -name '*.jsonl' -type f 2>/dev/null | while IFS= read -r f; do
      printf '%s %s\n' "$(stat -c %Y "$f" 2>/dev/null || stat -f %m "$f" 2>/dev/null || echo 0)" "$f"
    done | sort -rn | head -n 1 | cut -d' ' -f2- | grep . && exit 0
  done
}
case "$agent" in
  claude|claude-code)
    root="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/projects"
    if [ -n "$id" ]; then
      for r in "$CLAUDE_CONFIG_DIR/projects" "$HOME/.claude/projects"; do
        [ -n "$r" ] || continue
        f=$(find "$r" -name "$id.jsonl" -type f 2>/dev/null | head -n 1)
        [ -n "$f" ] && { printf '%s\n' "$f"; exit 0; }
      done
    fi
    if [ -n "$cwd" ]; then
      slug=$(printf '%s' "$cwd" | tr -c 'A-Za-z0-9' '-' | sed 's/-$//')
      for r in "${CLAUDE_CONFIG_DIR:-$HOME/.claude}/projects" "$HOME/.claude/projects"; do
        [ -d "$r" ] || continue
        f=$(newest "$r/$slug" "$r")
        [ -n "$f" ] && { printf '%s\n' "$f"; exit 0; }
      done
    fi
    ;;
  pi|pi-coding-agent)
    root="${PI_CODING_AGENT_DIR:-$HOME/.pi/agent}/sessions"
    if [ -n "$id" ]; then
      for r in "$PI_CODING_AGENT_DIR/sessions" "$HOME/.pi/agent/sessions"; do
        [ -d "$r" ] || continue
        f=$(find "$r" -name "*$id*" -type f 2>/dev/null | head -n 1)
        [ -n "$f" ] && { printf '%s\n' "$f"; exit 0; }
      done
    fi
    if [ -n "$cwd" ]; then
      prefix="--$(printf '%s' "$cwd" | sed 's#^/##; s#[/:]#-#g')"
      for r in "${PI_CODING_AGENT_DIR:-$HOME/.pi/agent}/sessions" "$HOME/.pi/agent/sessions"; do
        [ -d "$r" ] || continue
        f=$(newest "$r/$prefix--" "$r/$prefix-"* "$r")
        [ -n "$f" ] && { printf '%s\n' "$f"; exit 0; }
      done
    fi
    ;;
  codex|openai-codex)
    home="${CODEX_HOME:-$HOME/.codex}"
    if [ -n "$id" ]; then
      f=$(find "$home/sessions" "$home/archived_sessions" -name "*$id*" -type f 2>/dev/null | head -n 1)
      [ -n "$f" ] && { printf '%s\n' "$f"; exit 0; }
    fi
    f=$(newest "$home/sessions" "$home/archived_sessions")
    [ -n "$f" ] && { printf '%s\n' "$f"; exit 0; }
    ;;
esac
exit 2`

func fetchSSHResolveOnce(ctx context.Context, client *ssh.Client, script, agent, id, cwd string) (string, bool, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", false, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()
	out, err := sess.Output("sh -c " + shellQuote(script) + " sh " + shellQuote(agent) + " " + shellQuote(id) + " " + shellQuote(cwd))
	if err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 2 {
			return "", false, nil
		}
		return "", false, err
	}
	path := strings.TrimSpace(string(out))
	if path == "" {
		return "", false, nil
	}
	return path, true, nil
}

// RunSSHCommand runs one POSIX shell command over the shared SSH connection
// and returns its stdout. It is used by the remote history lister, whose
// script only reads file metadata and prints paths.
func RunSSHCommand(ctx context.Context, cfg SSHConfig, command string) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return nil, err
		}
		out, err := runSSHCommandOnce(ctx, lease.client, command)
		if err == nil {
			lease.release()
			return out, nil
		}
		var exit *ssh.ExitError
		if !errors.As(err, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: remote command: %v", ErrSSHRemote, err)
	}
	return nil, fmt.Errorf("%w: remote command", ErrSSHRemote)
}

func runSSHCommandOnce(ctx context.Context, client *ssh.Client, command string) ([]byte, error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()
	stdout, err := sess.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := sess.Start(command); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(stdout, 4<<20))
	if err != nil {
		_ = sess.Wait()
		return nil, err
	}
	if len(data) >= 4<<20 {
		_ = sess.Wait()
		return nil, errors.New("command output exceeds 4 MiB")
	}
	if err := sess.Wait(); err != nil {
		return nil, err
	}
	return data, nil
}

// FetchSSHFileHead reads at most maxBytes from the beginning of a remote
// file, together with the file's full size and mtime. A remote history row
// only needs the head for its title and working directory; the whole
// transcript is mirrored lazily when the conversation is opened.
func FetchSSHFileHead(ctx context.Context, cfg SSHConfig, path string, maxBytes int64, dst io.Writer) (size, mod int64, err error) {
	if maxBytes <= 0 {
		maxBytes = 512 << 10
	}
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return 0, 0, err
		}
		size, mod, written, err := fetchSSHFileHeadOnce(ctx, lease.client, path, maxBytes, dst)
		if err == nil {
			lease.release()
			return size, mod, nil
		}
		var exit *ssh.ExitError
		if !written && !errors.As(err, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if errors.As(err, &exit) {
			switch exit.ExitStatus() {
			case 2:
				return 0, 0, fmt.Errorf("%w: %s", fs.ErrNotExist, path)
			case 3:
				return 0, 0, fmt.Errorf("%w: %s", fs.ErrPermission, path)
			}
		}
		if ctx.Err() != nil {
			return 0, 0, ctx.Err()
		}
		return 0, 0, fmt.Errorf("%w: reading %s: %v", ErrSSHRemote, path, err)
	}
	return 0, 0, fmt.Errorf("%w: reading %s", ErrSSHRemote, path)
}

const sshFileHeadScript = `p="$1"; n="$2"
[ -f "$p" ] || exit 2
[ -r "$p" ] || exit 3
s=$(wc -c < "$p") || exit 4
m=$(stat -c %Y "$p" 2>/dev/null || stat -f %m "$p" 2>/dev/null || echo 0)
gz="-"
if command -v gzip >/dev/null 2>&1; then gz="gz"; fi
printf '%s %s %s\n' "$s" "$m" "$gz" || exit 5
if [ "$s" -gt 0 ]; then
  if [ "$s" -gt "$n" ]; then
    if [ "$gz" = "gz" ]; then
      head -c "$n" "$p" | gzip -c || exit 6
    else
      head -c "$n" "$p" || exit 6
    fi
  else
    if [ "$gz" = "gz" ]; then
      cat "$p" | gzip -c || exit 6
    else
      cat "$p" || exit 6
    fi
  fi
fi
exit 0`

func sshFileHeadCommand(path string, maxBytes int64) string {
	return "sh -c " + shellQuote(sshFileHeadScript) + " sh " + shellQuote(path) + " " + strconv.FormatInt(maxBytes, 10)
}

func fetchSSHFileHeadOnce(ctx context.Context, client *ssh.Client, path string, maxBytes int64, dst io.Writer) (size, mod int64, written bool, err error) {
	sess, err := client.NewSession()
	if err != nil {
		return 0, 0, false, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()

	stdout, err := sess.StdoutPipe()
	if err != nil {
		return 0, 0, false, err
	}
	if err := sess.Start(sshFileHeadCommand(path, maxBytes)); err != nil {
		return 0, 0, false, err
	}
	rd := bufio.NewReaderSize(stdout, 32<<10)
	line, err := rd.ReadString('\n')
	if err != nil {
		if waitErr := sess.Wait(); waitErr != nil {
			return 0, 0, false, waitErr
		}
		return 0, 0, false, err
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || len(fields) > 3 {
		if waitErr := sess.Wait(); waitErr != nil {
			return 0, 0, false, waitErr
		}
		return 0, 0, false, fmt.Errorf("unexpected header %q", line)
	}
	size, err = strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		_ = sess.Wait()
		return 0, 0, false, fmt.Errorf("unexpected size %q", fields[0])
	}
	mod, err = strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		_ = sess.Wait()
		return 0, 0, false, fmt.Errorf("unexpected mtime %q", fields[1])
	}
	compressed := false
	if len(fields) == 3 {
		switch fields[2] {
		case "gz":
			compressed = true
		case "-":
		default:
			_ = sess.Wait()
			return 0, 0, false, fmt.Errorf("unexpected header %q", line)
		}
	}
	body := io.Reader(rd)
	if compressed && size > 0 {
		zr, err := gzip.NewReader(rd)
		if err != nil {
			_ = sess.Wait()
			return 0, 0, false, err
		}
		defer zr.Close()
		body = zr
	}
	if _, err := io.Copy(dst, body); err != nil {
		_ = sess.Wait()
		return 0, 0, true, err
	}
	if err := sess.Wait(); err != nil {
		return 0, 0, true, err
	}
	return size, mod, true, nil
}
