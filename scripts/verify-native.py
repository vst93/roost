#!/usr/bin/env python3
"""Check a release binary's platform/architecture without executing it.

Usage: python3 scripts/verify-native.py <os/arch|darwin/universal> <binary>
Only headers are checked; this does not prove the application will launch.
"""

import argparse
import os
import struct
import sys


CPUS = {0x01000007: "amd64", 0x0100000C: "arm64"}
PE_CPUS = {0x8664: "amd64", 0xAA64: "arm64"}
ELF_CPUS = {62: "amd64", 183: "arm64"}
TARGETS = [f"{system}/{arch}" for system in ("darwin", "windows", "linux")
           for arch in ("amd64", "arm64")] + ["darwin/universal"]


def read_at(stream, offset, size):
    stream.seek(offset)
    data = stream.read(size)
    if len(data) != size:
        raise ValueError("truncated executable header")
    return data


def cpu_name(value, names):
    if value not in names:
        raise ValueError(f"unsupported CPU 0x{value:x}")
    return names[value]


def macho_cpu(stream, offset=0):
    header = read_at(stream, offset, 32)
    endian = {b"\xcf\xfa\xed\xfe": "<", b"\xfe\xed\xfa\xcf": ">"}.get(header[:4])
    if endian is None:
        raise ValueError("expected a 64-bit Mach-O header")
    cpu, _, filetype = struct.unpack(endian + "III", header[4:16])
    if filetype != 2:  # MH_EXECUTE
        raise ValueError("Mach-O is not an executable")
    return cpu_name(cpu, CPUS)


def identify(stream):
    """Return (OS, architectures); reject malformed/unsupported headers."""
    magic = read_at(stream, 0, 4)
    if magic == b"\x7fELF":
        header = read_at(stream, 0, 64)
        if header[4:7] != b"\x02\x01\x01":  # ELF64, little endian, v1
            raise ValueError("expected a little-endian ELF64 header")
        filetype, cpu, version = struct.unpack("<HHI", header[16:24])
        if filetype not in (2, 3) or version != 1:  # ET_EXEC / PIE
            raise ValueError("ELF is not an executable or PIE")
        return "linux", {cpu_name(cpu, ELF_CPUS)}
    if magic[:2] == b"MZ":
        dos = read_at(stream, 0, 64)
        offset = struct.unpack("<I", dos[60:64])[0]
        if offset < 64:
            raise ValueError("invalid PE header offset")
        header = read_at(stream, offset, 24)
        if header[:4] != b"PE\0\0":
            raise ValueError("missing PE signature")
        cpu = struct.unpack("<H", header[4:6])[0]
        optional_size, flags = struct.unpack("<HH", header[20:24])
        if optional_size < 112 or not flags & 2 or flags & 0x2000:
            raise ValueError("PE is not an executable with a PE32+ header")
        optional = read_at(stream, offset + 24, optional_size)
        if optional[:2] != b"\x0b\x02":
            raise ValueError("expected PE32+ (64-bit)")
        return "windows", {cpu_name(cpu, PE_CPUS)}
    if magic in (b"\xcf\xfa\xed\xfe", b"\xfe\xed\xfa\xcf"):
        return "darwin", {macho_cpu(stream)}
    if magic == b"\xca\xfe\xba\xbe":
        count = struct.unpack(">I", read_at(stream, 4, 4))[0]
        if count != 2:
            raise ValueError("universal Mach-O must contain exactly two slices")
        stream.seek(0, os.SEEK_END)
        length = stream.tell()
        archs, spans = set(), []
        for i in range(count):
            cpu, _, offset, size, align = struct.unpack(">IIIII", read_at(stream, 8 + i * 20, 20))
            arch = cpu_name(cpu, CPUS)
            if arch in archs:
                raise ValueError(f"duplicate Mach-O architecture: {arch}")
            if (offset < 8 + count * 20 or size < 32 or offset + size > length
                    or align > 31 or offset % (1 << align)):
                raise ValueError("invalid Mach-O slice bounds/alignment")
            if any(offset < end and offset + size > start for start, end in spans):
                raise ValueError("overlapping Mach-O slices")
            if macho_cpu(stream, offset) != arch:
                raise ValueError("Mach-O slice CPU disagrees with fat header")
            archs.add(arch)
            spans.append((offset, offset + size))
        return "darwin", archs
    raise ValueError("unrecognized executable format")


def verify(path, target):
    system, arch = target.split("/")
    expected = {"amd64", "arm64"} if arch == "universal" else {arch}
    with open(path, "rb") as stream:
        actual_system, actual_archs = identify(stream)
    if (actual_system, actual_archs) != (system, expected):
        actual = actual_system + "/" + "+".join(sorted(actual_archs))
        raise ValueError(f"expected {target}, found {actual}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=TARGETS)
    parser.add_argument("binary")
    args = parser.parse_args()
    try:
        verify(args.binary, args.target)
    except (OSError, ValueError) as error:
        print(f"{args.target}: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
