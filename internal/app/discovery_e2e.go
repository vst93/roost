//go:build e2e

package app

import (
	"encoding/json"
	"os"

	"github.com/vst93/roost/internal/discovery"
)

// Automation builds must opt into an explicit fixture endpoint allowlist.
// No file, invalid JSON, or missing variable means no discovery, never a
// fallback to the developer's real localhost/runtime directories.
func discoveryEndpoints() []discovery.Endpoint {
	data, err := os.ReadFile(os.Getenv("ROOST_DISCOVERY_FIXTURE"))
	if err != nil {
		return nil
	}
	var endpoints []discovery.Endpoint
	if json.Unmarshal(data, &endpoints) != nil {
		return nil
	}
	return endpoints
}
