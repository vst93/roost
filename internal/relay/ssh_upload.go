package relay

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"
)

// sshUploadScript writes the attachment to a per-user temporary directory on
// the far host: owner-only directory and file, a unique name that keeps the
// original extension, and a cleanup of yesterday's uploads on every write. The
// filename arrives as a positional argument, never spliced into the script.
const sshUploadScript = `set -e
umask 077
mode="$2"
if [ "$mode" = "gz" ] && ! command -v gzip >/dev/null 2>&1; then exit 9; fi
base="${TMPDIR:-/tmp}"
case "$base" in /*) ;; *) base="/tmp" ;; esac
d="$base/roost-uploads-$(id -u)"
[ -L "$d" ] && exit 4
mkdir -p "$d" 2>/dev/null || exit 4
[ -d "$d" ] && [ ! -L "$d" ] || exit 4
owner=$(stat -c %u "$d" 2>/dev/null || stat -f %u "$d" 2>/dev/null || echo "")
uid=$(id -u)
[ -n "$owner" ] && [ "$owner" = "$uid" ] || exit 4
chmod 700 "$d" 2>/dev/null || exit 4
find "$d" -mindepth 1 -maxdepth 1 -name 'roost-*' -mtime +0 -exec rm -rf {} + 2>/dev/null || true
name=$(printf '%s' "$1" | tr -c 'A-Za-z0-9._-' '-' | sed 's/^[.-]*//')
[ -n "$name" ] || name=attachment
sub=$(mktemp -d "$d/roost-XXXXXX") || exit 5
trap 'rm -rf "$sub"' EXIT HUP INT TERM
final="$sub/$name"
if [ "$mode" = "gz" ]; then
  gzip -dc > "$final" || exit 6
else
  cat > "$final" || exit 6
fi
chmod 600 "$final" || exit 7
trap - EXIT HUP INT TERM
abs=$(cd "$sub" && pwd) || exit 8
printf '%s/%s\n' "$abs" "$name"
`

const (
	sshUploadGzipThreshold = 4 << 10
	sshUploadNoGzipStatus  = 9
)

// sshUploadPayload gzips data when it is large enough and the result is
// meaningfully smaller, so small or incompressible attachments still travel
// as plaintext. The far side decompresses it only when gzip is available.
func sshUploadPayload(data []byte) ([]byte, bool) {
	if len(data) < sshUploadGzipThreshold {
		return data, false
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		return data, false
	}
	if err := zw.Close(); err != nil {
		return data, false
	}
	if int64(buf.Len())*10 >= int64(len(data))*9 {
		return data, false
	}
	return buf.Bytes(), true
}

func sshUploadCommand(name, mode string) string {
	return "sh -c " + shellQuote(sshUploadScript) + " roost-upload " + shellQuote(name) + " " + shellQuote(mode)
}

// UploadSSHFile stages one attachment on the remote SSH host and returns the
// path there. It is the SSH half of remote uploads; Roost's relay has its own
// HTTP endpoint because there is no shell to borrow.
func UploadSSHFile(ctx context.Context, cfg SSHConfig, name string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("empty attachment")
	}
	name = safeUploadName(name)
	plainCommand := sshUploadCommand(name, "-")
	command := plainCommand
	payload := data
	if compressed, ok := sshUploadPayload(data); ok {
		command = sshUploadCommand(name, "gz")
		payload = compressed
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		lease, reused, err := sshPool.acquire(ctx, cfg)
		if err != nil {
			return "", err
		}
		path, err := uploadSSHFileOnce(ctx, lease.client, command, payload)
		if err == nil {
			lease.release()
			return path, nil
		}
		lastErr = err
		var exit *ssh.ExitError
		if command != plainCommand && errors.As(err, &exit) && exit.ExitStatus() == sshUploadNoGzipStatus {
			lease.release()
			command = plainCommand
			payload = data
			attempt--
			continue
		}
		if !errors.As(err, &exit) && reused && ctx.Err() == nil {
			lease.evict()
			continue
		}
		lease.release()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.As(err, &exit) {
			return "", fmt.Errorf("%w: uploading %s (exit %d)", ErrSSHRemote, name, exit.ExitStatus())
		}
		return "", fmt.Errorf("%w: uploading %s: %v", ErrSSHRemote, name, err)
	}
	return "", fmt.Errorf("%w: uploading %s: %v", ErrSSHRemote, name, lastErr)
}

func uploadSSHFileOnce(ctx context.Context, client *ssh.Client, command string, data []byte) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()
	sess.Stdin = bytes.NewReader(data)
	out, err := sess.Output(command)
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(string(out))
	if path == "" {
		return "", errors.New("remote upload returned no path")
	}
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("remote upload returned a relative path %q", path)
	}
	return path, nil
}
