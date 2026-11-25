#!/usr/bin/env python3
"""native-dispatch.py — does each package's Swift answer the calls its C sends?

Why this exists (docs/M266-R6.md). The P0 was "Save fails with `unsupported: no
Swift rooststore`": the package was missing from the mac bundle. R1-R5 put all
three packages back, made `asuka build -p mac` really run in CI, and taught the
gates to read signatures (swift-conformance.py) and call-site labels
(swift-arg-order.py). One way to get the same word back is still unguarded.

A package is two halves that meet over numbers, not names:

  * desktop/<pkg>.asuka.c is generated: `case 1: // load` inside `call()`, and
    `case 1: // sessions` inside `start()` — the wire's method numbers;
  * swift/<Name>.asuka.swift is also generated, but its dispatch is the half
    the *hand-written* Swift never sees: `case (0, 1): // Store.Load`.

If the two disagree — a method renumbered on one side, a case dropped from the
Swift switch, an iface added to the C only — the host sends `(0, 3)` and the
Swift answers `AsukaNativeError.unsupported("no method 0.3")`. That is the
person's error message, verbatim, at runtime, with every existing gate green:
mac-native.sh asks whether the class is in the bundle, swift-conformance.py
whether the protocol is implemented, swift-arg-order.py whether a call's labels
are in order. None of them reads a method number.

So this compares, per package and per entry point (`call`, `start`), the exact
set of `(iface, method)` pairs each side dispatches, plus the method's name as
each side's comment spells it — a swap of two numbers keeps the set identical
and is caught only by the names.

  scripts/smoke/native-dispatch.py            # every package that has Swift
  scripts/smoke/native-dispatch.py net sock   # just these
  scripts/smoke/native-dispatch.py --control  # + prove a renumbering fails

Exit: 0 the two halves agree; 1 they disagree; 2 a package cannot be read.
"""
import glob
import os
import re
import sys

REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))


def strip_comments(src: str) -> str:
    """Drop comments, but keep a `case 1: { // load` line's trailing name.

    Whole-line comments go (a commented-out case is not a dispatch); trailing
    ones stay, because the method's name lives there and the name is half the
    check — two numbers swapped keeps the set identical.
    """
    src = re.sub(r"/\*.*?\*/", "", src, flags=re.S)
    out = []
    for line in src.split("\n"):
        if line.lstrip().startswith("//"):
            continue
        out.append(line)
    return "\n".join(out)


strip_c_comments = strip_comments
strip_swift_comments = strip_comments


def braced(src: str, start: int) -> str:
    """The body of the block whose `{` is at or after `start`."""
    i = src.find("{", start)
    if i < 0:
        return ""
    depth, j = 0, i
    while j < len(src):
        if src[j] == "{":
            depth += 1
        elif src[j] == "}":
            depth -= 1
            if depth == 0:
                return src[i : j + 1]
        j += 1
    return src[i:]


def c_entry(src: str, name: str):
    """{iface: {method: name}} for one entry point of the C provider."""
    m = re.search(r"static void " + name + r"\(void \*obj[^)]*\)", src)
    if not m:
        return None
    body = braced(src, m.end())
    # `case 0: {` for the iface, then `case 1: { // load` for each method.
    out = {}
    for im in re.finditer(r"case (\d+):\s*\{", body):
        iface = int(im.group(1))
        inner = braced(body, im.end() - 1)
        methods = {}
        for mm in re.finditer(r"case (\d+):\s*\{\s*//\s*([\w.]+)", inner):
            methods[int(mm.group(1))] = mm.group(2).split(".")[-1].lower()
        out[iface] = methods
    return out


def swift_entry(src: str, name: str):
    """{iface: {method: name}} for one entry point of the Swift provider."""
    m = re.search(r"public static func " + name + r"\(", src)
    if not m:
        return None
    body = braced(src, m.end())
    out = {}
    for mm in re.finditer(r"case \((\d+),\s*(\d+)\):\s*//\s*([\w.]+)", body):
        out.setdefault(int(mm.group(1)), {})[int(mm.group(2))] = mm.group(3).split(".")[-1].lower()
    return out


def pairs(table) -> set:
    return {(i, m) for i, ms in (table or {}).items() for m in ms}


