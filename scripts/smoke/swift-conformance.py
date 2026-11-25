#!/usr/bin/env python3
"""swift-conformance.py — does a package's hand-written Swift satisfy its protocol?

Why this exists (docs/M264-R4-spec.md). The P0 failure was "every gate green,
nothing of the package in the mac bundle". R1–R3 put the three packages back,
but the gate they left behind is the same shape one layer down:

  * mac-native.sh asserts Package.swift exists, swift/ has a file, the @objc
    class name matches the C's provider path, and `asuka native check` is not
    stale — all *structural* facts about the tree;
  * CI runs `swiftc -parse`, which is a syntax pass, not a type check.

Neither compares the signatures the generated file demands with the ones the
hand-written file writes. Measured at the start of this round: deleting
`func search(...)` from app/net/swift/Net.swift, or changing `lines: Int` to
`lines: Int32`, both left `mac-native.sh net --strict` at PASS / exit 0 — and
both are compile errors on macOS, where `final class SwiftTransport: Transport`
stops conforming. That is a green gate in front of a broken mac build, which is
exactly what docs/M261-R1.md was written about.

So this reads the protocol the generator wrote and the class that claims to
implement it, and compares every requirement by its whole signature: argument
labels, argument types, return type, and `async`/`throws`.

  scripts/smoke/swift-conformance.py net
  scripts/smoke/swift-conformance.py app/net            # a package directory
  scripts/smoke/swift-conformance.py                    # every package that has Swift

Exit: 0 every requirement is implemented; 1 something is missing or differs;
2 the package cannot be read (no generated file, no protocol, no conforming
class) — 2 is not a pass.
"""
import glob
import os
import re
import sys

REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))


def strip_comments(src: str) -> str:
    """Drop // and /* */ so a commented-out signature is not a requirement."""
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
                    out.append(src[i : i + 2])
                    i += 2
                    continue
                out.append(src[i])
                if src[i] == '"':
                    i += 1
                    break
                i += 1
        else:
            out.append(c)
            i += 1
    return "".join(out)


def split_top(text: str, sep: str = ",") -> list[str]:
    """Split on sep at depth 0 (angle brackets, parens, brackets)."""
    parts, cur, depth = [], [], 0
    for c in text:
        if c in "<([":
            depth += 1
        elif c in ">)]":
            depth -= 1
        if c == sep and depth == 0:
            parts.append("".join(cur))
            cur = []
        else:
            cur.append(c)
    tail = "".join(cur)
    if tail.strip():
        parts.append(tail)
    return [p.strip() for p in parts if p.strip()]


def normalise(text: str) -> str:
    """One spelling for whitespace, so formatting is not a difference."""
    text = re.sub(r"\s+", " ", text).strip()
    text = re.sub(r"\s*\*\s*", "*", text)
    return text


def parse_funcs(src: str) -> dict[str, str]:
    """name -> normalised signature, for every `func` in src.

    A signature is `label: Type` for each parameter, then the return type, then
    the effect markers — the parts that make two functions the same to a
    protocol. A body is skipped by matching braces, so a signature inside a
    function is not mistaken for a requirement.
    """
    out: dict[str, str] = {}
    for m in re.finditer(r"\bfunc\s+([A-Za-z_]\w*)\s*(?:<[^>]*>)?\s*\(", src):
        name = m.group(1)
        i = m.end() - 1
        depth = 0
        while i < len(src):
            if src[i] == "(":
                depth += 1
            elif src[i] == ")":
                depth -= 1
                if depth == 0:
                    break
            i += 1
        params = src[m.end() : i]
        # What follows the parameter list: effects, return type, then `{` or the
        # end of the requirement.
        rest = src[i + 1 :]
        stop = len(rest)
        for j, c in enumerate(rest):
            if c in "{\n":
                stop = j
                break
        tail = normalise(rest[:stop])
        tail = re.sub(r"^(async\s+)?(throws(\s*\([^)]*\))?\s*)?", "", tail).strip()
        ret = re.sub(r"^->\s*", "", tail) or "Void"
        effects = []
        pre = normalise(src[i + 1 : i + 1 + stop])
        if re.search(r"\basync\b", pre):
            effects.append("async")
        if re.search(r"\bthrows\b", pre):
            effects.append("throws")
        sig = ";".join(normalise(p) for p in split_top(params))
        out[name] = f"({sig}) -> {normalise(ret)} [{' '.join(effects)}]"
    return out


