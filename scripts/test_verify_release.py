#!/usr/bin/env python3
"""Release regressions; fixtures are headers and metadata, not runnable apps."""

import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import plistlib
import shutil
import struct
import subprocess
import tarfile
import tempfile
import unittest
import zipfile


SCRIPTS = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("native", SCRIPTS / "verify-native.py")
native = importlib.util.module_from_spec(spec)
spec.loader.exec_module(native)
CONFIG = json.loads((SCRIPTS.parent / "app/asuka.json").read_text())
VERSION = CONFIG["version"]


def mac_plist(**overrides):
    values = {
        "CFBundleExecutable": CONFIG["name"],
        "CFBundleIdentifier": CONFIG["id"],
        "CFBundlePackageType": "APPL",
        "CFBundleShortVersionString": VERSION,
        "CFBundleVersion": str(CONFIG["build"]),
    }
    values.update(overrides)
    return plistlib.dumps(values)


def mac_members(binary=None, plist=None):
    return {"roost.app/Contents/MacOS/roost": fat() if binary is None else binary,
            "roost.app/Contents/Info.plist": mac_plist() if plist is None else plist}


def macho(arch):
    cpu = {"amd64": 0x01000007, "arm64": 0x0100000C}[arch]
    return struct.pack("<8I", 0xFEEDFACF, cpu, 0, 2, 0, 0, 0, 0)


def fat():
    return (struct.pack(">II", 0xCAFEBABE, 2)
            + struct.pack(">IIIII", 0x01000007, 0, 48, 32, 0)
            + struct.pack(">IIIII", 0x0100000C, 0, 80, 32, 0)
            + macho("amd64") + macho("arm64"))


def pe(arch):
    data = bytearray(200)
    data[:2] = b"MZ"
    struct.pack_into("<I", data, 60, 64)
    data[64:68] = b"PE\0\0"
    struct.pack_into("<H", data, 68, {"amd64": 0x8664, "arm64": 0xAA64}[arch])
    struct.pack_into("<HHH", data, 84, 112, 2, 0x20B)
    return bytes(data)


def elf(arch):
    data = bytearray(64)
    data[:7] = b"\x7fELF\x02\x01\x01"
    struct.pack_into("<HHI", data, 16, 2, {"amd64": 62, "arm64": 183}[arch], 1)
    return bytes(data)


def zip_asset(path, members, mode=0o755):
    with zipfile.ZipFile(path, "w") as archive:
        for name, content in members.items():
            info = zipfile.ZipInfo(name)
            info.create_system = 3
            info.external_attr = (0o100000 | mode) << 16
            archive.writestr(info, content)


def tar_asset(path, members, mode=0o755):
    with tarfile.open(path, "w:gz") as archive:
        for name, content in members.items():
            info = tarfile.TarInfo(name)
            info.mode, info.size = mode, len(content)
            archive.addfile(info, io.BytesIO(content))


def manifests(root):
    """Re-sign fixtures so wrong-architecture tests cannot pass on checksum failure."""
    assets = sorted(p for p in root.iterdir() if p.name.startswith(("roost-", "roostd-")))
    hashes = {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in assets}
    (root / "SHA256SUMS").write_text("".join(f"{hashes[p.name]}  {p.name}\n" for p in assets))
    (root / "release-manifest.txt").write_text(
        f"roost {VERSION}\nasset bytes sha256\n" + "".join(
            f"{p.name} {p.stat().st_size} {hashes[p.name]}\n" for p in assets))


