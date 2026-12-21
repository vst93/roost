package relay

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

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
printf '%s %s %s\n' "$s" "$m" "$h" || exit 5
if [ "$s" -gt "$off" ]; then
  tail -c "+$((off+1))" "$p" || exit 6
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
	if len(fields) < 2 || len(fields) > 3 {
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
	if len(fields) == 3 {
		remotePrefix = fields[2]
	}
	if size > offset {
		if _, err := io.Copy(dst, rd); err != nil {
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
