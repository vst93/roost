#!/usr/bin/env python3
"""verify-dist.py — read the artifacts in dist/ and say what they really are.

Every number in docs/DIST.md was written down by hand after one build, and a
release build has nobody re-checking it: the Windows .exe sat at 13,347,328
bytes while the same command produced 14,389,248. This reads the files instead
of trusting the doc: a Mach-O fat header that actually carries arm64 *and*
x86_64, a PE32+ whose COFF machine matches the directory it is in, an APK whose
assets really hold the web build, and six roostd tarballs that match
SHA256SUMS.

    ./scripts/verify-dist.py            # check dist/
    ./scripts/verify-dist.py --out DIR  # check another directory

Exit 0 = every check passed. Nothing is built, nothing is installed, and no
file is written: this only reads.
"""

import argparse
import hashlib
import json
import os
import plistlib
import struct
import sys
import zipfile

CPU_ARM64 = 0x0100000C
CPU_X86_64 = 0x01000007
MACH_MAGICS = {0xFEEDFACF: "mach-o 64 (little-endian)", 0xCFFAEDFE: "mach-o 64"}
ELF_MACHINES = {0x3E: "x86-64", 0xB7: "aarch64"}
PE_MACHINES = {0x8664: "x86-64", 0xAA64: "arm64", 0x014C: "x86"}
# The Go name for an architecture and the name in the header differ on purpose:
# Go says amd64, Mach-O says x86_64, PE says x86-64 with its own machine word.
PE_MACHINE_FOR_GO = {"amd64": 0x8664, "arm64": 0xAA64}
MACHO_ARCH_FOR_GO = {"amd64": "x86_64", "arm64": "arm64"}

results = []


def check(ok, msg):
    results.append((bool(ok), msg))
    return ok


def note(msg):
    results.append((None, msg))


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def size(path):
    return os.path.getsize(path)


# --- binary headers -------------------------------------------------------


def macho_archs(path):
    """Return the set of architecture names in a Mach-O (thin or fat)."""
    with open(path, "rb") as f:
        head = f.read(8)
        if len(head) < 8:
            return set()
        magic_be = struct.unpack(">I", head[:4])[0]
        if magic_be == 0xCAFEBABE:  # fat, big-endian header
            n = struct.unpack(">I", head[4:8])[0]
            archs = set()
            for _ in range(n):
                ent = f.read(20)
                if len(ent) < 20:
                    return archs
                cputype = struct.unpack(">I", ent[:4])[0]
                archs.add(
                    "arm64" if cputype == CPU_ARM64 else
                    "x86_64" if cputype == CPU_X86_64 else
                    hex(cputype)
                )
            return archs
        magic_le = struct.unpack("<I", head[:4])[0]
        if magic_le in (0xFEEDFACF, 0xFEEDFACE):
            cputype = struct.unpack("<I", head[4:8])[0]
            return {"arm64" if cputype == CPU_ARM64 else
                    "x86_64" if cputype == CPU_X86_64 else hex(cputype)}
        return set()


def pe_info(path):
    """Return (machine, subsystem, pe32plus) or None."""
    with open(path, "rb") as f:
        data = f.read(1024)
        if data[:2] != b"MZ":
            return None
        e_lfanew = struct.unpack("<I", data[0x3C:0x40])[0]
        f.seek(e_lfanew)
        hdr = f.read(24 + 70)
    if hdr[:4] != b"PE\0\0":
        return None
    machine = struct.unpack("<H", hdr[4:6])[0]
    magic = struct.unpack("<H", hdr[24:26])[0]
    subsystem = struct.unpack("<H", hdr[24 + 68:24 + 70])[0]
    return machine, subsystem, magic == 0x20B


def elf_machine(path):
    with open(path, "rb") as f:
        head = f.read(20)
    if head[:4] != b"\x7fELF" or len(head) < 20:
        return None
    return struct.unpack("<H", head[18:20])[0]


# --- per-platform ---------------------------------------------------------