def check(pkg: str):
    cfile = os.path.join(REPO, "app", pkg, "desktop", f"{pkg}.asuka.c")
    gen = sorted(glob.glob(os.path.join(REPO, "app", pkg, "swift", "*.asuka.swift")))
    if not os.path.isfile(cfile) or not gen:
        print(f"NATIVE_DISPATCH_{pkg.upper()}=SKIP (no C provider or no generated Swift)")
        return 2
    csrc = strip_c_comments(open(cfile, encoding="utf-8").read())
    ssrc = strip_swift_comments(open(gen[0], encoding="utf-8").read())

    problems = []
    for entry in ("call", "start"):
        c = c_entry(csrc, entry)
        s = swift_entry(ssrc, entry)
        if c is None or s is None:
            # A package with nothing to do on one side is fine as long as the
            # other side is empty too: store's `start` is an empty switch.
            if pairs(c) or pairs(s):
                problems.append(
                    f"{entry}: one side has no {entry}() while the other dispatches "
                    f"{sorted(pairs(c) or pairs(s))}"
                )
            continue
        cp, sp = pairs(c), pairs(s)
        for miss in sorted(cp - sp):
            problems.append(
                f"{entry}: the C sends {miss[0]}.{miss[1]} ({c[miss[0]][miss[1]]}) "
                f"but the Swift has no case for it — the host answers "
                f"\"no method {miss[0]}.{miss[1]}\""
            )
        for extra in sorted(sp - cp):
            problems.append(
                f"{entry}: the Swift answers {extra[0]}.{extra[1]} "
                f"({s[extra[0]][extra[1]]}) but the C never sends it (dead case)"
            )
        # Same numbers, different names: a swap. Only the comments tell them apart.
        for k in sorted(cp & sp):
            if c[k[0]][k[1]] != s[k[0]][k[1]]:
                problems.append(
                    f"{entry}: {k[0]}.{k[1]} is {c[k[0]][k[1]]} in the C but "
                    f"{s[k[0]][k[1]]} in the Swift — the two numbers were swapped"
                )

    if problems:
        print(f"NATIVE_DISPATCH_{pkg.upper()}=FAIL")
        for p in problems:
            print(f"  - {p}")
        return 1
    total = len(pairs(c_entry(csrc, "call"))) + len(pairs(c_entry(csrc, "start")))
    print(f"NATIVE_DISPATCH_{pkg.upper()}=PASS ({total} methods, the C and the Swift agree)")
    return 0


def control() -> int:
    """A renumbering must fail. Proves the check reads the numbers."""
    pkg = "store"
    cfile = os.path.join(REPO, "app", "store", "desktop", "store.asuka.c")
    gen = glob.glob(os.path.join(REPO, "app", "store", "swift", "*.asuka.swift"))[0]
    ssrc = open(gen, encoding="utf-8").read()
    # Swap what the Swift claims for method 2 and 3 — the exact drift that would
    # make Save answer "no method 0.3".
    swapped = ssrc.replace("case (0, 2): // Store.Path", "case (0, 2): // Store.Save")
    swapped = swapped.replace("case (0, 3): // Store.Save", "case (0, 3): // Store.Path")
    if swapped == ssrc:
        print("CONTROL=FAIL (could not build the swapped source)", file=sys.stderr)
        return 1
    c = c_entry(strip_c_comments(open(cfile, encoding="utf-8").read()), "call")
    s = swift_entry(strip_swift_comments(swapped), "call")
    bad = [k for k in pairs(c) & pairs(s) if c[k[0]][k[1]] != s[k[0]][k[1]]]
    if not bad:
        print("CONTROL=FAIL (a swapped method number went unnoticed)", file=sys.stderr)
        return 1
    print(f"CONTROL=PASS (swap 0.2/0.3 in the Swift is caught: {len(bad)} mismatch)")
    return 0


def main() -> int:
    args = [a for a in sys.argv[1:] if a != "--control"]
    do_control = "--control" in sys.argv[1:]
    if not args:
        args = sorted(
            {
                os.path.basename(os.path.dirname(os.path.dirname(p)))
                for p in glob.glob(os.path.join(REPO, "app", "*", "swift", "*.asuka.swift"))
            }
        )
    if not args:
        print("native-dispatch: no package with Swift under app/", file=sys.stderr)
        return 2
    rc = 0
    for a in args:
        pkg = os.path.basename(os.path.normpath(a))
        r = check(pkg)
        if r != 0:
            rc = r
    if do_control and control() != 0:
        rc = 1
    return rc


if __name__ == "__main__":
    sys.exit(main())
