package relay

import (
	"strings"
	"testing"

	"github.com/vst93/roost/internal/tasks"
)

func TestParseSSHWorktreeSections(t *testing.T) {
	out := "\x01ROOT\x01\x00/repo\x00" +
		"\x01BRANCH\x01\x00main\x00" +
		"\x01HEAD\x01\x00abc\x00" +
		"\x01NUMSTAT\x01\x001\t2\tmain.go\x00" +
		"\x01NAME\x01\x00M\x00main.go\x00" +
		"\x01OTHERS\x01\x00new.txt\x00" +
		"\x01END\x01"
	got := parseSSHWorktree([]byte(out))
	if !got.Git || got.Root != "/repo" || got.Branch != "main" || len(got.Files) != 2 {
		t.Fatalf("parsed = %+v", got)
	}
	if f := got.Files[0]; f.Path != "main.go" || f.Status != "M" || f.Additions != 1 || f.Deletions != 2 {
		t.Errorf("main.go = %+v", f)
	}
	if f := got.Files[1]; f.Path != "new.txt" || f.Status != "A" {
		t.Errorf("new.txt = %+v", f)
	}
}

func TestSafeWorktreeRelPath(t *testing.T) {
	for _, ok := range []string{"main.go", "a/b/c.txt"} {
		if !safeWorktreeRelPath(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "../x", "/abs", "a/../../b"} {
		if safeWorktreeRelPath(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestWorktreeChangeRoundTripShape(t *testing.T) {
	files, truncated := tasks.ParseWorktreeChanges("3\t1\tmain.go\x00", "M\x00main.go\x00", "", nil)
	if truncated || len(files) != 1 || files[0].Additions != 3 {
		t.Fatalf("files=%+v truncated=%v", files, truncated)
	}
	if !strings.Contains(tasks.UntrackedPatch("a.txt", []byte("x\ny\n")), "+x\n+y") {
		t.Fatal("untracked patch missing lines")
	}
}