class NativeHeaders(unittest.TestCase):
    def test_all_desktop_headers(self):
        for system, build in (("linux", elf), ("windows", pe), ("darwin", macho)):
            for arch in ("amd64", "arm64"):
                with self.subTest(system=system, arch=arch):
                    self.assertEqual(native.identify(io.BytesIO(build(arch))), (system, {arch}))
        self.assertEqual(native.identify(io.BytesIO(fat())), ("darwin", {"amd64", "arm64"}))

    def test_every_truncated_header_fails(self):
        for data in (elf("amd64"), pe("arm64"), macho("amd64"), fat()):
            for size in range(len(data)):
                with self.subTest(magic=data[:4], size=size):
                    with self.assertRaises(ValueError):
                        native.identify(io.BytesIO(data[:size]))

    def test_invalid_headers(self):
        cases = []
        for original, offset, replacement in (
            (pe("amd64"), 64, b"NOPE"),
            (pe("amd64"), 88, b"\x0b\x01"),  # PE32
            (pe("amd64"), 86, b"\x02\x20"),  # DLL
            (elf("amd64"), 4, b"\x01"),  # ELF32
            (elf("amd64"), 5, b"\x02"),  # wrong endian
            (elf("amd64"), 18, b"\x00\x00"),
            (macho("amd64"), 12, b"\x06\x00\x00\x00"),  # dylib
            (fat(), 28, struct.pack(">I", 0x01000007)),  # duplicate CPU
            (fat(), 80, macho("amd64")),  # lying slice CPU
            (fat(), 36, struct.pack(">I", 48)),  # overlapping slices
            (fat(), 40, struct.pack(">I", 1000)),  # slice past EOF
        ):
            data = bytearray(original)
            data[offset:offset + len(replacement)] = replacement
            cases.append(data)
        for index, data in enumerate(cases):
            with self.subTest(index=index), self.assertRaises(ValueError):
                native.identify(io.BytesIO(data))


