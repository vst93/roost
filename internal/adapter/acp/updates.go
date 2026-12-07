package acp

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
)

type content struct {
	Type    string   `json:"type"`
	Text    string   `json:"text,omitempty"`
	Path    string   `json:"path,omitempty"`
	Old     string   `json:"oldText,omitempty"`
	New     string   `json:"newText,omitempty"`
	Child   string   `json:"sessionId,omitempty"`
	Content *content `json:"content,omitempty"`
}

type configOption struct {
	Category string          `json:"category"`
	Current  json.RawMessage `json:"currentValue"`
}

func applyConfig(info *core.Session, options []configOption) {
	if options == nil {
		return
	}
	model, effort := "", ""
	for _, option := range options {
		switch option.Category {
		case "model":
			_ = json.Unmarshal(option.Current, &model)
		case "thought_level":
			_ = json.Unmarshal(option.Current, &effort)
		}
	}
	previousModel, previousProvider := info.Model, info.Provider
	info.Model, info.ThinkingEffort = model, effort
	info.Provider = ""
	// Hermes publishes provider:model IDs, including custom:<slug>:model.
	if strings.EqualFold(info.Agent, "hermes") || strings.EqualFold(info.Agent, "hermes-agent") {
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
	Body     json.RawMessage `json:"content"`
	Input    json.RawMessage `json:"rawInput"`
	Output   json.RawMessage `json:"rawOutput"`
	Used     *int64          `json:"used"`
	Size     int64           `json:"size"`
	Config   []configOption  `json:"configOptions"`
	Commands []struct {
		Name string `json:"name"`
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
		if json.Unmarshal(u.Body, &chunk) != nil || chunk.Type != "text" || chunk.Text == "" {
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
		if u.Used == nil || *u.Used < 0 || u.Size <= 0 {
			return
		}
		usage := core.ContextUsage{Used: *u.Used, Size: u.Size}
		if s.info.ContextUsage == nil || *s.info.ContextUsage != usage {
			s.info.ContextUsage = &usage
			c.publishSessionInfo(s)
		}
	case "available_commands_update":
		commands := make([]string, 0, len(u.Commands))
		for _, command := range u.Commands {
			if command.Name != "" {
				commands = append(commands, command.Name)
			}
		}
		s.info.Commands = commands
		c.publishSessionInfo(s)
	case "config_option_update":
		applyConfig(&s.info, u.Config)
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
				}
			case "diff":
				output = append(output, item.Path+"\n"+item.New)
			case "session":
				event.ChildID = item.Child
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
