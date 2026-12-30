package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/vst93/roost/internal/tasks"
)

// runTasksCommand is `roostd tasks …`: a thin CLI over internal/tasks.Client.
// Global flags (-server, -token, -json) may appear before or after the
// subcommand; they are peeled out first and the rest goes to the subcommand.
func runTasksCommand(args []string, stdout, stderr io.Writer) int {
	var server, token string
	jsonOut := false
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-server" || a == "--server":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "roostd tasks: -server needs a value")
				return 2
			}
			server = args[i+1]
			i++
		case strings.HasPrefix(a, "-server="):
			server = strings.TrimPrefix(a, "-server=")
		case a == "-token" || a == "--token":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "roostd tasks: -token needs a value")
				return 2
			}
			token = args[i+1]
			i++
		case strings.HasPrefix(a, "-token="):
			token = strings.TrimPrefix(a, "-token=")
		case a == "-json" || a == "--json":
			jsonOut = true
		case strings.HasPrefix(a, "-json="):
			v, err := strconv.ParseBool(strings.TrimPrefix(a, "-json="))
			if err != nil {
				fmt.Fprintf(stderr, "roostd tasks: bad -json value %q\n", a)
				return 2
			}
			jsonOut = v
		default:
			rest = append(rest, a)
		}
	}
	if server == "" {
		server = os.Getenv("ROOST_RELAY_SERVER")
	}
	if server == "" {
		server = "http://127.0.0.1:9443"
	}
	if token == "" {
		token = os.Getenv("ROOST_RELAY_TOKEN")
	}
	cli := &tasksCLI{client: tasks.NewClient(server, nil, token), stdout: stdout, stderr: stderr, jsonOut: jsonOut}

	if len(rest) == 0 {
		cli.usage()
		return 2
	}
	cmd, sub := rest[0], rest[1:]
	switch cmd {
	case "spaces":
		return cli.spaces(sub)
	case "agents":
		return cli.agents(sub)
	case "list":
		return cli.list(sub)
	case "create":
		return cli.create(sub)
	case "get":
		return cli.get(sub)
	case "start", "retry", "reopen", "cancel", "stop", "pause", "accept", "merge", "push":
		return cli.action(cmd, sub)
	case "request-changes":
		return cli.requestChanges(sub)
	case "run-now":
		return cli.runNow(sub)
	case "reorder":
		return cli.reorder(sub)
	case "explain":
		return cli.explain(sub)
	case "approve":
		return cli.approve(sub)
	case "comment", "steer":
		return cli.message(cmd, sub)
	case "events":
		return cli.events(sub)
	case "prune":
		return cli.prune(sub)
	case "inbox":
		return cli.inbox(sub)
	case "help", "-h", "--help":
		cli.usage()
		return 0
	default:
		fmt.Fprintf(stderr, "roostd tasks: unknown subcommand %q\n", cmd)
		cli.usage()
		return 2
	}
}

type tasksCLI struct {
	client  *tasks.Client
	stdout  io.Writer
	stderr  io.Writer
	jsonOut bool
}

func (c *tasksCLI) usage() {
	fmt.Fprint(c.stderr, "Usage: roostd tasks <spaces|agents|list|get|create|start|run-now|reorder|explain|approve|accept|merge|push|request-changes|cancel|stop|retry|reopen|comment|steer|events|inbox|prune> [flags]\n\n"+
		"Global flags (before or after the subcommand):\n"+
		"  -server URL   relay server (default ROOST_RELAY_SERVER or http://127.0.0.1:9443)\n"+
		"  -token TOKEN  bearer token (default ROOST_RELAY_TOKEN)\n"+
		"  -json         print raw JSON where supported\n"+
		"  prune         delete events older than -days in the local tasks.db (-db path, -dry-run)\n")
}

// fail reports an API or transport error and returns the API-error exit code.
func (c *tasksCLI) fail(err error) int {
	var apiErr *tasks.APIError
	if errors.As(err, &apiErr) {
		fmt.Fprintf(c.stderr, "roostd tasks: %s: %s\n", apiErr.Code, apiErr.Message)
		return 1
	}
	fmt.Fprintf(c.stderr, "roostd tasks: %v\n", err)
	return 1
}

func (c *tasksCLI) usageErr(format string, a ...any) int {
	fmt.Fprintf(c.stderr, "roostd tasks: "+format+"\n", a...)
	return 2
}

