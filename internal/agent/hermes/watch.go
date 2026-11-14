package hermes

import (
	"context"

	"github.com/vst93/roost/internal/proto"
)

// Watch implements agent.Adapter's push feed: the events the gateway sends on
// roost's own connection, mapped to proto.Event and fanned out to every
// subscriber (the hub turns them into SSE frames).
//
// What it actually delivers on Hermes 0.23.1, stated plainly rather than
// over-promised:
//   - every event of a turn this process is running (a Send on the same
//     connection), which is what makes a hub's live view move while roost is
//     sending;
//   - the global `sessions.changed` notifications the gateway pushes to every
//     connected client, which is what makes a client re-list;
//   - nothing for a session nobody resumed: the gateway only streams a session
//     to a connection that holds it. roost does not resume every session just to
//     listen (a resume answers with the whole transcript — megabytes), so a
//     session that only the user's own TUI is driving is not streamed here.
//     That is a limit of the transport, not a bug in the mapping.
//
// The returned channel is closed when ctx ends, so a disconnected SSE client
// leaves no goroutine behind (docs/PRINCIPLES.md rule 8).
func (a *Adapter) Watch(ctx context.Context) (<-chan proto.Event, error) {
	// A watch is only useful with a connection; starting it here also means
	// `serve` begins the handshake on the first SSE client instead of at boot.
	if _, err := a.waitConnected(ctx); err != nil {
		return nil, err
	}
	ch := make(chan proto.Event, listenerBuffer)

	a.mu.Lock()
	id := a.nextSub
	a.nextSub++
	a.listeners[id] = ch
	a.mu.Unlock()

	go func() {
		<-ctx.Done()
		a.mu.Lock()
		if cur, ok := a.listeners[id]; ok && cur == ch {
			delete(a.listeners, id)
			close(ch)
		}
		a.mu.Unlock()
	}()
	return ch, nil
}
