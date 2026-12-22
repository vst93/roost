package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func TestCacheRoundTripsSourcesTranscriptsAndTerminals(t *testing.T) {
	dir := t.TempDir()
	c := OpenCache(dir)
	sessions := []core.Session{{ID: "s1", Source: "remote", Title: "Remote", Status: core.StatusIdle, Updated: time.Unix(100, 0)}}
	events := []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "cached reply"}}
	if !c.PutSourceSessions("remote", "fp1", sessions) {
		t.Fatal("storing sessions did not change the cache")
	}
	if !c.PutTranscript("remote\x00s1", "fp1", events, true, "cursor-1") {
		t.Fatal("storing transcript did not change the cache")
	}
	if !c.PutTerminal("remote\x00s1\x00w1\x00t1\x00term1", "fp1", CacheTerminalEntry{
		Target: "s1", Workspace: "w1", Tab: "t1", Text: "$ echo hi", ANSI: "\x1b[32m$ echo hi\x1b[0m",
	}) {
		t.Fatal("storing terminal screen did not change the cache")
	}
	if !c.Dirty() {
		t.Fatal("cache changes did not mark it dirty")
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if c.Dirty() {
		t.Fatal("save left the cache dirty")
	}
	indexPath := filepath.Join(dir, "cache", "index.json")
	info, err := os.Stat(indexPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("cache index = %v, err %v; want private 0600 file", info, err)
	}
	records, err := filepath.Glob(filepath.Join(dir, "cache", "*.json"))
	if err != nil || len(records) != 4 {
		t.Fatalf("cache records = %v, err %v; want index plus 3 records", records, err)
	}
	for _, file := range records {
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("cache file %s = %v, err %v; want private 0600 file", file, info, err)
		}
	}

	reloaded := OpenCache(dir)
	if entry, ok := reloaded.SourceSessions("remote", "fp1"); !ok || len(entry.Sessions) != 1 || entry.Sessions[0].Title != "Remote" {
		t.Fatalf("reloaded sessions = %+v, ok=%v", entry, ok)
	}
	if _, ok := reloaded.SourceSessions("remote", "different"); ok {
		t.Fatal("a cache entry matched another connection's fingerprint")
	}
	if entry, ok := reloaded.Transcript("remote\x00s1", "fp1"); !ok || len(entry.Events) != 1 || entry.Events[0].Text != "cached reply" || !entry.More || entry.Cursor != "cursor-1" {
		t.Fatalf("reloaded transcript = %+v, ok=%v", entry, ok)
	}
	if entry, ok := reloaded.Terminal("remote\x00s1\x00w1\x00t1\x00term1", "fp1"); !ok || entry.Target != "s1" || entry.Text != "$ echo hi" || !strings.Contains(entry.ANSI, "\x1b[32m") {
		t.Fatalf("reloaded terminal = %+v, ok=%v", entry, ok)
	}
	if reloaded.PutTerminal("remote\x00s1\x00w1\x00t1\x00term1", "fp1", CacheTerminalEntry{
		Target: "s1", Workspace: "w1", Tab: "t1", Text: "$ echo hi", ANSI: "\x1b[32m$ echo hi\x1b[0m",
	}) {
		t.Fatal("an identical terminal screen marked the cache dirty")
	}
}

func TestCacheDiscardsCorruptFileAndOversizedEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache", "index.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := OpenCache(dir)
	if _, ok := c.SourceSessions("remote", "fp"); ok {
		t.Fatal("a corrupt cache returned sessions")
	}
	if !c.PutSourceSessions("remote", "fp", []core.Session{{ID: "s1"}}) {
		t.Fatal("a corrupt cache stayed unusable")
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if reopened := OpenCache(dir); reopened.recordCount(cacheKindSource) != 1 {
		t.Fatal("saving did not replace the corrupt cache")
	}

	// A transcript too large to fit the budget drops any older copy instead of
	// leaving stale rows to paint on reopen.
	c.PutTranscript("k", "fp", []core.Event{{ID: "ok", Kind: core.EventMessage, Text: "small"}}, false, "")
	if !c.PutTranscript("k", "fp", []core.Event{{ID: "huge", Kind: core.EventMessage, Text: strings.Repeat("x", cacheMaxTranscriptBytes+1)}}, false, "") {
		t.Fatal("storing an oversized transcript did not clear the old entry")
	}
	if _, ok := c.Transcript("k", "fp"); ok {
		t.Fatal("an oversized transcript left a stale cached copy")
	}
}

