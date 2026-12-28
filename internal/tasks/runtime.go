package tasks

import (
	"context"

	"github.com/vst93/roost/internal/version/fallback"
)

// RuntimeStatus is GET /v1/task-runtime's runtime object: what this server
// runs, whether herdr is reachable, and the scheduler's current state.
type RuntimeStatus struct {
	Version   string `json:"version"`
	HostID    string `json:"host_id"`
	HerdrOK   bool   `json:"herdr_ok"`
	HerdrVer  string `json:"herdr_version,omitempty"`
	HerdrErr  string `json:"herdr_error,omitempty"`
	Enabled   bool   `json:"enabled"`
	Paused    bool   `json:"paused"`
	MaxConc   int    `json:"max_concurrency"`
	Active    int    `json:"active"`
	Queued    int    `json:"queued"`
	AutoSched bool   `json:"auto_schedule"`
}

// runtimeStatus gathers the runtime status: the build version, the host id
// and scheduler settings/counts from HostStatus, and a live herdr probe.
func (m *Module) runtimeStatus(ctx context.Context) RuntimeStatus {
	out := RuntimeStatus{
		Version: fallback.Version,
		Enabled: m != nil,
	}
	if m == nil {
		return out
	}
	if host, err := m.st.HostStatus(ctx); err == nil {
		out.HostID = host.ID
		out.Paused = host.Paused
		out.MaxConc = host.MaxConcurrency
		out.Active = host.Active
		out.Queued = host.Queued
		out.AutoSched = !host.Paused
	}
	if _, err := m.herdr.panes(ctx); err != nil {
		out.HerdrErr = err.Error()
	} else {
		out.HerdrOK = true
	}
	return out
}
