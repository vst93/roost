// Command roostd is the roost hub daemon. In M0-H it only exposes the
// read-only Hermes adapter through three subcommands; the daemon, HTTP/SSE
// transport and client UI land in later milestones.
//
//	roostd sessions   --agent hermes --json [--limit N] [--include-background] [--db PATH]
//	roostd transcript --agent hermes --id ID --json [--since-id N] [--limit N] [--db PATH]
//	roostd search     --agent hermes --q KW --json [--limit N] [--db PATH]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/hermes"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "roostd: "+err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("missing subcommand")
	}
	cmd, rest := args[0], args[1:]
	ctx := context.Background()

	switch cmd {
	case "sessions":
		return cmdSessions(ctx, rest)
	case "transcript":
		return cmdTranscript(ctx, rest)
	case "search":
		return cmdSearch(ctx, rest)
	case "-h", "--help", "help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("unknown subcommand %q", cmd)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `roostd — roost hub (M0-H read-only slice)

  roostd sessions   --agent hermes --json [--limit N] [--include-background] [--db PATH]
  roostd transcript --agent hermes --id ID --json [--since-id N] [--limit N] [--db PATH]
  roostd search     --agent hermes --q KW --json [--limit N] [--db PATH]

--db defaults to ~/.hermes/state.db (opened read-only). --json is the only
supported output format in this milestone.
`)
}

// defaultFlags registers the flags every subcommand shares.
type commonFlags struct {
	agent string
	json  bool
	db    string
}

func (c *commonFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&c.agent, "agent", hermes.AgentName, "agent adapter to use")
	fs.BoolVar(&c.json, "json", false, "emit JSON (currently the only format)")
	fs.StringVar(&c.db, "db", "", "path to Hermes state.db (default ~/.hermes/state.db)")
}

// openAdapter constructs the requested adapter. Only Hermes exists in M0-H.
func openAdapter(name, dbPath string) (agent.Adapter, func() error, error) {
	switch name {
	case "", hermes.AgentName:
		a, err := hermes.Open(dbPath)
		if err != nil {
			return nil, nil, err
		}
		return a, a.Close, nil
	default:
		return nil, nil, fmt.Errorf("unknown agent %q (known: %s)", name, hermes.AgentName)
	}
}

func emit(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func cmdSessions(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	var (
		cf         commonFlags
		limit      int
		background bool
	)
	cf.register(fs)
	fs.IntVar(&limit, "limit", 0, "maximum sessions (0 = all)")
	fs.BoolVar(&background, "include-background", false, "also list cron/subagent sessions")
	if err := fs.Parse(args); err != nil {
		return err
	}
	a, closeFn, err := openAdapter(cf.agent, cf.db)
	if err != nil {
		return err
	}
	defer closeFn()

	sessions, err := a.List(ctx, agent.ListOptions{Limit: limit, IncludeBackground: background})
	if err != nil {
		return err
	}
	// Adapters always return a non-nil slice, so this encodes as [] not null.
	return emit(sessions)
}

func cmdTranscript(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("transcript", flag.ContinueOnError)
	var (
		cf      commonFlags
		id      string
		sinceID int64
		limit   int
	)
	cf.register(fs)
	fs.StringVar(&id, "id", "", "session id (required)")
	fs.Int64Var(&sinceID, "since-id", 0, "resume after this messages.id cursor")
	fs.IntVar(&limit, "limit", 0, "maximum message rows (0 = all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if id == "" {
		return errors.New("transcript: --id is required")
	}
	a, closeFn, err := openAdapter(cf.agent, cf.db)
	if err != nil {
		return err
	}
	defer closeFn()

	events, _, err := a.Transcript(ctx, id, agent.Cursor{SinceID: sinceID}, limit)
	if err != nil {
		return err
	}
	return emit(events)
}

func cmdSearch(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	var (
		cf    commonFlags
		query string
		limit int
	)
	cf.register(fs)
	fs.StringVar(&query, "q", "", "search keyword (required)")
	fs.IntVar(&limit, "limit", hermes.DefaultSearchLimit, "maximum hits")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if query == "" {
		return errors.New("search: --q is required")
	}
	a, closeFn, err := openAdapter(cf.agent, cf.db)
	if err != nil {
		return err
	}
	defer closeFn()

	hits, err := a.Search(ctx, query, agent.SearchOptions{Limit: limit})
	if err != nil {
		return err
	}
	return emit(hits)
}
