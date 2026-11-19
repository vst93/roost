#!/usr/bin/env python3
"""Unit tests for the probe's two locator/assertion helpers.

`locate_row.py` (the probe's row locator) and `reply_line.py` (does the window show
the agent's answer).

The probe's sidebar rows are as tall as their titles need, so a fixed row pitch
clicks the wrong session. locate_row.py reads tesseract's TSV boxes instead. These
tests pin the three cases that made the fixed pitch wrong:

  1. a phrase spread over one OCR line is matched as a phrase (not word-by-word);
  2. a wrapped title never matches as one line, so the first word is used;
  3. anything outside the sidebar (the transcript) is never a row.

    python3 -m unittest scripts/test_asuka_v2_probe.py -v
"""
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
LOCATOR = os.path.join(HERE, "asuka-v2-probe", "locate_row.py")
REPLY_LINE = os.path.join(HERE, "asuka-v2-probe", "reply_line.py")
HEADER = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n"


def word(left, top, width, height, text, line=1, conf=90):
    return "5\t1\t0\t0\t%d\t1\t%d\t%d\t%d\t%d\t%d\t%s\n" % (line, left, top, width, height, conf, text)


class LocateRow(unittest.TestCase):
    def run_locator(self, tsv, want, *extra):
        with tempfile.NamedTemporaryFile("w", suffix=".tsv", delete=False) as f:
            f.write(HEADER + tsv)
            path = f.name
        try:
            return subprocess.run(
                [sys.executable, LOCATOR, path, want, *extra],
                capture_output=True, text=True,
            )
        finally:
            os.unlink(path)

    def test_a_phrase_on_one_line_is_matched_as_a_phrase(self):
        # "PROBE_OK reply" is one title; its two words are two OCR words.
        tsv = word(26, 506, 55, 12, "PROBE_OK") + word(97, 506, 40, 12, "reply")
        r = self.run_locator(tsv, "PROBE_OK reply")
        self.assertEqual(r.returncode, 0, r.stderr)
        # left = min, top = min, width = span to the right edge, height = bottom - top
        self.assertEqual(r.stdout.strip(), "26 506 111 12")

    def test_a_wrapped_title_falls_back_to_its_first_word(self):
        # A long title wraps: no single OCR line holds the whole phrase.
        tsv = (word(26, 261, 60, 12, "Reply", line=1)
               + word(26, 277, 70, 12, "PROBE_OK", line=2)
               + word(26, 310, 60, 12, "Other", line=3))
        r = self.run_locator(tsv, "Reply with PROBE_OK")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.strip(), "26 261 60 12")

    def test_the_transcript_side_is_never_a_row(self):
        # The same words appear in the transcript (x >= 340); clicking there
        # would click the message, not the session.
        tsv = word(400, 506, 55, 12, "PROBE_OK") + word(470, 506, 40, 12, "reply")
        r = self.run_locator(tsv, "PROBE_OK reply")
        self.assertEqual(r.returncode, 1)
        self.assertEqual(r.stdout.strip(), "")

    def test_sidebar_width_is_configurable(self):
        # A narrow window shrinks the sidebar; the split is then not at 340.
        tsv = word(200, 300, 55, 12, "PROBE_OK")
        self.assertEqual(self.run_locator(tsv, "PROBE_OK").returncode, 0)
        r = self.run_locator(tsv, "PROBE_OK", "--sidebar-width", "150")
        self.assertEqual(r.returncode, 1, "x=200 is outside a 150pt sidebar")

    def test_loose_matching_finds_a_label_ocr_glued_together(self):
        # Measured on the R3 window: 10pt "Test connection" comes back as one
        # word, "Testconnection", so a click by label failed on a window that
        # plainly showed it.
        tsv = word(60, 420, 120, 14, "Testconnection")
        self.assertEqual(self.run_locator(tsv, "Test connection").returncode, 1)
        r = self.run_locator(tsv, "Test connection", "--loose")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.strip(), "60 420 120 14")

    def test_loose_matching_does_not_match_everything(self):
        tsv = word(60, 420, 120, 14, "Testconnection")
        self.assertEqual(self.run_locator(tsv, "Copy the fix", "--loose").returncode, 1)

    def test_an_unknown_title_exits_nonzero_without_clicking(self):
        tsv = word(26, 100, 40, 12, "something")
        r = self.run_locator(tsv, "nothing here")
        self.assertEqual(r.returncode, 1)
        self.assertEqual(r.stdout.strip(), "")


class ReplyLine(unittest.TestCase):
    """The R4 probe asserts that the agent's answer reached the screen.

    The answer is short ("42"), so the assertion has to tell it apart from the
    prompt that asked for it ("the product of 6 and 7") and from longer numbers.
    The rule is "a whole line is the reply" — written as a grep it was
    `[^0-9]42[^0-9]`, which failed on the run it was written for because the
    bubble's body has a line start before it and a line end after it, and nothing
    else. These tests pin that.
    """

    def run_reply(self, text, reply):
        with tempfile.NamedTemporaryFile("w", suffix=".txt", delete=False, encoding="utf-8") as f:
            f.write(text)
            path = f.name
        try:
            return subprocess.run(
                [sys.executable, REPLY_LINE, path, reply],
                capture_output=True, text=True,
            )
        finally:
            os.unlink(path)

    def test_the_reply_alone_on_a_line_is_found(self):
        # Exactly what tesseract gave on the real run: the bubble's body on its own
        # line, with the prompt three lines above it.
        ocr = ("user - user_message\n"
               "reply with only the product of 6 and 7\n"
               "assistant - assistant_text\n"
               "42\n"
               "sent - hub 200 - reply in 13536 ms\n")
        self.assertEqual(self.run_reply(ocr, "42").returncode, 0)

    def test_a_line_that_only_contains_the_reply_is_not_it(self):
        # "142" and "42 ms" both contain 42 and neither is the answer.
        ocr = "tokens 142\nwaited 42 ms\n"
        self.assertEqual(self.run_reply(ocr, "42").returncode, 1)

    def test_the_prompt_line_does_not_count_as_the_reply(self):
        ocr = "reply with only the product of 6 and 7\n"
        self.assertEqual(self.run_reply(ocr, "6 and 7").returncode, 1)

    def test_surrounding_space_is_ignored(self):
        # OCR pads boxes with stray spaces; that is not a different answer.
        self.assertEqual(self.run_reply("   42  \n", "42").returncode, 0)

    def test_an_empty_reply_never_matches(self):
        self.assertEqual(self.run_reply("\n\n", "  ").returncode, 1)


if __name__ == "__main__":
    unittest.main()
