# Android preview — 2026-11-28

Explicit user-requested APK packaging while the sustained iteration goal is paused. This is not another completed iteration batch or an eight-hour completion claim.

- Base: `819e6de`, plus the existing uncommitted paused-queue editor. Those edits remain uncommitted and are included in the preview, not represented as an independently delivered feature batch.
- Required packaging fix: isolate `plugins/terminal` behind desktop build constraints. The previously hidden auxiliary-shell entry still brought `libghostty-vt` into Android's native-plugin graph, which has no Android artifact. Shared original-pane snapshots are unchanged; mobile `openTerminalIn` is guarded.
- Built in a separate source snapshot with mygo v0.10.0. Repository desktop config was not migrated: staged config uses `identifier: dev.roost.client` (the existing `id` field was ignored by the packager), version `0.3.0-preview.20261128`, versionCode `2026112801`, minSdk 26, and no desktop updater configuration.
- `go tool mygo build -platform android` produced all three ABIs: arm64-v8a, armeabi-v7a, x86_64. SDK 36, NDK 27.2.12479018, JDK 17. Debug certificate, not a Play release key. Signing key is not shared.
- APK v2 signature verification and `zipalign -c -P 16 -v 4` passed; ELF LOAD alignment is 0x4000. Size: 49,621,076 bytes.
- SHA-256: `af944f00127d75516161237055c2005f6dbaa80ebb42bdd0d5632155e83c41b9`.
- Focused snapshot tests and terminal-related/navigation/queue tests passed; desktop `go build ./...` and `git diff --check` passed. Android dependency listing no longer includes the terminal plugin. No full-suite claim.

## Native check

Private Android 15/API 35 x86_64 emulator with its own AVD and adb server port 5047. Installed and launched the final `dev.roost.client` APK. Actual settled screenshot was opened and shows the empty session list; Settings and Remote sources were tapped and shown. No user device, real runtime, token or session was used. Original first-launch screenshot was black; the settled screenshot is the actual visible-UI evidence, not just `am start` success. Emulator and private adb server were stopped afterwards.

The initial AVD on tmpfs lacked space; moved the owned AVD and build scratch to a disk-backed cache. The first built APK used the packager's fallback `com.mygo.roost` because of the old config field; it was not shared. Rebuilt with the correct staged identifier and repeated install/launch/signature checks.

This first preview used a desktop two-column settings layout and was cramped on a portrait phone. The earlier suggestion to use landscape was not verified and is withdrawn: later rotation testing found a rendered-surface size mismatch (see the settings-mobile evidence). No physical-phone, real remote-service connection, complete touch/IME/background-lifecycle or Android 8 device validation. Desktop local socket paths are not remotely accessible from the phone. Auxiliary local shell is intentionally unavailable.

## Delivery

Local artifact: `dist/android-preview/roost-0.3.0-preview.20261128.apk`, alongside README and SHA256SUMS. Only these three files were copied to the sharing directory. No source, logs, config, signing key or credentials are exposed.

The default tunelo relay did not establish a connection. Final path uses `tunelo serve --local` for that dedicated file directory and a temporary Cloudflare HTTPS tunnel over HTTP/2. Both have two-hour process limits. The public APK URL was downloaded completely and compared byte-for-byte with the local artifact; SHA-256 matched. This is a bearer-link preview, not an authenticated distribution channel or availability guarantee. No runtime service is tunneled.

## Platform-isolation delivery

The desktop/unsupported auxiliary-terminal split is committed separately from the queue editor and narrow-settings work. Final Android arm64 dependency enumeration excludes `plugins/terminal`; focused herdr TUI/core snapshot tests and desktop build passed. No dependency version, adapter contract or original-screen behavior changed. The APK above remains a historical dirty-worktree snapshot, not a clean source release.
