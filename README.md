# roost

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android-lightgrey.svg)](.)

<div align="center">

**Coding agents as tasks: hand over a ticket, review the result.**

roost is a desktop and mobile client for the coding agents you already run.
Write a request as a ticket and let an agent do it on your machine, with the
result delivered through Git — or open a conversation and follow along when you
want to.

[English](README.md) · [中文](README.zh-CN.md) · [Build & packaging](docs/BUILD.md) · [Technical notes](docs/TECHNICAL.md)

</div>

<p align="center">
  <img src="docs/screenshots/desktop-chat.png" alt="roost desktop: read agent conversations like chat and approve in place" width="860">
</p>

## What roost is

roost connects to agents that are already running on your computer or server.
It does not install them, start them or change their configuration, and it never
runs an agent process of its own. Close roost and everything is where you left it.

It gives you two ways to work:

- **Tasks** — hand over a request and let an agent finish it. This is the part
  that does the work for you.
- **Conversations** — watch a running session as a readable chat and answer it
  when it needs a decision.

## Tasks: requests as tickets

Chat is a good way to explore a problem and a poor way to get work done. A
conversation depends on you staying in it: the agent runs in a terminal you are
watching, the result lives in a scrolling screen, and nothing checks whether the
change is any good. It demos well; it is hard to rely on.

Tasks turn the same agent into a queue of tickets:

1. You describe what you want in a **ticket**. The agent works on it on its own.
2. It runs in its own **git worktree** on a branch `roost/task-<id>`, so your
   working copy and the target branch are untouched while it works.
3. When the agent stops, roost **commits** the result, merges it into the target
   branch in a separate worktree and runs the space's **verify** command there.
   Only if that passes is the target branch updated.
4. If anything fails — the agent stopped early, verify failed, the merge
   conflicts — the ticket stops in **Blocked** or **Conflict** with the work
   kept, waiting for you. Nothing is discarded and nothing is force-pushed.
5. Review can sit in the middle: unless the space accepts verified runs on its
   own, a ticket stops in **Review**, and accepting delivers exactly the commit
   you looked at.

<p align="center">
  <img src="docs/screenshots/desktop-tasks.png" alt="roost Tasks: a ticket board with spaces, states and an inbox" width="860">
</p>

**A space** is where tickets run: a repository folder, the target branch, the
agent (tool, model, extra arguments) and the rules every ticket in it follows —
a workspace note put at the top of each prompt, the concurrency limit and the
optional `setup` / `verify` / `cleanup` commands. Pick the folder, and the
defaults are filled in for you.

**What the queue guarantees:**

- **A restart never runs work twice.** Tickets that were in flight come back as
  `Interrupted` and wait for you to retry.
- **Retries keep their place.** A run that made no changes, failed verify or hit
  an infrastructure error is retried with the reason in the prompt, up to two
  times, in the same worktree and the same agent session — a manual retry
  continues where the last one stopped instead of starting over.
- **A finished ticket is still a conversation.** Comment on a blocked, failed or
  reviewed ticket and it is queued again with your note, in the same session and
  worktree. You can also move a ticket to any state by hand.
- **Git is never taken by force.** Commit, accept, merge and push are separate
  switches on the space, and a ticket can override the delivery mode: `auto`
  merges into the target branch, `manual` stops in Review for you, `none` leaves
  Git alone and keeps only the agent's answer (for research or questions).
- **You see the diff before you accept it.** Every ticket has Activity, Changes
  and Runs views with files, line counts, commits and integration state.

Tasks run where the code is. A desktop install serves them for this computer
with no extra setup (the app embeds the service, and its relay serves paired
phones too). For an always-on machine, run `roostd` there with `-tasks`, or
connect to it over SSH. Each machine is its own environment, and environments are
never mixed.

### Running Tasks from the CLI

Everything in the app is also available on the command line:

