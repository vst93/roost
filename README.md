# roost

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android-lightgrey.svg)](.)

<div align="center">

**Your coding agents, in one calm window.**

roost brings Hermes, herdr, and your saved Codex / Claude Code / Pi conversations
into one readable workspace. See which session needs you, read it like a chat,
approve or reply in a tap, and jump back to the real terminal when you want to.

[English](README.md) · [中文](README.zh-CN.md) · [Build & packaging](docs/BUILD.md) · [Technical notes](docs/TECHNICAL.md)

</div>

<p align="center">
  <img src="docs/screenshots/desktop-chat.png" alt="roost desktop: read agent conversations like chat and approve in place" width="860">
</p>

## What you get

- **What needs you comes first.** Sessions are sorted into *Needs you*, *Working*, and *Recent*, with an unread badge on each row. `Cmd/Ctrl+Shift+J` jumps straight to the next session waiting on you.
- **Conversations that read like chat.** Messages, thinking, tool calls, and streamed replies are laid out in order — not as a wall of terminal output.
- **Reply and approve without leaving the window.** Approvals and clarification requests become buttons in the conversation. Type a reply or stop the work from the same composer.
- **Back to the real terminal in one click.** Any herdr pane switches between its conversation and the actual terminal, with keyboard, mouse, scrollback, and full-screen programs working as usual.
- **All your local history in one place.** The *History* tab gathers saved Pi, Codex, and Claude Code sessions, read-only, and hands any of them to a running herdr to continue.
- **Local, remote, or on your phone.** Connect to a service on this machine, one on another computer, or check in from your phone to approve and reply.

<p align="center">
  <img src="docs/screenshots/desktop-terminal.png" alt="roost desktop: switch back to the real terminal" width="860">
</p>

## On your phone

The Android app is a remote client: it runs no agents, it just connects back to
the Hermes service or `roostd` relay on your computer or server. Glance at what
is waiting, approve with a tap, reply in a line, then pick it up at the desk.

<p align="center">
  <img src="docs/screenshots/mobile-sessions.png" alt="roost phone: session list" width="240">
  &nbsp;&nbsp;
  <img src="docs/screenshots/mobile-chat.png" alt="roost phone: conversation" width="240">
</p>

## Install

**macOS / Linux**

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash
```

**Windows (PowerShell)**

```powershell
irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1 | iex
```

The scripts detect your system and architecture, download the latest stable
release, verify its SHA-256 checksum, and install it. For a preview or a
specific version:

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --pre-release
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --version 0.3.15
```

