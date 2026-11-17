#!/usr/bin/env python3
"""Exercise dist.sh with macOS-style tool availability on any Unix host.

Go/Asuka emit tiny fixtures; archive tools and SHA-256 hashing are real.
The restricted PATH has shasum but no sha256sum; find/stat reject GNU flags.
This checks packaging shell behavior, not native macOS execution or signing.
Run: python3 scripts/test_dist_portability.py
"""

import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zipfile


REPO = Path(__file__).resolve().parents[1]
VERSION = json.loads((REPO / "app/asuka.json").read_text())["version"]


class DistPortability(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="roost-dist-portable-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.out = self.root / "release output"
        for command in ("bash", "sh", "dirname", "mkdir", "rm", "cp", "sed", "head",
                        "sort", "wc", "tr", "du", "cut", "file", "zip", "tar", "gzip", "shasum"):
            target = shutil.which(command, path=os.defpath) or shutil.which(command)
            if target is None:
                self.fail(f"missing test prerequisite: {command}")
            (self.bin / command).symlink_to(target)
        self.stub("go", """
import sys
from pathlib import Path
args = sys.argv[1:]
if '-o' in args:
    path = Path(args[args.index('-o') + 1])
    path.write_bytes(b'CLI fixture\\n')
    path.chmod(0o755)
""")
        self.stub("asuka", """
import sys
from pathlib import Path
args = sys.argv[1:]
out = Path(args[args.index('-o') + 1])
platform = args[args.index('-p') + 1]
files = {'web': ['web/index.html', 'web/main.wasm'],
         'windows': ['roost/roost.exe'],
         'linux': ['linux/roost/roost', 'linux/roost.tar.gz'],
         'mac': ['roost.app/Contents/MacOS/roost']}[platform]
for name in files:
    path = out / name
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(b'build fixture\\n')
""")
        for command, rejected in (("find", ["-printf", "-quit"]), ("stat", ["-c"])):
            # Resolve the OS tool directly: PATH may contain shell wrappers
            # that rediscover themselves under this deliberately restricted PATH.
            actual = shutil.which(command, path=os.defpath)
            self.stub(command, f"""
import os, sys
if any(arg in {rejected!r} for arg in sys.argv[1:]):
    sys.exit('BSD tool rejects GNU-only option: ' + ' '.join(sys.argv[1:]))
os.execv({actual!r}, [{actual!r}, *sys.argv[1:]])
""")
        for command in ("lipo", "codesign", "iconutil"):
            self.stub(command, "pass\n")
        self.env = {**os.environ, "PATH": str(self.bin)}
        self.env.pop("BASH_ENV", None)

    def stub(self, name, body):
        path = self.bin / name
        # Use an absolute Python path: this PATH deliberately omits python3.
        path.write_text(f"#!/bin/sh\nexec {shlex.quote(sys.executable)} -c "
                        + shlex.quote(body) + ' "$@"\n')
        path.chmod(0o755)

    def build(self, platform):
        result = subprocess.run(
            [str(REPO / "scripts/dist.sh"), platform, "--out", str(self.out)],
            cwd=self.root, env=self.env, capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, (result.stdout + result.stderr)[-1800:])
        self.assertEqual(result.stderr, "", result.stderr[-1800:])
        self.assertFalse(list(self.out.glob(".stage-*")), "staging directory leaked")
        return result.stdout

    def test_web_lists_real_file_sizes(self):
        output = self.build("web")
        for name in ("index.html", "main.wasm"):
            path = self.out / "web" / name
            self.assertRegex(output, re.escape(str(path)) + rf"\s+{path.stat().st_size} bytes")

    def test_windows_archive_reports_real_size(self):
        output = self.build("windows")
        path = self.out / "roost-windows-amd64.zip"
        with zipfile.ZipFile(path) as archive:
            self.assertEqual(archive.read("roost.exe"), b"build fixture\n")
        self.assertIn(f"({path.stat().st_size} bytes)", output)

    def test_linux_lists_nested_artifacts(self):
        output = self.build("linux")
        self.assertRegex(output, r"linux/roost/roost\s+14 bytes")
        self.assertRegex(output, r"linux/roost.tar.gz\s+14 bytes")

    def test_mac_finds_bundle_without_gnu_find(self):
        self.build("mac")
        self.assertEqual((self.out / "mac/roost.app/Contents/MacOS/roost").read_bytes(),
                         b"build fixture\n")

    def test_cli_archives_have_valid_shasum_manifest(self):
        self.build("roostd")
        root = self.out / "roostd"
        lines = (root / "SHA256SUMS").read_text().splitlines()
        self.assertEqual(len(lines), 6)
        for line in lines:
            digest, name = line.split("  ", 1)
            path = root / name
            self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(), digest)
            if path.suffix == ".zip":
                with zipfile.ZipFile(path) as archive:
                    self.assertEqual(archive.read("roostd.exe"), b"CLI fixture\n")
            else:
                with tarfile.open(path) as archive:
                    self.assertEqual(archive.extractfile("roostd").read(), b"CLI fixture\n")


if __name__ == "__main__":
    unittest.main(verbosity=2)