func TestCacheSaveTouchesOnlyChangedRecords(t *testing.T) {
	dir := t.TempDir()
	c := OpenCache(dir)
	c.PutTranscript("a", "fp", []core.Event{{ID: "a", Kind: core.EventMessage, Text: "alpha"}}, false, "")
	c.PutTranscript("b", "fp", []core.Event{{ID: "b", Kind: core.EventMessage, Text: "beta"}}, false, "")
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	indexData, err := os.ReadFile(c.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(indexData), "alpha") || strings.Contains(string(indexData), "beta") {
		t.Fatal("the cache index carries transcript payloads instead of only metadata")
	}
	aPath := c.recordPathLocked(cacheKindTranscript, "a")
	bPath := c.recordPathLocked(cacheKindTranscript, "b")
	aBefore, err := os.Stat(aPath)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	c.PutTranscript("b", "fp", []core.Event{{ID: "b", Kind: core.EventMessage, Text: "beta changed"}}, false, "")
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	aAfter, err := os.Stat(aPath)
	if err != nil {
		t.Fatal(err)
	}
	if !aAfter.ModTime().Equal(aBefore.ModTime()) {
		t.Fatal("saving one transcript rewrote another transcript's record")
	}
	if bAfter, err := os.Stat(bPath); err != nil || !bAfter.ModTime().After(aBefore.ModTime()) {
		t.Fatalf("changed transcript record was not rewritten: %v, err %v", bAfter, err)
	}
	reloaded := OpenCache(dir)
	if entry, ok := reloaded.Transcript("b", "fp"); !ok || len(entry.Events) != 1 || entry.Events[0].Text != "beta changed" {
		t.Fatalf("reloaded changed transcript = %+v, ok=%v", entry, ok)
	}
}

func TestCacheEvictsOldestTranscriptsAndTerminalScreens(t *testing.T) {
	c := OpenCache(t.TempDir())
	for i := 0; i < cacheMaxTranscripts+2; i++ {
		c.PutTranscript(string(rune('a'+i)), "fp", []core.Event{{ID: "e", Kind: core.EventMessage, Text: "x"}}, false, "")
	}
	if got := c.recordCount(cacheKindTranscript); got != cacheMaxTranscripts {
		t.Fatalf("transcripts = %d, want %d", got, cacheMaxTranscripts)
	}
	c2 := OpenCache(t.TempDir())
	for i := 0; i < cacheMaxTerminals+2; i++ {
		key := "term-" + string(rune('a'+i))
		c2.PutTerminal(key, "fp", CacheTerminalEntry{Text: key})
	}
	if got := c2.recordCount(cacheKindTerminal); got != cacheMaxTerminals {
		t.Fatalf("terminals = %d, want %d", got, cacheMaxTerminals)
	}
	c2.PutTerminal("s\x00id\x00w\x00t\x00term", "fp", CacheTerminalEntry{Text: "session"})
	c2.PutTerminal("s\x00id2\x00w\x00t\x00term", "fp", CacheTerminalEntry{Text: "other"})
	if !c2.DeleteTerminalsForSession("s\x00id\x00") {
		t.Fatal("DeleteTerminalsForSession did not find the session prefix")
	}
	if _, ok := c2.Terminal("s\x00id\x00w\x00t\x00term", "fp"); ok {
		t.Fatal("session terminal survived prefix deletion")
	}
	if _, ok := c2.Terminal("s\x00id2\x00w\x00t\x00term", "fp"); !ok {
		t.Fatal("another session's terminal was removed")
	}
	before := c2.recordCount(cacheKindTerminal)
	if !c2.DeleteTerminal("s\x00id2\x00w\x00t\x00term") || c2.recordCount(cacheKindTerminal) != before-1 {
		t.Fatal("DeleteTerminal did not remove the entry")
	}
}
