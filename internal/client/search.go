package client

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

const searchConcurrency = 4

// SearchUpdate is a completed source, not a claim that its entire history was
// searched. Hits carry the same source-qualified session keys as Search.
// Progress is serialized on the SearchProgress caller, never on worker threads.
type SearchUpdate struct {
	Source           core.SourceID
	Hits             []core.SearchHit
	Err              error
	Completed, Total int
}

// SearchProgress publishes each source as it finishes. At most four adapter
// searches run across this Client, including overlapping/cancelled queries.
// Cancellation stops callbacks promptly; an adapter which ignores cancellation
// retains its slot until it returns instead of permitting unbounded new I/O.
func (c *Client) SearchProgress(ctx context.Context, src core.SourceID, query string, limit int, publish func(SearchUpdate)) error {
	var ids []core.SourceID
	for _, conn := range c.Conns() {
		if src != "" && src != conn.Source.ID {
			continue
		}
		if _, ok := conn.Adapter.(adapter.Searcher); ok {
			ids = append(ids, conn.Source.ID)
		}
	}
	return c.SearchProgressSources(ctx, ids, query, limit, publish)
}

// SearchProgressSources searches only the listed sources, which is how the
// sidebar keeps transcript search inside the inventory and filters it shows.
// The caller owns the order; unavailable or non-searching sources are skipped.
func (c *Client) SearchProgressSources(ctx context.Context, sources []core.SourceID, query string, limit int, publish func(SearchUpdate)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-c.searchClosed:
		return errors.New("client closed")
	default:
	}
	var ids []core.SourceID
	for _, id := range sources {
		conn, ok := c.Conn(id)
		if !ok {
			continue
		}
		if _, ok := conn.Adapter.(adapter.Searcher); ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan core.SourceID, len(ids))
	for _, id := range ids {
		jobs <- id
	}
	close(jobs)
	results := make(chan SearchUpdate, searchConcurrency)
	var workers sync.WaitGroup
	for range min(searchConcurrency, len(ids)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				var id core.SourceID
				select {
				case <-runCtx.Done():
					return
				case <-c.searchClosed:
					return
				case next, ok := <-jobs:
					if !ok {
						return
					}
					id = next
				}
				// The shared gate also prevents query changes from multiplying requests
				// against adapters still unwinding their previous cancellation.
				select {
				case <-runCtx.Done():
					return
				case <-c.searchClosed:
					return
				case c.searchSlots <- struct{}{}:
				}
				result := c.searchSource(runCtx, id, query, limit)
				<-c.searchSlots
				select {
				case <-runCtx.Done():
					return
				case <-c.searchClosed:
					return
				case results <- result:
				}
			}
		}()
	}
	go func() { workers.Wait(); close(results) }()
	completed := 0
	var joined error
	for {
		select {
		case <-ctx.Done():
			return errors.Join(joined, ctx.Err())
		case <-c.searchClosed:
			return errors.Join(joined, errors.New("client closed"))
		case result, ok := <-results:
			if err := ctx.Err(); err != nil {
				return errors.Join(joined, err)
			}
			select {
			case <-c.searchClosed:
				return errors.Join(joined, errors.New("client closed"))
			default:
			}
			if !ok {
				return joined
			}
			completed++
			result.Completed, result.Total = completed, len(ids)
			joined = errors.Join(joined, result.Err)
			if publish != nil {
				publish(result)
			}
		}
	}
}
func (c *Client) searchSource(ctx context.Context, id core.SourceID, query string, limit int) SearchUpdate {
	result := SearchUpdate{Source: id}
	if err := ctx.Err(); err != nil {
		result.Err = err
		return result
	}
	conn, ok := c.Conn(id)
	if !ok || conn.State != StateConnected {
		result.Err = fmt.Errorf("%s: source unavailable", id)
		return result
	}
	searcher, ok := conn.Adapter.(adapter.Searcher)
	if !ok {
		result.Err = fmt.Errorf("%s: search unavailable", id)
		return result
	}
	hits, err := searcher.Search(ctx, query, limit)
	if err != nil {
		result.Err = fmt.Errorf("%s: %w", id, err)
		return result
	}
	if err := ctx.Err(); err != nil {
		result.Err = err
		return result
	}
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	// Do not rewrite storage owned by an adapter or another concurrent query.
	result.Hits = append([]core.SearchHit(nil), hits...)
	for i := range result.Hits {
		result.Hits[i].Session = string(id) + "\x00" + result.Hits[i].Session
	}
	return result
}

// Search preserves the aggregate interface and stable source ordering for
// non-interactive callers. Interactive search uses SearchProgress directly.
func (c *Client) Search(ctx context.Context, src core.SourceID, query string, limit int) ([]core.SearchHit, error) {
	var batches []SearchUpdate
	err := c.SearchProgress(ctx, src, query, limit, func(update SearchUpdate) { batches = append(batches, update) })
	sort.Slice(batches, func(i, j int) bool { return batches[i].Source < batches[j].Source })
	var hits []core.SearchHit
	for _, batch := range batches {
		hits = append(hits, batch.Hits...)
	}
	return hits, err
}
