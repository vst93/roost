#!/usr/bin/env python3
"""Generate user-facing release notes from the commits since the last release.

The notes answer "what changed for someone using roost", not "which commits
landed". Each commit subject is classified into one of four sections — new
features, fixes, experience improvements and breaking changes — and commits
that only touch the repository itself (CI, tests, docs, dependency bumps,
release commits) are left out. Commit bodies are read for BREAKING CHANGE
markers, and a trailing "(#123)" becomes a link to the pull request.

Usage:
    generate-release-notes.py --tag 0.4.0 --out changes.md [--repo .]
                              [--previous 0.3.0] [--version 0.4.0]
                              [--prerelease] [--max 40]
"""
from __future__ import annotations

import argparse
import re
import subprocess
import sys

# A version tag is three plain numbers: Major.Minor.Patch. The release scheme
# never uses a `v` prefix, but tags from before it (v0.3.0) still name earlier
# releases, so finding the *previous* release accepts either spelling.
VERSION_TAG = re.compile(r"^(\d+)\.(\d+)\.(\d+)$")
ANY_VERSION_TAG = re.compile(r"^v?(\d+)\.(\d+)\.(\d+)$")

# Conventional-commit prefixes, when a commit uses them.
CONVENTIONAL = re.compile(r"^(?P<type>[a-zA-Z]+)(?:\((?P<scope>[^)]*)\))?(?P<bang>!)?:\s*(?P<rest>.*)$")

# Keyword rules, in the order they are tried. The first match wins, so a
# subject that both adds and fixes ("Add X and fix Y") reads as a feature.
FEATURE_PREFIXES = (
    "add ", "adds ", "introduce ", "support ", "implement ", "enable ",
    "new ", "allow ", "expose ", "surface ",
)
FIX_PREFIXES = (
    "fix ", "fixes ", "correct ", "repair ", "resolve ", "prevent ", "avoid ",
    "stop ", "restore ", "keep ", "honour ", "honor ",
)
IMPROVE_PREFIXES = (
    "refine ", "improve ", "polish ", "simplify ", "update ", "tidy ",
    "adjust ", "make ", "move ", "rename ", "widen ", "tighten ", "group ",
    "harden ", "replace ", "drop ", "remove ", "show ", "hide ", "read ",
    "match ", "put ", "let ", "give ", "budget ", "start ", "follow ", "say ",
    "collapse ", "soften ", "retune ", "rework ", "unify ", "split ", "clean ",
)
SKIP_PREFIXES = (
    "merge ", "bump ", "release ", "wip ", "revert ", "chore", "ci:",
    "test:", "tests:", "docs:", "doc:", "build:", "style:",
)
SKIP_EXACT = re.compile(r"^v?\d+\.\d+\.\d+", re.IGNORECASE)

PR_SUFFIX = re.compile(r"\s*\(#(\d+)\)\s*$")
BREAKING_BODY = re.compile(r"^BREAKING[ -]CHANGE:", re.MULTILINE | re.IGNORECASE)


