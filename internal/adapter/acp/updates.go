package acp

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
)

type content struct {
	Type     string   `json:"type"`
	Text     string   `json:"text,omitempty"`
	Path     string   `json:"path,omitempty"`
	Old      string   `json:"oldText,omitempty"`
	New      string   `json:"newText,omitempty"`
	Child    string   `json:"sessionId,omitempty"`
	Content  *content `json:"content,omitempty"`
	MIMEType string   `json:"mimeType,omitempty"`
	Data     string   `json:"data,omitempty"`
	URI      string   `json:"uri,omitempty"`
	Name     string   `json:"name,omitempty"`
	Resource *struct {
		URI  string `json:"uri"`
		Text string `json:"text"`
	} `json:"resource,omitempty"`
}

type configChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Group       string `json:"group,omitempty"`
}

type configOption struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Category string          `json:"category"`
	Current  json.RawMessage `json:"currentValue"`
	Options  json.RawMessage `json:"options"`
}

func (o configOption) selectChoices() []configChoice {
	if len(o.Options) == 0 || string(o.Options) == "null" {
		return nil
	}
	var flat []configChoice
	flatOK := json.Unmarshal(o.Options, &flat) == nil
	if flatOK {
		// A grouped payload unmarshals into flat entries with no value; only
		// an all-valued array is the flat shape.
		allValued := len(flat) > 0
		for _, choice := range flat {
			if choice.Value == "" {
				allValued = false
				break
			}
		}
		if allValued {
			return flat
		}
	}
	var groups []struct {
		Group   string         `json:"group"`
		Name    string         `json:"name"`
		Options []configChoice `json:"options"`
	}
	if json.Unmarshal(o.Options, &groups) == nil {
		var out []configChoice
		for _, g := range groups {
			group := strings.TrimSpace(g.Group)
			if group == "" {
				group = strings.TrimSpace(g.Name)
			}
			for _, choice := range g.Options {
				if choice.Group == "" {
					choice.Group = group
				}
				out = append(out, choice)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if flatOK {
		return flat
	}
	return nil
}

// applySessionConfig records the session's config options and updates the
// route metadata the composer shows. Keeping the raw options is what lets the
// model picker list the choices the peer advertised without guessing.
func applySessionConfig(s *session, options []configOption) {
	if options == nil {
		return
	}
	s.config = options
	applyConfig(&s.info, options)
}

func applyConfig(info *core.Session, options []configOption) {
	if options == nil {
		return
	}
	model, effort, provider := "", "", ""
	if opt := modelConfigOption(options); opt != nil {
		_ = json.Unmarshal(opt.Current, &model)
	}
	if opt := effortConfigOption(options); opt != nil {
		_ = json.Unmarshal(opt.Current, &effort)
	}
	if opt := providerConfigOption(options); opt != nil {
		_ = json.Unmarshal(opt.Current, &provider)
	}
	previousModel, previousProvider := info.Model, info.Provider
	info.Model, info.ThinkingEffort = model, effort
	info.Provider = provider
	// Hermes publishes provider:model IDs, including custom:<slug>:model.
	if strings.EqualFold(info.Agent, "hermes") || strings.EqualFold(info.Agent, "hermes-agent") || info.Agent == "" {
		prefix, rest, ok := strings.Cut(model, ":")
		if prefix == "custom" {
			if slug, tail, found := strings.Cut(rest, ":"); found && slug != "" && tail != "" {
				prefix, rest = prefix+":"+slug, tail
			}
		}
		if ok && prefix != "" && rest != "" {
			info.Provider, info.Model = prefix, rest
		}
	}
	if previousModel != "" && (previousModel != info.Model || previousProvider != info.Provider) {
		info.ContextUsage = nil
	}
}

type update struct {
	Type   string `json:"sessionUpdate"`
	Title  string `json:"title"`
	Child  string `json:"sessionId"`
	ToolID string `json:"toolCallId"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	State  struct {
		State string `json:"state"`
	} `json:"state"`
	Body   json.RawMessage `json:"content"`
	Input  json.RawMessage `json:"rawInput"`
	Output json.RawMessage `json:"rawOutput"`
	Used   *int64          `json:"used"`
	Size   int64           `json:"size"`
	Cost   *struct {
		Amount   float64 `json:"amount"`
		Currency string  `json:"currency"`
	} `json:"cost"`
	Config   []configOption `json:"configOptions"`
	Commands []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Input       *struct {
			Hint string `json:"hint"`
		} `json:"input"`
	} `json:"availableCommands"`
}

func (c *connection) handle(msg packet) {
	if msg.Method == "session/update" && len(msg.ID) == 0 {
		var body struct {
			ID     string `json:"sessionId"`
			Update update `json:"update"`
		}
		if json.Unmarshal(msg.Params, &body) == nil && body.ID != "" {
			c.mu.Lock()
			c.update(body.ID, body.Update)
			c.mu.Unlock()
		}
		return
	}
	if len(msg.ID) != 0 && string(msg.ID) != "null" {
		c.handleRequest(msg)
	}
}

func (s *session) finishChunk() {
	if n := len(s.events); n > 0 {
		s.events[n-1].Streaming = false
	}
}

func (s *session) append(event core.Event) {
	s.finishChunk()
	if event.ID == "" {
		event.ID = fmt.Sprintf("event:%d", len(s.events)+1)
	}
	if event.At.IsZero() {
		event.At = time.Now()
	}
	s.events = append(s.events, event)
}

func (c *connection) replaying(s *session) bool {
	for s != nil {
		if s.loading != nil {
			return true
		}
		s = c.sessions[s.info.ParentID]
	}
	return false
}

func (c *connection) update(id string, u update) {
	s := c.ensure(id)
	switch u.Type {
	case "agent_message_chunk", "agent_thought_chunk", "user_message_chunk":
		var chunk content
		if json.Unmarshal(u.Body, &chunk) != nil {
			return
		}
		kind, role := core.EventMessage, core.RoleAssistant
		switch u.Type {
		case "agent_thought_chunk":
			kind = core.EventThinking
		case "user_message_chunk":
			role = core.RoleUser
			// Live turns already record the sent prompt. Replay owns history.
			if s.running {
				return
			}
		}
		if chunk.Type != "text" {
			att, ok := contentAttachment(chunk)
			if !ok {
				return
			}
			event := core.Event{Kind: kind, Role: role, Attachments: []core.Attachment{att}}
			n := len(s.events)
			if n > 0 && s.events[n-1].Kind == kind && s.events[n-1].Role == role && s.events[n-1].Streaming {
				s.events[n-1].Attachments = append(s.events[n-1].Attachments, att)
			} else {
				s.append(event)
				s.events[len(s.events)-1].Streaming = true
			}
			c.changed(s)
			return
		}
		if chunk.Text == "" {
			return
		}
		event := core.Event{Kind: kind, Role: role, Text: chunk.Text}
		n := len(s.events)
		if n > 0 && s.events[n-1].Kind == kind && s.events[n-1].Role == role && s.events[n-1].Streaming {
			s.events[n-1].Text += chunk.Text
		} else {
			s.append(event)
			s.events[len(s.events)-1].Streaming = true
		}
		c.changed(s)
	case "tool_call", "tool_call_update":
		if u.ToolID == "" {
			return
		}
		s.finishChunk()
		c.tool(s, u)
		c.changed(s)
	case "subagent_update":
		if u.Child == "" || u.Child == id {
			return
		}
		child := c.ensure(u.Child)
		if child.loaded || child.info.ParentID != "" && child.info.ParentID != id {
			return
		}
		for ancestor := s; ancestor != nil; ancestor = c.sessions[ancestor.info.ParentID] {
			if ancestor == child {
				return
			}
		}
		child.info.ParentID, child.info.ReadOnly = id, true
		if u.Title != "" {
			child.info.Title = u.Title
		}
		switch {
		case c.replaying(child):
			child.info.Status = core.StatusUnknown
		case u.State.State == "running":
			child.info.Status = core.StatusWorking
		case u.State.State == "idle":
			child.finishChunk()
			child.info.Status = core.StatusIdle
		case u.State.State == "requires_action":
			child.info.Status = core.StatusBlocked
		}
		index, ok := s.children[u.Child]
		if !ok {
			index = len(s.events)
			s.append(core.Event{Kind: core.EventTool, Role: core.RoleTool, ChildID: u.Child})
			s.children[u.Child] = index
		}
		s.events[index].Title = child.info.Title
		if !c.replaying(child) {
			info := child.info
			c.publish(core.Notice{Session: u.Child, SessionInfo: &info})
			c.changed(s)
		}
	case "usage_update":
		changed := false
		if u.Cost != nil {
			if usd := acpCostUSD(u.Cost.Amount, u.Cost.Currency); usd > 0 {
				uTotal := core.TokenUsage{}
				if s.info.TokenUsage != nil {
					uTotal = *s.info.TokenUsage
				}
				if uTotal.CostUSD != usd || !uTotal.CostKnown {
					uTotal.CostUSD, uTotal.CostKnown, uTotal.CostComplete = usd, true, true
					s.info.TokenUsage = &uTotal
					changed = true
				}
			}
		}
		if u.Used != nil && *u.Used >= 0 && u.Size > 0 {
			usage := core.ContextUsage{Used: *u.Used, Size: u.Size}
			if s.info.ContextUsage == nil || *s.info.ContextUsage != usage {
				s.info.ContextUsage = &usage
				changed = true
			}
		}
		if changed {
			c.publishSessionInfo(s)
		}
	case "available_commands_update":
		commands := make([]string, 0, len(u.Commands))
		details := make([]core.Command, 0, len(u.Commands))
		for _, command := range u.Commands {
			if command.Name == "" {
				continue
			}
			commands = append(commands, command.Name)
			details = append(details, core.Command{
				Name:         command.Name,
				Description:  command.Description,
				ArgumentHint: commandInputHint(command.Input),
			})
		}
		s.info.Commands = commands
		s.info.CommandDetails = details
		c.publishSessionInfo(s)
	case "config_option_update":
		applySessionConfig(s, u.Config)
		c.publishSessionInfo(s)
	case "session_info_update":
		if u.Title != "" {
			s.info.Title = u.Title
			c.publishSessionInfo(s)
		}
	}
}

func (c *connection) publishSessionInfo(s *session) {
	if !c.replaying(s) {
		info := s.info
		c.publish(core.Notice{Session: info.ID, SessionInfo: &info})
	}
}

func (c *connection) changed(s *session) {
	if !c.replaying(s) {
		c.publish(core.Notice{Session: s.info.ID, TranscriptChanged: true})
	}
}

func (c *connection) tool(s *session, u update) {
	pos, ok := s.tools[u.ToolID]
	if !ok {
		pos = len(s.events)
		s.append(core.Event{Kind: core.EventTool, Role: core.RoleTool})
		s.tools[u.ToolID] = pos
	}
	event := &s.events[pos]
	if u.Title != "" {
		event.Title = u.Title
	}
	if u.Kind != "" {
		event.Tool = u.Kind
	}
	if u.Status != "" {
		event.ToolStatus = u.Status
	}
	if input := displayJSON(u.Input); input != "" {
		event.Text = input
	}
	if output := displayJSON(u.Output); output != "" {
		event.Output = output
	}
	var items []content
	if len(u.Body) != 0 && json.Unmarshal(u.Body, &items) == nil {
		var output []string
		event.ChildID = ""
		for _, item := range items {
			switch item.Type {
			case "content":
				if item.Content != nil && item.Content.Type == "text" {
					output = append(output, item.Content.Text)
				} else if item.Content != nil {
					if att, ok := contentAttachment(*item.Content); ok {
						event.Attachments = append(event.Attachments, att)
					}
				}
			case "diff":
				output = append(output, item.Path+"\n"+item.New)
			case "session":
				event.ChildID = item.Child
			case "image", "resource_link", "resource":
				if att, ok := contentAttachment(item); ok {
					event.Attachments = append(event.Attachments, att)
				}
			}
		}
		if len(output) > 0 {
			event.Output = strings.Join(output, "\n")
		}
	}
}

func displayJSON(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

// acpCostUSD reads the ACP Cost object ({amount, currency}). A cost in another
// currency is not converted: roost has no exchange rate and showing a wrong
// dollar figure would be worse than showing unavailable.
func acpCostUSD(amount float64, currency string) float64 {
	if amount <= 0 {
		return 0
	}
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "", "USD":
		return amount
	default:
		return 0
	}
}
