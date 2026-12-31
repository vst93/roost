# mygo 1.0 adoption

This records what the roost UI took from `mygo v1.0.0-beta.12`, and what it
left alone, so the decisions do not have to be re-made.

## Configuration (`mygo.json`)

| Field | Value | Why |
|---|---|---|
| `linux.webview` | `false` | The Linux build is pure GTK. The app has no web content, and dropping the WebView removes a large dependency and a build failure mode from the Linux build. |
| `android.identifier` | `dev.roost.client` | Present from before the migration; unchanged. |
| `macos.formats` | not set | An installer package is only produced when a release is cut. The app ships as a directory for development and a plain binary for the desktop targets, so no format is declared. |
| `macos.signingIdentity` / `macos.notarize` | not set | Signing and notarization are release-time choices for the maintainer, not properties of the source. |
| `updates` | unchanged | Existing update channel configuration. |

## Adopted

- **Retained, signal-driven model**: views are built once and follow signals
  (`ui.Signal`, `ui.Memo`, `ui.Dynamic`, `ui.DynamicOn`, `ui.Watch`,
  `ui.Show`, `ui.For`). State that a view reads is either a signal it binds
  to, or read once on purpose with `Peek`.
- **Virtualized keyed lists** for the transcript and the sidebar feeds,
  built from `ui.List(items, key, row)` with `FollowEnd`/`HoldPlace` for the
  chat and reading-place semantics.
- **State attributes**: hover and pressed states are `s.Hover` /
  `s.GroupHover` / `s.Pressed` attributes rather than rebuilding controls.
- **Layer caching and paint-time animation** for the lens glass and the
  floating composer; the lens drags across its track and paints at paint
  time.
- **Signal-driven inputs**: the composer, the filter fields and the find bar
  bind to signals, so typing runs a bounded number of bindings instead of
  rebuilding the window.
- **Theme and package-level style bundles**: the window's theme is set from
  roost's own palette (`app.Palette.Theme`), and `s.Of` builds repeated
  style bundles once instead of at each call site.
- **Build tag `mygo_nowebview`** together with `linux.webview: false`, so the
  Linux build has no WebView dependency; the six-platform cross-compile
  check uses it.
- **`mygo vet`** in CI, as the check for the retained model's own rules
  (reads and writes a view body is not allowed to make).

## Not adopted, and why

- **Native window chrome hooks beyond what the title bar gives**: the app
  draws its own header inside the window. The window chrome is left to the
  toolkit.
- **WebView**: no web content in the app, so no webview at all (see
  `linux.webview: false`).
- **Mobile-only layouts** (iOS/Android specific chrome): the app is
  desktop-first; the phone layout is a narrower variant of the same view,
  not a separate platform build. No platform-specific fields are declared.
- **Animations beyond the lens and the overlays**: motion is used where it
  states something (the lens travel, the overlay arriving). Decorative
  motion was left out.

## Skills

`mygo install-skills .` was run during the migration and the project keeps
the installed skills in the working tree; they are not committed as source.
`.agents/skills/mygo-skills/` and `.claude/skills/mygo-skills/` are gitignored so
fresh task worktrees do not advertise a dev-only skill to task agents.
