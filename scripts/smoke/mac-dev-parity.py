#!/usr/bin/env python3
"""mac-dev-parity.py — does `asuka dev` on a Mac build the same three packages
as `asuka build -p mac`?

Why this exists (docs/M267-R7.md): the person's report is

    unsupported: no Swift rooststore: build the app with its packages' native code

and the fix (docs/M261-R1.md … M263-R3.md) was to give each native package a
Package.swift, because Asuka decides a package has Swift for macOS by one file:

    nativegen.HasPlatform(dir, "swift") == exists(dir/Package.swift)

Every gate up to here, and the one real build in CI
(run 45552655337, `asuka build -p mac`), proves that for the *release* build.
The person does not run that: they run `cd app && asuka dev`. A dev player is a
different code path (`devDesktop` → `buildDesktopPlayer`), so "the release
bundle has rooststore" is not by itself the answer to their report.

What this checks, from the pinned CLI's own source (the same version
scripts/asuka-cli.sh installs — not a reimplementation of its rules, the text of
them):

  1. `nativeFor(app, "macos")` keeps a package only if it has Package.swift
     *and* its manifest declares macOS *and* it has a library product.
  2. The dev player's mac branch reaches `macBuild.executable`.
  3. `macBuild.executable` is where `nativeFor(b.app, "macos")` is called — so
     dev and release share one list, and a future release that gives dev its own
     list makes this gate red instead of silently answering "unsupported".
  4. Each of roost's three packages satisfies 1 on the tree as it stands.

No swift, no Xcode, no network: it reads the CLI's source and roost's manifests.

  scripts/smoke/mac-dev-parity.py
  scripts/smoke/mac-dev-parity.py --control   # also: a package without
                                              # Package.swift must fail 4
  ASUKA_SRC=/path/to/asuka scripts/smoke/mac-dev-parity.py

Exit: 0 all checks pass; 1 a check failed; 2 the probe cannot run here (no
asuka source for the pinned version — `go mod download github.com/egoist/asuka@<ver>`).
2 is not a pass.
"""
import argparse
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent.parent
PACKAGES = ("store", "net", "sock")


def pinned_version() -> str:
    """The version scripts/asuka-cli.sh installs (VER="v0.2.12")."""
    text = (REPO / "scripts/asuka-cli.sh").read_text(encoding="utf-8")
    m = re.search(r'^VER="([^"]+)"', text, re.MULTILINE)
    if not m:
        sys.exit("mac-dev-parity: no VER= line in scripts/asuka-cli.sh")
    return m.group(1)


def asuka_source() -> Path:
    """The pinned CLI's source: ASUKA_SRC, else the Go module cache."""
    if d := os.environ.get("ASUKA_SRC"):
        return Path(d)
    ver = pinned_version()
    out = subprocess.run(["go", "env", "GOMODCACHE"], capture_output=True, text=True)
    if out.returncode != 0:
        sys.exit("mac-dev-parity: go env GOMODCACHE failed: " + out.stderr)
    d = Path(out.stdout.strip()) / "github.com" / "egoist" / f"asuka@{ver}"
    if not d.is_dir():
        # Fetched, not installed: the source is all this needs.
        subprocess.run(["go", "mod", "download", f"github.com/egoist/asuka@{ver}"],
                       capture_output=True, text=True)
    if not d.is_dir():
        print(f"mac-dev-parity: no asuka source at {d} "
              f"(go mod download github.com/egoist/asuka@{ver})", file=sys.stderr)
        sys.exit(2)
    return d


def read(p: Path) -> str:
    try:
        return p.read_text(encoding="utf-8")
    except OSError:
        return ""


def squash(s: str) -> str:
    """Source with comments dropped and whitespace collapsed, so an assertion
    reads the code and not its formatting."""
    s = re.sub(r"//[^\n]*", "", s)
    s = re.sub(r"/\*.*?\*/", "", s, flags=re.DOTALL)
    return re.sub(r"\s+", " ", s)


def func_body(src: str, signature: str) -> str:
    """The body of the function whose declaration contains signature."""
    i = src.find(signature)
    if i < 0:
        return ""
    j = src.find("{", i)
    if j < 0:
        return ""
    depth = 0
    for k in range(j, len(src)):
        if src[k] == "{":
            depth += 1
        elif src[k] == "}":
            depth -= 1
            if depth == 0:
                return src[j:k]
    return ""


