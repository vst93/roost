# Android preview .3 — final queue protection

Source `d1175e0`: same narrow settings as .2, now including the final paused-queue editor and protection from external links/notification navigation. All staged Go sources/go.mod/go.sum were byte-checked against the repository before delivery. Only staged mygo.json differs for preview identifier/versionCode/minSdk and removal of desktop-updater configuration. Built with pinned mygo v0.10.0 and the same private debug signing key, not a production release.

- Package `dev.roost.client`; version `0.3.0-preview.20261128.3`; versionCode `2026112803`; minSdk26/target36; universal arm64-v8a/armeabi-v7a/x86_64.
- Size 49,669,464 bytes; SHA-256 `f20fa730fdd39f488b4bc2c083d3987d474b097b8386c9e7edf1e039af6f5477`.
- APK signature verification and 16-KB zip alignment passed. Certificate SHA256 matches both earlier previews.
- Private emulator retained userdata: `adb install -r` succeeded without uninstall/wipe, firstInstallTime unchanged, Chinese appearance retained. Portrait session page and Sources→Remote→Add form were actually tapped and screenshots opened. Queue behavior itself is covered by the isolated desktop-native/unit evidence in `../queue-edit/`, not a new Android queue/IME acceptance claim.
- Cold-start ANR recurred at 17:54:47; by 17:55 the settled session UI was visible and settings navigation worked. **Startup reliability remains unresolved**, not merely presumed host pressure. Rotation was not re-certified; the .2 rendering mismatch remains a known limitation. Recommend locked portrait and do not rotate with unsaved settings. No physical-phone/real-service/all-IME/background-lifecycle claim.
- Initial emulator restart pointed at the build scratch instead of the AVD cache and failed; corrected the exact owned AVD path. One installation attempt ran before Android's package service finished booting and failed; repeated only after boot_completed=1. Neither failure is install evidence.
- Only APKs, README and SHA256SUMS are shared. The previously delivered .2 artifact remains at its old filename for the original bounded link lifetime; README identifies .3 as current. Public HTTPS download of .3 at 17:57 +08 was compared byte-for-byte and hashed identically. Share still expires with its original two-hour timeout at approximately 19:32 +08; packaging did not renew it.
- Owned emulator and private adb server stopped after cmdline/AVD identity check; owned Gradle daemon stopped before observation. Only the bounded artifact-sharing processes remain. No credential/config/key/source/runtime service is exposed.

This user-requested packaging segment is not counted toward the sustained goal's effective-time total. Current total remains 406 minutes; the goal continues, not completed.
