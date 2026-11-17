#!/usr/bin/env python3
"""Real javac/d8 and APK metadata regressions; requires an Android SDK.

Run: python3 scripts/test_android_bytecode.py
Generated sources and outputs are temporary. No device, GUI or signing key is used.
"""

import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest


HELPER = Path(__file__).resolve().parent / "lib" / "android-bytecode.sh"
RESOURCES = HELPER.with_name("android-resources.sh")
ANDROID = HELPER.parents[2] / "mobile" / "android"


def newest(directory, pattern):
    candidates = []
    for path in directory.iterdir():
        match = re.fullmatch(pattern, path.name)
        if path.is_dir() and match:
            candidates.append((tuple(map(int, match.groups())), path))
    if not candidates:
        raise RuntimeError(f"no stable Android SDK package under {directory}")
    return max(candidates)[1]


class AndroidSDK(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        sdk = os.environ.get("ANDROID_HOME") or os.environ.get("ANDROID_SDK_ROOT")
        if not sdk:
            raise RuntimeError("set ANDROID_HOME to an Android SDK with platform/build-tools 35")
        root = Path(sdk)
        cls.jar = newest(root / "platforms", r"android-(\d+)") / "android.jar"
        cls.btools = newest(root / "build-tools", r"(\d+)\.(\d+)\.(\d+)")


class AndroidBytecode(AndroidSDK):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="roost-bytecode-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        # Spaces exercise argument handling in both the class-file list and paths.
        self.src = self.root / "java sources"
        self.package = self.src / "dev/vst93/roost"
        self.package.mkdir(parents=True)
        self.build = self.root / "bytecode output"
        self.dex = self.build / "dex/classes.dex"
        self.marker = self.root / "packaging-reached"
        (self.package / "MainActivity.java").write_text(
            "package dev.vst93.roost; public class MainActivity {}\n")
        self.source("static class Retired {}")

    def source(self, body):
        (self.package / "AssetServer.java").write_text(
            "package dev.vst93.roost; public class AssetServer {" + body + "}\n")

    def run_stage(self, stage, success=True):
        self.marker.unlink(missing_ok=True)
        command = ['source "$1"', 'shift']
        if stage in ("classes", "all"):
            command.append('android_classes "$1" "$2" "$3" "$4"')
        if stage in ("dex", "all"):
            command.append('android_dex "$2" "$3" "$4"')
        command.append('touch "$5"')
        result = subprocess.run(
            ["bash", "-eu", "-o", "pipefail", "-c", "\n".join(command),
             "bytecode-test", str(HELPER), str(self.src), str(self.build),
             str(self.jar), str(self.btools), str(self.marker)],
            capture_output=True, text=True, timeout=60)
        if success:
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertTrue(self.marker.exists())
        else:
            self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertFalse(self.marker.exists(), "packaging continued after compiler failure")
            self.assertFalse(self.dex.exists(), "failed build left usable stale dex")
        return result

    def test_deleted_class_does_not_survive_rebuild(self):
        self.run_stage("all")
        retired = b"Ldev/vst93/roost/AssetServer$Retired;"
        self.assertIn(retired, self.dex.read_bytes())
        self.source("")
        self.run_stage("all")
        self.assertFalse((self.build / "classes/dev/vst93/roost/AssetServer$Retired.class").exists())
        self.assertNotIn(retired, self.dex.read_bytes())
        self.assertIn(b"Ldev/vst93/roost/MainActivity;", self.dex.read_bytes())

    def test_javac_failure_invalidates_previous_dex(self):
        self.run_stage("all")
        self.source("this is not Java")
        result = self.run_stage("classes", success=False)
        self.assertIn("javac failed", result.stderr)

    def test_d8_failure_stops_packaging_and_can_recover(self):
        self.run_stage("all")
        (self.build / "classes/dev/vst93/roost/MainActivity.class").write_bytes(b"broken class")
        result = self.run_stage("dex", success=False)
        self.assertIn("d8 failed", result.stderr)
        self.run_stage("all")
        self.assertTrue(self.dex.read_bytes().startswith(b"dex\n"))


class AndroidMetadata(AndroidSDK):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="roost-apk-metadata-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.build = self.root / "apk output"
        self.assets = self.root / "web assets"
        self.assets.mkdir()
        (self.assets / "index.html").write_text("<title>roost metadata test</title>")

    def package(self, version, code):
        result = subprocess.run(
            ["bash", "-eu", "-o", "pipefail", "-c",
             'source "$1"; shift; android_resources "$@"', "metadata-test",
             str(RESOURCES), str(ANDROID), str(self.build), str(self.jar),
             str(self.btools), str(self.assets), version, str(code)],
            capture_output=True, text=True, timeout=60)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        result = subprocess.run(
            [str(self.btools / "aapt2"), "dump", "badging", str(self.build / "base.apk")],
            capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        package = result.stdout.splitlines()[0]
        self.assertIn("name='dev.vst93.roost'", package)
        self.assertIn("minSdkVersion:'26'", result.stdout)
        self.assertIn("targetSdkVersion:'35'", result.stdout)
        return package

    def test_version_code_updates_on_rebuild(self):
        for code in (20261117, 20261118):
            with self.subTest(code=code):
                package = self.package("0.0.1", code)
                self.assertIn(f"versionCode='{code}'", package)

    def test_version_name_updates_on_rebuild(self):
        for version in ("0.2.0", "0.3.0-rc.1"):
            with self.subTest(version=version):
                package = self.package(version, 20261117)
                self.assertIn(f"versionName='{version}'", package)


if __name__ == "__main__":
    unittest.main(verbosity=2)