func (c *tasksCLI) parse(fs *flag.FlagSet, args []string) (int, bool) {
	fs.SetOutput(c.stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return 2, false
	}
	return 0, true
}

func (c *tasksCLI) writeJSON(v any) int {
	enc := json.NewEncoder(c.stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return c.fail(err)
	}
	return 0
}

func (c *tasksCLI) agents(args []string) int {
	if len(args) == 0 {
		return c.usageErr("agents needs a subcommand: list, create, delete")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		fs := flag.NewFlagSet("roostd tasks agents list", flag.ContinueOnError)
		if code, ok := c.parse(fs, rest); !ok {
			return code
		}
		if fs.NArg() > 0 {
			return c.usageErr("unexpected arguments: %s", strings.Join(fs.Args(), " "))
		}
		agents, err := c.client.ListAgents(context.Background())
		if err != nil {
			return c.fail(err)
		}
		if c.jsonOut {
			return c.writeJSON(map[string]any{"agents": agents})
		}
		tw := tabwriter.NewWriter(c.stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tKIND\tMODEL\tARGS")
		for _, a := range agents {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", a.ID, a.Name, a.Kind, a.Model, a.Args)
		}
		if err := tw.Flush(); err != nil {
			return c.fail(err)
		}
		return 0
	case "create":
		fs := flag.NewFlagSet("roostd tasks agents create", flag.ContinueOnError)
		name := fs.String("name", "", "agent name")
		kind := fs.String("kind", "", "agent kind: pi, codex or claude")
		model := fs.String("model", "", "model id passed to the agent as --model")
		args := fs.String("args", "", "extra agent CLI arguments")
		instructions := fs.String("instructions", "", "fixed instructions prepended to prompts")
		if code, ok := c.parse(fs, rest); !ok {
			return code
		}
		if fs.NArg() > 0 {
			return c.usageErr("unexpected arguments: %s", strings.Join(fs.Args(), " "))
		}
		if *name == "" || *kind == "" {
			return c.usageErr("agents create needs -name and -kind")
		}
		a, err := c.client.CreateAgent(context.Background(), tasks.Agent{
			Name: *name, Kind: *kind, Model: *model, Args: *args, Instructions: *instructions,
		})
		if err != nil {
			return c.fail(err)
		}
		if c.jsonOut {
			return c.writeJSON(map[string]any{"agent": a})
		}
		fmt.Fprintf(c.stdout, "%s\t%s kind=%s\n", a.ID, a.Name, a.Kind)
		return 0
	case "delete":
		fs := flag.NewFlagSet("roostd tasks agents delete", flag.ContinueOnError)
		if code, ok := c.parse(fs, rest); !ok {
			return code
		}
		if fs.NArg() != 1 {
			return c.usageErr("usage: roostd tasks agents delete <id>")
		}
		id := fs.Arg(0)
		if err := c.client.DeleteAgent(context.Background(), id); err != nil {
			return c.fail(err)
		}
		fmt.Fprintf(c.stdout, "deleted %s\n", id)
		return 0
	default:
		return c.usageErr("unknown agents subcommand %q", sub)
	}
}

func (c *tasksCLI) spaces(args []string) int {
	if len(args) == 0 {
		return c.usageErr("spaces needs a subcommand: list, create, get, delete")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		fs := flag.NewFlagSet("roostd tasks spaces list", flag.ContinueOnError)
		if code, ok := c.parse(fs, rest); !ok {
			return code
		}
		if fs.NArg() > 0 {
			return c.usageErr("unexpected arguments: %s", strings.Join(fs.Args(), " "))
		}
		spaces, err := c.client.ListSpaces(context.Background())
		if err != nil {
			return c.fail(err)
		}
		if c.jsonOut {
			return c.writeJSON(map[string]any{"spaces": spaces})
		}
		tw := tabwriter.NewWriter(c.stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tBASE_DIR\tBRANCH\tAGENT\tCONC")
		for _, sp := range spaces {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\n", sp.ID, sp.Name, sp.BaseDir, sp.TargetBranch, sp.Agent, sp.Concurrency)
		}
		if err := tw.Flush(); err != nil {
			return c.fail(err)
		}
		return 0
	case "create":
		fs := flag.NewFlagSet("roostd tasks spaces create", flag.ContinueOnError)
		name := fs.String("name", "", "space name")
		baseDir := fs.String("base-dir", "", "existing absolute checkout directory")
		agent := fs.String("agent", "", "agent kind herdr runs")
		agentID := fs.String("agent-id", "", "task agent id to use for this space")
		branch := fs.String("branch", "", "target branch")
		concurrency := fs.Int("concurrency", 2, "max concurrent tasks")
		remote := fs.String("remote", "", "git remote for pushes")
		autoPushTarget := fs.Bool("auto-push-target", false, "push the target branch after merge")
		manualAccept := fs.Bool("manual-accept", false, "require approve before done")
		delivery := fs.String("delivery", "", "delivery mode: auto, manual or none")
		isolation := fs.String("isolation", "direct", "isolation mode: direct or worktree")
		autoAccept := fs.Bool("auto-accept", false, "accept verified runs automatically without waiting in review")
		noHumanReview := fs.Bool("no-human-review", false, "alias of -auto-accept")
		autoMerge := fs.Bool("auto-merge", false, "merge the task feature branch into the target branch")
		autoRetry := fs.Bool("auto-retry", false, "retry failed runs automatically")
		maxAutoRetries := fs.Int("max-auto-retries", 2, "max automatic retries per failure streak")
		autoCommit := fs.Bool("auto-commit", true, "commit agent changes on the task branch automatically")
		model := fs.String("model", "", "model id passed to the agent as --model")
		agentArgs := fs.String("agent-args", "", "extra agent CLI arguments")
		instructions := fs.String("instructions", "", "workspace instructions prepended to every task prompt")
		target := fs.String("target", "", "target checkout directory")
		if code, ok := c.parse(fs, rest); !ok {
			return code
		}
		if fs.NArg() > 0 {
			return c.usageErr("unexpected arguments: %s", strings.Join(fs.Args(), " "))
		}
		if *name == "" || *baseDir == "" || *agent == "" || *branch == "" {
			return c.usageErr("spaces create needs -name, -base-dir, -agent and -branch")
		}
		sp := tasks.Space{
			Name:           *name,
			BaseDir:        *baseDir,
			Agent:          *agent,
			AgentID:        *agentID,
			TargetBranch:   *branch,
			Concurrency:    *concurrency,
			Remote:         *remote,
			AutoPushTarget: *autoPushTarget,
			ManualAccept:   *manualAccept,
			Isolation:      *isolation,
			AutoSchedule:   true,
			AutoCommit:     *autoCommit,
			AutoMerge:      *autoMerge,
			HumanReview:    !(*autoAccept || *noHumanReview),
			AutoRetry:      *autoRetry,
			MaxAutoRetries: *maxAutoRetries,
			Model:          *model,
			AgentArgs:      *agentArgs,
			Instructions:   *instructions,
			Target:         *target,
		}
		if *delivery != "" {
			sp.Delivery = *delivery
		}
		sp, err := c.client.CreateSpace(context.Background(), sp)
		if err != nil {
			return c.fail(err)
		}
		if c.jsonOut {
			return c.writeJSON(map[string]any{"space": sp})
		}
		if sp.Model != "" {
			fmt.Fprintf(c.stdout, "%s\t%s branch=%s agent=%s model=%s conc=%d\n", sp.ID, sp.Name, sp.TargetBranch, sp.Agent, sp.Model, sp.Concurrency)
		} else {
			fmt.Fprintf(c.stdout, "%s\t%s branch=%s agent=%s conc=%d\n", sp.ID, sp.Name, sp.TargetBranch, sp.Agent, sp.Concurrency)
		}
		return 0
	case "get":
		fs := flag.NewFlagSet("roostd tasks spaces get", flag.ContinueOnError)
		if code, ok := c.parse(fs, rest); !ok {
			return code
		}
		if fs.NArg() != 1 {
			return c.usageErr("usage: roostd tasks spaces get <id>")
		}
		sp, err := c.client.GetSpace(context.Background(), fs.Arg(0))
		if err != nil {
			return c.fail(err)
		}
		if c.jsonOut {
			return c.writeJSON(map[string]any{"space": sp})
		}
		tw := tabwriter.NewWriter(c.stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintf(tw, "ID\t%s\n", sp.ID)
		fmt.Fprintf(tw, "Name\t%s\n", sp.Name)
		fmt.Fprintf(tw, "BaseDir\t%s\n", sp.BaseDir)
		fmt.Fprintf(tw, "Branch\t%s\n", sp.TargetBranch)
		fmt.Fprintf(tw, "Agent\t%s\n", sp.Agent)
		fmt.Fprintf(tw, "Concurrency\t%d\n", sp.Concurrency)
		if sp.Target != "" {
			fmt.Fprintf(tw, "Target\t%s\n", sp.Target)
		}
		if sp.Remote != "" {
			fmt.Fprintf(tw, "Remote\t%s\n", sp.Remote)
		}
		fmt.Fprintf(tw, "AutoCommit\t%t\n", sp.AutoCommit)
		fmt.Fprintf(tw, "AutoAccept\t%t\n", !sp.HumanReview)
		fmt.Fprintf(tw, "AutoMerge\t%t\n", sp.AutoMerge)
		fmt.Fprintf(tw, "AutoPushTarget\t%t\n", sp.AutoPushTarget)
		fmt.Fprintf(tw, "ManualAccept\t%t\n", sp.ManualAccept)
		if err := tw.Flush(); err != nil {
			return c.fail(err)
		}
		return 0
	case "delete":
		fs := flag.NewFlagSet("roostd tasks spaces delete", flag.ContinueOnError)
		if code, ok := c.parse(fs, rest); !ok {
			return code
		}
		if fs.NArg() != 1 {
			return c.usageErr("usage: roostd tasks spaces delete <id>")
		}
		id := fs.Arg(0)
		if err := c.client.DeleteSpace(context.Background(), id); err != nil {
			return c.fail(err)
		}
		fmt.Fprintf(c.stdout, "deleted %s\n", id)
		return 0
	default:
		return c.usageErr("unknown spaces subcommand %q", sub)
	}
}

func (c *tasksCLI) list(args []string) int {
	fs := flag.NewFlagSet("roostd tasks list", flag.ContinueOnError)
	space := fs.String("space", "", "filter by space id")
	state := fs.String("state", "", "filter by state")
	limit := fs.Int("limit", 0, "max tasks")
	if code, ok := c.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		return c.usageErr("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	items, next, err := c.client.ListTasks(context.Background(), tasks.TaskFilter{SpaceID: *space, State: *state, Limit: *limit})
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"tasks": items, "next": next})
	}
	tw := tabwriter.NewWriter(c.stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATE\tPRIORITY\tTITLE")
	for _, t := range items {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", t.ID, t.State, t.Priority, t.Title)
	}
	if err := tw.Flush(); err != nil {
		return c.fail(err)
	}
	return 0
}

func (c *tasksCLI) create(args []string) int {
	fs := flag.NewFlagSet("roostd tasks create", flag.ContinueOnError)
	space := fs.String("space", "", "space id")
	title := fs.String("title", "", "task title")
	body := fs.String("body", "", "task body")
	acceptance := fs.String("acceptance", "", "acceptance criteria")
	priority := fs.Int("priority", 0, "higher runs first")
	delivery := fs.String("delivery", "", "delivery mode: auto, manual or none")
	agentID := fs.String("agent-id", "", "task agent id to use for this task")
	deps := fs.String("deps", "", "comma-separated dependency task ids")
	if code, ok := c.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		return c.usageErr("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *space == "" || *title == "" {
		return c.usageErr("create needs -space and -title")
	}
	var depList []string
	for _, d := range strings.Split(*deps, ",") {
		if d = strings.TrimSpace(d); d != "" {
			depList = append(depList, d)
		}
	}
	task := tasks.Task{
		SpaceID:    *space,
		AgentID:    *agentID,
		Title:      *title,
		Body:       *body,
		Acceptance: *acceptance,
		Priority:   *priority,
		Deps:       depList,
	}
	if *delivery != "" {
		task.Delivery = *delivery
	}
	t, err := c.client.CreateTask(context.Background(), task)
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"task": t})
	}
	fmt.Fprintln(c.stdout, t.ID)
	return 0
}

