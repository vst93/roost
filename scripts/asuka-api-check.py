#!/usr/bin/env python3
"""asuka-api-check.py — does this CLI still have everything the window uses?

Run this after every asuka bump (v0.2.10 → v0.2.12, and the next one). It reads
the app's own source for the two facts a bump can break — which `std/*` and
`platform/*` packages it imports, and which members it calls on them — and asks
the CLI under test to document each one. A package that disappeared, or a
member that was renamed, comes back as a named failure instead of as a compiler
error forty files deep.

What it does *not* decide: whether the member behaves the same. That is
`asuka test`, `asuka build` and the window probes (scripts/smoke/asuka-r*.py),
which this script runs nothing of.

Usage:
  python3 scripts/asuka-api-check.py                 # ASUKA_BIN or /tmp/asuka-v0212/asuka
  python3 scripts/asuka-api-check.py --cli /tmp/asuka-v0212/asuka
  python3 scripts/asuka-api-check.py --baseline /tmp/asuka-v0212/asuka
        # also diff the two CLIs' own documentation, so a change is visible
        # even where the app happens not to call it

Exit code 0 only when every imported package resolves and every member the app
calls is still documented.
"""
import argparse
import os
from pathlib import Path
import re
import subprocess
import sys

repo = Path(__file__).resolve().parents[1]
# The app under test. A negative control points this at a copy with one member
# renamed, and asserts this script goes red (ASUKA_APP).
app = Path(os.environ.get('ASUKA_APP', str(repo / 'app')))

# `import std/json` / `import platform/device` / `import ../net`. Only the first
# two are the CLI's own surface; a relative import is this repository's code.
IMPORT = re.compile(r'^\s*import\s+((?:std|platform)/[a-z0-9]+)\s*$', re.M)


def cli_version(cli):
    """The module version the binary was built from, not the binary's own word."""
    proc = subprocess.run(['go', 'version', '-m', cli], capture_output=True, text=True)
    for line in proc.stdout.splitlines():
        # The line starts with a tab, so the first field is empty: strip them all.
        fields = [f.strip() for f in line.split('\t') if f.strip()]
        if len(fields) >= 3 and fields[0] == 'mod' and 'asuka' in fields[1]:
            return fields[2]
    return '(unknown)'


def doc(cli, package):
    proc = subprocess.run([cli, 'doc', package], capture_output=True, text=True)
    return proc.returncode, proc.stdout + proc.stderr


def sources():
    return sorted(app.rglob('*.asuka'))


def imports():
    """{package: set(alias)} — an alias is the package's last segment."""
    found = {}
    for path in sources():
        for package in IMPORT.findall(path.read_text()):
            found.setdefault(package, set()).add(package.split('/')[-1])
    return found


def members(packages):
    """{package: {member: [file:line, …]}} for every `alias.member` in the app.

    A member is anything after the dot that reads like a name — a call, a field
    read, a component (`markdown.View`). Enum cases (`ColorScheme.light`) are
    spelled the same way and are checked the same way: the doc lists them.
    """
    alias_to_package = {}
    for package, aliases in packages.items():
        for alias in aliases:
            alias_to_package[alias] = package
    call = re.compile(r'\b(' + '|'.join(sorted(map(re.escape, alias_to_package))) + r')\.([A-Za-z_][A-Za-z0-9_]*)')
    found = {}
    for path in sources():
        for number, line in enumerate(path.read_text().splitlines(), 1):
            code = line.split('//', 1)[0]
            for alias, member in call.findall(code):
                package = alias_to_package[alias]
                try:
                    shown = path.relative_to(repo)
                except ValueError:
                    shown = path            # a negative control outside the repository
                where = '{0}:{1}'.format(shown, number)
                found.setdefault(package, {}).setdefault(member, []).append(where)
    return found


def documented(text, member):
    """Is `member` a name the doc text declares, rather than a word in prose?

    The docs are Markdown with `### name` sections and `fn name(` signatures; a
    bare `in text` would pass on a member that only survives in an example.
    """
    patterns = [
        r'^###+\s+' + re.escape(member) + r'\s*$',
        r'^###+\s+' + re.escape(member) + r'\s*\(',
        r'\bfn\s+' + re.escape(member) + r'\s*\(',
        r'\b(?:let|state|struct|enum|interface|component)\s+' + re.escape(member) + r'\b',
        r'^\s*' + re.escape(member) + r'\s*$',
        r'^\s*' + re.escape(member) + r'\(',   # an enum case, listed one per line
    ]
    return any(re.search(p, text, re.M) for p in patterns)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--cli', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--baseline', default='', help='another CLI: also diff its docs against --cli')
    args = parser.parse_args()

    cli = args.cli
    if not Path(cli).exists():
        print('ASUKA_API=FAIL  no CLI at {0}'.format(cli))
        return 2
    print('cli: {0} ({1})'.format(cli, cli_version(cli)))

    packages = imports()
    used = members(packages)
    print('imports: {0} ({1})'.format(', '.join(sorted(packages)), len(packages)))
    print('members called: {0} across {1} files'.format(
        sum(len(m) for m in used.values()), len(sources())))

    failures = []
    for package in sorted(packages):
        code, text = doc(cli, package)
        if code != 0:
            failures.append('{0}: the CLI does not document it (exit {1}): {2}'.format(
                package, code, text.strip().splitlines()[:1]))
            continue
        called = used.get(package, {})
        missing = sorted(m for m in called if not documented(text, m))
        if missing:
            failures.append('{0}: no longer documented: {1}'.format(
                package, ', '.join('{0} ({1})'.format(m, called[m][0]) for m in missing)))
        print('ok  {0}: {1} members, all documented'.format(package, len(called)))

    if args.baseline:
        if not Path(args.baseline).exists():
            failures.append('baseline CLI not found: ' + args.baseline)
        else:
            print('baseline: {0} ({1})'.format(args.baseline, cli_version(args.baseline)))
            for package in sorted(packages):
                _, old = doc(args.baseline, package)
                _, new = doc(cli, package)
                if old != new:
                    added = len(set(new.splitlines()) - set(old.splitlines()))
                    gone = len(set(old.splitlines()) - set(new.splitlines()))
                    print('changed {0}: +{1} / -{2} lines of documentation'.format(package, added, gone))

    if failures:
        for failure in failures:
            print('FAIL ' + failure)
        print('ASUKA_API=FAIL ({0})'.format(len(failures)))
        return 1
    print('ASUKA_API=PASS ({0} packages, {1} members)'.format(
        len(packages), sum(len(m) for m in used.values())))
    return 0


if __name__ == '__main__':
    sys.exit(main())
