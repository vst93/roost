"""Tests for R7's helpers (docs/ASUKA-V2.md §3.5).

The probe itself is proven by real runs (real Chromium, real emulator); what is
worth a unit test is the small piece of logic that decides pass/fail, because a
helper that always returns 0 turns a failing probe green.
"""
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
HELPER = os.path.join(HERE, "asuka-v2-probe", "r7-last-turn.py")
FIELD = os.path.join(HERE, "asuka-v2-probe", "r7-field.py")

# One `uiautomator dump` of R7 on a 2340px emulator, cut to the nodes the probe
# taps. The composer really does sit at 2185..2309 (measured), which is why
# --top exists.
UI = """<?xml version='1.0' encoding='UTF-8' standalone='yes' ?>
<hierarchy rotation="0">
  <node index="0" class="android.widget.EditText" text="http://10.0.2.2:7798" bounds="[39,184][519,308]" />
  <node index="1" class="android.widget.EditText" text="" bounds="[540,184][778,308]" />
  <node index="2" class="android.widget.Button" text="Connect" bounds="[800,180][1042,312]" />
  <node index="3" class="android.widget.EditText" text="Message the agent" bounds="[603,2185][778,2309]" />
  <node index="4" class="android.widget.Button" text="Send" bounds="[805,2181][1047,2313]" />
</hierarchy>
"""


def run(events):
    with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False) as f:
        json.dump({"events": events}, f)
        path = f.name
    try:
        return subprocess.run([sys.executable, HELPER, path],
                              capture_output=True, text=True)
    finally:
        os.unlink(path)


class LastTurnTest(unittest.TestCase):
    def test_an_assistant_reply_is_a_finished_turn(self):
        r = run([
            {"id": 1, "role": "user", "text": "6 times 7"},
            {"id": 2, "role": "assistant", "text": "42"},
        ])
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("('assistant', '42')", r.stdout)

    def test_a_user_message_with_no_reply_is_not(self):
        # The send landed but the model never answered: the screen may show the
        # user's line, and that must not count as a turn.
        r = run([
            {"id": 1, "role": "assistant", "text": "hi"},
            {"id": 2, "role": "user", "text": "6 times 7"},
        ])
        self.assertEqual(r.returncode, 1)
        self.assertIn("not the agent's reply", r.stderr)

    def test_an_empty_transcript_is_not_a_turn(self):
        r = run([])
        self.assertEqual(r.returncode, 1)

    def test_a_missing_file_is_an_error_not_a_pass(self):
        r = subprocess.run([sys.executable, HELPER, "/nonexistent/x.json"],
                           capture_output=True, text=True)
        self.assertNotEqual(r.returncode, 0)


class FieldTest(unittest.TestCase):
    def run_field(self, *args):
        with tempfile.NamedTemporaryFile("w", suffix=".xml", delete=False) as f:
            f.write(UI)
            path = f.name
        try:
            return subprocess.run([sys.executable, FIELD, path, *args],
                                  capture_output=True, text=True)
        finally:
            os.unlink(path)

    def test_the_composer_middle_is_inside_the_gesture_inset(self):
        # This is the defect, stated as a number: the centre is y=2247 and the
        # gesture bar starts around 2250, so a centre tap is a home gesture.
        r = self.run_field("--edit 2")
        self.assertEqual(r.returncode, 0, r.stderr)
        x, y = r.stdout.split()
        self.assertEqual((int(x), int(y)), (690, 2247))

    def test_top_edge_keeps_the_tap_out_of_the_gesture_bar(self):
        r = self.run_field("--edit 2", "--top")
        self.assertEqual(r.returncode, 0, r.stderr)
        _, y = r.stdout.split()
        self.assertEqual(int(y), 2197)
        self.assertLess(int(y), 2247)

    def test_a_button_is_found_by_its_label(self):
        r = self.run_field("Send")
        self.assertEqual(r.stdout.split(), ["926", "2247"])

    def test_an_edittext_is_found_by_its_order_not_its_placeholder(self):
        # A field holding a saved value has no placeholder left; ordering is the
        # only stable handle, and a placeholder-only locator failed on device.
        r = self.run_field("--edit 1")
        self.assertEqual(r.stdout.split(), ["659", "246"])

    def test_a_missing_node_exits_nonzero_and_says_nothing(self):
        r = self.run_field("NoSuchButton")
        self.assertEqual(r.returncode, 1)
        self.assertEqual(r.stdout, "")


if __name__ == "__main__":
    unittest.main()
