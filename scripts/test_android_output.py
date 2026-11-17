#!/usr/bin/env python3
"""Build real signed APKs and check output paths and failed-build preservation.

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
import sys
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
        cls.sdk = Path(sdk).resolve()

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
        self.assertFalse(list(destination.glob(".roost-apk-*")), "staging directory leaked")
        print(f"SIGNED_APK_OK={script} (default output unchanged)", flush=True)
        return apk

    def test_dist_relative_output_from_another_directory(self):
        with tempfile.TemporaryDirectory(prefix="roost-dist-output-") as directory:
            root = Path(directory)
            self.build("dist.sh", ["android", "--out", "release output"], root,
                       root / "release output/android")

    def test_apk_absolute_output(self):
        with tempfile.TemporaryDirectory(prefix="roost-apk-output-") as directory:
            root = Path(directory)
            destination = root / "direct output"
            destination.mkdir()
            old = destination / f"roost-{VERSION}.apk"
            old.write_bytes(b"previous build")
            old.with_suffix(".apk.idsig").write_bytes(b"obsolete incremental signature")
            self.build("apk.sh", ["-o", str(destination)], root, destination)
            self.assertFalse(old.with_suffix(".apk.idsig").exists(), "stale v4 signature survived")

    def test_failed_signing_or_inspection_preserves_previous_apk(self):
        with tempfile.TemporaryDirectory(prefix="roost-apk-failure-") as directory:
            root = Path(directory)
            destination = root / "release output"
            # Every failure starts with a real, independently verified installable APK.
            apk = self.build("apk.sh", ["-o", str(destination)], root, destination)
            signature = apk.with_suffix(".apk.idsig")
            signature.write_bytes(b"previous incremental signature")
            before = {path.name: (hashlib.sha256(path.read_bytes()).hexdigest(), path.stat().st_mtime_ns)
                      for path in destination.iterdir()}
            defaults = default_outputs()
            sdk = root / "sdk"
            sdk.mkdir()
            for platform in (self.sdk / "platforms").iterdir():
                if (platform / "android.jar").is_file():
                    target = sdk / "platforms" / platform.name
                    target.mkdir(parents=True)
                    (target / "android.jar").symlink_to(platform / "android.jar")
            btools = sdk / "build-tools" / self.tools.name
            btools.mkdir(parents=True)
            for tool in self.tools.iterdir():
                if tool.name not in ("apksigner", "aapt2"):
                    (btools / tool.name).symlink_to(tool.resolve(), target_is_directory=tool.is_dir())
            # Only the chosen final step fails. Compilation, resources, alignment,
            # and all other SDK calls use the real toolchain.
            for name in ("apksigner", "aapt2"):
                wrapper = btools / name
                wrapper.write_text(f"#!{sys.executable}\n" +
                    "import os, pathlib, sys\n"
                    "args = sys.argv[1:]\n"
                    "phase = os.environ['ROOST_APK_FAIL_PHASE']\n"
                    "if args[0] == phase:\n"
                    "    if phase == 'sign':\n"
                    "        pathlib.Path(args[args.index('--out') + 1]).write_bytes(b'partial APK')\n"
                    "    print('injected ' + phase + ' failure', file=sys.stderr)\n"
                    "    sys.exit(73)\n" +
                    f"os.execv({str(self.tools / name)!r}, [{str(self.tools / name)!r}, *args])\n")
                wrapper.chmod(0o755)
            for phase in ("sign", "verify", "dump"):
                with self.subTest(phase=phase):
                    env = dict(os.environ, ANDROID_HOME=str(sdk), ROOST_APK_FAIL_PHASE=phase)
                    result = subprocess.run(
                        [str(REPO / "scripts/apk.sh"), "-o", str(destination)],
                        cwd=root, env=env, capture_output=True, text=True, timeout=600)
                    self.assertEqual(result.returncode, 73, (result.stdout + result.stderr)[-2000:])
                    after = {path.name: (hashlib.sha256(path.read_bytes()).hexdigest(), path.stat().st_mtime_ns)
                             for path in destination.iterdir() if path.is_file()}
                    self.assertEqual(after, before, f"{phase} failure changed the previous release")
                    self.assertEqual(set(path.name for path in destination.iterdir()), set(before),
                                     "failed build left staging files")
                    self.assertEqual(default_outputs(), defaults)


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