def verify_mac(out):
    app = os.path.join(out, "mac", "roost.app")
    if not check(os.path.isdir(app), "mac: %s exists" % app):
        return
    plist_path = os.path.join(app, "Contents", "Info.plist")
    if check(os.path.isfile(plist_path), "mac: Contents/Info.plist exists"):
        with open(plist_path, "rb") as f:
            pl = plistlib.load(f)
        check(pl.get("CFBundleIdentifier") == "dev.vst93.roost",
              "mac: CFBundleIdentifier = dev.vst93.roost (got %r)" % pl.get("CFBundleIdentifier"))
        exe = pl.get("CFBundleExecutable")
        check(exe == "roost", "mac: CFBundleExecutable = roost (got %r)" % exe)
        check(bool(pl.get("CFBundleIconFile") or pl.get("CFBundleIconName")),
              "mac: Info.plist names an icon")
    binary = os.path.join(app, "Contents", "MacOS", "roost")
    if check(os.path.isfile(binary), "mac: Contents/MacOS/roost exists (%s bytes)" % (
            size(binary) if os.path.isfile(binary) else "missing")):
        archs = macho_archs(binary)
        check(archs == {"arm64", "x86_64"},
              "mac: the binary is universal — %s (got %s)" % (
                  "arm64 + x86_64", " + ".join(sorted(archs)) or "nothing"))
    icns = os.path.join(app, "Contents", "Resources", "AppIcon.icns")
    if check(os.path.isfile(icns), "mac: Resources/AppIcon.icns exists"):
        with open(icns, "rb") as f:
            blob = f.read()
        ok = blob[:4] == b"icns" and len(blob) >= 8
        declared = struct.unpack(">I", blob[4:8])[0] if ok else 0
        entries, off = 0, 8
        while ok and off + 8 <= len(blob):
            elen = struct.unpack(">I", blob[off + 4:off + 8])[0]
            if elen < 8:
                break
            entries += 1
            off += elen
        check(ok and declared == len(blob) and entries > 0,
              "mac: AppIcon.icns is a real icon — %d bytes, header says %d, %d entr%s" % (
                  len(blob), declared, entries, "y" if entries == 1 else "ies"))


def verify_windows(out, arch):
    exe = os.path.join(out, "windows-%s" % arch, "roost.exe")
    zpath = os.path.join(out, "roost-windows-%s.zip" % arch)
    if not check(os.path.isfile(exe), "windows/%s: %s exists (%s bytes)" % (
            arch, exe, size(exe) if os.path.isfile(exe) else "missing")):
        pass
    else:
        info = pe_info(exe)
        if check(info is not None, "windows/%s: it is a PE file (MZ + PE\\0\\0)" % arch):
            machine, subsystem, plus = info
            want = PE_MACHINE_FOR_GO[arch]
            check(machine == want,
                  "windows/%s: COFF machine = %s (got %s)" % (
                      arch, PE_MACHINES.get(want), PE_MACHINES.get(machine, hex(machine))))
            check(plus, "windows/%s: PE32+ optional header (64-bit)" % arch)
            check(subsystem == 2, "windows/%s: subsystem = GUI, not console (got %d)" % (
                arch, subsystem))
    if check(os.path.isfile(zpath), "windows/%s: %s exists (%s bytes)" % (
            arch, zpath, size(zpath) if os.path.isfile(zpath) else "missing")):
        with zipfile.ZipFile(zpath) as z:
            names = z.namelist()
        check("roost.exe" in names,
              "windows/%s: the zip carries roost.exe (members: %s)" % (
                  arch, ", ".join(names[:5]) or "none"))


def verify_android(out, version):
    apk = os.path.join(out, "android", "roost-%s.apk" % version)
    if not check(os.path.isfile(apk), "android: %s exists (%s bytes)" % (
            apk, size(apk) if os.path.isfile(apk) else "missing")):
        return
    with zipfile.ZipFile(apk) as z:
        names = z.namelist()
        infos = {i.filename: i for i in z.infolist()}
    check("AndroidManifest.xml" in names, "android: AndroidManifest.xml is in the apk")
    check("classes.dex" in names, "android: classes.dex is in the apk (the shell is real Java)")
    www = [n for n in names if n.startswith("assets/www/")]
    check("assets/www/index.html" in names,
          "android: assets/www/index.html ships inside (%d asset files)" % len(www))
    wasm = [n for n in names if n.startswith("assets/www/") and n.endswith(".wasm")]
    if check(bool(wasm), "android: the web build's .wasm is bundled"):
        biggest = max(wasm, key=lambda n: infos[n].file_size)
        check(infos[biggest].file_size > 1_000_000,
              "android: %s is %d bytes (a real wasm build, not a stub)" % (
                  biggest, infos[biggest].file_size))


