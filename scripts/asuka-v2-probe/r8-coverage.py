#!/usr/bin/env python3
"""r8-coverage.py — what of app/*_test.go can move to `asuka test`, and what can't.

R8 of docs/ASUKA-V2.md asks one question: the 199 Go tests in app/ are written
against `asuka/uitest` (v0.1.x), which v0.2 does not have. `asuka test` has its
own primitives. Which of those 199 tests can be re-expressed with them, and
which are blocked — by which primitive's absence?

This answers it by *reading the tests*, not by estimating: each test's body is
scanned for the calls it makes, and each call is a fact about what the test
needs. A test that needs a primitive `asuka test` lacks is blocked; a test that
only needs the ones it has is portable.

Why a scanner and not a person: a hand-written table drifts the moment someone
adds a test, and "portable" would then be a claim about last week. Run this in
the round that touches the tests and the numbers are the tree's.

    python3 scripts/asuka-v2-probe/r8-coverage.py            # the table
    python3 scripts/asuka-v2-probe/r8-coverage.py --json     # one object
    python3 scripts/asuka-v2-probe/r8-coverage.py --portable # names only

The verdicts come from probes/asuka-v2-r8/, where the portable ones actually
run: `scripts/asuka-v2-probe.sh r8-test`. A row here that the probe contradicts
is a bug in this file.
"""

import argparse
import json
import os
import re
import sys

# What each uitest call needs, and whether `asuka test` has it. The key is the
# selector as it appears in the source; the value is (verdict, why).
#
# "portable" means the v0.2 primitive exists and the probe (probes/asuka-v2-r8)
# exercises it; "blocked" means it does not, and the reason names what is
# missing — the reason is what makes this table worth reading.
NEEDS = {
    # --- portable: the language has the primitive, measured in the R8 probe ---
    "a.Expect": ("portable", "app.expect"),
    "a.ExpectNo": ("portable", "app.expectNo"),
    "a.WaitFor": ("portable", "app.waitFor"),
    "a.WaitGone": ("portable", "app.waitGone"),
    "a.Tap": ("portable", "app.tap"),
    "a.Type": ("portable", "app.type(_:into:)"),
    "a.Submit": ("portable", "app.submit"),
    "a.Settle": ("portable", "await app.idle()"),
    "a.Disabled": ("portable", "app.disabled"),
    "a.Texts": ("portable", "app.texts"),
    "a.Until": ("portable", "app.until"),
    "a.In": ("portable", "app.in(scope) / app.nextTo(label)"),
    "uitest.Under": ("portable", "app.nextTo(label)"),
    "a.Key": ("portable", "app.pressKey(key)"),
    "a.Get": ("portable", "app.frameOf(text) / app.dump()"),
    # `a.All(ops.KindView)` has no language equivalent, but `app.ops()` returns
    # the host's op log, which carries `Listen <id> Press` and `SetFrame` — so
    # enumeration is *possible*, by parsing, which is what the probe does. It is
    # a different shape (text, not views), so it is portable-with-work.
    "a.All": ("portable", "parse app.ops() (Listen/SetFrame lines) — different shape"),
    "ops.PropGradient": ("portable", "app.ops() SetProp Gradient=<hex>"),
    "v.Props[": ("portable", "app.ops() SetProp lines"),
    "v.Listens[": ("portable", "app.ops() Listen lines"),
    ".Frame[": ("portable", "app.frameOf(text)"),

    # --- blocked: the primitive is gone, or the fake host cannot do it ---
    "uitest.Size": ("blocked", "mount has no size: the fake host is fixed at 390x844"),
    "SetEnvironment": ("blocked", "no way to resize: setWindowState moves the window, not environment()"),
    "uitest.Platform": ("portable", "mount(view, platform: .macOS) — one platform per mount"),
    "httptest": ("blocked", "asuka test's fake host has no network"),
    "newHubServer": ("blocked", "asuka test's fake host has no network"),
    "fakeHub": ("blocked", "asuka test's fake host has no network"),
    "RGBA()": ("blocked", "app.ops() gives colours as text; a colour is not a value to compare"),
}

