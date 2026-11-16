#!/usr/bin/env python3
"""Release header regressions; fixtures are headers, not runnable applications."""

import hashlib
import importlib.util
import io
import json
from pathlib import Path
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
VERSION = json.loads((SCRIPTS.parent / "app/asuka.json").read_text())["version"]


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


def zip_asset(path, members):
    with zipfile.ZipFile(path, "w") as archive:
        for name, content in members.items():
            info = zipfile.ZipInfo(name)
            info.create_system = 3
            info.external_attr = 0o100755 << 16
            archive.writestr(info, content)


def tar_asset(path, members):
    with tarfile.open(path, "w:gz") as archive:
        for name, content in members.items():
            info = tarfile.TarInfo(name)
            info.mode, info.size = 0o755, len(content)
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
                  {"roost.app/Contents/MacOS/roost": fat()})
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

    def test_matching_headers_pass(self):
        result = self.run_verify()
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("RELEASE_VERIFY=PASS", result.stdout)

    def test_swapped_windows_app(self):
        zip_asset(self.asset("roost-VERSION-windows-arm64.zip"), {"roost.exe": pe("amd64")})
        self.assert_rejected("expected windows/arm64, found windows/amd64")

    def test_swapped_linux_app(self):
        tar_asset(self.asset("roost-VERSION-linux-amd64.tar.gz"), {"app/bin/roost": elf("arm64")})
        self.assert_rejected("expected linux/amd64, found linux/arm64")

    def test_roostd_wrong_arch(self):
        tar_asset(self.asset("roostd-VERSION-darwin-arm64.tar.gz"), {"roostd": macho("amd64")})
        self.assert_rejected("expected darwin/arm64, found darwin/amd64")

    def test_roostd_wrong_os(self):
        tar_asset(self.asset("roostd-VERSION-darwin-amd64.tar.gz"), {"roostd": elf("amd64")})
        self.assert_rejected("expected darwin/amd64, found linux/amd64")

    def test_duplicate_universal_slice(self):
        data = bytearray(fat())
        struct.pack_into(">I", data, 28, 0x01000007)
        zip_asset(self.asset("roost-VERSION-mac-universal.zip"), {"roost.app/Contents/MacOS/roost": data})
        self.assert_rejected("duplicate Mach-O architecture")

    def test_missing_roostd_is_not_reported_as_six_successes(self):
        self.asset("roostd-VERSION-darwin-arm64.tar.gz").unlink()
        result = self.run_verify()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertNotIn("roostd: 6/6", result.stdout)


if __name__ == "__main__":
    unittest.main()