def check_cli(src: Path, problems: list[str]) -> None:
    gen = squash(read(src / "internal/nativegen/generate.go"))
    # 1. The switch: a package has Swift for macOS exactly when it has
    #    Package.swift. If this ever becomes a different file, roost's three
    #    packages drop out of the bundle again.
    if not re.search(r'case "swift": return exists\(filepath\.Join\(dir, "Package\.swift"\)\)', gen):
        problems.append("nativegen.HasPlatform(\"swift\") is no longer "
                        "exists(dir/Package.swift): the file the three packages "
                        "add would stop being the switch")

    native = read(src / "cmd/asuka/native.go")
    body = squash(func_body(native, "func nativeFor("))
    if not body:
        problems.append("cmd/asuka/native.go has no nativeFor: the CLI's package selection moved")
    else:
        # 1, continued: for macos, the Package.swift test is what keeps a
        # package, and the manifest must declare macOS.
        if 'case "ios", "macos":' not in body or 'HasPlatform(p.dir, "swift")' not in body:
            problems.append("nativeFor's ios/macos branch no longer tests "
                            "HasPlatform(p.dir, \"swift\"): a package without "
                            "Package.swift may now be kept, or one with it dropped")
        if "info.supports(platform)" not in body:
            problems.append("nativeFor no longer asks the manifest whether it "
                            "supports the platform: a .iOS-only manifest would be "
                            "kept for a mac build")
    supports = squash(func_body(native, "func (s swiftInfo) supports("))
    if "slices.Contains(s.Platforms, platform)" not in supports:
        problems.append("swiftInfo.supports no longer reads the manifest's "
                        "platforms: the .macOS declaration in Package.swift would "
                        "stop mattering")

    # 2. The dev player's mac branch. This is the path the person's `asuka dev`
    #    takes, and it is not the release build's.
    desktop = read(src / "cmd/asuka/desktop.go")
    player = squash(func_body(desktop, "func buildDesktopPlayer("))
    if not player:
        problems.append("cmd/asuka/desktop.go has no buildDesktopPlayer: asuka dev's "
                        "player moved, and this gate no longer reads the path it names")
    else:
        mac = player[player.find("platformMac"):] if "platformMac" in player else ""
        if "platformMac" not in player:
            problems.append("buildDesktopPlayer has no platformMac branch: asuka dev "
                            "on a Mac is no longer the path this gate reads")
        elif "mb.executable(" not in mac and "mb.executable(" not in player:
            problems.append("buildDesktopPlayer's mac branch no longer builds a "
                            "macBuild executable: dev's Swift packages come from "
                            "somewhere this gate does not read")

    # 3. And that executable is where the native list is taken — the one place,
    #    shared with the release build.
    swift = read(src / "cmd/asuka/mac_swift.go")
    exe = squash(func_body(swift, "func (b *macBuild) executable("))
    if not exe:
        problems.append("cmd/asuka/mac_swift.go has no (b *macBuild) executable: "
                        "the mac build's Swift entry moved")
    elif 'nativeFor(b.app, "macos")' not in exe:
        problems.append("macBuild.executable no longer calls nativeFor(b.app, "
                        "\"macos\"): dev and release no longer share the native "
                        "package list, so this gate cannot speak for `asuka dev`")


def check_tree(app: Path, problems: list[str]) -> None:
    """4. Each package is one nativeFor(macos) keeps: Package.swift, .macOS,
    a library product, and the Swift in swift/."""
    for pkg in PACKAGES:
        d = app / pkg
        man = read(d / "Package.swift")
        if not man:
            problems.append(f"app/{pkg}/Package.swift is missing: nativeFor(macos) "
                            f"drops the package and the app answers "
                            f"\"unsupported: no Swift roost{pkg}\"")
            continue
        if not re.search(r"\.macOS\(", man):
            problems.append(f"app/{pkg}/Package.swift declares no .macOS: "
                            f"swiftInfo.supports(\"macos\") is false and the "
                            f"package is skipped")
        if not re.search(r"\.library\(", man):
            problems.append(f"app/{pkg}/Package.swift has no .library product: "
                            f"swiftPackageInfo errors, the app links nothing")
        if 'path: "swift"' not in man:
            problems.append(f"app/{pkg}/Package.swift's target is not path: \"swift\"")
        if not list((d / "swift").glob("*.swift")):
            problems.append(f"app/{pkg}/swift/ has no Swift: the package has a "
                            f"manifest and nothing to build")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--control", action="store_true",
                    help="also: a tree without app/sock/Package.swift must fail")
    a = ap.parse_args()

    src = asuka_source()
    problems: list[str] = []
    check_cli(src, problems)
    check_tree(REPO / "app", problems)

    print(f"asuka source: {src}")
    if problems:
        for p in problems:
            print(f"  - {p}", file=sys.stderr)
        print("MAC_DEV_PARITY=FAIL", file=sys.stderr)
        return 1
    print("MAC_DEV_PARITY=PASS (dev and release share nativeFor(macos); "
          f"{len(PACKAGES)} packages have Package.swift + .macOS + a library + swift/)")

    if a.control:
        # The check that this gate is not vacuous: take one package's manifest
        # away, exactly as roost was before R1, and step 4 must go red.
        with tempfile.TemporaryDirectory() as tmp:
            copy = Path(tmp) / "app"
            shutil.copytree(REPO / "app", copy, symlinks=True)
            (copy / "sock/Package.swift").unlink()
            ctl: list[str] = []
            check_tree(copy, ctl)
            if not any("app/sock/Package.swift is missing" in p for p in ctl):
                print("CONTROL=FAIL (a package without Package.swift passed step 4)",
                      file=sys.stderr)
                return 1
            print(f"CONTROL=PASS (app/sock without Package.swift is caught: {len(ctl)} problem(s))")
    return 0


if __name__ == "__main__":
    sys.exit(main())
