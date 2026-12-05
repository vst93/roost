// Package acp connects Roost to an externally managed Agent Client Protocol
// peer over a local socket carrying the ACP newline-delimited JSON-RPC stream.
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("ACP %d: %s", e.Code, e.Message) }

type packet struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type wire struct {
	conn    net.Conn
	done    chan struct{}
	writeMu sync.Mutex
	mu      sync.Mutex
	next    uint64
	waiting map[string]chan packet
	err     error
}

func newWire(conn net.Conn) *wire {
	return &wire{conn: conn, done: make(chan struct{}), waiting: make(map[string]chan packet)}
}

func (w *wire) close(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err == nil {
		w.err = err
		close(w.done)
		_ = w.conn.Close()
	}
}

func (w *wire) failure() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

func (w *wire) read(handle func(packet)) {
	scanner := bufio.NewScanner(w.conn)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	for scanner.Scan() {
		var msg packet
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil || msg.Version != "2.0" {
			w.close(errors.New("invalid ACP JSON-RPC message"))
			return
		}
		if msg.Method != "" {
			handle(msg)
			continue
		}
		w.mu.Lock()
		if reply := w.waiting[string(msg.ID)]; reply != nil {
			delete(w.waiting, string(msg.ID))
			reply <- msg
		}
		w.mu.Unlock()
	}
	if err := scanner.Err(); err != nil {
		w.close(err)
	} else {
		w.close(errors.New("ACP connection closed"))
	}
}

func (w *wire) write(ctx context.Context, msg packet) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(5 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	msg.Version = "2.0"
	if err := w.conn.SetWriteDeadline(deadline); err != nil {
		w.close(err)
		return err
	}
	if err := json.NewEncoder(w.conn).Encode(msg); err != nil {
		w.close(err)
		return err
	}
	return nil
}

func (w *wire) start(ctx context.Context, method string, params any) (func(context.Context, any) error, error) {
	data, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	w.next++
	id := fmt.Sprint(w.next)
	reply := make(chan packet, 1)
	w.waiting[id] = reply
	w.mu.Unlock()
	release := func() {
		w.mu.Lock()
		delete(w.waiting, id)
		w.mu.Unlock()
	}
	if err := w.write(ctx, packet{ID: json.RawMessage(id), Method: method, Params: data}); err != nil {
		release()
		return nil, err
	}
	return func(ctx context.Context, dest any) error {
		defer release()
		select {
		case response := <-reply:
			if response.Error != nil {
				return response.Error
			}
			if dest != nil {
				return json.Unmarshal(response.Result, dest)
			}
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-w.done:
			return w.failure()
		}
	}, nil
}

func (w *wire) call(ctx context.Context, method string, params any, dest any) error {
	wait, err := w.start(ctx, method, params)
	if err != nil {
		return err
	}
	return wait(ctx, dest)
}

func (w *wire) respond(ctx context.Context, id json.RawMessage, result any, failure *rpcError) error {
	msg := packet{ID: id, Error: failure}
	if failure == nil {
		data, err := json.Marshal(result)
		if err != nil {
			return err
		}
		msg.Result = data
	}
	return w.write(ctx, msg)
}
