//go:build live

package herdrtui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveSendReachesAPane is the write half of the herdr acceptance, and it
// works only in a workspace it creates itself.
//
// A pane is the person's live terminal, so this test never touches one it did
// not make: it opens a workspace, sends a line into the shell pane that
// workspace started with, reads it back, and closes the workspace in every
// path, including failure.
func TestLiveSendReachesAPane(t *testing.T) {
	sock := os.Getenv("HERDR_LIVE_SOCKET")
	if sock == "" {
		sock = Discover()
	}
	if _, err := os.Stat(sock); err != nil {
		t.Skipf("no herdr socket at %s", sock)
	}
	a := New(Config{Socket: sock, SourceID: "tui"})
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	p, err := a.rpc()
	if err != nil {
		t.Fatalf("rpc: %v", err)
	}

	// A workspace of our own, named so a person looking at their TUI knows
	// where it came from.
	var created struct {
		Workspace struct {
			WorkspaceID string `json:"workspace_id"`
		} `json:"workspace"`
		RootPane struct {
			PaneID string `json:"pane_id"`
		} `json:"root_pane"`
	}
	if err := p.call(ctx, "workspace.create", map[string]any{"name": "roost send probe"}, &created); err != nil {
		t.Fatalf("workspace.create: %v", err)
	}
	ws, pane := created.Workspace.WorkspaceID, created.RootPane.PaneID
	if ws == "" || pane == "" {
		t.Fatalf("create answered workspace=%q pane=%q", ws, pane)
	}
	t.Logf("opened %s with pane %s", ws, pane)
	// Whatever happens next, the workspace does not outlive the test.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := p.call(ctx, "workspace.close", map[string]any{"workspace_id": ws}, nil); err != nil {
			t.Errorf("closing %s: %v — it was left open", ws, err)
		} else {
			t.Logf("closed %s", ws)
		}
	}()

	// Send a line into the shell pane: text and its Enter, in one call.
	const marker = "ROOST_SEND_PROBE_OK"
	if err := a.sendKeys(ctx, pane, "echo "+marker, "Enter"); err != nil {
		t.Fatalf("sendKeys: %v", err)
	}
	t.Log("sent the line")

	// Read it back off the same pane.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var read struct {
			Read struct {
				Text string `json:"text"`
			} `json:"read"`
		}
		if err := p.call(ctx, "pane.read", map[string]any{"pane_id": pane, "source": "recent"}, &read); err != nil {
			t.Fatalf("pane.read: %v", err)
		}
		// The echo is visible twice: the line typed, and its output.
		if strings.Count(read.Read.Text, marker) >= 2 {
			t.Logf("the marker came back %d times: the text reached the pane and ran",
				strings.Count(read.Read.Text, marker))
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Error("the marker never appeared in the pane after sending it")
}

// TestLiveSendToAShellPaneNeedsNoAgent is the defect this test was written for:
// `agent.send_keys` addresses an agent, and a pane running a shell has none, so
// a keystroke path built on it fails for the most ordinary pane there is.
func TestLiveSendToAShellPaneNeedsNoAgent(t *testing.T) {
	sock := os.Getenv("HERDR_LIVE_SOCKET")
	if sock == "" {
		sock = Discover()
	}
	if _, err := os.Stat(sock); err != nil {
		t.Skipf("no herdr socket at %s", sock)
	}
	a := New(Config{Socket: sock, SourceID: "tui"})
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	p, err := a.rpc()
	if err != nil {
		t.Fatalf("rpc: %v", err)
	}

	var created struct {
		Workspace struct {
			WorkspaceID string `json:"workspace_id"`
		} `json:"workspace"`
		RootPane struct {
			PaneID string `json:"pane_id"`
		} `json:"root_pane"`
	}
	if err := p.call(ctx, "workspace.create", map[string]any{"name": "roost keys probe"}, &created); err != nil {
		t.Fatalf("workspace.create: %v", err)
	}
	ws, pane := created.Workspace.WorkspaceID, created.RootPane.PaneID
	if ws == "" || pane == "" {
		t.Fatalf("create answered workspace=%q pane=%q", ws, pane)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := p.call(ctx, "workspace.close", map[string]any{"workspace_id": ws}, nil); err != nil {
			t.Errorf("closing %s: %v — it was left open", ws, err)
		}
	}()

	// A plain shell pane is not an agent, and the runtime says so.
	err = p.call(ctx, "agent.send_keys", map[string]any{"target": pane, "keys": []string{"Enter"}}, nil)
	if err == nil {
		t.Log("this runtime now accepts agent.send_keys on a shell pane")
		return
	}
	if !strings.Contains(err.Error(), "agent_not_found") {
		t.Fatalf("agent.send_keys on a shell pane: %v", err)
	}
	t.Logf("agent.send_keys refuses a shell pane (%v), which is why the keystroke path uses pane.send_input", err)

	// And the path roost actually uses works on it.
	if err := a.sendKeys(ctx, pane, "", "Enter"); err != nil {
		t.Errorf("pane.send_input with keys only: %v", err)
	} else {
		t.Log("pane.send_input takes keys on the same pane")
	}
}
