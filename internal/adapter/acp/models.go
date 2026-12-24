package acp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Commands returns the slash catalog the peer advertised for this session.
func (a *Adapter) Commands(ctx context.Context, session core.Session) ([]core.Command, error) {
	c, err := a.current()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[session.ID]
	if s == nil {
		return nil, &adapter.NoSession{ID: session.ID}
	}
	if len(s.info.CommandDetails) > 0 {
		return append([]core.Command(nil), s.info.CommandDetails...), nil
	}
	out := make([]core.Command, 0, len(s.info.Commands))
	for _, name := range s.info.Commands {
		if name != "" {
			out = append(out, core.Command{Name: name})
		}
	}
	return out, nil
}

func modelConfigOption(options []configOption) *configOption {
	for i := range options {
		o := &options[i]
		if strings.EqualFold(o.Category, "model") || strings.EqualFold(o.ID, "model") {
			return o
		}
	}
	return nil
}

// providerConfigOption finds a separate provider select when a peer exposes
// one beside the model select. Hermes folds the provider into the model id,
// while other ACP agents may name them as two config options.
func providerConfigOption(options []configOption) *configOption {
	for i := range options {
		o := &options[i]
		if strings.EqualFold(o.Category, "provider") || strings.EqualFold(o.ID, "provider") {
			return o
		}
	}
	return nil
}

func currentConfigString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

// SupportsModels narrows the generic ACP model manager to sessions whose peer
// actually advertised a model select option. Peers without one keep their own
// /model command instead of an empty window picker.
func (a *Adapter) SupportsModels(session core.Session) bool {
	c, err := a.current()
	if err != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[session.ID]
	return s != nil && modelConfigOption(s.config) != nil
}

// Models lists the peer's advertised model choices. ACP exposes them as a
// select config option, sometimes grouped by provider; the group becomes the
// provider label so the window can filter long generic-protocol catalogs.
func (a *Adapter) Models(ctx context.Context, session core.Session) ([]core.ModelOption, error) {
	c, err := a.current()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[session.ID]
	if s == nil {
		return nil, &adapter.NoSession{ID: session.ID}
	}
	opt := modelConfigOption(s.config)
	if opt == nil {
		return nil, nil
	}
	current := currentConfigString(opt.Current)
	provider := ""
	if providerOpt := providerConfigOption(s.config); providerOpt != nil {
		provider = currentConfigString(providerOpt.Current)
	}
	choices := opt.selectChoices()
	out := make([]core.ModelOption, 0, len(choices)+1)
	foundCurrent := false
	for _, choice := range choices {
		if choice.Value == "" {
			continue
		}
		name := choice.Name
		if name == "" {
			name = choice.Value
		}
		choiceProvider := choice.Group
		if choiceProvider == "" {
			choiceProvider = provider
		}
		currentChoice := choice.Value == current
		if currentChoice {
			foundCurrent = true
		}
		out = append(out, core.ModelOption{
			ID:          choice.Value,
			Name:        name,
			Provider:    choiceProvider,
			Description: choice.Description,
			Current:     currentChoice,
			ModelID:     choice.Value,
			ProviderID:  choiceProvider,
		})
	}
	// Older peers may advertise only the current route with no selectable
	// choices; keep it visible instead of rendering an empty picker.
	if current != "" && !foundCurrent {
		out = append([]core.ModelOption{{
			ID: current, Name: current, Provider: provider, Current: true,
			ModelID: current, ProviderID: provider,
		}}, out...)
	}
	return out, nil
}

// SetModel writes the session's model config option, falling back to the
// session/set_model extension on peers that only implement that method.
func (a *Adapter) SetModel(ctx context.Context, session core.Session, modelID string) error {
	c, err := a.current()
	if err != nil {
		return err
	}
	c.mu.Lock()
	s := c.sessions[session.ID]
	if s == nil {
		c.mu.Unlock()
		return &adapter.NoSession{ID: session.ID}
	}
	configID := "model"
	if opt := modelConfigOption(s.config); opt != nil && opt.ID != "" {
		configID = opt.ID
	}
	c.mu.Unlock()
	var reply struct {
		Config []configOption `json:"configOptions"`
	}
	err = c.wire.call(ctx, "session/set_config_option", map[string]any{
		"sessionId": session.ID,
		"configId":  configID,
		"value":     modelID,
	}, &reply)
	if err != nil {
		var rpc *rpcError
		if errorsAs(err, &rpc) && (rpc.Code == -32601 || rpc.Code == -32602) {
			err = c.wire.call(ctx, "session/set_model", map[string]any{
				"sessionId": session.ID,
				"modelId":   modelID,
			}, nil)
		}
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(reply.Config) > 0 {
		applySessionConfig(s, reply.Config)
	} else {
		s.info.Model = modelID
	}
	c.publishSessionInfo(s)
	return nil
}

// errorsAs is a tiny indirection so models.go needs no extra import in the
// common path; it is errors.As.
func errorsAs(err error, target **rpcError) bool {
	for err != nil {
		if e, ok := err.(*rpcError); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
