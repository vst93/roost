package herdrcore

import (
	"context"
	"fmt"

	"github.com/vst93/roost/internal/adapter"
)

// The core addresses terminals directly; its existing terminal.get response
// has no workspace field. Do not manufacture a TUI workspace from an address.
func (a *Adapter) ReadScreen(ctx context.Context, address string) (adapter.Screen, error) {
	p, err := a.rpc()
	if err != nil {
		return adapter.Screen{}, err
	}
	var res struct {
		Terminal terminal `json:"terminal"`
		Screen   string   `json:"screen"`
	}
	if err := p.call(ctx, "terminal.get", map[string]any{"terminal": address}, &res); err != nil {
		if isNotFound(err) {
			return adapter.Screen{}, &adapter.NoSession{ID: address, Err: err}
		}
		return adapter.Screen{}, err
	}
	if res.Terminal.Address != address {
		return adapter.Screen{}, fmt.Errorf("screen target mismatch: requested %q, got %q", address, res.Terminal.Address)
	}
	text := res.Screen
	if text == "" {
		text = res.Terminal.Screen
	}
	return adapter.Screen{Target: address, Text: text}, nil
}