On a slow connection in mainland China the scripts fall back to mirrors
automatically; add `--skip-github` to use mirrors only, or `--lang zh` for
Chinese prompts. **Android:** download the APK from
[Releases](https://github.com/vst93/roost/releases).

## Get started

1. **Connect a source.** Open **Settings → Sources** and add your running Hermes service, or enable a discovered herdr connection (use **Test connection** before saving). Nothing configured yet? roost opens with sample data so you can look around.
2. **Pick a session.** Choose a conversation in the sidebar and read where it is.
3. **Reply, approve, or switch to the terminal.** Tap a button when a decision is needed; switch to **Terminal** to work in the real pane, then switch back.

### Herdr setup

roost's main workflow is built around **herdr**: herdr owns the terminal panes
and the coding agents running inside them, while roost reads their
conversations, sends your replies, and switches back to the real terminal. roost
never installs, starts, or changes herdr — it connects to the one you run.

```sh
curl -fsSL https://herdr.dev/install.sh | sh   # macOS / Linux, or: brew install herdr
herdr
```

On Windows use `irm https://herdr.dev/install.ps1 | iex`. Then run `herdr` in a
project folder, start your agent in a pane, and enable the connection under
**Settings → Sources → Local services**. The first launch walks you through it,
and the guide stays in the app menu.

### What it can connect to

| Source | What you can do |
|---|---|
| **Hermes** | Read, reply, answer approvals and clarifications, stop work — over its official API and event stream |
| **herdr TUI** | Read the agent conversation, reply through a selected pane, stop, open the terminal |
| **herdr-core** | Read and control terminal-backed sessions when its capabilities allow |
| **ACP** | Use whatever the configured local ACP adapter supports |
| **Codex / Claude Code / Pi history** | Browse saved conversations read-only; continue in local herdr |

The interface only shows actions a source actually supports: a read-only
history has no reply box, and a source without approvals has no approve button.

## Remote access: `roostd`

To reach an always-on machine from your phone or another computer, install the
headless relay there — one static binary, no desktop, display, or GTK:

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --server
```

Register it as a background service and print a connection token:

```sh
roostd service install -gen-token   # save config, start at boot, start now
roostd service status               # manager, installed, autostart, running
roostd update                       # download, verify, replace and restart (stable)
roostd update -pre-release          # update to the newest preview release
```

Add the address and token under **Settings → Sources → Remote** in the client.
All flags, TLS options, and the config file are in
[Build & packaging](docs/BUILD.md).

## Tasks

Turn a request into a ticket that an agent works on by itself. Tasks is a small queue
that runs on `roostd` machines, and the desktop app embeds the same service locally so you
can use it without installing anything (its built-in relay serves Tasks to paired phones
too). Nothing is scheduled on a phone.

```sh
roostd -tasks                       # opt in; state lives in roost/tasks under the config dir
roostd tasks spaces create -name my-repo -base-dir /srv/my-repo -agent codex -branch main
roostd tasks create -space <space> -title "Fix the flaky upload test"
roostd tasks start <task>
roostd tasks events -task <task>     # every state change, in order
```

Each ticket runs in its own git worktree on `roost/task-<id>`, created by roost under
its own tasks directory. When the agent goes idle roost commits the worktree, merges it
into the target branch in an integration worktree, runs the space's `verify` hook there
and only then fast-forwards the target — or stops in **blocked** with the work kept for
you to look at. `manual_accept` puts a ticket in **review** instead, and `approve`
delivers the exact candidate commit you reviewed.

- One environment = one machine serving Tasks. On desktop this computer is an environment
  automatically (the app embeds the service; data lives in `tasks/` beside its settings).
  Other machines are `roostd -tasks` instances added as Relay connections, or reached over
  an SSH connection (the app reads `~/.config/roost/roostd.json` on that host and tunnels to
  its roostd). The client probes `GET /v1/capabilities` and only `tasks.enabled` answers
  count. Environments are not merged or scheduled across each other.
- The Tasks entry (sidebar on desktop, header on the phone) shows when this computer or a
  connection serves Tasks, unless you switch **Settings → General → Tasks** off. Tasks opens
  as its own page: spaces on the left, tickets on the right with state chips and a search box;
  while work is in flight the page refreshes itself every few seconds.
- A space names the repo, the target branch, the bot (a saved bot or a kind/model/extra
  arguments configured for this space), a workspace-level prompt prepended to every task
  in plain text (so it works with pi, codex, claude and other bot tools alike), the
  concurrency limit, branch delivery switches, and optional `setup` / `verify` / `cleanup`
  hooks. Branch delivery is split into four independent switches: **Auto commit** and
  **Auto push** act on the task's feature branch, **Auto merge** merges that branch into
  the target branch, and **Push after merge** pushes the target branch once the merge
  completes. Spaces are created, edited and deleted in the Tasks page itself
  (Spaces → New / Edit / Delete); on desktop the form is a card over the Tasks window.
  Pick the folder first (browse the server's directories or paste a path); the space is
  named after the folder until you rename it, and branches, bots and models are editable
  drop-downs. The form groups repository, bot, workspace instructions and execution &
  delivery in a two-column layout on wide windows; the four branch switches — auto commit,
  auto accept, auto merge and push after merge — sit in a compact two-by-two grid.
  Acceptance comes before merging and pushing: auto accept skips review, auto merge merges
  the accepted feature branch into the target branch, and push after merge pushes the target
  branch only; feature branches are never pushed automatically. Hooks, auto-schedule,
  auto-retry and timeout live under a folded **Advanced settings** section that opens by
  itself when an existing space already uses them. The `delivery` field (`auto` / `manual` /
  `none`) remains available through the API and CLI and can still be overridden per ticket.
  The CLI does the same over the API.
- A ticket can be created, edited (the title is optional — the first line of the body is used
  when it is empty — plus body, acceptance, priority) and driven through its states from the
  Tasks page, alongside the state actions. A new ticket is queued right away unless you untick
  **Start right away**. A ticket's **delivery** override can still be `auto` (merge into the
  target branch), `manual` (stop in **review** for approval) or `none` (leave git alone — the
  ticket just finishes with the agent's reply, for research or question-style tickets).
  Commenting on a finished, blocked or in-review ticket continues the
  conversation: it queues a follow-up run in the same agent session and worktree with your note
  in the prompt. You can also move a ticket to any state by hand. A run that makes no changes,
  fails its verify hook, or hits an
  infrastructure error is retried automatically with the reason (and the ticket's comments)
  passed into the next prompt — up to two times before the ticket stops in **blocked** —
  reusing its worktree and agent session, so a manual retry continues where the last one
  stopped instead of starting over. Canceling cleans up the worktree and pane. Settings → Sources shows each Relay
  connection's task service state (ready / module off / no service), and the Tasks page's
  Refresh re-probes connections after you enable the module on a server. `roostd tasks` is a
  thin CLI over the same API.

- Execution isolation: **Direct** (default) runs one ticket at a time in the space's own folder,
  even when spaces share a folder; **Worktree** gives each ticket its own git worktree, reused
  across runs.
- List, Queue and Board views plus an **Inbox** of things that need you (review, failed, conflict,
  done) with an unread count; the phone switches between List / Queue / Inbox.
- Acceptance is separate from integration: `accept` only moves a reviewed ticket to done, merge and
  push are explicit actions, and a conflict lands in `integration=conflict` without destructive
  resets or force pushes.
- A restart never reruns work: runs that were in flight when the app or roostd stopped are marked
  **interrupted** and wait for a manual retry; `start` is idempotent.
- Changes view: `GET /v1/tasks/{id}/changes` and `/patch` show files, line counts, commits and
  integration state; ticket details split into Activity / Changes / Runs.

Design notes, the data contract and the ADRs are in [docs/TASKS.md](docs/TASKS.md); the
agent-facing skill is [skills/roost-tasks/SKILL.md](skills/roost-tasks/SKILL.md).

## Updates

- Desktop checks for updates daily and installs them from **Settings → About**; Android downloads the APK in-app and opens the installer.
- For previews, pick **Include previews** under **Settings → General → Update channel**.
- On a slow GitHub connection, turn on **Use China mirror acceleration** in **Settings → General**.
- `roostd` shares the app's version; update it with `roostd update` (stable by default, `-pre-release` for previews or `-version <ver>` to pin) or from a connected client.

## Stepping out of the way

- roost never starts, stops, installs, or configures agent services; closing it leaves everything as it was.
- It does not read agent databases, and local history files stay read-only — their modification time is untouched too.
- Credentials live in the operating system keychain.
- Drafts, pins, and filters belong to roost and live apart from runtime data.
- `roostd` runs only when you start it; the desktop app starts no background service behind your back.

## Platforms & license

macOS (Apple Silicon and Intel, 13+), Windows (x86_64 / ARM64), Linux (x86_64 / ARM64; deb/rpm or the portable archive),
and Android (remote client). Desktop builds have signed auto-updates. To build from source:
`go build -tags mygo_nowebview -o roost ./cmd/roost`. Packaging and cross-compilation are in
[docs/BUILD.md](docs/BUILD.md); implementation notes and acknowledgements are in
[docs/TECHNICAL.md](docs/TECHNICAL.md).

[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE) — MIT-style permissions for everyone
except Anthropic, PBC and its affiliates. It is a source-available license derived
from MIT, not an OSI-approved open source license.