func (c *tasksCLI) get(args []string) int {
	fs := flag.NewFlagSet("roostd tasks get", flag.ContinueOnError)
	if code, ok := c.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return c.usageErr("usage: roostd tasks get <id>")
	}
	t, runs, err := c.client.GetTask(context.Background(), fs.Arg(0))
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"task": t, "runs": runs})
	}
	tw := tabwriter.NewWriter(c.stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintf(tw, "ID\t%s\n", t.ID)
	fmt.Fprintf(tw, "Space\t%s\n", t.SpaceID)
	fmt.Fprintf(tw, "State\t%s\n", t.State)
	fmt.Fprintf(tw, "Priority\t%d\n", t.Priority)
	fmt.Fprintf(tw, "Title\t%s\n", t.Title)
	if t.Body != "" {
		fmt.Fprintf(tw, "Body\t%s\n", t.Body)
	}
	if t.Acceptance != "" {
		fmt.Fprintf(tw, "Acceptance\t%s\n", t.Acceptance)
	}
	if len(t.Deps) > 0 {
		fmt.Fprintf(tw, "Deps\t%s\n", strings.Join(t.Deps, ","))
	}
	if err := tw.Flush(); err != nil {
		return c.fail(err)
	}
	if len(runs) > 0 {
		last := runs[len(runs)-1]
		for _, r := range runs[1:] {
			if r.Seq > last.Seq {
				last = r
			}
		}
		d := last.Delivery
		summary := fmt.Sprintf("verified=%t pushed=%t", d.Verified, d.Pushed)
		if d.Integration != "" {
			summary += " integration=" + d.Integration
		}
		if d.CandidateSHA != "" {
			summary += " candidate=" + d.CandidateSHA
		}
		if d.Note != "" {
			summary += " note=" + d.Note
		}
		fmt.Fprintf(c.stdout, "Run %d\tstate=%s phase=%s delivery: %s\n", last.Seq, last.State, last.Phase, summary)
	}
	return 0
}

