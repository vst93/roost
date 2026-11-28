# Narrow settings and Android preview .2 — 2026-11-28

## Delivered behavior

- Below 720 available DIPs, Sources and content are separate full-width panes. Wide windows retain the 232-DIP sidebar. Back/Escape closes compact Sources before leaving settings.
- Stable construction keys and Hidden preserve the working form/native editors. Toggling Sources, selecting the same category/current source, or resizing does not reload credentials, save settings, reconnect, rescan or replace the composer. Explicitly choosing another source/category retains its pre-existing navigation semantics; this is not persistent settings drafts.
- Source fields, navigation and source action buttons have 44-DIP minimum heights in compact mode; configured rows have 56-DIP minimum height. Appearance segments/switch and unrelated app controls have not all been converted to touch sizes.
- Advanced source kind uses a native Select on narrow windows, preserving the kind mapping. Native touch selected herdr and showed the correct socket placeholder/auth-fields removal, without saving or contacting it.
- Removed duplicate safe-area padding from the small-window session page: mygo's root already reserves system/keyboard insets. No renderer, adapter, transport, schema or dependency upgrade.

## Automated evidence

Five new settings tests, related source/remote/composer/conversation/shortcut/focus/navigation regressions, settings-only race, `go build ./...`, and `git diff --check` passed. Final app checks use `-tags=e2e` with no discovery allowlist (therefore no default endpoints). Layout tests also use cancelled contexts.

English/Chinese sizes: 320×568, 390×844, 520×460, 719×500, 720×500, 1240×820. Tests cover widths, hidden accessibility, same-source/category retention, hide/show Undo, resize retention, authentication working copies, keyboard insets, selection/draft/unknown-queue/client/settings/discovery invariants, actual keyboard Select choice and touch-sized source actions. These are native UI Tester checks, not Android rendering certification.

The old settings-entry test still expected the former Sources heading; it now checks all three actual category buttons. Its first execution without the e2e tag accidentally used default minimal discovery probes. It did not enable a candidate, authenticate, list sessions, read history or send. That run is NOT isolated evidence; final execution uses the empty e2e allowlist. No private credential file was read. Future settings-entry regression runs must use the e2e tag.

## Android observation and failures

Private API 35 x86_64 AVD, separate adb server 5047, 720×1280 at density 280. No real phone, runtime or credential used in this Android check. Actual screenshots were opened, including failures.

- Same package `dev.roost.client`, same certificate, `adb install -r` succeeds over the first preview; package history retains firstInstallTime, and Chinese appearance preference survives. No uninstall/wipe-data. App is signed with a debug certificate but is not a debuggable build (`run-as` refused); no file-level state audit is claimed.
- Portrait EN/ZH full-width form, collapsible Sources/back, scrolling to Save/Test and appearance, native kind choice, keyboard appearance and confirmed soft-keyboard input retention observed. Final Chinese Save/Test bounds are 77 device pixels (44 DIPs), fully on screen. Blank remote address gives the existing localized validation error before I/O, preserving the Name.
- `adb input text` did not populate the expected text. A real soft-keyboard G tap worked; composing text was visible before accessibility reported it, and the keyboard Done key committed it. No claim of all IMEs/hardware keyboards. A 45-second driver timeout happened after screenshots were already produced; later focused actions completed explicitly.
- Initial rotation assertions checked tree geometry only. The opened screenshots revealed stale drawing dimensions, large black areas and offset content even after returning to portrait. Repeated settled capture reproduced it. **Landscape rendering has NOT passed.** Source inspection points toward the Android surface/render path, but the exact cause is not proven. No mygo upgrade or unsafe form-destroying workaround was introduced. Use this preview in locked portrait; do not rotate with unsaved settings input.
- Host memory/swap pressure coincided with a System UI ANR and later roost cold-start ANR. Only the verified owned Gradle daemon was stopped. After a relaunch and settling, roost's session page and settings were operable; final screenshots show the actual UI. This does not prove pressure was the only cause or resolve startup latency. No general cold-start/background lifecycle claim.
- A failed `uiautomator dump` initially allowed the driver to read an old XML file. The driver now removes the old file first; final checks used fresh dumps. Offscreen/zero-bounds nodes are not visibility evidence.

## Artifact

Version `0.3.0-preview.20261128.2`, versionCode `2026112802`, Android 8+ (minSdk26), target/compile36, arm64-v8a/armeabi-v7a/x86_64. APK size 49,668,216 bytes. SHA-256:

`6c0f2c0801548af948e9e957db684590fecb9f22b98c8bc2810da756f876b63b`

APK signature verification and 16-KB zip alignment passed. Built from a separate snapshot using mygo v0.10.0, SDK36, NDK27.2.12479018/JDK17. Same signing certificate as preview .1. Preview includes the still-uncommitted queue editor; it is not a clean-source release or an independently accepted queue feature batch. Desktop build config remains unchanged; staging uses `identifier`, explicit preview version/code and no desktop updater.

No full suite, physical phone, real remote connection, all-page touch audit, full credential lifecycle, Android8 device or complete Android lifecycle validation. System-bar contrast is still platform-dependent. No runtime service is exposed by artifact sharing.

## Delivery and cleanup

The staged mobile-only tree (without the uncommitted queue editor) was exported to an isolated directory; `go build ./...` and the five settings tests passed there too. This checks that the commit does not depend on the remaining queue work.

The dedicated share contains only APK, README and SHA256SUMS. A full HTTPS download through the temporary relay at 2026-11-28 17:33 +08:00 was byte-compared with the local artifact; SHA-256 matched. Both file server and relay have two-hour process limits starting at 17:32 +08:00. The public link is not an authenticated channel or an availability guarantee. Owned emulator/private adb and build daemon are stopped after observation; only the bounded artifact-sharing processes remain. The queue-editor work stays intact and uncommitted.
