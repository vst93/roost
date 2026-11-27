// Command local-observe measures adapter behavior against private Unix fixtures.
// It never discovers or connects to a user's runtime. Exit 1 means a safety
// expectation was violated; this is a reproduction tool, not a passing test.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/core"
)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}
type fixture struct {
	path    string
	ln      net.Listener
	mu      sync.Mutex
	methods []string
	conns   []net.Conn
	wg      sync.WaitGroup
}

func serve(dir, name string, reply func(request) (any, bool)) *fixture {
	f := &fixture{path: filepath.Join(dir, name+".sock")}
	var err error
	f.ln, err = net.Listen("unix", f.path)
	if err != nil {
		panic(err)
	}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		for {
			c, e := f.ln.Accept()
			if e != nil {
				return
			}
			f.mu.Lock()
			f.conns = append(f.conns, c)
			f.mu.Unlock()
			f.wg.Add(1)
			go func() {
				defer f.wg.Done()
				defer c.Close()
				rd := bufio.NewScanner(c)
				for rd.Scan() {
					var r request
					if json.Unmarshal(rd.Bytes(), &r) != nil {
						return
					}
					f.mu.Lock()
					f.methods = append(f.methods, r.Method)
					f.mu.Unlock()
					result, ok := reply(r)
					if !ok {
						return
					}
					if json.NewEncoder(c).Encode(map[string]any{"id": r.ID, "result": result}) != nil {
						return
					}
				}
			}()
		}
	}()
	return f
}
func (f *fixture) close() {
	f.ln.Close()
	f.mu.Lock()
	for _, c := range f.conns {
		c.Close()
	}
	f.mu.Unlock()
	f.wg.Wait()
}
func (f *fixture) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.methods...)
}
func tuiList() any {
	return map[string]any{"agents": []map[string]any{{"pane_id": "p-test", "workspace_id": "w-isolated"}}}
}
func readResult(tui bool) any {
	if tui {
		return map[string]any{"read": map[string]any{"pane_id": "p-test", "text": "ISOLATED SCREEN"}}
	}
	return map[string]any{"terminal": map[string]any{"address": "t-test", "screen": "ISOLATED SCREEN"}}
}
func main() {
	only := flag.String("only", "", "delivery to run only the lost-reply probe")
	flag.Parse()
	dir, err := os.MkdirTemp("", "roost-probe-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	failures := 0
	// Prompt reaches fixture, but its reply is lost. Any second write is unsafe.
	func() {
		f := serve(dir, "lost-reply", func(r request) (any, bool) {
			if r.Method == "agent.prompt" {
				return nil, false
			}
			return map[string]any{}, true
		})
		defer f.close()
		a := herdrtui.New(herdrtui.Config{Socket: f.path})
		defer a.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err := a.Send(ctx, core.SendRequest{Session: "p-test", Text: "isolated-message"})
		calls := f.calls()
		bad := len(calls) > 1 || err == nil
		fmt.Printf("lost_reply unsafe=%v returned_error=%v calls=%v\n", bad, err, calls)
		if bad {
			failures++
		}
	}()
	if *only == "delivery" {
		if failures > 0 {
			os.RemoveAll(dir)
			os.Exit(1)
		}
		fmt.Println("delivery probe passed (isolated fixture only)")
		return
	}
	for _, tui := range []bool{true, false} {
		func() {
			name, id := "core", "t-test"
			if tui {
				name, id = "tui", "p-test"
			}
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			f := serve(dir, "cancel-"+name, func(r request) (any, bool) {
				if r.Method == "agent.list" {
					return tuiList(), true
				}
				once.Do(func() { close(entered) })
				<-release
				return readResult(tui), true
			})
			defer f.close()
			var a interface {
				adapter.ScreenReader
				Close() error
			}
			if tui {
				a = herdrtui.New(herdrtui.Config{Socket: f.path})
			} else {
				a = herdrcore.New(herdrcore.Config{Socket: f.path})
			}
			defer a.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { _, e := a.ReadScreen(ctx, id); done <- e }()
			<-entered
			start := time.Now()
			cancel()
			pending := false
			select {
			case err = <-done:
			case <-time.After(150 * time.Millisecond):
				pending = true
			}
			close(release)
			if pending {
				err = <-done
			}
			fmt.Printf("cancel_%s pending_after_150ms=%v elapsed=%s returned_error=%v calls=%v\n", name, pending, time.Since(start).Round(time.Millisecond), err, f.calls())
			calls := f.calls()
			wantCalls := 1
			if tui {
				wantCalls = 2
			}
			if pending || !errors.Is(err, context.Canceled) || len(calls) != wantCalls {
				failures++
			}
		}()
	}
	func() {
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		f := serve(dir, "core-lock", func(r request) (any, bool) {
			if r.Method == "terminal.get" {
				once.Do(func() { close(entered) })
				<-release
				return readResult(false), true
			}
			return map[string]any{"terminals": []any{}}, true
		})
		defer f.close()
		a := herdrcore.New(herdrcore.Config{Socket: f.path})
		defer a.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		readDone := make(chan struct{})
		go func() { a.ReadScreen(ctx, "t-test"); close(readDone) }()
		<-entered
		short, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer stop()
		done := make(chan error, 1)
		start := time.Now()
		go func() { _, e := a.List(short); done <- e }()
		pending := false
		select {
		case err = <-done:
		case <-time.After(150 * time.Millisecond):
			pending = true
		}
		close(release)
		<-readDone
		if pending {
			err = <-done
		}
		fmt.Printf("core_lock deadline=50ms pending_after_150ms=%v elapsed=%s returned_error=%v\n", pending, time.Since(start).Round(time.Millisecond), err)
		if pending || !errors.Is(err, context.DeadlineExceeded) {
			failures++
		}
	}()
	if failures > 0 {
		fmt.Printf("UNSAFE observations: %d; this probe does not modify production code\n", failures)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	fmt.Println("all four focused probes passed (isolated fixtures only)")
}
