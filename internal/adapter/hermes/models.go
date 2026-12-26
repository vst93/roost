package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Commands reads the gateway's command catalog, including its canonical
// aliases and descriptions. The menu the composer draws is this list, so a
// Hermes plugin, skill or quick command appears without a client release.
func (a *Adapter) Commands(ctx context.Context, session core.Session) ([]core.Command, error) {
	w, err := a.conn(ctx)
	if err != nil {
		return nil, err
	}
	s, err := a.attach(ctx, w, session.ID)
	if err != nil {
		return nil, err
	}
	raw, err := s.call("commands.catalog", func(runtime string) map[string]any {
		return map[string]any{"session_id": runtime}
	})
	if err != nil {
		if isMethodNotFound(err) {
			return nil, &adapter.Unsupported{What: "commands.catalog"}
		}
		return nil, err
	}
	var payload struct {
		Pairs [][]string        `json:"pairs"`
		Canon map[string]string `json:"canon"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	aliases := map[string][]string{}
	for alias, canonical := range payload.Canon {
		canonical = strings.TrimPrefix(strings.TrimSpace(canonical), "/")
		alias = strings.TrimPrefix(strings.TrimSpace(alias), "/")
		if canonical == "" || alias == "" || alias == canonical {
			continue
		}
		aliases[canonical] = append(aliases[canonical], alias)
	}
	out := make([]core.Command, 0, len(payload.Pairs))
	seen := map[string]bool{}
	for _, pair := range payload.Pairs {
		if len(pair) == 0 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimSpace(pair[0]), "/")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		desc := ""
		if len(pair) > 1 {
			desc = pair[1]
		}
		out = append(out, core.Command{
			Name:        name,
			Description: desc,
			Aliases:     aliases[name],
		})
	}
	return out, nil
}

// Models reads the gateway's model inventory. Each option's ID is what
// config.set model accepts; a provider other than the current one is named
// with Hermes's own --provider flag so the switch is unambiguous.
func (a *Adapter) Models(ctx context.Context, session core.Session) ([]core.ModelOption, error) {
	w, err := a.conn(ctx)
	if err != nil {
		return nil, err
	}
	s, err := a.attach(ctx, w, session.ID)
	if err != nil {
		return nil, err
	}
	raw, err := s.call("model.options", func(runtime string) map[string]any {
		return map[string]any{"session_id": runtime}
	})
	if err != nil {
		if isMethodNotFound(err) {
			return nil, &adapter.Unsupported{What: "model.options"}
		}
		return nil, err
	}
	var payload struct {
		Providers []struct {
			Slug      string            `json:"slug"`
			Name      string            `json:"name"`
			IsCurrent bool              `json:"is_current"`
			Models    []json.RawMessage `json:"models"`
		} `json:"providers"`
		Model    string `json:"model"`
		Provider string `json:"provider"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	currentProvider := payload.Provider
	if currentProvider == "" {
		currentProvider = session.Provider
	}
	currentModel := payload.Model
	if currentModel == "" {
		currentModel = session.Model
	}
	var out []core.ModelOption
	seen := map[string]bool{}
	for _, provider := range payload.Providers {
		for _, item := range provider.Models {
			var id, name, desc string
			if json.Unmarshal(item, &id) != nil {
				var obj struct {
					ID          string `json:"id"`
					Model       string `json:"model"`
					Name        string `json:"name"`
					Description string `json:"description"`
				}
				if json.Unmarshal(item, &obj) != nil {
					continue
				}
				id = firstNonEmpty(obj.ID, obj.Model)
				name, desc = obj.Name, obj.Description
			}
			if id == "" || seen[provider.Slug+"/"+id] {
				continue
			}
			seen[provider.Slug+"/"+id] = true
			sendID := id
			if provider.Slug != "" && !provider.IsCurrent && provider.Slug != currentProvider {
				sendID = id + " --provider " + provider.Slug
			}
			label := name
			if label == "" {
				label = id
			}
			out = append(out, core.ModelOption{
				ID:          sendID,
				Name:        label,
				Provider:    provider.Name,
				Description: desc,
				Current:     id == currentModel && (provider.IsCurrent || provider.Slug == currentProvider),
				ModelID:     id,
				ProviderID:  provider.Slug,
			})
		}
	}
	return out, nil
}

// SetModel switches the live session's model through config.set model, the
// same RPC the Hermes desktop picker uses. A model that needs an expensive
// confirmation is reported rather than silently persisted.
func (a *Adapter) SetModel(ctx context.Context, session core.Session, modelID string) error {
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	s, err := a.attach(ctx, w, session.ID)
	if err != nil {
		return err
	}
	raw, err := s.call("config.set", func(runtime string) map[string]any {
		return map[string]any{
			"session_id": runtime,
			"key":        "model",
			"value":      modelID,
		}
	})
	if err != nil {
		return err
	}
	var reply struct {
		ConfirmRequired bool   `json:"confirm_required"`
		ConfirmMessage  string `json:"confirm_message"`
		Warning         string `json:"warning"`
	}
	_ = json.Unmarshal(raw, &reply)
	if reply.ConfirmRequired {
		if reply.ConfirmMessage != "" {
			return errors.New(reply.ConfirmMessage)
		}
		return errors.New("this model needs confirmation")
	}
	if reply.Warning != "" {
		return errors.New(reply.Warning)
	}
	a.readUsage(ctx, session.ID, true)
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
