package herdrtui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// A nested herdr copies through OSC 52, and the runtime forwards that to its
// foreground client only, so a client attached through the control stream has
// to ask for the text. The question it asks is addressed in the runtime's own
// rows: the viewport's first row is added to the row the client drew.
func TestSelectionReadAddsTheViewportTop(t *testing.T) {
	type read struct {
		anchor, cursor map[string]any
	}
	reads := make(chan read, 1)
	sock := fakeHerdrSocket(t, func(method string, raw json.RawMessage) any {
		switch method {
		case "pane.get":
			return map[string]any{"type": "pane_info", "pane": map[string]any{
				"pane_id": "w1:p1",
				"scroll": map[string]any{
					"offset_from_bottom":     2,
					"max_offset_from_bottom": 10,
					"viewport_rows":          30,
				},
			}}
		case "pane.selection.read":
			var p struct {
				Anchor map[string]any `json:"anchor"`
				Cursor map[string]any `json:"cursor"`
			}
			_ = json.Unmarshal(raw, &p)
			reads <- read{p.Anchor, p.Cursor}
			return map[string]any{"type": "pane_selection", "pane_id": "w1:p1", "text": "nested"}
		}
		return nil
	})
	a := New(Config{Socket: sock, SourceID: "tui"})
	t.Cleanup(func() { _ = a.Close() })
	s := core.Session{ID: "w1:p1"}
	text, err := a.ReadTerminalSelection(context.Background(), s, 1, 2, 3, 6)
	if err != nil {
		t.Fatalf("read selection: %v", err)
	}
	if text != "nested" {
		t.Errorf("text = %q, want the runtime's answer", text)
	}
	got := <-reads
	// The pane is scrolled two rows back from the bottom of a ten-row
	// scrollback, so its first visible row is buffer row eight.
	if got.anchor["row"] != float64(9) || got.anchor["col"] != float64(2) {
		t.Errorf("anchor = %v, want row 9 col 2", got.anchor)
	}
	if got.cursor["row"] != float64(11) || got.cursor["col"] != float64(6) {
		t.Errorf("cursor = %v, want row 11 col 6", got.cursor)
	}
}

// unknownMethodSocket answers every request with herdr's unknown_method error,
// which is what a runtime that predates a method sends.
func unknownMethodSocket(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rd := bufio.NewReader(c)
				line, err := rd.ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID     string `json:"id"`
					Method string `json:"method"`
				}
				if json.Unmarshal(line, &req) != nil {
					return
				}
				out, _ := json.Marshal(map[string]any{
					"id": req.ID, "error": map[string]any{"code": "unknown_method", "message": req.Method},
				})
				c.Write(append(out, '\n'))
			}(c)
		}
	}()
	return path
}

// A runtime without the method says so rather than reporting an empty copy.
func TestSelectionReadReportsUnsupported(t *testing.T) {
	sock := unknownMethodSocket(t)
	a := New(Config{Socket: sock, SourceID: "tui"})
	t.Cleanup(func() { _ = a.Close() })
	_, err := a.ReadTerminalSelection(context.Background(), core.Session{ID: "w1:p1"}, 0, 0, 0, 4)
	var unsupported *adapter.Unsupported
	if !errors.As(err, &unsupported) {
		t.Fatalf("err = %v, want Unsupported", err)
	}
}

// A pane whose foreground program is a multiplexer is named so the client can
// tell that its copies will never arrive on their own.
func TestForegroundProgramNamesTheProcess(t *testing.T) {
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		if method == "pane.process_info" {
			return map[string]any{"type": "pane_process_info", "process_info": map[string]any{
				"pane_id": "w1:p1",
				"foreground_processes": []map[string]any{
					{"pid": 7, "name": "herdr", "argv": []string{"/usr/bin/herdr"}, "cmdline": "/usr/bin/herdr"},
				},
			}}
		}
		return nil
	})
	a := New(Config{Socket: sock, SourceID: "tui"})
	t.Cleanup(func() { _ = a.Close() })
	got, err := a.ForegroundProgram(context.Background(), core.Session{ID: "w1:p1"})
	if err != nil {
		t.Fatalf("foreground program: %v", err)
	}
	if got != "herdr" {
		t.Errorf("program = %q, want herdr", got)
	}
}

// A runtime too old to report the foreground process answers nothing, which
// leaves the pane an ordinary one.
func TestForegroundProgramIsEmptyWithoutTheMethod(t *testing.T) {
	sock := unknownMethodSocket(t)
	a := New(Config{Socket: sock, SourceID: "tui"})
	t.Cleanup(func() { _ = a.Close() })
	got, err := a.ForegroundProgram(context.Background(), core.Session{ID: "w1:p1"})
	if err != nil || got != "" {
		t.Fatalf("program = %q, err = %v, want an empty answer and no error", got, err)
	}
}
