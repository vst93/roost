#!/usr/bin/env python3
"""Point the build's release URLs at plain version tags.

roost's tags are `Major.Minor.Patch` with no `v` prefix, but `mygo build`
derives every release URL from `updates.tagPrefix` (default `v`) plus the
version, so the manifests it writes and the install script's usage line name
`.../releases/download/v0.4.0/...`, a tag that does not exist.

This rewrites those URLs in the built update manifests (`url` of the archive
and of each delta), in `install.sh` and in `install.ps1`. The archive
signatures are unaffected: they sign the file's identity and digest, never its
URL. The manifest's own `version` is left alone and checked against the tag, so
a mismatch is a failure rather than a silent rewrite.

    fix-release-urls.py <assets-dir> <version>
"""
from __future__ import annotations

import json
import pathlib
import re
import sys

VERSION = re.compile(r"^\d+\.\d+\.\d+$")


def rewrite_url(url: str, version: str) -> str:
    old = f"/releases/download/v{version}/"
    new = f"/releases/download/{version}/"
    if old in url:
        return url.replace(old, new)
    return url


def fix_manifest(path: pathlib.Path, version: str) -> bool:
    data = json.loads(path.read_text())
    if data.get("version") != version:
        raise SystemExit(
            f"{path.name}: manifest version {data.get('version')!r} != tag {version!r}"
        )
    changed = False
    url = data.get("url", "")
    new = rewrite_url(url, version)
    if new != url:
        data["url"] = new
        changed = True
    for delta in data.get("deltas", []) or []:
        url = delta.get("url", "")
        new = rewrite_url(url, version)
        if new != url:
            delta["url"] = new
            changed = True
    if changed:
        path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n")
    return changed


def fix_script(path: pathlib.Path, version: str) -> bool:
    text = path.read_text()
    new = rewrite_url(text, version)
    if new != text:
        path.write_text(new)
        return True
    return False


def main() -> int:
    if len(sys.argv) != 3:
        print("usage: fix-release-urls.py <assets-dir> <version>", file=sys.stderr)
        return 2
    root, version = pathlib.Path(sys.argv[1]), sys.argv[2]
    if not VERSION.match(version):
        print(f"error: {version!r} is not Major.Minor.Patch", file=sys.stderr)
        return 2
    if not root.is_dir():
        print(f"error: {root} is not a directory", file=sys.stderr)
        return 2

    touched = []
    for path in sorted(root.glob("update-*.json")):
        if fix_manifest(path, version):
            touched.append(path.name)
    for name in ("install.sh", "install.ps1"):
        path = root / name
        if path.exists() and fix_script(path, version):
            touched.append(name)

    # Nothing may still name the v-prefixed tag: a leftover would send an
    # installed app to a URL that 404s.
    stale = f"/releases/download/v{version}/"
    for path in sorted(root.iterdir()):
        if path.is_file() and path.suffix in {".json", ".sh", ".ps1"}:
            if stale in path.read_text():
                print(f"error: {path.name} still names {stale}", file=sys.stderr)
                return 1

    print(f"rewrote {len(touched)} file(s) to tag {version}: {', '.join(touched) or 'none'}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
