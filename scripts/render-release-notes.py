#!/usr/bin/env python3
"""Render .github/release-notes.md with the current release metadata."""
import os
import pathlib
import sys

KEYS = {
    "VERSION": "RELEASE_VERSION",
    "TAG": "RELEASE_TAG",
    "COMMIT": "RELEASE_COMMIT",
    "SHORT_COMMIT": "RELEASE_SHORT_COMMIT",
    "RUN_URL": "RELEASE_RUN_URL",
    "BUILD_TIME": "RELEASE_BUILD_TIME",
}


def main() -> int:
    if len(sys.argv) != 3:
        print("usage: render-release-notes.py <template> <output>", file=sys.stderr)
        return 2
    template = pathlib.Path(sys.argv[1]).read_text()
    for placeholder, env in KEYS.items():
        value = os.environ.get(env, "")
        if not value:
            print(f"missing {env} for {{{{ {placeholder} }}}}", file=sys.stderr)
            return 1
        template = template.replace("{{" + placeholder + "}}", value)
    if "{{" in template or "}}" in template:
        print("unresolved placeholder in release notes", file=sys.stderr)
        return 1
    pathlib.Path(sys.argv[2]).write_text(template)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
