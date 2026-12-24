# roost

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](LICENSE)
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
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --version 0.3.12
```

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1))) -Version 0.3.12
```

**On a slow connection in mainland China?** Both scripts try GitHub directly
first, then fall back to mirrors automatically. Add `--skip-github` (Windows:
`-SkipGitHub`) to use mirrors only, or `--mirror <url>` (`-Mirror <url>`) to
choose one. The Linux/macOS script also respects `HTTPS_PROXY` / `ALL_PROXY`.
Script messages are in English by default; add `--lang zh` (Windows: `-Lang zh`)
for Chinese.

**Android:** download the APK from [Releases](https://github.com/vst93/roost/releases).
The Android app is a remote client: point it at a Hermes service or a `roostd`
relay reachable from your phone.

Everything else — installers, archives, headless `roostd` server builds for Linux,
macOS, and Windows (amd64 and arm64) plus an Android arm64 CLI, and checksums —
is on [Releases](https://github.com/vst93/roost/releases). Desktop builds update
themselves from signed releases.

## Server (`roostd`)

To reach an always-on machine from the phone app or another computer, install
the headless relay on it — one static binary, no desktop, display, or GTK:

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --server
```

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1))) -Server
```

It installs `roostd` into `/usr/local/bin` (or `~/.local/bin` without sudo,
`%LOCALAPPDATA%\Programs\roostd` on Windows) and takes the same `--version` /
`--pre-release` options as the desktop installer. Then:

```sh
roostd version                                  # installed version
roostd status                                   # is a relay running, and which version?
roostd serve -gen-token -listen 127.0.0.1:9443  # print a token and start
```

Add targets such as `-hermes http://127.0.0.1:9119` or `-herdr-tui <socket>`,
put TLS in front (or pass `-tls-cert` / `-tls-key`), and enter the address and
token in the client.

Run it in the background with auto-start at boot (Linux systemd, macOS launchd,
Windows Task Scheduler):

```sh
roostd service install -gen-token   # save config, register the service, start it now
roostd service status               # manager, installed, autostart, running
roostd service disable              # keep the service, stop starting it at boot
roostd service enable
roostd service uninstall            # remove the service; the config stays
```

Update the server (download, SHA-256 check, replace the binary, restart the
service). It never checks for updates on its own:

```sh
roostd update          # newest release
roostd update -check   # only report whether a newer release exists
```

A remote client holding the relay token can do the same through the server:
`GET /v1/server/status` and `POST /v1/server/update` (optional
`{"version":"0.3.15"}`), which updates and restarts it. All flags, the config
file and platform notes: [Build & packaging](docs/BUILD.md).

## Herdr setup

roost's main workflow is built around **herdr**. herdr owns the terminal panes
and the coding agents running inside them; roost reads their conversations,
sends your replies, and can switch back to the real terminal. roost never
installs, starts, or reconfigures herdr — it connects to the herdr you run.

The first time roost opens it shows a short setup guide, and the guide stays
available from **Settings → General → Herdr workflow** and the app menu.
Desktop builds detect the current platform and walk through install → start →
connect with copyable commands and live status for the herdr binary, its socket,
and the roost connection.

**macOS / Linux**

```sh
curl -fsSL https://herdr.dev/install.sh | sh
herdr
```

On macOS, `brew install herdr` is also supported. **Windows (PowerShell):**

```powershell
powershell -ExecutionPolicy Bypass -c "irm https://herdr.dev/install.ps1 | iex"
herdr
```

If script execution is blocked, use the Command Prompt fallback:

```cmd
curl.exe -fsSLo install.cmd https://herdr.dev/install.cmd && install.cmd && del install.cmd
```

After installing, run `herdr` in a project folder, start your coding agent in a
pane, then enable the discovered local herdr connection in **Settings → Sources
→ Local services**. Homebrew, mise, Nix, and manual downloads are listed at
[herdr.dev](https://herdr.dev/tui/docs/install/).

**On phones** (Android/iOS), roost is a remote client, so there is nothing to
install on the device. The first-run guide only explains the remote setup: run
herdr and your agents on your computer or server, expose it with the `roostd`
relay or SSH, then add a remote source in **Settings → Sources → Remote**.

## Updates

- **Desktop** checks for updates once a day and installs signed updates from
  **Settings → About** (or **roost → Check for Updates…**). The About page shows
  the version, whether it is a stable or preview build, how roost was installed,
  and the matching update action: in-app install for the regular app, or an
  in-app download of the matching release file for package-manager and portable
  copies (with the releases page kept as a fallback).
- **Android** checks the same releases and downloads the APK for the device's
  architecture inside the app, with progress, then opens the system installer;
  grant "install unknown apps" when prompted and retry if needed.
- **Preview versions:** **Settings → General → Update channel** offers Auto
  (follow the running build), Stable only, and Include previews. The install
  scripts take `--pre-release` (`-PreRelease` on Windows) or `--version 0.4.0`
  (`-Version`).
- **Slow GitHub connections:** turn on **Use China mirror acceleration** in
  **Settings → General**. It prefers GitHub mirrors for update checks and
  downloads; when off, roost tries GitHub first and falls back to mirrors.
- **`roostd`** shares the app's version and release; replace the binary and
  restart to upgrade it.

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

[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE) — MIT-style permissions for
everyone except Anthropic, PBC and its affiliates. It is a source-available
license derived from MIT, not an OSI-approved open source license.
License text: <https://github.com/the-shop/mitnc>.
