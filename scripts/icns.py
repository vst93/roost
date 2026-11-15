#!/usr/bin/env python3
"""icns.py — write an .icns from an .iconset, without macOS (docs/M35-D4.md).

asuka's mac build runs `iconutil -c icns -o out.icns AppIcon.iconset`, which
only exists on macOS. `app/asuka.json` now names an icon (the Android build
wants one), so a Linux release build suddenly needed a Mac to finish. This
writes the same file from the same iconset directory.

An .icns carrying PNG payloads is what `iconutil` produces on any macOS since
10.7; each entry is a 4-byte type, a big-endian length (header included) and the
PNG bytes as they are. Sizes map to the types Apple documents:

    icon_16x16.png      16   icp4        icon_16x16@2x.png  32   icp5
    icon_32x32.png      32   icp5        icon_32x32@2x.png  64   icp6
    icon_128x128.png    128  ic07        icon_128x128@2x.png 256 ic08
    icon_256x256.png    256  ic08        icon_256x256@2x.png 512 ic09
    icon_512x512.png    512  ic09        icon_512x512@2x.png 1024 ic10

Usage: icns.py -c icns -o out.icns AppIcon.iconset
       (the same arguments iconutil takes, so it can stand in for it)
"""
import struct
import sys

# The iconset file name -> (type, pixels). Apple's table; a size may appear
# under two names (@1x of one, @2x of the one before), so the last write wins
# and either way the pixels match the type.
SIZES = {
    "icon_16x16.png": ("icp4", 16),
    "icon_16x16@2x.png": ("icp5", 32),
    "icon_32x32.png": ("icp5", 32),
    "icon_32x32@2x.png": ("icp6", 64),
    "icon_128x128.png": ("ic07", 128),
    "icon_128x128@2x.png": ("ic08", 256),
    "icon_256x256.png": ("ic08", 256),
    "icon_256x256@2x.png": ("ic09", 512),
    "icon_512x512.png": ("ic09", 512),
    "icon_512x512@2x.png": ("ic10", 1024),
}


def main(argv):
    out, src = None, None
    i = 1
    while i < len(argv):
        a = argv[i]
        if a == "-o":
            i += 1
            out = argv[i]
        elif a == "-c":
            i += 1
        elif a.startswith("-"):
            raise SystemExit("icns.py: unknown flag %s" % a)
        else:
            src = a
        i += 1
    if not out or not src:
        raise SystemExit("usage: icns.py -c icns -o out.icns AppIcon.iconset")

    # Read every entry we know, in type order, one per type.
    entries = {}
    for name, (kind, _px) in SIZES.items():
        try:
            with open("%s/%s" % (src, name), "rb") as f:
                data = f.read()
        except FileNotFoundError:
            continue
        if data[:8] != b"\x89PNG\r\n\x1a\n":
            raise SystemExit("icns.py: %s/%s is not a PNG" % (src, name))
        entries[kind] = data
    if not entries:
        raise SystemExit("icns.py: %s has no icon_*.png" % src)

    order = ["icp4", "icp5", "icp6", "ic07", "ic08", "ic09", "ic10"]
    body = b"".join(
        kind.encode("ascii") + struct.pack(">I", len(entries[kind]) + 8) + entries[kind]
        for kind in order
        if kind in entries
    )
    with open(out, "wb") as f:
        f.write(b"icns" + struct.pack(">I", len(body) + 8) + body)
    print("icns.py: %s (%d entries, %d bytes)" % (out, len(entries), len(body) + 8))


if __name__ == "__main__":
    main(sys.argv)
