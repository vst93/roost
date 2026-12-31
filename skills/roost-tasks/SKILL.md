---
name: roost-tasks
description: Use when driving Roost Tasks (task spaces, tickets, runs, delivery) from a shell or an agent.
---

# Roost Tasks

Roost Tasks turns a request into a ticket that a herdr-hosted agent works on in its own Git worktree,
then merges, verifies and delivers it. This skill covers **how to operate it and what it is allowed to do**.
It does not schedule anything itself: the server (`roostd`) owns the queue, the worktrees and the
delivery record.

## Environments

- One environment = one machine running `roostd -tasks` (the Tasks module is off by default).
- Every environment has a stable `server_id` from `GET /v1/capabilities`, plus a `hostname` for display.
- Task spaces, tickets and runs belong to exactly one environment. Nothing is aggregated or scheduled
  across servers.
- The desktop app embeds the same Tasks service: "This computer" is always an environment there
  (data in `tasks/` beside the app's settings), and its built-in relay serves Tasks to paired
  phones when enabled. Phones schedule nothing locally.
- The client probes `GET /v1/capabilities` on every Relay connection, and over SSH connections
  it first reads `~/.config/roost/roostd.json` (falling back to `~/.config/roost/token`) and
  tunnels to that roostd; only `tasks.enabled` answers count as environments. The Tasks entry appears when this computer or a
  connection serves Tasks, unless **Settings → General → Tasks** is switched off.
  Spaces and tickets (create, edit title/body/acceptance/priority, state actions) are managed
  in the Tasks page — a full page now (spaces left, tickets right with state chips and search);
  Settings → Sources shows each Relay connection's task service state. The space form is
  sectioned, picks folders from the server, reads branches from the repo into editable
  drop-downs, and auto-fills the current branch unless you typed one.

## Connect

```sh
roostd -gen-token                                   # prints a bearer token once; pass it as -token
roostd -listen 127.0.0.1:9443 -token <token> -tasks # add -tasks-dir to move the data directory
export ROOST_RELAY_SERVER=http://127.0.0.1:9443
export ROOST_RELAY_TOKEN=<token>
roostd tasks spaces list
```

CLI — `-server`, `-token` and `-json` work before or after the subcommand:

```sh
roostd tasks spaces create -name <name> -base-dir <repo> -agent <kind> -branch <target> \
        [-concurrency 2] [-remote origin] [-auto-push-target] [-auto-accept] [-auto-merge] [-manual-accept] \
        [-instructions "workspace prompt"] [-delivery auto|manual|none]
roostd tasks spaces list | get <id> | delete <id>
roostd tasks create -space <space> -title <title> [-body …] [-acceptance …] [-priority N] [-deps id,id]
roostd tasks list [-space <id>] [-state <state>] [-limit N]
roostd tasks get <id>                          # task, last run, delivery summary
roostd tasks start|retry|reopen|cancel <id>
roostd tasks approve <id> -candidate <sha>
roostd tasks comment <id> <text>               # record a note on the ticket
roostd tasks steer <id> <text>                 # send a follow-up to the running agent
roostd tasks events [-task <id>] [-after <seq>] [-limit N]
```

HTTP API (same bearer token, base `/v1`): `capabilities`, `task-spaces`, `tasks`, `task-events`,
`git/inspect`, `git/init`. Errors are `{"error":{"code","message"}}` with 400/404/409/501/500.
`PATCH` carries `revision` for optimistic concurrency; `POST` accepts `Idempotency-Key`.

## States

`backlog → queued → running → integrating → review|done`, plus `blocked` and `canceled`.
The server validates every transition. `done` and `canceled` are terminal; `reopen` queues again.
An agent going idle only triggers verification — it is not proof the ticket is complete.

## What it does (and does not do)

- Runs each ticket in a fresh worktree on branch `roost/task-<id>`, created by roost under its own
  tasks directory, and records the base commit.
- Prepends the space's workspace instructions (plain text, before the bot's own instructions) to every
  task prompt, so project-wide conventions work with every bot tool.
- Merges into the target branch in a roost-managed integration worktree, runs the space's `verify` hook
  there, and only then fast-forwards the target. No verify hook means "not verified", never "passed".
- Never force-pushes and never rewrites a ref that the user's checkout has checked out and dirty; it
  blocks instead and keeps the work for inspection.
- Without auto accept (`human_review`) a ticket stops in `review`; `approve` must name the `candidate_sha` of the
  latest run, so the delivered commit is the one that was reviewed. Auto accept also requires file changes: a run
  that changed no files records `auto accept failed: no file changes` and falls back to `review`. With
  `-auto-merge`, acceptance merges the feature branch into the target branch; `-auto-push-target` pushes the
  target branch after the merge.
- Runs `setup` / `verify` / `cleanup` hooks as the server user, in the ticket's worktree — treat a
  space's hooks as code you trust.
- Keeps the pane and worktree of blocked or canceled runs. Only finished runs are cleaned up, and only
  when they are clean; a failed cleanup is reported as `cleanup.failed` and keeps the scene.
- Requires the bearer token for every call. It does not accept client-chosen sockets, arbitrary
  commands, or paths outside the registered task space.
