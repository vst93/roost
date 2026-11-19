#!/usr/bin/env python3
"""Unit tests for scripts/asuka-v2-probe/glass_steps.py (the R2 layer measurement).

The R2 probe's claim is "the three glass layers are gradients, not flat tints"
(docs/ASUKA-V2.md §3.2). The measurement is only worth something if it fails on
a flat fill, so these tests pin exactly that:

  1. a vertical gradient counts many steps;
  2. a flat fill counts one — this is the negative control the probe runs;
  3. text drawn on the layer is skipped, not counted as steps (the first version
     of the tool counted 26 steps on a flat fill because it read the glyphs);
  4. a band with nothing on it exits 1 instead of reporting a fake zero.

    python3 -m unittest scripts/test_asuka_v2_glass_steps.py -v
"""
import os
import subprocess
import sys
import tempfile
import unittest

from PIL import Image

HERE = os.path.dirname(os.path.abspath(__file__))
TOOL = os.path.join(HERE, "asuka-v2-probe", "glass_steps.py")


def gradient_image(path, top=(0x2C, 0x2C, 0x2C), bottom=(0x0B, 0x0B, 0x0D), width=120, height=300):
    img = Image.new("RGB", (width, height))
    for y in range(height):
        t = y / (height - 1)
        px = tuple(int(a + (b - a) * t) for a, b in zip(top, bottom))
        for x in range(width):
            img.putpixel((x, y), px)
    img.save(path)


class GlassSteps(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp(prefix="glass-steps-")
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", self.dir], check=False))

    def path(self, name):
        return os.path.join(self.dir, name)

    def run_tool(self, png, *args):
        return subprocess.run(
            [sys.executable, TOOL, png, *args], capture_output=True, text=True
        )

    def test_a_gradient_counts_many_steps(self):
        png = self.path("gradient.png")
        gradient_image(png)
        r = self.run_tool(png, "--x0", "10", "--x1", "110", "--y0", "0", "--y1", "300")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("steps=", r.stdout)
        steps = int(r.stdout.split("steps=")[1].split()[0])
        self.assertGreater(steps, 5, r.stdout)

    def test_a_flat_fill_counts_one_step(self):
        # The negative control: same band, same size, one colour. A tool that
        # still counts many steps here is not measuring the gradient.
        png = self.path("flat.png")
        gradient_image(png, top=(0x0F, 0x0F, 0x11), bottom=(0x0F, 0x0F, 0x11))
        r = self.run_tool(png, "--x0", "10", "--x1", "110", "--y0", "0", "--y1", "300")
        self.assertEqual(r.returncode, 0, r.stderr)
        steps = int(r.stdout.split("steps=")[1].split()[0])
        self.assertEqual(steps, 1, r.stdout)

    def test_text_on_the_layer_is_skipped_not_counted(self):
        # A flat layer with "text" drawn across it: rows through the glyphs are
        # not the layer, so they must not become steps.
        png = self.path("flat-with-text.png")
        gradient_image(png, top=(0x0F, 0x0F, 0x11), bottom=(0x0F, 0x0F, 0x11))
        img = Image.open(png)
        for y in range(120, 180, 6):
            for x in range(20, 100, 3):
                img.putpixel((x, y), (0xED, 0xED, 0xEF))
        img.save(png)
        r = self.run_tool(png, "--x0", "10", "--x1", "110", "--y0", "0", "--y1", "300")
        self.assertEqual(r.returncode, 0, r.stderr)
        steps = int(r.stdout.split("steps=")[1].split()[0])
        self.assertEqual(steps, 1, r.stdout)

    def test_a_band_with_nothing_uniform_exits_nonzero(self):
        # Every row has a stripe in it, so no row is the layer itself. Reporting
        # "0 steps" as a pass would be the worst outcome; it must fail instead.
        png = self.path("stripes.png")
        img = Image.new("RGB", (120, 300), (0x0F, 0x0F, 0x11))
        for y in range(300):
            for x in range(0, 120, 4):
                img.putpixel((x, y), (0xED, 0xED, 0xEF))
        img.save(png)
        r = self.run_tool(png, "--x0", "10", "--x1", "110", "--y0", "0", "--y1", "300")
        self.assertEqual(r.returncode, 1, r.stdout)


if __name__ == "__main__":
    unittest.main()