func (c *tasksCLI) action(action string, args []string) int {
	fs := flag.NewFlagSet("roostd tasks "+action, flag.ContinueOnError)
	if code, ok := c.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return c.usageErr("usage: roostd tasks %s <id>", action)
	}
	var t tasks.Task
	var err error
	switch action {
	case "accept":
		t, err = c.client.AcceptTask(context.Background(), fs.Arg(0))
	case "merge":
		t, err = c.client.MergeTask(context.Background(), fs.Arg(0))
	case "push":
		t, err = c.client.PushTask(context.Background(), fs.Arg(0))
	default:
		t, _, err = c.client.TaskAction(context.Background(), fs.Arg(0), action, "")
	}
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"task": t})
	}
	fmt.Fprintln(c.stdout, t.State)
	return 0
}

func (c *tasksCLI) runNow(args []string) int {
	fs := flag.NewFlagSet("roostd tasks run-now", flag.ContinueOnError)
	if code, ok := c.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return c.usageErr("usage: roostd tasks run-now <id>")
	}
	t, err := c.client.RunTaskNow(context.Background(), fs.Arg(0))
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"task": t})
	}
	fmt.Fprintln(c.stdout, t.State)
	return 0
}

func (c *tasksCLI) reorder(args []string) int {
	if len(args) != 2 {
		return c.usageErr("usage: roostd tasks reorder <id> <position>")
	}
	pos, err := strconv.Atoi(args[1])
	if err != nil {
		return c.usageErr("reorder position must be an integer")
	}
	t, err := c.client.ReorderTask(context.Background(), args[0], pos)
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"task": t})
	}
	fmt.Fprintf(c.stdout, "%d\n", t.Position)
	return 0
}

