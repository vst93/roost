package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vst93/roost/internal/relay"
)

// configFile is the JSON file `roostd service install` writes under roost's
// own config directory and `roostd serve -config <path>` reads. Pointer fields
// distinguish "absent" (keep the built-in default) from an explicit empty
// string (disable that target).
type configFile struct {
	Listen          *string        `json:"listen,omitempty"`
	Socket          *string        `json:"socket,omitempty"`
	Token           *string        `json:"token,omitempty"`
	Hermes          *string        `json:"hermes,omitempty"`
	HermesToken     *string        `json:"hermes_token,omitempty"`
	HerdrTui        *string        `json:"herdr_tui,omitempty"`
	HerdrTuiClient  *string        `json:"herdr_tui_client,omitempty"`
	HerdrCore       *string        `json:"herdr_core,omitempty"`
	HerdrCoreClient *string        `json:"herdr_core_client,omitempty"`
	TLSCert         *string        `json:"tls_cert,omitempty"`
	TLSKey          *string        `json:"tls_key,omitempty"`
	AllowOrigins    []string       `json:"allow_origins,omitempty"`
	Targets         []targetConfig `json:"targets,omitempty"`
	Tasks           *bool          `json:"tasks,omitempty"`
	TasksDir        *string        `json:"tasks_dir,omitempty"`
}

type targetConfig struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Addr       string `json:"addr"`
	ClientAddr string `json:"client_addr,omitempty"`
	Token      string `json:"token,omitempty"`
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

// taskConfig is the Tasks module state that belongs in roostd.json but not in
// relay.Config (whose Tasks field is the HTTP handler installed at startup).
// parseFlags records what the next saveConfigFile should write: flags and the
// loaded config file have already been merged, so an omitted flag keeps the
// file's value instead of wiping the Tasks module.
type taskConfigState struct {
	set     bool
	enabled *bool
	dir     string
}

var savedTaskConfig taskConfigState

func defaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "roost", "roostd.json"), nil
}

func loadConfigFile(path string) (*configFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	return &cfg, nil
}

// configArg finds -config before the flag set is built, so the file can supply
// defaults for every other flag.
func configArg(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-config" || a == "--config":
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		case strings.HasPrefix(a, "-config="):
			return strings.TrimPrefix(a, "-config=")
		case strings.HasPrefix(a, "--config="):
			return strings.TrimPrefix(a, "--config=")
		}
	}
	return ""
}

// saveConfigFile writes the serve configuration to path with 0600 permissions
// through a temp file, because it carries the relay bearer token.
func saveConfigFile(path string, cfg relay.Config) error {
	out := configFile{
		Listen:       strPtr(cfg.ListenAddr),
		Socket:       strPtr(cfg.SocketPath),
		Token:        strPtr(cfg.Token),
		TLSCert:      strPtr(cfg.TLSCertFile),
		TLSKey:       strPtr(cfg.TLSKeyFile),
		AllowOrigins: append([]string(nil), cfg.AllowedOrigins...),
	}
	if savedTaskConfig.set {
		if savedTaskConfig.enabled != nil {
			out.Tasks = boolPtr(*savedTaskConfig.enabled)
		}
		if savedTaskConfig.dir != "" {
			out.TasksDir = strPtr(savedTaskConfig.dir)
		}
	} else if prev, err := loadConfigFile(path); err == nil {
		// No serve flags were parsed (e.g. a direct saveConfigFile call):
		// keep the Tasks settings already on disk rather than dropping them.
		if prev.Tasks != nil {
			out.Tasks = boolPtr(*prev.Tasks)
		}
		if prev.TasksDir != nil && *prev.TasksDir != "" {
			out.TasksDir = strPtr(*prev.TasksDir)
		}
	}
	for _, t := range cfg.Targets {
		out.Targets = append(out.Targets, targetConfig{
			ID:         t.ID,
			Kind:       t.Kind,
			Addr:       t.Addr,
			ClientAddr: t.ClientAddr,
			Token:      t.Token,
		})
		// Legacy fields keep the first target of each kind so older roostd
		// binaries can still read a file written by this one.
		switch t.Kind {
		case "hermes":
			if out.Hermes == nil {
				out.Hermes = strPtr(t.Addr)
				out.HermesToken = strPtr(t.Token)
			}
		case "herdr-tui":
			if out.HerdrTui == nil {
				out.HerdrTui = strPtr(t.Addr)
				out.HerdrTuiClient = strPtr(t.ClientAddr)
			}
		case "herdr-core":
			if out.HerdrCore == nil {
				out.HerdrCore = strPtr(t.Addr)
				out.HerdrCoreClient = strPtr(t.ClientAddr)
			}
		}
	}
	// Disabled targets stay present as empty strings so a later
	// `serve -config` does not rediscover sockets the person turned off.
	if out.Hermes == nil {
		out.Hermes = strPtr("")
	}
	if out.HerdrTui == nil {
		out.HerdrTui = strPtr("")
	}
	if out.HerdrCore == nil {
		out.HerdrCore = strPtr("")
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".roostd-config-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