```sh
roostd -tasks                       # opt in; state lives in roost/tasks under the config dir
roostd tasks spaces create -name my-repo -base-dir /srv/my-repo -agent codex -branch main
roostd tasks create -space <space> -title "Fix the flaky upload test"
roostd tasks start <task>
roostd tasks events -task <task>     # every state change, in order
```

Execution isolation can be switched to **Direct**, which runs tickets one at a
time in the space's own folder. The page also has **Queue**, **List** and
**Inbox** views, and tickets can carry dependencies and a priority so the order
matters. Design notes and the data contract are in
[docs/TASKS.md](docs/TASKS.md); the agent-facing skill is
[skills/roost-tasks/SKILL.md](skills/roost-tasks/SKILL.md).

## Conversations

When you do want to watch, a session reads like a chat instead of terminal output:

- **What needs you comes first.** Sessions are sorted into *Needs you*,
  *Working*, and *Recent*, with an unread badge on each row. `Cmd/Ctrl+Shift+J`
  jumps to the next session waiting on you.
- **Read it like a conversation.** Messages, thinking, tool calls and streamed
  replies are laid out in order.
- **Reply and approve in place.** Approvals and clarification requests become
  buttons in the conversation; type a reply or stop the work from the same box.
- **Back to the real terminal in one click.** Any herdr pane switches between
  its conversation and the actual terminal — keyboard, mouse, scrollback and
  full-screen programs work as usual.
- **History in one place.** The *History* tab gathers saved Pi, Codex and Claude
  Code sessions read-only, and hands one to a running herdr to continue.

<p align="center">
  <img src="docs/screenshots/desktop-terminal.png" alt="roost desktop: switch back to the real terminal" width="860">
</p>

## It leaves your setup alone

roost is a client, not a runtime. That is a design rule, not a promise:

- It never starts, stops, installs or configures agent services, and no agent
  process runs inside it — it connects to what you already run (Hermes, herdr).
- It does not read agent databases; local history files stay read-only, and even
  their modification time is untouched.
- Credentials live in the operating system keychain.
- Drafts, pins and filters belong to roost and live apart from runtime data.
- `roostd` runs only when you start it; the desktop app starts no background
  service behind your back.

## On your phone

The Android app is a remote client: it runs no agents, it connects back to your
computer or server. Look at what is waiting, approve with a tap, reply in a line,
follow Tasks, then pick it up at the desk.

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

1. **Connect a source.** Open **Settings → Sources** and add your running Hermes
   service, or enable a discovered herdr connection (use **Test connection**
   before saving). Nothing configured yet? roost opens with sample data so you
   can look around.
2. **Open Tasks, or pick a session.** Create a space for a repository and file a
   ticket; or choose a conversation in the sidebar and read where it is.
3. **Approve, reply, or switch to the terminal.** Tap a button when a decision is
   needed; switch to **Terminal** to work in the real pane, then switch back.

### Herdr setup

Conversations and Tasks are built around **herdr**: herdr owns the terminal
panes and the coding agents running inside them, while roost reads their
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

## Updates

- Desktop checks for updates daily and installs them from **Settings → About**; Android downloads the APK in-app and opens the installer.
- For previews, pick **Include previews** under **Settings → General → Update channel**.
- On a slow GitHub connection, turn on **Use China mirror acceleration** in **Settings → General**.
- `roostd` shares the app's version; update it with `roostd update` (stable by default, `-pre-release` for previews or `-version <ver>` to pin) or from a connected client.

## Platforms & license

macOS (Apple Silicon and Intel, 13+), Windows (x86_64 / ARM64), Linux (x86_64 / ARM64; deb/rpm or the portable archive),
and Android (remote client). Desktop builds have signed auto-updates. To build from source:
`go build -tags mygo_nowebview -o roost ./cmd/roost`. Packaging and cross-compilation are in
[docs/BUILD.md](docs/BUILD.md); implementation notes and acknowledgements are in
[docs/TECHNICAL.md](docs/TECHNICAL.md).

[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE) — MIT-style permissions for everyone
except Anthropic, PBC and its affiliates. It is a source-available license derived
from MIT, not an OSI-approved open source license.
