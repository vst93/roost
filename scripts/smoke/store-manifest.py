#!/usr/bin/env python3
"""store-manifest.py — does app/store/Package.swift say what Asuka needs?

Why this exists (docs/M261-R1.md): the person's macOS build answered

    unsupported: no Swift rooststore: build the app with its packages' native code

because Asuka's macOS host is Swift and it decides whether a native package has
Swift by one file: `nativegen.HasPlatform(dir, "swift")` is
`exists(dir/Package.swift)` (internal/nativegen/generate.go:36). roost's three
native packages had only `desktop/*.c`, so `nativeFor(app, "macos")`
(cmd/asuka/native.go:105) dropped all three and the bundle held none of them.

Having the file is not enough, though: `nativeFor` then reads it with
`swift package dump-package` (cmd/asuka/native.go's swiftPackageInfo) and keeps
the package only if

  - it declares a platform the build targets (`.macOS` for the .app), and
  - it has a library product (the app links one).

A manifest that parses but says `.iOS` only, or has no product, is a package
Asuka silently leaves out — the same failure with a file present, which is
exactly the shape of bug this gate exists for. So this reads the JSON
`swift package dump-package` prints and asserts those two things, plus the
target layout the CLI compiles (`path: "swift"`, depending on Asuka's product).

  scripts/smoke/store-manifest.py /tmp/store-package.json
  scripts/smoke/store-manifest.py            # runs swift itself, if it is here

Exit: 0 the manifest is one Asuka will take; 1 it is not; 2 it cannot be read
(no swift, no file) — 2 is not a pass.
"""
import json
import os
import shutil
import subprocess
import sys
import tempfile

REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
PKG = os.path.join(REPO, "app", "store")


def dump() -> dict:
    """The package's manifest as `swift package dump-package` prints it."""
    if len(sys.argv) > 1:
        with open(sys.argv[1], encoding="utf-8") as f:
            return json.load(f)
    swift = shutil.which("swift")
    if not swift:
        sys.exit("store-manifest: no `swift` here and no dump-package JSON given "
                 "(pass the file, or run this on a Mac)")
    out = subprocess.run([swift, "package", "dump-package", "--package-path", PKG],
                         capture_output=True, text=True)
    if out.returncode != 0:
        sys.exit(f"store-manifest: swift package dump-package failed:\n{out.stderr}")
    return json.loads(out.stdout)


def main() -> int:
    d = dump()
    problems = []

    plats = sorted({p.get("platformName", "") for p in d.get("platforms", [])})
    # nativeFor(app, "macos") keeps the package only when its platforms are none
    # (all) or include macos.
    if plats and "macos" not in plats:
        problems.append(f"platforms are {plats}: nativeFor(macos) would skip the package")

    products = [p.get("name") for p in d.get("products", []) if "library" in p.get("type", {})]
    if not products:
        problems.append("no library product: the app links one (swiftPackageInfo errors on this)")

    targets = d.get("targets", [])
    if not targets:
        problems.append("no target")
    for t in targets:
        if t.get("type") != "regular":
            continue
        if (t.get("path") or "").strip("/") != "swift":
            problems.append(f"target {t.get('name')} has path {t.get('path')!r}, not 'swift': "
                            "the Swift is in app/store/swift/")
        # dump-package prints a product dependency as {"product": [name, package]}.
        deps = [dep.get("product") for dep in t.get("dependencies", [])]
        if ["Asuka", "asuka"] not in deps:
            problems.append(f"target {t.get('name')} does not depend on Asuka's product "
                            f"(.product(name: \"Asuka\", package: \"asuka\")); it has {deps}")

    tools = d.get("toolsVersion", {}).get("_version", "?")
    print(f"package {d.get('name')!r}, tools {tools}, platforms {plats or ['all']}, "
          f"libraries {products or ['none']}, targets {[t.get('name') for t in targets]}")
    if problems:
        for p in problems:
            print(f"  - {p}", file=sys.stderr)
        print("STORE_MANIFEST=FAIL", file=sys.stderr)
        return 1
    print("STORE_MANIFEST=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