def find_protocol(gen_src: str, hand_srcs: dict[str, str]) -> tuple[str, str] | None:
    """(protocol name, its body) — the one a hand-written class conforms to."""
    protos = {}
    for m in re.finditer(r"\bpublic\s+protocol\s+(\w+)\s*:", gen_src):
        protos[m.group(1)] = m.start()
    for m in re.finditer(r"\bpublic\s+protocol\s+(\w+)\s*\{", gen_src):
        protos.setdefault(m.group(1), m.start())
    for name, start in protos.items():
        i = gen_src.index("{", start)
        depth, j = 0, i
        while j < len(gen_src):
            if gen_src[j] == "{":
                depth += 1
            elif gen_src[j] == "}":
                depth -= 1
                if depth == 0:
                    break
            j += 1
        body = gen_src[i + 1 : j]
        # A hand-written class that says `: <name>` is the implementer.
        if any(re.search(r"\bclass\s+\w+\s*:\s*[^{]*\b" + name + r"\b", s) for s in hand_srcs.values()):
            return name, body
    return None


def check(pkg: str) -> int:
    d = pkg if os.path.isdir(pkg) else os.path.join(REPO, "app", pkg)
    name = os.path.basename(os.path.abspath(d))
    if not os.path.isdir(d):
        print(f"swift-conformance: no package at {d}", file=sys.stderr)
        return 2
    gen = sorted(glob.glob(os.path.join(d, "swift", "*.asuka.swift")))
    if not gen:
        print(f"swift-conformance: {name}: no generated *.asuka.swift", file=sys.stderr)
        return 2
    hands = [f for f in sorted(glob.glob(os.path.join(d, "swift", "*.swift"))) if not f.endswith(".asuka.swift")]
    if not hands:
        print(f"swift-conformance: {name}: no hand-written Swift beside the generated file", file=sys.stderr)
        return 2
    hand_srcs = {os.path.basename(f): strip_comments(open(f, encoding="utf-8").read()) for f in hands}
    gen_src = strip_comments(open(gen[0], encoding="utf-8").read())

    found = find_protocol(gen_src, hand_srcs)
    if not found:
        print(f"swift-conformance: {name}: no hand-written class conforms to a protocol in {os.path.basename(gen[0])}", file=sys.stderr)
        return 2
    proto, body = found
    required = parse_funcs(body)
    if not required:
        print(f"swift-conformance: {name}: protocol {proto} declares no functions", file=sys.stderr)
        return 2

    impl: dict[str, str] = {}
    for fname, src in hand_srcs.items():
        for k, v in parse_funcs(src).items():
            impl.setdefault(k, v)

    problems = []
    for req_name, req_sig in required.items():
        if req_name not in impl:
            problems.append(f"{proto}.{req_name}{req_sig}: not implemented")
        elif impl[req_name] != req_sig:
            problems.append(f"{proto}.{req_name}: required {req_sig}, written {impl[req_name]}")

    if problems:
        print(f"SWIFT_CONFORMANCE_{name.upper()}=FAIL")
        for p in problems:
            print(f"  - {p}")
        return 1
    print(f"SWIFT_CONFORMANCE_{name.upper()}=PASS ({proto}: {len(required)} signatures, all implemented)")
    return 0


def main() -> int:
    args = sys.argv[1:]
    if not args:
        args = [
            os.path.dirname(p)
            for p in sorted(glob.glob(os.path.join(REPO, "app", "*", "swift", "*.asuka.swift")))
        ]
        args = sorted({os.path.dirname(p) for p in args})
        if not args:
            print("swift-conformance: no package with Swift under app/", file=sys.stderr)
            return 2
    rc = 0
    for a in args:
        r = check(a)
        if r != 0:
            rc = r
    return rc


if __name__ == "__main__":
    sys.exit(main())
