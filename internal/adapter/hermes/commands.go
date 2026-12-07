package hermes

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func (a *Adapter) RunCommand(ctx context.Context, session core.Session, name, arg string) (string, error) {
	if name != "model" {
		return "", &adapter.Unsupported{What: "/" + name}
	}
	w, err := a.conn(ctx)
	if err != nil {
		return "", err
	}
	runtime, err := a.ensure(ctx, w, session.ID)
	if err != nil {
		return "", err
	}
	raw, err := w.call(ctx, "command.dispatch", map[string]string{"session_id": runtime, "name": name, "arg": arg})
	if err != nil {
		return "", err
	}
	var reply struct {
		Type   string `json:"type"`
		Output string `json:"output"`
		Notice string `json:"notice"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", err
	}
	if reply.Type != "exec" {
		return "", fmt.Errorf("Hermes /model returned %q", reply.Type)
	}
	a.ReadUsage(ctx, session.ID)
	if reply.Output != "" {
		return reply.Output, nil
	}
	return reply.Notice, nil
}
