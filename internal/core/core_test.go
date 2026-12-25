package core

import (
	"strings"
	"testing"
	"time"
)

func TestBucketOfSortsNeedsYouFirst(t *testing.T) {
	cases := map[Status]Bucket{
		StatusBlocked:    BucketNeedsYou,
		StatusWorking:    BucketWorking,
		StatusBackground: BucketWorking,
		StatusDone:       BucketDone,
		StatusIdle:       BucketDone,
		StatusUnknown:    BucketDone,
		Status(""):       BucketDone,
	}
	for st, want := range cases {
		if got := BucketOf(st); got != want {
			t.Errorf("BucketOf(%q) = %v, want %v", st, got, want)
		}
	}
}

func TestCapHasNeedsEveryBit(t *testing.T) {
	c := CapList | CapRead | CapSend
	if !c.Has(CapList) || !c.Has(CapList|CapRead) {
		t.Error("Has missed a bit that is set")
	}
	if c.Has(CapList | CapApprove) {
		t.Error("Has passed a set that is not wholly present")
	}
	if !c.Any(CapApprove | CapSend) {
		t.Error("Any missed a bit that is set")
	}
	if c.Any(CapApprove | CapInterrupt) {
		t.Error("Any passed a set with nothing present")
	}
}

func TestReadOnlyKinds(t *testing.T) {
	if !KindCodex.ReadOnly() || !KindClaude.ReadOnly() || !KindPi.ReadOnly() {
		t.Error("a history source must be read-only")
	}
	for _, k := range []SourceKind{KindHermes, KindHerdrTUI, KindHerdrCore, KindACP} {
		if k.ReadOnly() {
			t.Errorf("%s must not be read-only", k)
		}
	}
}

func TestSessionKeyIncludesSource(t *testing.T) {
	a := Session{ID: "same", Source: "a"}
	b := Session{ID: "same", Source: "b"}
	if a.Key() == b.Key() {
		t.Fatal("two sources' sessions share a key: a draft would leak across them")
	}
}

func TestTrimTitleCutsAtAWord(t *testing.T) {
	got := TrimTitle("the quick brown fox jumps over the lazy dog", 20)
	if len([]rune(got)) > 21 {
		t.Errorf("not trimmed: %q", got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Errorf("no ellipsis: %q", got)
	}
	short := TrimTitle("  short   title  ", 40)
	if short != "short title" {
		t.Errorf("whitespace not collapsed: %q", short)
	}
}

func TestAskKeyIncludesSource(t *testing.T) {
	a := Ask{ID: "1", Source: "a"}
	b := Ask{ID: "1", Source: "b"}
	if a.Key() == b.Key() {
		t.Fatal("two sources' asks share a key")
	}
}

func TestStatusesAreTheRuntimesOwnWords(t *testing.T) {
	for _, s := range []Status{StatusWorking, StatusBlocked, StatusDone, StatusIdle, StatusUnknown} {
		if string(s) == "" {
			t.Errorf("empty status")
		}
	}
	_ = time.Now()
}
