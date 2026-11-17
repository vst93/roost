#!/usr/bin/env python3
"""Build real signed APKs and check the output-directory contract.

Run: python3 scripts/test_android_output.py
Requires the same Go/Asuka/JDK/Android SDK toolchain as scripts/apk.sh.
Build intermediates use build/apk; final APKs live in temporary directories.
No emulator, device, GUI or agent is used.
"""

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest
import zipfile


REPO = Path(__file__).resolve().parents[1]
VERSION = json.loads((REPO / "app/asuka.json").read_text())["version"]


def default_outputs():
    return {
        path.name: (hashlib.sha256(path.read_bytes()).hexdigest(), path.stat().st_mtime_ns)
        for path in (REPO / "dist/android").glob("*.apk")
    }


class AndroidOutput(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        sdk = os.environ.get("ANDROID_HOME") or os.environ.get("ANDROID_SDK_ROOT")
        if not sdk:
            raise RuntimeError("set ANDROID_HOME to an Android SDK with platform/build-tools 35")
        versions = []
        for path in (Path(sdk) / "build-tools").iterdir():
            if path.is_dir() and re.fullmatch(r"\d+\.\d+\.\d+", path.name):
                versions.append((tuple(map(int, path.name.split("."))), path))
        cls.tools = max(versions)[1]

    def build(self, script, args, cwd, destination):
        before = default_outputs()
        result = subprocess.run(
            [str(REPO / "scripts" / script), *args], cwd=cwd,
            capture_output=True, text=True, timeout=600)
        self.assertEqual(result.returncode, 0, (result.stdout + result.stderr)[-2500:])
        apk = destination / f"roost-{VERSION}.apk"
        self.assertTrue(apk.is_file(), f"APK missing from requested destination: {apk}")
        self.assertEqual(default_outputs(), before, "custom output must not change default APKs")
        with zipfile.ZipFile(apk) as archive:
            self.assertIn("classes.dex", archive.namelist())
            self.assertIn("assets/www/index.html", archive.namelist())
            self.assertTrue(any(name.endswith(".wasm") for name in archive.namelist()))
        verified = subprocess.run(
            [str(self.tools / "apksigner"), "verify", "--verbose", str(apk)],
            capture_output=True, text=True, timeout=30)
        self.assertEqual(verified.returncode, 0, verified.stdout + verified.stderr)
        self.assertIn("Verifies", verified.stdout)
        print(f"SIGNED_APK_OK={script} (default output unchanged)", flush=True)

    def test_dist_relative_output_from_another_directory(self):
        with tempfile.TemporaryDirectory(prefix="roost-dist-output-") as directory:
            root = Path(directory)
            self.build("dist.sh", ["android", "--out", "release output"], root,
                       root / "release output/android")

    def test_apk_absolute_output(self):
        with tempfile.TemporaryDirectory(prefix="roost-apk-output-") as directory:
            root = Path(directory)
            destination = root / "direct output"
            self.build("apk.sh", ["-o", str(destination)], root, destination)


class OutputArguments(unittest.TestCase):
    def test_bad_output_arguments_fail_before_toolchain_detection(self):
        env = os.environ.copy()
        env.pop("ANDROID_HOME", None)
        env.pop("ANDROID_SDK_ROOT", None)
        for script, prefix in (("dist.sh", ["android"]), ("apk.sh", [])):
            for option in ("--out", "-o"):
                for values in ([], [""], ["--debug"]):
                    with self.subTest(script=script, option=option, values=values):
                        result = subprocess.run(
                            [str(REPO / "scripts" / script), *prefix, option, *values],
                            env=env, capture_output=True, text=True, timeout=10)
                        self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
                        self.assertIn("requires a directory", result.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)
