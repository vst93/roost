package app

import (
	"errors"
	"reflect"
	"testing"

	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

func TestPaletteProgressAppendSelectionAndStopIsolation(t *testing.T) {
	a := searchScopeTestApp(t)
	a.openPalette()
	a.palette.query.Set("recent")
	a.setPaletteScope("", true)
	a.palette.metadataOnly.Set(false)
	a.palette.searching = true
	a.palette.choice = 1
	seq, cl := a.palette.seq, a.client
	localCount := len(a.palette.hits)
	selected := a.palette.hits[1].key()
	a.appendPaletteSearch(cl, seq, "", client.SearchUpdate{Source: "B", Completed: 1, Total: 2, Hits: []core.SearchHit{{Session: "B\x00recent", Event: "4"}}})
	if len(a.palette.hits) != localCount+1 || !a.palette.searching || a.palette.completed != 1 || a.palette.hits[a.palette.choice].key() != selected {
		t.Fatal("first source waits or moves selection")
	}
	a.appendPaletteSearch(cl, seq, "", client.SearchUpdate{Source: "A", Completed: 2, Total: 2, Hits: []core.SearchHit{{Session: "A\x00recent", Event: "4"}, {Session: "B\x00recent", Event: "4"}}, Err: errors.New("source failed")})
	if len(a.palette.hits) != localCount+2 || a.palette.err == nil {
		t.Fatal("incremental dedupe/partial failure")
	}
	called := false
	a.palette.cancel = func() { called = true }
	before := append([]paletteHit(nil), a.palette.hits...)
	a.stopPaletteSearch()
	if !called || a.palette.searching || !a.palette.stopped || a.palette.seq <= seq || !reflect.DeepEqual(before, a.palette.hits) {
		t.Fatal("stop dropped results or did not cancel")
	}
	a.appendPaletteSearch(cl, seq, "", client.SearchUpdate{Source: "A", Hits: []core.SearchHit{{Session: "A\x00recent", Event: "10"}}})
	a.finishPaletteSearch(cl, seq, "", nil, nil)
	if !a.palette.stopped || !reflect.DeepEqual(before, a.palette.hits) {
		t.Fatal("late completion changed stopped intent")
	}
	a.setPaletteScope("B", true)
	if a.palette.stopped || a.palette.err != nil || a.palette.completed != 0 {
		t.Fatal("new scope retained old progress")
	}
}
