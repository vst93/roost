package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestGroupsIdentityMembershipRenameAndRestart(t *testing.T) {
	dir := t.TempDir()
	g := OpenGroups(dir)
	a := core.SessionKey{Source: "a", ID: "same"}
	b := core.SessionKey{Source: "b", ID: "same"}
	work, err := g.Create("  Work  ")
	if err != nil {
		t.Fatal(err)
	}
	later, err := g.Create("Later")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{work, later} {
		if err := g.Assign(id, a, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.Assign(work, a, true); err != nil {
		t.Fatal(err)
	}
	if len(g.All()[0].Members) != 1 || g.All()[0].Has(b) {
		t.Fatal("duplicate or cross-source membership")
	}
	if err := g.Assign(work, b, true); err != nil {
		t.Fatal(err)
	}
	if err := g.Rename(work, "Research"); err != nil {
		t.Fatal(err)
	}
	if got := g.All()[0]; got.ID != work || got.Name != "Research" || !got.Has(a) || !got.Has(b) {
		t.Fatal("rename changed identity", got)
	}
	snapshot := g.All()
	snapshot[0].Members[0] = core.SessionKey{}
	if !g.All()[0].Has(a) {
		t.Fatal("snapshot aliases store")
	}
	reloaded := OpenGroups(dir)
	if reloaded.Err() != nil || !reflect.DeepEqual(reloaded.All(), g.All()) {
		t.Fatal("restart lost groups")
	}
	if err := g.Assign(work, a, false); err != nil {
		t.Fatal(err)
	}
	if g.All()[0].Has(a) || !g.All()[1].Has(a) || !g.All()[0].Has(b) {
		t.Fatal("unassignment crossed group/source")
	}
	if err := g.Remove(work); err != nil {
		t.Fatal(err)
	}
	if len(g.All()) != 1 || g.All()[0].ID != later || !g.All()[0].Has(a) {
		t.Fatal("remove affected another group")
	}
}
func TestGroupsValidationAndSaveFailure(t *testing.T) {
	dir := t.TempDir()
	g := OpenGroups(dir)
	id, err := g.Create("Work")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "  ", "two\nlines", "null\x00name", strings.Repeat("长", 65)} {
		if _, err := g.Create(name); !errors.Is(err, ErrGroupName) {
			t.Errorf("bad name accepted: %q", name)
		}
	}
	if _, err := g.Create(" work "); !errors.Is(err, ErrGroupDuplicate) {
		t.Fatal("duplicate accepted", err)
	}
	if err := g.Rename("missing", "new"); !errors.Is(err, ErrGroupMissing) {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "groups.json")
	os.Remove(path)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	before := g.All()
	for _, op := range []func() error{
		func() error { return g.Rename(id, "Changed") }, func() error { return g.Assign(id, core.SessionKey{Source: "a", ID: "same"}, true) }, func() error { return g.Remove(id) }, func() error { _, err := g.Create("New"); return err },
	} {
		if op() == nil {
			t.Fatal("expected write failure")
		}
		if !reflect.DeepEqual(g.All(), before) {
			t.Fatal("failed write changed memory")
		}
	}
}
func TestGroupsCorruptionNeverOverwritten(t *testing.T) {
	for _, data := range []string{`not JSON`, `[{"id":"same","name":"One"},{"id":"same","name":"Two"}]`, `[{"id":"x","name":""}]`, `[{"id":"x","name":"Work","members":[{"Source":"A","ID":"same"},{"Source":"A","ID":"same"}]}]`} {
		dir := t.TempDir()
		path := filepath.Join(dir, "groups.json")
		os.WriteFile(path, []byte(data), 0600)
		g := OpenGroups(dir)
		if g.Err() == nil {
			t.Fatal("corrupt file accepted")
		}
		if _, err := g.Create("New"); err == nil {
			t.Fatal("corrupt file overwritten")
		}
		got, _ := os.ReadFile(path)
		if string(got) != data {
			t.Fatal("original content changed")
		}
	}
}
