#!/usr/bin/env python3
"""swift-arg-order.py — a Swift memberwise initializer's labels, in order.

Why this exists (docs/M265-R5.md). The person's `asuka build -p mac` stopped at

  app/net/swift/Net.swift:144:43: error: argument 'text' must precede argument 'cwd'

which is one line: `create` called `Call(kind: .create, …, cwd: cwd, text: text)`
while `struct Call` declares `text` before `cwd`. Swift's memberwise initializer
takes its labels in declaration order, so this is a type error, not a style
preference — and no gate here read it: `swiftc -parse` is a syntax pass,
`swift-conformance.py` compares method signatures, `mac-native.sh` asks
structural questions about the tree. All three stayed green while the Mac
bundle could not be built at all.

So this reads each `struct`'s stored properties (in declaration order) and every
call site of its memberwise initializer in the same file, and checks that the
labels given are a subsequence of that order — the same rule the compiler
enforces. It is the one class of type error this machine can check: there is no
Swift on Linux, so `asuka build -p mac` is CI's job (native.yml's macos job).

  scripts/smoke/swift-arg-order.py                 # every app/*/swift/*.swift
  scripts/smoke/swift-arg-order.py app/net/swift/Net.swift
  scripts/smoke/swift-arg-order.py --verbose

Exit: 0 every call site's labels are in declaration order; 1 one is not.
"""
import glob
import os
import re
import sys

REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

IDENT = re.compile(r"[A-Za-z_][A-Za-z0-9_]*")
DECL = re.compile(r"^(\s*)(?:let|var)\s+([A-Za-z_][A-Za-z0-9_]*)\s*:\s*(.+?)\s*$")


def strip_comments(src):
    """Drop // and /* */, keeping strings (a label never lives in one)."""
    out, i, n = [], 0, len(src)
    while i < n:
        c = src[i]
        if c == "/" and i + 1 < n and src[i + 1] == "/":
            while i < n and src[i] != "\n":
                i += 1
        elif c == "/" and i + 1 < n and src[i + 1] == "*":
            i += 2
            depth = 1
            while i < n and depth:
                if src.startswith("/*", i):
                    depth, i = depth + 1, i + 2
                elif src.startswith("*/", i):
                    depth, i = depth - 1, i + 2
                else:
                    i += 1
        elif c == '"':
            out.append(c)
            i += 1
            while i < n:
                if src[i] == "\\":
                    out.append(src[i:i + 2])
                    i += 2
                elif src[i] == '"':
                    out.append(src[i])
                    i += 1
                    break
                else:
                    out.append(src[i])
                    i += 1
        else:
            out.append(c)
            i += 1
    return "".join(out)


def structs(src):
    """{name: [(property, line)]} for each struct's stored properties, in order.

    A stored property is a `let`/`var` at the struct's own body level whose
    indentation is the first body line's, and which has no `{` — a computed
    property is not part of the memberwise initializer.
    """
    lines = src.split("\n")
    found = {}
    i = 0
    while i < len(lines):
        m = re.match(r"^(\s*)(?:public |private |internal |fileprivate |final )*struct\s+([A-Za-z_][A-Za-z0-9_]*)", lines[i])
        if not m:
            i += 1
            continue
        name, indent = m.group(2), len(m.group(1))
        props = []
        depth = lines[i].count("{") - lines[i].count("}")
        body_indent = None
        i += 1
        while i < len(lines) and depth > 0:
            line = lines[i]
            stripped = line.strip()
            if body_indent is None and stripped and not stripped.startswith("//"):
                body_indent = len(line) - len(line.lstrip())
            d = DECL.match(line)
            if d and len(d.group(1)) == (body_indent or indent + 1) and "{" not in line:
                props.append((d.group(2), i + 1))
            depth += line.count("{") - line.count("}")
            i += 1
        if props:
            found[name] = props
    return found


def calls(src, name):
    """[(line, [labels in the order written])] for `Name(` call sites."""
    out = []
    for m in re.finditer(r"(?<![A-Za-z0-9_.])" + re.escape(name) + r"\s*\(", src):
        start = m.end()
        depth, i, n = 1, start, len(src)
        args, cur, paren = [], [], 0
        while i < n and depth:
            c = src[i]
            if c in "([{":
                paren += 1
            elif c in ")]}":
                if paren == 0 and c == ")":
                    depth = 0
                    break
                paren -= 1
            if c == "," and paren == 0:
                args.append("".join(cur))
                cur = []
            else:
                cur.append(c)
            i += 1
        args.append("".join(cur))
        labels = []
        for a in args:
            a = a.strip()
            if not a:
                continue
            lm = re.match(r"([A-Za-z_][A-Za-z0-9_]*)\s*:", a)
            labels.append(lm.group(1) if lm else None)
        line = src.count("\n", 0, m.start()) + 1
        out.append((line, labels))
    return out


def check(path):
    """[problem] for one file."""
    src = strip_comments(open(path, encoding="utf-8").read())
    problems = []
    for name, props in structs(src).items():
        order = [p for p, _ in props]
        for line, labels in calls(src, name):
            if not labels or all(l is None for l in labels):
                continue  # `Name(…)` positionally, or not a call we can read
            if any(l is None for l in labels):
                problems.append(f"{path}:{line}: {name}(…): a mix of labelled and "
                                f"unlabelled arguments")
                continue
            unknown = [l for l in labels if l not in order]
            if unknown:
                problems.append(f"{path}:{line}: {name}(…) has no argument "
                                f"{unknown[0]!r} (declared: {', '.join(order)})")
                continue
            last = -1
            for l in labels:
                idx = order.index(l)
                if idx < last:
                    before = order[last]
                    problems.append(
                        f"{path}:{line}: {name}(…): argument '{l}' must precede "
                        f"argument '{before}' (declared order: {', '.join(order)})")
                    break
                last = idx
    return problems


def main(argv):
    verbose = "--verbose" in argv
    args = [a for a in argv if not a.startswith("--")]
    if not args:
        files = sorted(glob.glob(os.path.join(REPO, "app", "*", "swift", "*.swift")))
    else:
        files = []
        for a in args:
            if os.path.isdir(a):
                # A package directory (app/net) or its swift/ directory.
                here = os.path.join(a, "swift") if os.path.isdir(os.path.join(a, "swift")) else a
                files += sorted(glob.glob(os.path.join(here, "*.swift")))
            else:
                files.append(a)
    files = [f for f in files if not os.path.basename(f).endswith(".asuka.swift")]
    if not files:
        print("swift-arg-order: no Swift files to read", file=sys.stderr)
        return 1

    problems, checked = [], 0
    for f in files:
        rel = os.path.relpath(f, REPO) if os.path.isabs(f) else f
        found = check(f)
        src = strip_comments(open(f, encoding="utf-8").read())
        struct_names = structs(src)
        for name in struct_names:
            checked += len(calls(src, name))
        problems += found
        if verbose:
            print(f"{rel}: {len(struct_names)} struct(s), {len(found)} problem(s)")

    for p in problems:
        print(p)
    if problems:
        print(f"SWIFT_ARG_ORDER=FAIL ({len(problems)} call site(s))")
        return 1
    print(f"SWIFT_ARG_ORDER=PASS ({len(files)} file(s), {checked} call site(s))")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