class ReleaseArchives(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="roost-release-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.asset = lambda name: self.root / name.replace("VERSION", VERSION)
        zip_asset(self.asset("roost-VERSION-mac-universal.zip"),
                  mac_members())
        for arch in ("amd64", "arm64"):
            zip_asset(self.asset(f"roost-VERSION-windows-{arch}.zip"), {"roost.exe": pe(arch)})
            tar_asset(self.asset(f"roost-VERSION-linux-{arch}.tar.gz"), {"app/bin/roost": elf(arch)})
            zip_asset(self.asset(f"roostd-VERSION-windows-{arch}.zip"), {"roostd.exe": pe(arch)})
            for system, build in (("linux", elf), ("darwin", macho)):
                tar_asset(self.asset(f"roostd-VERSION-{system}-{arch}.tar.gz"), {"roostd": build(arch)})
        zip_asset(self.asset("roost-VERSION.apk"),
                  {"AndroidManifest.xml": b"fixture", "classes.dex": b"fixture", "assets/": b""})
        tar_asset(self.asset("roost-VERSION-web.tar.gz"),
                  {"web/app.wasm": b"fixture", "web/asuka/test/app.js": b"fixture"})

    def run_verify(self):
        manifests(self.root)
        return subprocess.run([str(SCRIPTS / "verify-release.sh"), "--dir", str(self.root)],
                              text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)

    def assert_rejected(self, message):
        result = self.run_verify()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("13/13 lines match", result.stdout)
        self.assertIn("13 rows, bytes and sha256 all agree", result.stdout)
        self.assertIn(message, result.stdout)
        self.assertIn("RELEASE_VERIFY=FAIL", result.stdout)
        return result

    def test_matching_headers_pass(self):
        result = self.run_verify()
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("RELEASE_VERIFY=PASS", result.stdout)

    def test_missing_mac_plist(self):
        zip_asset(self.asset("roost-VERSION-mac-universal.zip"),
                  {"roost.app/Contents/MacOS/roost": fat()})
        self.assert_rejected("Contents/Info.plist is missing")

    def test_unreadable_mac_plist(self):
        for content in (b"not a plist", b"<?xml version='1.0'?><plist><dict>"):
            with self.subTest(content=content):
                zip_asset(self.asset("roost-VERSION-mac-universal.zip"),
                          mac_members(plist=content))
                self.assert_rejected("Contents/Info.plist cannot be parsed")

    def test_mac_plist_must_be_a_dictionary(self):
        zip_asset(self.asset("roost-VERSION-mac-universal.zip"),
                  mac_members(plist=plistlib.dumps(["roost"])))
        self.assert_rejected("Info.plist must contain a dictionary")

    def test_mac_plist_contract(self):
        for key, value in (
            ("CFBundleExecutable", "missing"),
            ("CFBundleExecutable", "../roost"),
            ("CFBundleIdentifier", "dev.other.app"),
            ("CFBundlePackageType", "BNDL"),
            ("CFBundleShortVersionString", "99.99.99"),
            ("CFBundleVersion", "999999"),
        ):
            with self.subTest(key=key, value=value):
                zip_asset(self.asset("roost-VERSION-mac-universal.zip"),
                          mac_members(plist=mac_plist(**{key: value})))
                self.assert_rejected(f"Info.plist {key}:")

    def test_mac_plist_missing_executable_key(self):
        values = plistlib.loads(mac_plist())
        del values["CFBundleExecutable"]
        zip_asset(self.asset("roost-VERSION-mac-universal.zip"),
                  mac_members(plist=plistlib.dumps(values)))
        self.assert_rejected("Info.plist CFBundleExecutable:")

    def test_binary_mac_plist_passes(self):
        content = plistlib.dumps(plistlib.loads(mac_plist()), fmt=plistlib.FMT_BINARY)
        zip_asset(self.asset("roost-VERSION-mac-universal.zip"), mac_members(plist=content))
        result = self.run_verify()
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("RELEASE_VERIFY=PASS", result.stdout)

    def test_swapped_windows_app(self):
        zip_asset(self.asset("roost-VERSION-windows-arm64.zip"), {"roost.exe": pe("amd64")})
        self.assert_rejected("expected windows/arm64, found windows/amd64")

    def test_swapped_linux_app(self):
        tar_asset(self.asset("roost-VERSION-linux-amd64.tar.gz"), {"app/bin/roost": elf("arm64")})
        self.assert_rejected("expected linux/amd64, found linux/arm64")

    def test_linux_app_requires_exec_bit(self):
        for arch in ("amd64", "arm64"):
            with self.subTest(arch=arch):
                path = self.asset(f"roost-VERSION-linux-{arch}.tar.gz")
                members = {"app/bin/roost": elf(arch)}
                tar_asset(path, members, mode=0o644)
                try:
                    self.assert_rejected(f"linux/{arch} binary is not executable: roost")
                finally:
                    tar_asset(path, members)

    def test_roostd_requires_exec_bit(self):
        for system, build in (("linux", elf), ("darwin", macho)):
            for arch in ("amd64", "arm64"):
                with self.subTest(system=system, arch=arch):
                    path = self.asset(f"roostd-VERSION-{system}-{arch}.tar.gz")
                    members = {"roostd": build(arch)}
                    tar_asset(path, members, mode=0o644)
                    try:
                        result = self.assert_rejected(f"{system}/{arch} binary is not executable: roostd")
                        self.assertNotIn("roostd: 6/6", result.stdout)
                    finally:
                        tar_asset(path, members)

    def test_windows_does_not_require_unix_exec_bit(self):
        for arch in ("amd64", "arm64"):
            for name in ("roost", "roostd"):
                zip_asset(self.asset(f"{name}-VERSION-windows-{arch}.zip"),
                          {f"{name}.exe": pe(arch)}, mode=0o644)
        result = self.run_verify()
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("roostd: 6/6", result.stdout)
        self.assertIn("RELEASE_VERIFY=PASS", result.stdout)

    def test_roostd_wrong_arch(self):
        tar_asset(self.asset("roostd-VERSION-darwin-arm64.tar.gz"), {"roostd": macho("amd64")})
        self.assert_rejected("expected darwin/arm64, found darwin/amd64")

    def test_roostd_wrong_os(self):
        tar_asset(self.asset("roostd-VERSION-darwin-amd64.tar.gz"), {"roostd": elf("amd64")})
        self.assert_rejected("expected darwin/amd64, found linux/amd64")

    def test_duplicate_universal_slice(self):
        data = bytearray(fat())
        struct.pack_into(">I", data, 28, 0x01000007)
        zip_asset(self.asset("roost-VERSION-mac-universal.zip"), mac_members(binary=data))
        self.assert_rejected("duplicate Mach-O architecture")

    def test_missing_roostd_is_not_reported_as_six_successes(self):
        self.asset("roostd-VERSION-darwin-arm64.tar.gz").unlink()
        result = self.run_verify()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertNotIn("roostd: 6/6", result.stdout)


class ReleasePackaging(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="roost-package-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.build = self.root / "build tree"
        self.dest = self.root / "previous release"
        self.dest.mkdir()
        (self.dest / "old.zip").write_bytes(b"previous complete release")
        (self.dest / "SHA256SUMS").write_bytes(b"previous checksum manifest")
        self.previous = self.snapshot(self.dest)
        for name, content in mac_members().items():
            self.write("mac/" + name, content)
        self.write("web/app.wasm", b"fixture")
        self.write("web/asuka/test/app.js", b"fixture")
        apk = self.write(f"android/roost-{VERSION}.apk", b"")
        zip_asset(apk, {"AndroidManifest.xml": b"fixture", "classes.dex": b"fixture", "assets/": b""})
        for arch in ("amd64", "arm64"):
            zip_asset(self.write(f"roost-windows-{arch}.zip", b""), {"roost.exe": pe(arch)})
            folder = "linux" if arch == "amd64" else "linux-arm64"
            tar_asset(self.write(f"{folder}/roost-{VERSION}-linux-{arch}.tar.gz", b""),
                      {"app/bin/roost": elf(arch)})
            zip_asset(self.write(f"roostd/windows-{arch}/roostd-{VERSION}-windows-{arch}.zip", b""),
                      {"roostd.exe": pe(arch)})
            for system, build in (("linux", elf), ("darwin", macho)):
                tar_asset(self.write(f"roostd/{system}-{arch}/roostd-{VERSION}-{system}-{arch}.tar.gz", b""),
                          {"roostd": build(arch)})

    def write(self, name, content):
        path = self.build / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content)
        return path

    @staticmethod
    def snapshot(root):
        return {str(p.relative_to(root)): (p.read_bytes(), p.stat().st_mtime_ns)
                for p in root.rglob("*") if p.is_file()}

    def run_pack(self, dest=None, env=None):
        return subprocess.run(
            [str(SCRIPTS / "release-assets.sh"), "--out", self.build.name,
             "--dest", str(dest if dest is not None else self.dest.name)],
            cwd=self.root, env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
            timeout=20)

    def assert_preserved(self):
        self.assertEqual(self.snapshot(self.dest), self.previous)
        self.assertEqual(sorted(p.name for p in self.root.iterdir()),
                         sorted([self.build.name, self.dest.name]))

    def packaging_tools(self, checksum=None):
        """Real archive/hash tools, with only the requested checksum on PATH."""
        temporary = tempfile.TemporaryDirectory(prefix="roost-package-tools-")
        self.addCleanup(temporary.cleanup)
        commands = ["bash", "sh", "dirname", "basename", "sed", "head", "zip", "tar",
                    "gzip", "cp", "mkdir", "mktemp", "chmod", "mv", "rm", "ls", "grep",
                    "sort", "wc", "tr", "awk"]
        if checksum:
            commands.append(checksum)
        for command in commands:
            target = shutil.which(command, path=os.defpath) or shutil.which(command)
            self.assertIsNotNone(target, f"missing test prerequisite: {command}")
            (Path(temporary.name) / command).symlink_to(target)
        env = {**os.environ, "PATH": temporary.name}
        env.pop("BASH_ENV", None)
        return env

    def test_shasum_only_produces_valid_release_manifests(self):
        env = self.packaging_tools("shasum")
        result = self.run_pack(env=env)
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertFalse((self.dest / "old.zip").exists())
        assets = sorted(p for p in self.dest.iterdir()
                        if p.name not in ("SHA256SUMS", "release-manifest.txt"))
        self.assertEqual(len(assets), 13)
        hashes = {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in assets}
        self.assertEqual((self.dest / "SHA256SUMS").read_text(),
                         "".join(f"{hashes[p.name]}  {p.name}\n" for p in assets))
        rows = [line.split() for line in
                (self.dest / "release-manifest.txt").read_text().splitlines()[2:]]
        self.assertEqual(rows, [[p.name, str(p.stat().st_size), hashes[p.name]] for p in assets])
        result = subprocess.run(["shasum", "-a", "256", "-c", "SHA256SUMS"],
                                cwd=self.dest, env=env, text=True, capture_output=True, timeout=20)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.count(": OK\n"), 13)
        result = subprocess.run([str(SCRIPTS / "verify-release.sh"), "--dir", str(self.dest)],
                                text=True, capture_output=True, timeout=20)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("RELEASE_VERIFY=PASS", result.stdout)

    def test_missing_checksum_tools_preserves_previous_release(self):
        result = self.run_pack(env=self.packaging_tools())
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("sha256sum or shasum", result.stdout)
        self.assert_preserved()

    def test_failed_shasum_preserves_previous_release(self):
        env = self.packaging_tools()
        tool = Path(env["PATH"]) / "shasum"
        tool.write_text("#!/bin/sh\necho forced-shasum-failure >&2\nexit 23\n")
        tool.chmod(0o755)
        result = self.run_pack(env=env)
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("forced-shasum-failure", result.stdout)
        self.assert_preserved()

    def test_missing_platform_preserves_previous_release(self):
        (self.build / f"android/roost-{VERSION}.apk").unlink()
        result = self.run_pack()
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("Android APK", result.stdout)
        self.assert_preserved()

    def test_failed_first_package_leaves_no_partial_destination(self):
        (self.build / f"android/roost-{VERSION}.apk").unlink()
        result = self.run_pack("new release")
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertFalse((self.root / "new release").exists())
        self.assert_preserved()

    def test_compression_failure_preserves_previous_release(self):
        with tempfile.TemporaryDirectory(prefix="roost-package-tools-") as tools_dir:
            tool = Path(tools_dir) / "zip"
            tool.write_text("#!/bin/sh\necho forced-zip-failure >&2\nexit 23\n")
            tool.chmod(0o755)
            result = self.run_pack(env={**os.environ, "PATH": tools_dir + os.pathsep + os.environ["PATH"]})
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("forced-zip-failure", result.stdout)
        self.assert_preserved()

    def test_build_tree_cannot_be_the_destination(self):
        before = self.snapshot(self.build)
        result = self.run_pack(self.build.name)
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertEqual(self.snapshot(self.build), before)
        self.assert_preserved()

    def test_promotion_failure_restores_previous_release(self):
        with tempfile.TemporaryDirectory(prefix="roost-package-tools-") as tools_dir:
            tool = Path(tools_dir) / "mv"
            tool.write_text('#!/bin/sh\ncase "$1" in */assets) echo forced-promotion-failure >&2; exit 23;; esac\n'
                            'exec "$ROOST_TEST_REAL_MV" "$@"\n')
            tool.chmod(0o755)
            result = self.run_pack(env={**os.environ, "ROOST_TEST_REAL_MV": shutil.which("mv"),
                                       "PATH": tools_dir + os.pathsep + os.environ["PATH"]})
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("forced-promotion-failure", result.stdout)
        self.assert_preserved()

    def test_destination_cannot_contain_the_build_tree(self):
        before = self.snapshot(self.build)
        result = self.run_pack(".")
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertEqual(self.snapshot(self.build), before)
        self.assert_preserved()

    def test_destination_symlink_does_not_replace_its_target(self):
        alias = self.root / "release alias"
        alias.symlink_to(self.dest, target_is_directory=True)
        result = self.run_pack(str(alias) + "/")
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertTrue(alias.is_symlink())
        alias.unlink()
        self.assert_preserved()

    def test_destination_cannot_be_inside_the_build_tree(self):
        before = self.snapshot(self.build)
        result = self.run_pack(self.build / "web")
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertEqual(self.snapshot(self.build), before)
        self.assert_preserved()

    def test_success_replaces_old_release_and_verifies(self):
        result = self.run_pack()
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertFalse((self.dest / "old.zip").exists())
        self.assertEqual(len(list(self.dest.iterdir())), 15)
        result = subprocess.run([str(SCRIPTS / "verify-release.sh"), "--dir", str(self.dest)],
                                text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=20)
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("RELEASE_VERIFY=PASS", result.stdout)
        self.assertEqual(sorted(p.name for p in self.root.iterdir()),
                         sorted([self.build.name, self.dest.name]))


if __name__ == "__main__":
    unittest.main()
