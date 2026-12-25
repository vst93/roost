package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// DiscoverTargets asks a relay server for its configured targets. The token
// is the relay bearer token; the caller's context bounds the request.
func DiscoverTargets(ctx context.Context, base, token string) ([]Target, error) {
	url := strings.TrimRight(strings.TrimSpace(base), "/") + "/v1/targets"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil, fmt.Errorf("relay targets: HTTP %d", resp.StatusCode)
	}
	var out struct {
		Targets []Target `json:"targets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return out.Targets, nil
}

// PickTargetID chooses the target a client of one kind should dial. A target
// whose ID equals the kind name is the relay's compatibility alias and wins;
// otherwise the first ID in sorted order is picked. No matching kind is empty.
func PickTargetID(targets []Target, kind string) string {
	var ids []string
	for _, t := range targets {
		if t.Kind != kind {
			continue
		}
		if t.ID == kind {
			return t.ID
		}
		ids = append(ids, t.ID)
	}
	if len(ids) == 0 {
		return ""
	}
	sort.Strings(ids)
	return ids[0]
}
