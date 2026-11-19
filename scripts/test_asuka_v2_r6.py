"""Tests for R6's layout checker (docs/ASUKA-V2.md §3.6).

R6's whole claim is a measurement, so the thing worth a unit test is the checker
that turns `uiautomator dump` into pass/fail: a checker that always says PASS
would make the probe's green meaningless. Every rule below is tested twice —
once on a box that satisfies it and once on one that does not — so the test file
itself cannot rot into "asserts nothing".

The fixtures are real boxes measured on the emulator (`docs/probes/asuka-v2-r6`):
R6's composer at 1629..1761 with the gesture bar from 1788, and R7's at
1765..1889 with the same bar. 440dpi makes 48dp = 132px.
"""
import os
import subprocess
import sys
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
CHECKER = os.path.join(HERE, "asuka-v2-probe", "r6-layout.py")

NAV_TOP = 1788
MIN_PX = 132

HEAD = """<?xml version='1.0' encoding='UTF-8' standalone='yes' ?>
<hierarchy rotation="0">
"""


def node(cls, text, box, clickable=False):
    x0, y0, x1, y1 = box
    return (f'  <node class="{cls}" text="{text}" clickable="{str(clickable).lower()}" '
            f'bounds="[{x0},{y0}][{x1},{y1}]" />\n')


def screen(*nodes):
    return HEAD + "".join(nodes) + "</hierarchy>\n"


# R6's composer and Send, as measured: above the bar, both at least 132px.
GOOD = screen(
    node("android.widget.EditText", "Message the agent", (33, 1629, 778, 1761)),
    node("android.widget.Button", "Send", (805, 1629, 1047, 1761)),
)
# R7's, as measured: the composer's bottom (1889) is 101px into the bar.
STRADDLING = screen(
    node("android.widget.EditText", "Message the agent", (591, 1765, 778, 1889)),
    node("android.widget.Button", "Send", (805, 1761, 1047, 1893)),
)
# A row whose two labels are short but whose own box is fine: the labels must not
# be counted as targets of their own (they are not pressable).
ROW = screen(
    node("android.widget.EditText", "Message the agent", (33, 1629, 778, 1761)),
    node("android.widget.Button", "Send", (805, 1629, 1047, 1761)),
    node("android.view.ViewGroup", "", (22, 132, 1058, 290), clickable=True),
    node("android.widget.TextView", "hermes · 3 msgs · done", (55, 221, 383, 262)),
)


def run(xml, *extra):
    path = "/tmp/r6-layout-test.xml"
    with open(path, "w", encoding="utf-8") as f:
        f.write(xml)
    return subprocess.run(
        [sys.executable, CHECKER, path, "--nav-top", str(NAV_TOP), "--min-px", str(MIN_PX), *extra],
        capture_output=True, text=True)


class ComposerTest(unittest.TestCase):
    def test_a_composer_above_the_gesture_bar_passes(self):
        r = run(GOOD)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("R6_LAYOUT=PASS", r.stdout)
        # The numbers are printed either way: a bare PASS tells the next person
        # nothing about how much room there is.
        self.assertIn("bottom 1761", r.stdout)
        self.assertIn("vs gesture bar top 1788", r.stdout)

    def test_a_composer_into_the_gesture_bar_fails_with_the_overlap(self):
        # This is R7's box verbatim: the defect R6 exists to fix.
        r = run(STRADDLING)
        self.assertEqual(r.returncode, 1)
        self.assertIn("below the gesture bar's top 1788 by 101px", r.stdout)

    def test_a_composer_exactly_at_the_bar_passes(self):
        # The criterion is "above", and touching the edge is not overlapping:
        # the bar starts where the content ends.
        xml = screen(
            node("android.widget.EditText", "Message the agent", (33, 1629, 778, 1788)),
            node("android.widget.Button", "Send", (805, 1629, 1047, 1761)),
        )
        r = run(xml)
        self.assertEqual(r.returncode, 0, r.stdout)

    def test_a_screen_with_no_composer_fails(self):
        # A probe that cannot find the field it is measuring must not pass: the
        # old runner would have said "PASS" to an empty screen.
        r = run(screen(node("android.widget.Button", "Send", (805, 1629, 1047, 1761))))
        self.assertEqual(r.returncode, 1)
        self.assertIn("no EditText with the composer's placeholder", r.stdout)


class HitTargetTest(unittest.TestCase):
    def test_a_send_button_under_48dp_fails(self):
        # R7's browser narrow case was 38×22; the emulator's was 242×132. This is
        # the shape of the failure, not either measurement.
        xml = screen(
            node("android.widget.EditText", "Message the agent", (33, 1629, 778, 1761)),
            node("android.widget.Button", "Send", (805, 1629, 805 + 60, 1761)),
        )
        r = run(xml)
        self.assertEqual(r.returncode, 1)
        self.assertIn("60x132px, under the 132px (48dp) minimum", r.stdout)

    def test_a_short_control_beside_a_good_one_is_still_caught(self):
        xml = screen(
            node("android.widget.EditText", "Message the agent", (33, 1629, 778, 1761)),
            node("android.widget.Button", "Send", (805, 1629, 1047, 1761)),
            node("android.widget.Button", "Refresh", (805, 63, 1047, 195)),
        )
        r = run(xml)
        self.assertEqual(r.returncode, 0, r.stdout)  # 132px tall: fine
        xml2 = screen(
            node("android.widget.EditText", "Message the agent", (33, 1629, 778, 1761)),
            node("android.widget.Button", "Send", (805, 1629, 1047, 1761)),
            node("android.widget.Button", "Refresh", (805, 63, 1047, 120)),
        )
        r2 = run(xml2)
        self.assertEqual(r2.returncode, 1)
        self.assertIn('"Refresh"', r2.stdout)

    def test_a_label_inside_a_clickable_row_is_not_its_own_target(self):
        # The rows' second lines are 41px tall and inside a 158px row. Counting
        # them would report a bug that does not exist (measured: the first run of
        # this checker did exactly that).
        r = run(ROW)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)

    def test_a_clickable_row_that_is_too_short_is_caught(self):
        xml = screen(
            node("android.widget.EditText", "Message the agent", (33, 1629, 778, 1761)),
            node("android.widget.Button", "Send", (805, 1629, 1047, 1761)),
            node("android.view.ViewGroup", "", (22, 132, 1058, 200), clickable=True),
        )
        r = run(xml)
        self.assertEqual(r.returncode, 1)
        self.assertIn("68px", r.stdout)


class OneScreenTest(unittest.TestCase):
    def test_the_list_and_the_transcript_together_fail(self):
        xml = screen(
            node("android.widget.TextView", "8 sessions", (22, 88, 1058, 126)),
            node("android.widget.TextView", "user · user_message", (55, 300, 400, 340)),
            node("android.widget.EditText", "Message the agent", (33, 1629, 778, 1761)),
            node("android.widget.Button", "Send", (805, 1629, 1047, 1761)),
        )
        r = run(xml, "--one-screen")
        self.assertEqual(r.returncode, 1)
        self.assertIn("two squeezed columns", r.stdout)

    def test_the_transcript_alone_passes(self):
        r = run(GOOD, "--one-screen")
        self.assertEqual(r.returncode, 0, r.stdout)


if __name__ == "__main__":
    unittest.main()
