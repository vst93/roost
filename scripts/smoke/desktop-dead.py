#!/usr/bin/env python3
"""M256-V8: a local section that is down says it once.

The claim is a *position*, not a colour. With no local runtime answering, each
section used to draw a search box and a create form whose every possible answer
was the failure sentence already printed underneath it, plus an address line that
repeated the same URL. Those blocks pushed the hub's own rows below the fold - the
trap three earlier probes recorded while hunting for a hub row with the wheel
(M245-U11, M250-U16, M255-V7B).

Two readings, neither with a threshold:

  * the dead section's own search box is **gone** - its placeholder is a string
    only that box prints, so its absence is not a font or a threshold;
  * the fixture's own session row is **higher on the screen**, measured as the y
    of the first OCR word that names it, with no wheel click in either build.

A **control run** (the same binary twice) must read the same y and the same
placeholder count, so "it moved" is not the display's own noise.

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

# The sidebar only: the right pane is a placeholder and prints none of this.
SIDEBAR = (0, 40, 380, 900)
# A word from the fixture's own session titles (scripts/fakehub/main.go).
FIXTURE_WORDS = ("quiet", "staging", "bili", "review")


def ocr(path, psm="6", extra=()):
    return subprocess.run(["tesseract", str(path), "-", "--psm", psm] + list(extra),
                          capture_output=True, text=True).stdout


def read_frame(shot, label):
    """The sidebar's words, whether a dead section still offers its box, and
    where the first fixture row sits.

    tesseract's tsv output carries each word's box, so the y of the first word
    that names the fixture is measurable rather than inferred from line order.
    """
    img = Image.open(shot).convert("RGB").crop(SIDEBAR)
    pane = shot.with_name(label + "-sidebar.png")
    img.save(pane)
    text = ocr(pane).lower()
    rows = ocr(pane, extra=("tsv",)).splitlines()[1:]
    top = None
    for row in rows:
        cells = row.split("\t")
        if len(cells) < 12:
            continue
        word = cells[11].strip().lower()
        if word not in FIXTURE_WORDS:
            continue
        y = int(cells[7])
        top = y if top is None else min(top, y)
    return {"text": text, "box": "search this" in text, "fixture_y": top, "pane": pane}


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
    # No wheel: the point is what a person sees without scrolling.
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
        print("%s: dead-section search box %s, fixture row y=%s"
              % (label, "ON SCREEN" if r["box"] else "gone", r["fixture_y"]))

    problems = []
    if not reads["before"]["box"]:
        problems.append("before: the dead section drew no search box - this probe is "
                        "not looking at the frame it is about")
    if reads["after"]["box"]:
        problems.append("after: the dead section still draws a search box whose only "
                        "answer is the failure sentence below it")
    before_y, after_y = reads["before"]["fixture_y"], reads["after"]["fixture_y"]
    # A row that is not on the first screen has no y at all: "below the fold" is a
    # reading, not a missing one (the first version of this rule called it a
    # missing comparison and went red on the frame where the before build had
    # pushed the hub list off the bottom of the window).
    if after_y is None:
        problems.append("after: the fixture row is still below the fold - the space "
                        "the boxes gave up did not reach the hub list")
    if before_y is not None and after_y is not None and after_y >= before_y:
        problems.append("after: the fixture row sits at y=%d, not above before's y=%d"
                        % (after_y, before_y))
    if (reads["control"]["fixture_y"] != after_y
            or reads["control"]["box"] != reads["after"]["box"]):
        problems.append("control: the same binary read differently twice (y=%s vs %s) "
                        "- the reading is noise"
                        % (reads["control"]["fixture_y"], after_y))
    if problems:
        for p in problems:
            print("FAIL " + p)
        print("DESKTOP_DEAD=FAIL")
        raise SystemExit(1)
    print("DESKTOP_DEAD=PASS (dead section draws no box, fixture row %s -> %s)"
          % (before_y, after_y))


if __name__ == "__main__":
    main()
