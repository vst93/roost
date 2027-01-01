package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type Config struct {
	Socket   string
	SourceID core.SourceID
}

type Adapter struct {
	cfg       Config
	connectMu sync.Mutex
	mu        sync.Mutex
	closed    bool
	state     *connection
}

type connection struct {
	wire             *wire
	agent            string
	canList, canLoad bool
	acceptsImages    bool
	acceptsEmbedded  bool
	mu               sync.Mutex
	sessions         map[string]*session
	pending          map[string]*request
	generation       string
	wake             chan struct{}
	notices          []core.Notice
}

type session struct {
	info            core.Session
	config          []configOption
	events          []core.Event
	tools           map[string]int
	children        map[string]int
	loaded, running bool
	loading         chan struct{}
	loadErr         error
}

func New(cfg Config) *Adapter { return &Adapter{cfg: cfg} }

func (a *Adapter) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapWatch | core.CapNew | core.CapSend |
		core.CapInterrupt | core.CapApprove | core.CapClarify | core.CapAttachments |
		core.CapCommands | core.CapModelSwitch
}

func (a *Adapter) connect(ctx context.Context) (*connection, error) {
	a.connectMu.Lock()
	defer a.connectMu.Unlock()
	a.mu.Lock()
	current, closed := a.state, a.closed
	a.mu.Unlock()
	if closed {
		return nil, net.ErrClosed
	}
	if current != nil && current.wire.failure() == nil {
		return current, nil
	}
	if !filepath.IsAbs(a.cfg.Socket) {
		return nil, errors.New("ACP requires an absolute Unix socket path")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", a.cfg.Socket)
	if err != nil {
		return nil, &adapter.Unavailable{Addr: a.cfg.Socket, Err: err}
	}
	c := &connection{wire: newWire(conn), sessions: make(map[string]*session),
		pending: make(map[string]*request), generation: fmt.Sprint(time.Now().UnixNano()), wake: make(chan struct{}, 1)}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		c.wire.close(net.ErrClosed)
		return nil, net.ErrClosed
	}
	// Publish the socket before initialize so Close can interrupt a handshake.
	a.state = c
	a.mu.Unlock()
	go c.wire.read(c.handle)
	var init struct {
		Version   int `json:"protocolVersion"`
		AgentInfo struct {
			Name string `json:"name"`
		} `json:"agentInfo"`
		Caps struct {
			Load   bool `json:"loadSession"`
			Prompt struct {
				Image           bool `json:"image"`
				EmbeddedContext bool `json:"embeddedContext"`
			} `json:"promptCapabilities"`
			Session struct {
				List *struct{} `json:"list"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	err = c.wire.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]string{"name": "roost", "version": "0.3.0"},
		"clientCapabilities": map[string]any{"elicitation": map[string]any{"form": struct{}{}}, "subagents": struct{}{}},
	}, &init)
	if err == nil && init.Version != 1 {
		err = fmt.Errorf("ACP protocol version %d is incompatible with version 1", init.Version)
	}
	if err != nil {
		c.wire.close(err)
		return nil, err
	}
	c.mu.Lock()
	c.agent, c.canList, c.canLoad = init.AgentInfo.Name, init.Caps.Session.List != nil, init.Caps.Load
	c.acceptsImages, c.acceptsEmbedded = init.Caps.Prompt.Image, init.Caps.Prompt.EmbeddedContext
	c.mu.Unlock()
	return c, nil
}

func (a *Adapter) current() (*connection, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.state == nil || a.state.wire.failure() != nil {
		return nil, &adapter.Unavailable{Addr: a.cfg.Socket, Err: errors.New("ACP connection is offline")}
	}
	return a.state, nil
}

func (a *Adapter) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	if a.state != nil {
		a.state.wire.close(net.ErrClosed)
	}
	return nil
}

func (c *connection) ensure(id string) *session {
	if s := c.sessions[id]; s != nil {
		return s
	}
	s := &session{
		info:  core.Session{ID: id, Agent: c.agent, Runtime: "acp", Status: core.StatusUnknown, Updated: time.Now()},
		tools: make(map[string]int), children: make(map[string]int),
	}
	c.sessions[id] = s
	return s
}

func (a *Adapter) List(ctx context.Context) ([]core.Session, error) {
	c, err := a.connect(ctx)
	if err != nil {
		return nil, err
	}
	if c.canList {
		cursor := ""
		for range 20 {
			params := map[string]string{}
			if cursor != "" {
				params["cursor"] = cursor
			}
			var page struct {
				Sessions []struct {
					ID      string    `json:"sessionId"`
					Cwd     string    `json:"cwd"`
					Title   string    `json:"title"`
					Updated time.Time `json:"updatedAt"`
				} `json:"sessions"`
				Next string `json:"nextCursor"`
			}
			if err := c.wire.call(ctx, "session/list", params, &page); err != nil {
				return nil, err
			}
			c.mu.Lock()
			for _, item := range page.Sessions {
				if item.ID == "" {
					continue
				}
				s := c.ensure(item.ID)
				s.info.Cwd = item.Cwd
				if item.Title != "" {
					s.info.Title = item.Title
				}
				if !item.Updated.IsZero() {
					s.info.Updated = item.Updated
				}
			}
			c.mu.Unlock()
			if page.Next == "" || cursor == page.Next {
				break
			}
			cursor = page.Next
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	result := make([]core.Session, 0, len(c.sessions))
	for _, s := range c.sessions {
		info := s.info
		info.Source = a.cfg.SourceID
		info.ReadOnly = info.ParentID != "" || !s.loaded && !c.canLoad
		info.Writable = !info.ReadOnly
		if info.Title == "" {
			info.Title = info.ID
		}
		result = append(result, info)
	}
	slices.SortFunc(result, func(a, b core.Session) int {
		if n := b.Updated.Compare(a.Updated); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return result, nil
}

func sessionArgs(cwd string) map[string]any {
	return map[string]any{"cwd": cwd, "mcpServers": []any{}}
}

func (a *Adapter) Create(ctx context.Context, opts adapter.CreateOptions) (core.Session, error) {
	c, err := a.current()
	if err != nil {
		return core.Session{}, err
	}
	cwd := opts.Cwd
	if cwd == "" {
		cwd, err = os.UserHomeDir()
		if err != nil {
			return core.Session{}, err
		}
	}
	if !filepath.IsAbs(cwd) {
		return core.Session{}, errors.New("ACP requires an absolute working directory")
	}
	var reply struct {
		ID     string         `json:"sessionId"`
		Config []configOption `json:"configOptions"`
	}
	if err := c.wire.call(ctx, "session/new", sessionArgs(cwd), &reply); err != nil {
		return core.Session{}, err
	}
	if reply.ID == "" {
		return core.Session{}, errors.New("ACP returned no session ID")
	}
	c.mu.Lock()
	s := c.ensure(reply.ID)
	s.loaded = true
	s.info.Title, s.info.Cwd, s.info.Status = opts.Title, cwd, core.StatusIdle
	applySessionConfig(s, reply.Config)
	info := s.info
	info.Writable, info.Source = true, a.cfg.SourceID
	c.publish(core.Notice{Session: info.ID, SessionInfo: &info})
	c.mu.Unlock()
	if opts.Text != "" {
		if err := a.Send(ctx, core.SendRequest{Session: info.ID, Text: opts.Text}); err != nil {
			c.mu.Lock()
			c.publish(core.Notice{Session: info.ID, Message: err.Error()})
			c.mu.Unlock()
			info.UnsentPrompt = opts.Text
		}
	}
	return info, nil
}

func (a *Adapter) Transcript(ctx context.Context, id string, limit int) ([]core.Event, error) {
	c, err := a.current()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	s := c.sessions[id]
	if s == nil {
		c.mu.Unlock()
		return nil, &adapter.NoSession{ID: id}
	}
	if !s.loaded && s.info.ParentID == "" {
		if !c.canLoad {
			c.mu.Unlock()
			return nil, &adapter.Unsupported{What: "ACP history replay on this peer"}
		}
		if s.loading == nil {
			cwd := s.info.Cwd
			if !filepath.IsAbs(cwd) {
				c.mu.Unlock()
				return nil, errors.New("ACP history has no absolute working directory")
			}
			s.loading = make(chan struct{})
			go c.load(s, id, cwd)
		}
		done := s.loading
		c.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		c.mu.Lock()
	}
	defer c.mu.Unlock()
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	events := s.events
	if limit > 0 && len(events) > limit {
		events = events[len(events)-limit:]
	}
	return slices.Clone(events), nil
}

func (c *connection) load(s *session, id, cwd string) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	params := sessionArgs(cwd)
	params["sessionId"] = id
	var reply struct {
		Config []configOption `json:"configOptions"`
	}
	err := c.wire.call(ctx, "session/load", params, &reply)
	c.mu.Lock()
	defer c.mu.Unlock()
	s.loadErr = err
	s.loaded = err == nil
	if err == nil {
		applySessionConfig(s, reply.Config)
		info := s.info
		c.publish(core.Notice{Session: id, SessionInfo: &info})
		s.finishChunk()
		for _, child := range c.sessions {
			if child.info.ParentID != "" {
				child.finishChunk()
				info := child.info
				c.publish(core.Notice{Session: info.ID, SessionInfo: &info})
			}
		}
	}
	if err != nil {
		s.info.ContextUsage = nil
		s.events, s.tools, s.children = nil, make(map[string]int), make(map[string]int)
		c.removeChildren(id)
	}
	close(s.loading)
	s.loading = nil
}

func (c *connection) removeChildren(parent string) {
	for id, s := range c.sessions {
		if s.info.ParentID == parent {
			delete(c.sessions, id)
			c.removeChildren(id)
		}
	}
}

// applyPromptUsage folds a session/prompt response's cumulative token usage
// (and an optional cost extension some peers attach) into the session.
func (c *connection) applyPromptUsage(s *session, usage *struct {
	InputTokens       int64 `json:"inputTokens"`
	OutputTokens      int64 `json:"outputTokens"`
	ThoughtTokens     int64 `json:"thoughtTokens"`
	CachedReadTokens  int64 `json:"cachedReadTokens"`
	CachedWriteTokens int64 `json:"cachedWriteTokens"`
}, cost *struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}) {
	if s == nil || (usage == nil && cost == nil) {
		return
	}
	current := core.TokenUsage{}
	if s.info.TokenUsage != nil {
		current = *s.info.TokenUsage
	}
	if usage != nil {
		cachedRead, cachedWrite := usage.CachedReadTokens, usage.CachedWriteTokens
		input := usage.InputTokens - cachedRead - cachedWrite
		if input < 0 {
			input = 0
		}
		reasoning := usage.ThoughtTokens
		if reasoning > usage.OutputTokens {
			reasoning = usage.OutputTokens
		}
		current.Input, current.Output = input, usage.OutputTokens
		current.CacheRead, current.CacheWrite, current.Reasoning = cachedRead, cachedWrite, reasoning
	}
	if cost != nil {
		if usd := acpCostUSD(cost.Amount, cost.Currency); usd > 0 {
			current.CostUSD, current.CostKnown, current.CostComplete = usd, true, true
		}
	}
	if !current.HasUsage() {
		return
	}
	s.info.TokenUsage = &current
	c.publishSessionInfo(s)
}

func (a *Adapter) Send(ctx context.Context, req core.SendRequest) error {
	c, err := a.current()
	if err != nil {
		return err
	}
	c.mu.Lock()
	s := c.sessions[req.Session]
	if s == nil || !s.loaded || s.info.ParentID != "" || s.running {
		c.mu.Unlock()
		return errors.New("ACP session is not available for a new prompt")
	}
	blocks, err := promptBlocks(req.Text, req.Attachments, c.acceptsImages)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	s.running = true
	previous := len(s.events)
	atts := make([]core.Attachment, len(req.Attachments))
	copy(atts, req.Attachments)
	s.append(core.Event{Kind: core.EventMessage, Role: core.RoleUser, Text: req.Text, Attachments: atts})
	c.setStatus(s, core.StatusWorking)
	c.mu.Unlock()
	wait, err := c.wire.start(ctx, "session/prompt", map[string]any{
		"sessionId": req.Session, "prompt": blocks,
	})
	if err != nil {
		c.mu.Lock()
		s.running = false
		if len(s.events) == previous+1 {
			s.events = s.events[:previous]
		}
		c.setStatus(s, core.StatusIdle)
		c.mu.Unlock()
		return err
	}
	// A prompt response ends the turn and can wait for the user to answer.
	// Keep its lifetime on the connection rather than the composer timeout.
	go func() {
		var result struct {
			Usage *struct {
				InputTokens       int64 `json:"inputTokens"`
				OutputTokens      int64 `json:"outputTokens"`
				ThoughtTokens     int64 `json:"thoughtTokens"`
				CachedReadTokens  int64 `json:"cachedReadTokens"`
				CachedWriteTokens int64 `json:"cachedWriteTokens"`
			} `json:"usage"`
			Cost *struct {
				Amount   float64 `json:"amount"`
				Currency string  `json:"currency"`
			} `json:"cost"`
		}
		err := wait(context.Background(), &result)
		c.mu.Lock()
		defer c.mu.Unlock()
		s.running = false
		s.finishChunk()
		if err == nil {
			c.applyPromptUsage(s, result.Usage, result.Cost)
		}
		if err != nil {
			s.append(core.Event{Kind: core.EventError, Role: core.RoleSystem, Text: err.Error()})
		}
		c.setStatus(s, core.StatusDone)
	}()
	return nil
}

func (a *Adapter) Interrupt(ctx context.Context, id string) error {
	c, err := a.current()
	if err != nil {
		return err
	}
	c.mu.Lock()
	s := c.sessions[id]
	valid := s != nil && s.info.ParentID == "" && s.running
	c.mu.Unlock()
	if !valid {
		return &adapter.Unsupported{What: "cancelling this ACP session"}
	}
	data, _ := json.Marshal(map[string]string{"sessionId": id})
	return c.wire.write(ctx, packet{Method: "session/cancel", Params: data})
}

func (a *Adapter) Watch(ctx context.Context, emit func(core.Notice)) error {
	c, err := a.current()
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-c.wire.done:
			c.mu.Lock()
			old := c.pending
			c.pending = make(map[string]*request)
			c.mu.Unlock()
			for id, req := range old {
				emit(core.Notice{Session: req.ask.Session, AskDone: id})
			}
			return c.wire.failure()
		case <-c.wake:
			c.mu.Lock()
			notices := c.notices
			c.notices = nil
			c.mu.Unlock()
			for _, notice := range notices {
				emit(notice)
			}
		}
	}
}

// publish runs under connection.mu and preserves the peer's update order.
func (c *connection) publish(n core.Notice) {
	if n.TranscriptChanged && n.AskDone == "" && n.Status == "" && len(c.notices) != 0 {
		last := c.notices[len(c.notices)-1]
		if last.TranscriptChanged && last.Status == "" && last.Session == n.Session {
			return
		}
	}
	c.notices = append(c.notices, n)
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *connection) setStatus(s *session, status core.Status) {
	s.info.Status, s.info.Updated = status, time.Now()
	c.publish(core.Notice{Session: s.info.ID, Status: status, TranscriptChanged: true})
}
