package relay

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUploadSSHFileUsesOwnerOnlyTempDirAndPrunesOldFiles(t *testing.T) {
	f := newSSHFixture(t, "tester", "pw", nil)
	f.withHome(t)
	f.runShell = true
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	cfg := f.config("password")
	cfg.Password = "pw"

	dir := filepath.Join(root, "roost-uploads-"+itoa(os.Getuid()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "roost-old.txt")
	if err := os.WriteFile(old, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}

	path, err := UploadSSHFile(t.Context(), cfg, `../../evil name.png`, []byte("png-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Base(path)
	if base != "evil-name.png" {
		t.Fatalf("uploaded name = %q", base)
	}
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		t.Fatalf("uploaded path = %q, want under %q", path, dir)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "png-bytes" {
		t.Fatalf("stored = %q err=%v", got, err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode err=%v", err)
	}
	if st, err := os.Stat(filepath.Dir(path)); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("staged subdir mode err=%v", err)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode err=%v", err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("yesterday's upload was kept: %v", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
