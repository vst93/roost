package client

import (
	"context"
	"errors"
	"reflect"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

var ErrAskChanged = errors.New("request changed or ended")

// AskMatches checks only this client's latest known snapshot, not a remote lease.
func (c *Client) AskMatches(expected core.Ask) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	current, ok := c.asks[expected.Key()]
	return !c.closed && ok && reflect.DeepEqual(current, expected)
}

// AnswerCurrent rejects already-observed changes before entering the existing
// adapter path. The runtime can still change after this local check; no protocol,
// atomic remote identity guarantee, retry or alternate send channel is added.
func (c *Client) AnswerCurrent(ctx context.Context, expected core.Ask, choice string, answers map[string]string, secret string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	current, ok := c.asks[expected.Key()]
	if c.closed || !ok || !reflect.DeepEqual(current, expected) {
		c.mu.Unlock()
		return ErrAskChanged
	}
	conn := c.conns[expected.Source]
	if conn == nil || conn.State != StateConnected || !conn.Caps.Has(core.CapApprove) {
		c.mu.Unlock()
		return &adapter.Unavailable{Err: errors.New("request source unavailable")}
	}
	ap, ok := conn.Adapter.(adapter.Approver)
	c.mu.Unlock()
	if !ok {
		return &adapter.Unsupported{What: "approve"}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return ap.Answer(ctx, expected.Key(), choice, answers, secret)
}

// CompleteAnswer folds a successful application-side result only if its entire
// snapshot still matches, using the same locked update path as runtime notices.
func (c *Client) CompleteAnswer(expected core.Ask) bool {
	return c.applyNoticeIf(core.Notice{Source: expected.Source, Session: expected.Session, AskDone: expected.ID}, false, &expected)
}
