# roost

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android-lightgrey.svg)](.)

<div align="center">

**Your coding agents, in one calm window.**

roost brings Hermes, herdr, and your saved Codex / Claude Code / Pi conversations
into one readable workspace. See which session needs you, read it like a chat,
reply or approve with one tap, and jump back to the real terminal when you want to.

[English](README.md) · [中文](README.zh-CN.md) · [Build & packaging](docs/BUILD.md) · [Technical notes](docs/TECHNICAL.md)

</div>

---

## Install

**macOS / Linux**

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash
```

**Windows (PowerShell)**

```powershell
irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1 | iex
```

The scripts detect your system, download the latest stable release, verify its
SHA-256 checksum, and install it: a DMG into `/Applications` on macOS, a deb/rpm
package (or a per-user install in `~/.local/roost.app` when there is no package)
on Linux, and the installer on Windows. You will be asked to confirm.

Install a preview or a specific version:

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --pre-release
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --version 0.3.3
```

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1))) -Version 0.3.3
```

**On a slow connection in mainland China?** Both scripts try GitHub directly
first, then fall back to mirrors automatically. Add `--skip-github` (Windows:
`-SkipGitHub`) to use mirrors only, or `--mirror <url>` (`-Mirror <url>`) to
choose one. The Linux/macOS script also respects `HTTPS_PROXY` / `ALL_PROXY`.

**Android:** download the APK from [Releases](https://github.com/vst93/roost/releases).
The Android app is a remote client: point it at a Hermes service or a `roostd`
relay reachable from your phone.

Everything else — installers, archives, headless `roostd` server builds for Linux,
macOS, and Windows (amd64 and arm64) plus an Android arm64 CLI, and checksums —
is on [Releases](https://github.com/vst93/roost/releases). Desktop builds update
themselves from signed releases.

## What you get

- **What needs you, first.** Sessions are grouped into *Needs you*, *Working*,
  and *Recent*. Unread activity, drafts, pinned sessions, source, status, and
  project filters keep the list short. `Cmd/Ctrl+Shift+J` jumps to the next
  session waiting on you.
- **Conversations that read like chat.** User messages, thinking, tool calls,
  tool results, and streamed replies are shown in order — not as a wall of
  terminal output. Long histories page in as you scroll up, keeping your place.
- **Reply and approve without switching windows.** Approvals and clarification
  requests turn into buttons on the conversation that raised them. Reply from
  the composer, stop work, or resume where you left off. If a send is not
  confirmed, your draft is kept so nothing is lost.
- **One shortcut back to the real terminal.** Switch any herdr agent between its
  conversation and its actual pane, with keyboard, mouse, scrollback, and
  full-screen apps working normally. A missing history file still leaves the
  live terminal available.
- **All your local history in one place.** The *History* tab gathers saved Pi,
  Codex, and Claude Code sessions, read-only. Open one and choose **Continue
  conversation** to resume it in a running local herdr.
- **Local or remote.** Connect to a local service or one on another machine; the
  optional `roostd` relay shares it over HTTP(S) with a bearer token, without
  opening your agent to the whole network.

## How it works

1. Open **History** for local conversations, or connect a running service in
   **Settings → Sources** (test the connection before saving).
2. Pick a session from the sidebar and read it as a conversation.
3. Answer, approve, stop — or switch to **Terminal** and operate the pane
   directly.

roost only observes and talks to agents you already run. Closing it leaves your
services, terminals, configuration, and histories where they were.

## Connections

| Source | What you can do |
|---|---|
| **Hermes** | Read, reply, answer approvals and clarifications, stop work — over its official API and event stream |
| **herdr TUI** | Read the agent conversation, reply through a selected pane, stop, open the terminal |
| **herdr-core** | Read and control terminal-backed sessions when its capabilities allow |
| **ACP** | Use whatever the configured local ACP adapter supports |
| **Codex / Claude Code / Pi history** | Browse saved conversations, read-only; continue in local herdr |

The interface only shows actions a source actually supports: a read-only
history has no reply box, and a source without approvals has no approve button.

## Stepping out of the way

- roost does not start, stop, install, or configure agent services.
- It does not read agent databases, and it leaves JSONL histories untouched
  (content and modification time included).
- Credentials stay in the operating system keychain.
- Drafts, pins, titles, and filters belong to roost and live separately from
  runtime data.
- `roostd` runs only when you start it; the desktop app starts no background
  service behind your back.

## Platforms

macOS (Apple Silicon and Intel, 13+), Windows (x86_64 and ARM64), Linux (x86_64 and ARM64;
deb/rpm or the portable archive), and Android (remote client). Desktop builds
have signed auto-updates.

## Build from source

```sh
go build -tags mygo_nowebview -o roost ./cmd/roost
./roost
```

Packaging, cross-compilation, and troubleshooting live in [docs/BUILD.md](docs/BUILD.md).
Implementation details and acknowledgements are in [docs/TECHNICAL.md](docs/TECHNICAL.md).

## License

MIT