func (c *tasksCLI) explain(args []string) int {
	if len(args) != 1 {
		return c.usageErr("usage: roostd tasks explain <id>")
	}
	ex, err := c.client.ExplainTask(context.Background(), args[0])
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"explain": ex})
	}
	fmt.Fprintln(c.stdout, ex.BlockedReason)
	return 0
}

func (c *tasksCLI) approve(args []string) int {
	fs := flag.NewFlagSet("roostd tasks approve", flag.ContinueOnError)
	candidate := fs.String("candidate", "", "candidate commit SHA being approved (optional)")
	if code, ok := c.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return c.usageErr("usage: roostd tasks approve <id> [-candidate <sha>]")
	}
	var t tasks.Task
	var err error
	if *candidate != "" {
		t, err = c.client.ApproveTask(context.Background(), fs.Arg(0), *candidate)
	} else {
		t, err = c.client.AcceptTask(context.Background(), fs.Arg(0))
	}
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"task": t})
	}
	fmt.Fprintln(c.stdout, t.State)
	return 0
}

func (c *tasksCLI) requestChanges(args []string) int {
	if len(args) < 2 {
		return c.usageErr("usage: roostd tasks request-changes <id> <text...>")
	}
	id := args[0]
	text := strings.Join(args[1:], " ")
	if strings.TrimSpace(text) == "" {
		return c.usageErr("request-changes needs non-empty text")
	}
	t, err := c.client.RequestChanges(context.Background(), id, text)
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"task": t})
	}
	fmt.Fprintln(c.stdout, t.State)
	return 0
}