# The tests whose bodies are about the wire (an HTTP server, a socket, a
# process) are blocked even when no marker above appears: they call a helper
# that does. These are the helpers.
WIRE_HELPERS = re.compile(
    r"\b(newHubServer|hubFixture|httptest\.|fakeHermes|startHermes|net\.Listen|"
    r"exec\.Command|websocket|sseServer)\b"
)

# A function is a test when it is `func TestX(t *testing.T)`. Its body runs from
# the opening brace to the matching one — counted, because a body holds strings
# with braces in them (JSON fixtures).
TEST_RE = re.compile(r"^func (Test[A-Za-z0-9_]+)\((\w+) \*testing\.T\)", re.M)


def bodies(src):
    """Yield (name, body) for each test in src, by brace matching."""
    for m in TEST_RE.finditer(src):
        i = src.find("{", m.end())
        if i < 0:
            continue
        depth, j = 0, i
        while j < len(src):
            c = src[j]
            if c == "{":
                depth += 1
            elif c == "}":
                depth -= 1
                if depth == 0:
                    break
            j += 1
        yield m.group(1), src[i:j + 1]


def classify(body):
    """The verdict for one test body: (verdict, reason) — the first blocker wins."""
    seen = []
    for key, (verdict, why) in NEEDS.items():
        if key in body:
            seen.append((verdict, why, key))
    # A wire helper blocks whatever else the test does: no network, no test.
    if WIRE_HELPERS.search(body):
        seen.insert(0, ("blocked", "asuka test's fake host has no network", "wire helper"))
    for verdict, why, key in seen:
        if verdict == "blocked":
            return "blocked", why, key
    if seen:
        return "portable", seen[0][1], seen[0][2]
    return "portable", "only view/text assertions (the v0.2 defaults)", ""


def scan(root):
    rows = []
    for name in sorted(os.listdir(root)):
        if not name.endswith("_test.go"):
            continue
        path = os.path.join(root, name)
        with open(path, encoding="utf-8") as f:
            src = f.read()
        for test, body in bodies(src):
            verdict, why, key = classify(body)
            rows.append({"file": name, "test": test, "verdict": verdict, "why": why, "key": key})
    return rows


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("--app", default=os.path.join(os.path.dirname(__file__), "..", "..", "app"))
    ap.add_argument("--json", action="store_true")
    ap.add_argument("--portable", action="store_true")
    ap.add_argument("--blocked", action="store_true")
    args = ap.parse_args(argv)

    rows = scan(args.app)
    if not rows:
        print("no tests found under %s" % args.app, file=sys.stderr)
        return 1

    if args.json:
        print(json.dumps({"tests": rows, "total": len(rows)}, ensure_ascii=False, indent=1))
        return 0
    if args.portable:
        for r in rows:
            if r["verdict"] == "portable":
                print("%s\t%s" % (r["file"], r["test"]))
        return 0
    if args.blocked:
        for r in rows:
            if r["verdict"] == "blocked":
                print("%s\t%s\t%s" % (r["file"], r["test"], r["why"]))
        return 0

    portable = [r for r in rows if r["verdict"] == "portable"]
    blocked = [r for r in rows if r["verdict"] == "blocked"]
    print("app/ tests: %d  portable: %d  blocked: %d"
          % (len(rows), len(portable), len(blocked)))
    print()
    print("blocked, by reason (a reason with N tests is one missing primitive):")
    reasons = {}
    for r in blocked:
        reasons.setdefault(r["why"], []).append(r["test"])
    for why, tests in sorted(reasons.items(), key=lambda kv: -len(kv[1])):
        print("  %3d  %s" % (len(tests), why))
        for t in tests[:4]:
            print("         %s" % t)
        if len(tests) > 4:
            print("         … %d more" % (len(tests) - 4))
    print()
    print("portable, by the primitive it leans on:")
    needs = {}
    for r in portable:
        needs.setdefault(r["why"], []).append(r["test"])
    for why, tests in sorted(needs.items(), key=lambda kv: -len(kv[1])):
        print("  %3d  %s" % (len(tests), why))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
