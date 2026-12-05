package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type request struct {
	wireID   json.RawMessage
	ask      core.Ask
	form     bool
	inFlight bool
}

func (c *connection) handleRequest(msg packet) {
	var p struct {
		ID      string `json:"sessionId"`
		Mode    string `json:"mode"`
		Message string `json:"message"`
		Tool    struct {
			Title string `json:"title"`
		} `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"options"`
		Schema struct {
			Type     string               `json:"type"`
			Required []string             `json:"required"`
			Fields   map[string]formField `json:"properties"`
		} `json:"requestedSchema"`
	}
	var failure *rpcError
	req := &request{wireID: msg.ID}
	if json.Unmarshal(msg.Params, &p) != nil || p.ID == "" {
		failure = &rpcError{Code: -32602, Message: "expected a session-scoped ACP request"}
	} else {
		req.ask = core.Ask{ID: c.generation + ":" + string(msg.ID), Session: p.ID, At: time.Now(), CanDismiss: true}
		switch msg.Method {
		case "session/request_permission":
			req.ask.Kind, req.ask.Title = core.AskApproval, p.Tool.Title
			for _, option := range p.Options {
				if option.ID != "" && option.Name != "" {
					req.ask.Options = append(req.ask.Options, core.AskOpt{Value: option.ID, Label: option.Name, Danger: option.Kind == "allow_always"})
				}
			}
			if len(req.ask.Options) == 0 {
				failure = &rpcError{Code: -32602, Message: "no ACP permission options"}
			}
		case "elicitation/create":
			req.form = true
			req.ask.Kind, req.ask.Title, req.ask.Review = core.AskClarify, p.Message, true
			if p.Mode != "form" || p.Schema.Type != "object" {
				failure = &rpcError{Code: -32602, Message: "only ACP form elicitation is negotiated"}
			} else {
				var err error
				req.ask.Questions, err = formQuestions(p.Schema.Fields, p.Schema.Required)
				if err != nil {
					failure = &rpcError{Code: -32602, Message: err.Error()}
				}
			}
		default:
			failure = &rpcError{Code: -32601, Message: "ACP client method unavailable"}
		}
	}
	if failure == nil {
		c.mu.Lock()
		s := c.sessions[p.ID]
		if s != nil && (s.loaded || s.info.ParentID != "") && !c.replaying(s) && c.pending[req.ask.ID] == nil {
			c.pending[req.ask.ID] = req
			c.publish(core.Notice{Session: p.ID, Ask: &req.ask})
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		failure = &rpcError{Code: -32602, Message: "ACP request has no active session or reuses a pending ID"}
	}
	_ = c.wire.respond(context.Background(), msg.ID, nil, failure)
}

type formField struct {
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Enum        []string `json:"enum"`
	OneOf       []struct {
		Value string `json:"const"`
		Title string `json:"title"`
	} `json:"oneOf"`
	Items     *formField      `json:"items"`
	MinItems  *int            `json:"minItems"`
	MaxItems  *int            `json:"maxItems"`
	MinLength *int            `json:"minLength"`
	MaxLength *int            `json:"maxLength"`
	Minimum   *float64        `json:"minimum"`
	Maximum   *float64        `json:"maximum"`
	Format    string          `json:"format"`
	Default   json.RawMessage `json:"default"`
	AnyOf     []struct {
		Value string `json:"const"`
		Title string `json:"title"`
	} `json:"anyOf"`
}

func formQuestions(fields map[string]formField, required []string) ([]core.AskQ, error) {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]core.AskQ, 0, len(fields))
	for _, k := range keys {
		field := fields[k]
		q := core.AskQ{ID: k, Question: field.Title, Hint: field.Description, ValueType: field.Type, Optional: !slices.Contains(required, k),
			MinItems: field.MinItems, MaxItems: field.MaxItems, MinLength: field.MinLength, MaxLength: field.MaxLength,
			Minimum: field.Minimum, Maximum: field.Maximum, Format: field.Format, Default: string(field.Default)}
		if q.Question == "" {
			q.Question = k
		}
		choices := field
		switch field.Type {
		case "string", "integer", "number", "boolean":
		case "array":
			if field.Items == nil || field.Items.Type != "string" && field.Items.Type != "" {
				return nil, fmt.Errorf("unsupported ACP choice list %q", k)
			}
			q.Multi = true
			choices = *field.Items
		default:
			return nil, fmt.Errorf("unsupported ACP form field %q", k)
		}
		for _, v := range choices.Enum {
			q.Options = append(q.Options, v)
			q.OptionLabels = append(q.OptionLabels, v)
		}
		for _, options := range []([]struct {
			Value string `json:"const"`
			Title string `json:"title"`
		}){choices.OneOf, choices.AnyOf} {
			for _, opt := range options {
				label := opt.Title
				if label == "" {
					label = opt.Value
				}
				q.Options = append(q.Options, opt.Value)
				q.OptionLabels = append(q.OptionLabels, label)
			}
		}
		if field.Type == "boolean" && len(q.Options) == 0 {
			q.Options = []string{"true", "false"}
		}
		if q.Multi && len(q.Options) == 0 {
			return nil, fmt.Errorf("ACP list %q has no choices", k)
		}
		out = append(out, q)
	}
	return out, nil
}

func (a *Adapter) Pending() []core.Ask {
	c, err := a.current()
	if err != nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]core.Ask, 0, len(c.pending))
	for _, req := range c.pending {
		out = append(out, req.ask)
	}
	slices.SortFunc(out, func(a, b core.Ask) int { return a.At.Compare(b.At) })
	return out
}

func (a *Adapter) Answer(ctx context.Context, key core.AskKey, choice string, values map[string]string, _ string) error {
	if key.Source != a.cfg.SourceID {
		return adapter.NoAsk
	}
	c, err := a.current()
	if err != nil {
		return err
	}
	c.mu.Lock()
	req := c.pending[key.ID]
	if req == nil || req.inFlight {
		c.mu.Unlock()
		return adapter.NoAsk
	}
	req.inFlight = true
	c.mu.Unlock()
	result, err := req.result(choice, values)
	if err == nil {
		err = c.wire.respond(ctx, req.wireID, result, nil)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	req.inFlight = false
	if err == nil {
		delete(c.pending, key.ID)
		c.publish(core.Notice{Session: req.ask.Session, AskDone: key.ID})
	}
	return err
}

func (r *request) result(choice string, values map[string]string) (any, error) {
	if r.form {
		switch choice {
		case "decline", "cancel":
			return map[string]any{"action": choice}, nil
		case "":
			content := make(map[string]any, len(values))
			for _, q := range r.ask.Questions {
				value, present := values[q.ID]
				if q.Optional && (!present || value == "") {
					continue
				}
				v, err := q.ParseValue(value)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", q.Question, err)
				}
				content[q.ID] = v
			}
			return map[string]any{"action": "accept", "content": content}, nil
		}
		return nil, errors.New("invalid ACP form action")
	}
	outcome := map[string]string{}
	if choice == "" {
		outcome["outcome"] = "cancelled"
	} else {
		valid := slices.ContainsFunc(r.ask.Options, func(o core.AskOpt) bool { return o.Value == choice })
		if !valid || strings.TrimSpace(choice) == "" {
			return nil, errors.New("invalid ACP permission option")
		}
		outcome["outcome"], outcome["optionId"] = "selected", choice
	}
	return map[string]any{"outcome": outcome}, nil
}