func (c *tasksCLI) message(action string, args []string) int {
	if len(args) < 2 {
		return c.usageErr("usage: roostd tasks %s <id> <text...>", action)
	}
	id := args[0]
	text := strings.Join(args[1:], " ")
	if strings.TrimSpace(text) == "" {
		return c.usageErr("%s needs non-empty text", action)
	}
	_, ev, err := c.client.TaskAction(context.Background(), id, action, text)
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"event": ev})
	}
	if ev != nil {
		fmt.Fprintf(c.stdout, "event %d %s\n", ev.Seq, ev.Kind)
	}
	return 0
}

func (c *tasksCLI) events(args []string) int {
	fs := flag.NewFlagSet("roostd tasks events", flag.ContinueOnError)
	taskID := fs.String("task", "", "filter by task id")
	after := fs.Int64("after", 0, "only events with seq > after")
	limit := fs.Int("limit", 0, "max events")
	if code, ok := c.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		return c.usageErr("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	events, _, err := c.client.ListEvents(context.Background(), tasks.EventFilter{TaskID: *taskID, After: *after, Limit: *limit})
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"events": events})
	}
	tw := tabwriter.NewWriter(c.stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "SEQ\tTS\tKIND\tTASK_ID\tPAYLOAD")
	for _, ev := range events {
		payload := ""
		if ev.Payload != nil {
			if buf, err := json.Marshal(ev.Payload); err == nil {
				payload = string(buf)
			}
		}
		if len(payload) > 200 {
			payload = payload[:200]
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", ev.Seq, ev.TS.UTC().Format(time.RFC3339), ev.Kind, ev.TaskID, payload)
	}
	if err := tw.Flush(); err != nil {
		return c.fail(err)
	}
	return 0
}

func (c *tasksCLI) prune(args []string) int {
	fs := flag.NewFlagSet("roostd tasks prune", flag.ContinueOnError)
	days := fs.Int("days", 30, "delete events older than this many days")
	dbPath := fs.String("db", "", "path to tasks.db (default <config>/roost/tasks/tasks.db)")
	dryRun := fs.Bool("dry-run", false, "only report how many events would be pruned")
	if code, ok := c.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		return c.usageErr("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *days <= 0 {
		*days = 30
	}
	path := *dbPath
	if path == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return c.fail(err)
		}
		path = filepath.Join(base, "roost", "tasks", "tasks.db")
	}
	st, err := tasks.Open(path)
	if err != nil {
		return c.fail(err)
	}
	defer st.Close()
	ctx := context.Background()
	cutoff := time.Now().UTC().AddDate(0, 0, -*days).Truncate(time.Second)
	if *dryRun {
		n, err := st.CountEventsBefore(ctx, cutoff)
		if err != nil {
			return c.fail(err)
		}
		fmt.Fprintf(c.stdout, "would prune %d events older than %s\n", n, cutoff.Format("2006-01-02"))
		return 0
	}
	n, err := st.PruneEvents(ctx, cutoff)
	if err != nil {
		return c.fail(err)
	}
	fmt.Fprintf(c.stdout, "pruned %d events older than %s\n", n, cutoff.Format("2006-01-02"))
	return 0
}

func (c *tasksCLI) inbox(args []string) int {
	fs := flag.NewFlagSet("roostd tasks inbox", flag.ContinueOnError)
	open := fs.Bool("open", false, "only show unread items")
	if code, ok := c.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		return c.usageErr("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	items, counts, err := c.client.ListInbox(context.Background(), *open)
	if err != nil {
		return c.fail(err)
	}
	if c.jsonOut {
		return c.writeJSON(map[string]any{"items": items, "counts": counts})
	}
	tw := tabwriter.NewWriter(c.stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tKIND\tREAD\tUPDATED\tTITLE")
	for _, item := range items {
		fmt.Fprintf(tw, "%s\t%s\t%t\t%s\t%s\n", item.ID, item.Kind, item.Read, item.UpdatedAt.UTC().Format(time.RFC3339), item.Title)
	}
	if err := tw.Flush(); err != nil {
		return c.fail(err)
	}
	return 0
}
