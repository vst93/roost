package client

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type accessProbe struct{ writes, closes atomic.Int32 }

func (*accessProbe) Caps() core.Cap                                                { return core.CapList | core.CapRead | core.CapSend | core.CapNew }
func (*accessProbe) List(context.Context) ([]core.Session, error)                  { return nil, nil }
func (*accessProbe) Transcript(context.Context, string, int) ([]core.Event, error) { return nil, nil }
func (p *accessProbe) Close() error                                                { p.closes.Add(1); return nil }
func (p *accessProbe) Send(context.Context, core.SendRequest) error                { p.writes.Add(1); return nil }
func (p *accessProbe) Create(context.Context, adapter.CreateOptions) (core.Session, error) {
	p.writes.Add(1)
	return core.Session{}, nil
}

func TestClosedClientRejectsNewWork(t *testing.T) {
	c := New()
	p := &accessProbe{}
	c.Add(t.Context(), core.Source{ID: "local"}, func(core.Source) (adapter.Adapter, error) { return p, nil })
	c.Close()
	c.Close()
	if _, ok := c.Conn("local"); ok || len(c.Conns()) != 0 {
		t.Fatal("closed client still exposes connection")
	}
	if err := c.Send(t.Context(), core.SessionKey{Source: "local", ID: "one"}, "do not send"); err == nil {
		t.Fatal("closed send accepted")
	}
	if _, err := c.Create(t.Context(), "local", adapter.CreateOptions{}); err == nil {
		t.Fatal("closed create accepted")
	}
	if _, err := c.Transcript(t.Context(), core.SessionKey{Source: "local", ID: "one"}, 0); err == nil {
		t.Fatal("closed read accepted")
	}
	if p.writes.Load() != 0 || p.closes.Load() != 1 {
		t.Fatalf("writes=%d closes=%d", p.writes.Load(), p.closes.Load())
	}
}
