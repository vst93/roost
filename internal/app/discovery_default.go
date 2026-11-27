//go:build !e2e

package app

import "github.com/vst93/roost/internal/discovery"

func discoveryEndpoints() []discovery.Endpoint { return discovery.Defaults() }