def run(repo: str, *args: str) -> str:
    out = subprocess.run(
        ["git", "-C", repo, *args],
        check=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    return out.stdout


def version_key(tag: str) -> tuple[int, int, int]:
    m = ANY_VERSION_TAG.match(tag)
    if not m:
        raise ValueError(f"{tag!r} is not a version tag")
    return int(m.group(1)), int(m.group(2)), int(m.group(3))


def previous_tag(repo: str, tag: str) -> str | None:
    """The release tag right before tag, by version order.

    Both spellings count: the scheme has no `v` prefix, but earlier releases
    were tagged `v0.3.0` and they are still the version this one follows.
    """
    tags = run(repo, "tag", "--list").split()
    candidates = [t for t in tags if ANY_VERSION_TAG.match(t)]
    earlier = [t for t in candidates if version_key(t) < version_key(tag)]
    if not earlier:
        return None
    # The highest earlier version; prefer the plain spelling on a tie.
    return max(earlier, key=lambda t: (version_key(t), t == t.lstrip("v")))


def commits(repo: str, revision_range: str) -> list[dict]:
    """Subjects and bodies of the commits in revision_range, oldest first."""
    # NUL separators keep bodies with newlines intact.
    raw = run(
        repo,
        "log",
        "--no-merges",
        "--reverse",
        "--format=%s%x00%b%x1e",
        revision_range,
    )
    out = []
    for record in raw.split("\x1e"):
        record = record.strip("\n")
        if not record.strip():
            continue
        subject, _, body = record.partition("\x00")
        out.append({"subject": subject.strip(), "body": body.strip()})
    return out


def classify(subject: str, body: str) -> tuple[str | None, bool, str]:
    """Returns (section, breaking, cleaned subject)."""
    breaking = bool(BREAKING_BODY.search(body))
    text = subject.strip()
    m = CONVENTIONAL.match(text)
    if m:
        kind = m.group("type").lower()
        breaking = breaking or bool(m.group("bang"))
        text = m.group("rest").strip()
        if kind in {"feat", "feature"}:
            return "features", breaking, text
        if kind == "fix":
            return "fixes", breaking, text
        if kind in {"perf", "refactor", "style", "ui", "ux"}:
            return "improvements", breaking, text
        if kind in {"docs", "doc", "test", "tests", "ci", "build", "chore", "revert"}:
            return None, breaking, text
    lowered = text.lower()
    if SKIP_EXACT.match(text):
        return None, breaking, text
    if any(lowered.startswith(p) for p in SKIP_PREFIXES):
        return None, breaking, text
    if any(lowered.startswith(p) for p in FEATURE_PREFIXES):
        return "features", breaking, text
    if any(lowered.startswith(p) for p in FIX_PREFIXES):
        return "fixes", breaking, text
    if any(lowered.startswith(p) for p in IMPROVE_PREFIXES):
        return "improvements", breaking, text
    return "improvements", breaking, text


def clean(text: str) -> str:
    text = re.sub(r"\s+", " ", text).strip()
    if not text:
        return text
    # Sentences read better with a capital first letter and no trailing period.
    text = text[0].upper() + text[1:]
    text = text.rstrip(".")
    return text


def render(
    tag: str,
    version: str,
    previous: str | None,
    entries: list[dict],
    prerelease: bool,
    repo: str,
    max_items: int,
) -> str:
    sections: dict[str, list[str]] = {
        "breaking": [],
        "features": [],
        "fixes": [],
        "improvements": [],
    }
    seen: set[str] = set()
    for entry in entries:
        section, breaking, text = classify(entry["subject"], entry["body"])
        if section is None and not breaking:
            continue
        pr = PR_SUFFIX.search(text)
        pr_link = ""
        if pr:
            text = PR_SUFFIX.sub("", text)
            pr_link = f" ([#{pr.group(1)}](https://github.com/{repo}/pull/{pr.group(1)}))"
        cleaned = clean(text)
        if not cleaned:
            continue
        key = cleaned.lower()
        if key in seen:
            continue
        seen.add(key)
        line = f"- {cleaned}{pr_link}"
        if breaking:
            sections["breaking"].append(line)
        if section is not None:
            sections[section].append(line)

    titles = [
        ("breaking", "破坏性变更 / Breaking changes"),
        ("features", "新增功能 / New features"),
        ("fixes", "问题修复 / Fixes"),
        ("improvements", "体验改进 / Improvements"),
    ]

    out = []
    kind = "预发布版本 / Pre-release" if prerelease else "正式版本 / Stable release"
    out.append(f"## {version} — {kind}")
    out.append("")
    if previous:
        out.append(
            f"本次发布包含自 `{previous}` 以来的变更（[完整对比](https://github.com/{repo}/compare/{previous}...{tag})）。"
        )
    else:
        out.append("这是首个使用该版本号规范发布的版本。")
    out.append("")

    any_section = False
    for key, title in titles:
        items = sections[key]
        if not items:
            continue
        any_section = True
        out.append(f"### {title}")
        out.append("")
        shown = items[:max_items]
        out.extend(shown)
        if len(items) > len(shown):
            out.append(f"- 另有 {len(items) - len(shown)} 项变更未列出。")
        out.append("")

    if not any_section:
        out.append("本版本没有面向用户的变更（内部维护）。")
        out.append("")

    return "\n".join(out).rstrip() + "\n"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", default=".")
    parser.add_argument("--tag", required=True)
    parser.add_argument("--version", default="")
    parser.add_argument("--previous", default="")
    parser.add_argument("--prerelease", action="store_true")
    parser.add_argument("--max", type=int, default=40)
    parser.add_argument("--out", required=True)
    args = parser.parse_args()

    version = args.version or args.tag
    if not VERSION_TAG.match(args.tag):
        print(f"error: {args.tag!r} is not Major.Minor.Patch", file=sys.stderr)
        return 2

    repo = args.repo
    # The repository slug for PR/compare links, from the remote URL.
    slug = "vst93/roost"
    try:
        url = run(repo, "remote", "get-url", "origin").strip()
        m = re.search(r"github\.com[:/]([^/]+/[^/.]+)", url)
        if m:
            slug = m.group(1)
    except subprocess.CalledProcessError:
        pass

    previous = args.previous or previous_tag(repo, args.tag)
    if previous:
        entries = commits(repo, f"{previous}..{args.tag}")
    else:
        entries = commits(repo, args.tag)
        # The first release has no earlier tag to compare with; only the
        # newest window of history is worth listing.
        entries = entries[-args.max :]

    notes = render(args.tag, version, previous, entries, args.prerelease, slug, args.max)
    with open(args.out, "w") as f:
        f.write(notes)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