def verify_roostd(out, version):
    dst = os.path.join(out, "roostd")
    if not check(os.path.isdir(dst), "roostd: %s exists" % dst):
        return
    targets = [("linux", "amd64"), ("linux", "arm64"),
               ("darwin", "amd64"), ("darwin", "arm64"),
               ("windows", "amd64"), ("windows", "arm64")]
    for osname, arch in targets:
        binname = "roostd.exe" if osname == "windows" else "roostd"
        binpath = os.path.join(dst, "%s-%s" % (osname, arch), binname)
        label = "roostd %s/%s" % (osname, arch)
        if not check(os.path.isfile(binpath), "%s: %s (%s bytes)" % (
                label, binname, size(binpath) if os.path.isfile(binpath) else "missing")):
            continue
        if osname == "windows":
            info = pe_info(binpath)
            if check(info is not None, "%s: PE file" % label):
                machine, subsystem, plus = info
                want = PE_MACHINE_FOR_GO[arch]
                check(machine == want, "%s: COFF machine = %s" % (
                    label, PE_MACHINES.get(machine, hex(machine))))
                check(subsystem == 3, "%s: subsystem = console (%d)" % (label, subsystem))
        elif osname == "darwin":
            archs = macho_archs(binpath)
            want = MACHO_ARCH_FOR_GO[arch]
            check(archs == {want},
                  "%s: Mach-O for %s (got %s)" % (label, want, " + ".join(sorted(archs)) or "nothing"))
        else:
            m = elf_machine(binpath)
            want = ELF_MACHINES[0xB7 if arch == "arm64" else 0x3E]
            check(m == (0xB7 if arch == "arm64" else 0x3E),
                  "%s: ELF for %s (got %s)" % (
                      label, want, ELF_MACHINES.get(m, hex(m) if m else "nothing")))
        archive = os.path.join(
            dst, "%s-%s" % (osname, arch),
            "roostd-%s-%s-%s.%s" % (version, osname, arch,
                                    "zip" if osname == "windows" else "tar.gz"))
        check(os.path.isfile(archive), "%s: the archive %s exists" % (
            label, os.path.basename(archive)))
    sums = os.path.join(dst, "SHA256SUMS")
    if check(os.path.isfile(sums), "roostd: SHA256SUMS exists"):
        bad = []
        n = 0
        with open(sums) as f:
            for line in f:
                line = line.strip()
                if not line:
                    continue
                digest, _, name = line.partition("  ")
                n += 1
                p = os.path.join(dst, name)
                if not os.path.isfile(p) or sha256(p) != digest:
                    bad.append(name)
        check(not bad, "roostd: %d archive(s) match SHA256SUMS%s" % (
            n, "" if not bad else " — MISMATCH: " + ", ".join(bad)))


def verify_web(out):
    dst = os.path.join(out, "web")
    if not check(os.path.isdir(dst), "web: %s exists" % dst):
        return
    index = os.path.join(dst, "index.html")
    check(os.path.isfile(index), "web: index.html exists (%s bytes)" % (
        size(index) if os.path.isfile(index) else "missing"))
    wasm = [f for f in os.listdir(dst) if f.endswith(".wasm")] if os.path.isdir(dst) else []
    if check(bool(wasm), "web: a .wasm file is next to it"):
        biggest = max(wasm, key=lambda f: size(os.path.join(dst, f)))
        check(size(os.path.join(dst, biggest)) > 1_000_000,
              "web: %s is %d bytes" % (biggest, size(os.path.join(dst, biggest))))


def manifest(out, version):
    note("")
    note("artifacts under %s (version %s):" % (out, version))
    rows = []
    for platform in ("mac", "windows-amd64", "windows-arm64", "android", "web"):
        p = os.path.join(out, platform)
        if os.path.isdir(p):
            rows.append((platform + "/", "", None))
    for name in sorted(os.listdir(out)):
        p = os.path.join(out, name)
        if os.path.isfile(p) and (name.endswith(".zip") or name.endswith(".apk")):
            rows.append((name, "%d" % size(p), sha256(p)))
    for name, sz, digest in rows:
        if digest is None:
            note("  %s" % name)
        else:
            note("  %-34s %10s bytes  sha256 %s" % (name, sz, digest))


def main():
    ap = argparse.ArgumentParser(description="check what the distribution artifacts really are")
    ap.add_argument("--out", default=os.path.join(os.path.dirname(
        os.path.dirname(os.path.abspath(__file__))), "dist"))
    ap.add_argument("--no-manifest", action="store_true")
    args = ap.parse_args()
    out = os.path.abspath(args.out)

    repo = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    with open(os.path.join(repo, "app", "asuka.json")) as f:
        version = json.load(f)["version"]

    verify_mac(out)
    verify_windows(out, "amd64")
    verify_windows(out, "arm64")
    verify_android(out, version)
    verify_web(out)
    verify_roostd(out, version)

    failed = 0
    for ok, msg in results:
        if ok is None:
            print(msg)
            continue
        print("%s %s" % ("ok  " if ok else "FAIL", msg))
        if not ok:
            failed += 1
    if not args.no_manifest:
        manifest(out, version)
    print()
    total = sum(1 for ok, _ in results if ok is not None)
    print("%d/%d checks passed" % (total - failed, total))
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
