#!/usr/bin/env python3
"""M257-V9: a band's header starts on the column its rows' words start on.

The claim is a *position*, and it is read off two frames of the real window:

  * the x of the band header's own mark (the "Needs you"/"Working" line's icon),
    and
  * the x of the first title word under it.

Before the round the header was drawn from the sidebar's own edge (no gutter, no
padding) while `SessionRow` opened with the 2-point accent gutter plus 16 points
of padding, so the two were 18 points apart. After, they are the same column.

Both numbers come from tesseract's tsv boxes on a **sidebar-only crop**, because
a whole-window read merges the sidebar's line with the right pane's placeholder
on the same baseline (the trap M251-U17 recorded). The header's mark is an icon,
which OCR reads as nothing, so the header's column is read from its *first word*
— the band's own label — and compared with the row's first word. A control run
(same binary twice) has to read the same two numbers, or the delta is the
display's own noise.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import subprocess
import sys
import time
from pathlib import Path

from PIL import Image

sys.path.insert(0, str(Path(__file__).resolve().parent))
from importlib import import_module

ink = import_module("desktop-type-ink")
corner = import_module("desktop-corner")

SIDEBAR = (0, 40, 380, 900)
# The band labels the window prints (app/i18n), lower-cased. OCR merges the
# header's icon with its first word often enough that the token arrives as
# "1working", so these are matched as substrings, not as whole words.
BANDS = ("needs", "working", "done", "unknown")


def ocr(path, extra=()):
    return subprocess.run(["tesseract", str(path), "-", "--psm", "6"] + list(extra),
                          capture_output=True, text=True).stdout


def read_frame(shot, label):
    """The band line's text x, and the first title line's leftmost word x.

    The header is an icon plus its words; OCR reads the icon as a stray digit
    glued to the first word, so the token's own x is the *text* column and the
    icon is a separate token one glyph to the left. The row under it is read as
    the first line below the header that carries more than one word - a row's
    title line, whose leftmost word is the column every title starts on.
    """
    img = Image.open(shot).convert("RGB").crop(SIDEBAR)
    pane = shot.with_name(label + "-sidebar.png")
    img.save(pane)
    rows = ocr(pane, extra=("tsv",)).splitlines()[1:]
    words = []
    for row in rows:
        cells = row.split("\t")
        if len(cells) < 12 or not cells[11].strip():
            continue
        try:
            words.append((int(cells[6]), int(cells[7]), cells[11].strip()))
        except ValueError:
            continue
    band_x = band_y = None
    # Group into lines (8-point bins: OCR's own baseline jitter is a couple of
    # points). The band header is the line that has a fold chevron at the pane's
    # right edge - a one- or two-character token past x=300 - because the same
    # words appear in the create form above it ("The working directory is
    # optional"), and matching the word alone found that line first (measured:
    # band_x read 140, the form's "working", not the band's).
    lines = {}
    for x, y, w in words:
        lines.setdefault(y // 8, []).append((x, w))
    for key in sorted(lines):
        group = lines[key]
        has_chevron = any(x > 300 and len(w) <= 2 for x, w in group)
        band_word = [(x, w) for x, w in group if any(b in w.lower() for b in BANDS)]
        if has_chevron and band_word:
            band_x, band_y = min(band_word)[0], key * 8
            break
    title_x = None
    if band_y is not None:
        # The first line below the header with more than one word is a row's
        # title line; its leftmost word is the column every title starts on.
        for key in sorted(lines):
            if key * 8 <= band_y:
                continue
            group = lines[key]
            if len(group) >= 2:
                title_x = min(x for x, _ in group)
                break
    return {"band_x": band_x, "title_x": title_x, "pane": pane}


def open_window(probe, hub, binary, label, theme):
    display = corner.free_display()
    probe.start(["Xvfb", display, "-screen", "0", "1400x1000x24", "-nolisten", "tcp"], "xvfb")
    probe.env["DISPLAY"] = display
    time.sleep(1.5)
    probe.start(["openbox"], "openbox")
    for attempt in range(3):
        if attempt:
            probe.port = ink.free_port()
        probe.write_settings(theme)
        probe.start([str(hub), "--listen", "127.0.0.1:%d" % probe.port,
                     "--token", probe.token, "--no-pending", "--extra-sessions", "3"],
                    "hub-%d" % attempt)
        if corner.hub_answers(probe.port, probe.token):
            break
        proc, log = probe.procs.pop()
        proc.terminate()
        proc.wait(timeout=5)
        log.close()
    else:
        raise SystemExit("%s: no hub of this round answered on %d" % (label, probe.port))
    proc = probe.start([str(binary)], "window")
    wid = probe.wait_window(proc, probe.out / ("%s-window.log" % label))
    ink.run(["xdotool", "windowsize", wid, "1280", "900"], env=probe.env)
    ink.run(["xdotool", "windowmove", wid, "0", "0"], env=probe.env)
    time.sleep(3.0)
    frame = Image.open(probe.shot(wid, "frame"))
    shot = probe.out / ("%s-frame.png" % label)
    frame.save(shot)
    return shot


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", required=True, type=Path)
    parser.add_argument("--before", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--theme", default="black")
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)

    ink.run(["go", "build", "-o", str(args.output / "fakehub"), "./scripts/fakehub"])
    reads = {}
    for label, binary in (("before", args.before), ("after", args.binary),
                          ("control", args.binary)):
        name = "%s-%s" % (label, args.theme)
        probe = ink.Probe(args.output, name, binary)
        try:
            shot = open_window(probe, args.output / "fakehub", binary, name, args.theme)
            reads[label] = read_frame(shot, name)
        finally:
            probe.stop()

    for label in ("before", "after", "control"):
        r = reads[label]
        print("%s: band word x=%s, first title word x=%s"
              % (label, r["band_x"], r["title_x"]))

    problems = []
    b, a, c = reads["before"], reads["after"], reads["control"]
    if b["band_x"] is None or b["title_x"] is None:
        problems.append("before: no band word and/or title word on the sidebar - this "
                        "probe is not looking at the frame it is about")
    if a["band_x"] is None or a["title_x"] is None:
        problems.append("after: no band word and/or title word on the sidebar")
    if not problems:
        gap_before = b["title_x"] - b["band_x"]
        gap_after = a["title_x"] - a["band_x"]
        print("gap (title - band): before %d, after %d" % (gap_before, gap_after))
        # Before: the band's words sat 4 points right of the titles' column (the
        # mark is 14 wide and the gap was 8, against a row column of 18). After:
        # the same column. A one-point tolerance covers OCR's own box rounding.
        if abs(gap_before) < 3:
            problems.append("before: the header is already on the titles' column "
                            "(gap %d) - this probe cannot see the defect" % gap_before)
        if abs(gap_after) > 2:
            problems.append("after: the header is still %d points off the titles' "
                            "column (band x=%d, title x=%d)"
                            % (gap_after, a["band_x"], a["title_x"]))
        if (c["band_x"], c["title_x"]) != (a["band_x"], a["title_x"]):
            problems.append("control: the same binary read differently twice "
                            "(band %s/%s, title %s/%s) - the reading is noise"
                            % (c["band_x"], a["band_x"], c["title_x"], a["title_x"]))
    if problems:
        for p in problems:
            print("FAIL " + p)
        print("DESKTOP_HEADER=FAIL")
        raise SystemExit(1)
    print("DESKTOP_HEADER=PASS (header and titles share one column)")


if __name__ == "__main__":
    main()
