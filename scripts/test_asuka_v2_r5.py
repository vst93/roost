#!/usr/bin/env python3
"""The R5 probe's two conversions, each with the failure it exists to catch.

`md_parity.py` (does the v0.2 window read the same document roost's own renderer
does) and `locate_row.py --word` (click the Copy button, not the heading beside
it — the line's box is wide enough to hit either). Both turn OCR output into a
verdict, so a wrong conversion is a probe that passes on a broken renderer.

    python3 -m unittest scripts.test_asuka_v2_r5
"""

import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
PARITY = os.path.join(HERE, 'asuka-v2-probe', 'md_parity.py')
LOCATOR = os.path.join(HERE, 'asuka-v2-probe', 'locate_row.py')

HEADER = ('level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\t'
          'left\ttop\twidth\theight\tconf\ttext\n')


def word(left, top, width, height, text, line=0):
    return '%s\t1\t1\t1\t%d\t0\t%d\t%d\t%d\t%d\t95\t%s\n' % (
        '5', line, left, top, width, height, text)


class Parity(unittest.TestCase):
    """md_parity.py: the golden visible text vs the OCR of the v0.2 window."""

    def run_parity(self, golden, ocr):
        with tempfile.NamedTemporaryFile('w', suffix='.txt', delete=False) as g:
            g.write(golden)
        with tempfile.NamedTemporaryFile('w', suffix='.txt', delete=False) as o:
            o.write(ocr)
        try:
            return subprocess.run(
                [sys.executable, PARITY, g.name, o.name],
                capture_output=True, text=True,
            )
        finally:
            os.unlink(g.name)
            os.unlink(o.name)

    def test_the_same_words_in_order_pass(self):
        # What the R5 window really reads: the bullet is drawing, the words are
        # the content.
        r = self.run_parity('Summary\n• one thing\nname   value\n',
                            'Assistant\nSummary\n« one thing\nname value\n')
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)

    def test_a_dropped_line_fails(self):
        # The failure this exists for: a renderer that swallows a construct.
        r = self.run_parity('Summary\nquoted line\n', 'Summary\n')
        self.assertEqual(r.returncode, 1, r.stdout)
        self.assertIn('quoted line', r.stdout)
        self.assertIn('MISSING', r.stdout)

    def test_syntax_on_screen_fails(self):
        # A renderer that shows the markers is worse than none (docs/M153-S1.md).
        r = self.run_parity('Summary\n', '## Summary\n')
        self.assertEqual(r.returncode, 1, r.stdout)
        self.assertIn('syntax on screen: ##', r.stdout)

    def test_a_rule_of_dashes_is_drawing_not_content(self):
        r = self.run_parity('─────  ─────\n', 'name value\n')
        self.assertEqual(r.returncode, 0, r.stdout)
        self.assertIn('drawing, skipped', r.stdout)

    def test_an_ocr_mangled_word_is_tolerated_but_reported(self):
        # Measured on the R5 window: 10pt struck-through "gone" OCRs as "geRe".
        # The verdict is a pass, and the row says why — a miss cannot hide in it.
        r = self.run_parity('inline code, gone and a link.\n',
                            'inline code, geRe and a link.\n')
        self.assertEqual(r.returncode, 0, r.stdout)
        self.assertIn('ok (ocr', r.stdout)

    def test_the_tolerance_does_not_pass_a_different_sentence(self):
        # 0.8 is a tolerance for OCR, not for a renderer that said something else.
        r = self.run_parity('A bold word, an italic one, inline code.\n',
                            'totally different words here\n')
        self.assertEqual(r.returncode, 1, r.stdout)

    def test_words_are_compared_case_and_punctuation_insensitive(self):
        r = self.run_parity('Hello, World!\n', 'hello world\n')
        self.assertEqual(r.returncode, 0, r.stdout)

    def test_cjk_has_no_word_breaks_so_a_run_must_match_whole(self):
        r = self.run_parity('项目还是很简陋\n', '项 目 还 是 很 筒 陋\n')
        self.assertEqual(r.returncode, 0, 'spaced OCR still reads the run: ' + r.stdout)
        r = self.run_parity('项目还是很简陋\n', '项 目 还 是\n')
        self.assertEqual(r.returncode, 1, 'a truncated run is a miss: ' + r.stdout)


class ClickWord(unittest.TestCase):
    """locate_row.py --word: one OCR word, not the line it sits on."""

    def run_locator(self, tsv, want, *extra):
        with tempfile.NamedTemporaryFile('w', suffix='.tsv', delete=False) as f:
            f.write(HEADER + tsv)
            path = f.name
        try:
            return subprocess.run(
                [sys.executable, LOCATOR, path, want, *extra],
                capture_output=True, text=True,
            )
        finally:
            os.unlink(path)

    def test_a_word_is_clicked_where_it_is_not_where_its_line_is(self):
        # The measured shape: "output · 89,581 chars" and "Copy" are one OCR
        # line; the line's centre is the heading, and the click landed there.
        tsv = (word(30, 347, 300, 14, 'output') + word(120, 347, 90, 14, '89,581')
               + word(240, 347, 40, 14, 'chars') + word(715, 347, 36, 14, 'Copy'))
        line = self.run_locator(tsv, 'Copy', '--sidebar-width', '4000', '--loose')
        self.assertEqual(line.stdout.strip(), '30 347 721 14')
        box = self.run_locator(tsv, 'Copy', '--sidebar-width', '4000', '--loose', '--word')
        self.assertEqual(box.returncode, 0, box.stderr)
        self.assertEqual(box.stdout.strip(), '715 347 36 14')

    def test_index_picks_the_second_match(self):
        # Two "▸ skill_view" rows: the second is the 89 KB body. Clicking the
        # first opens the wrong one, and only the heading assertion notices.
        tsv = word(16, 300, 120, 20, 'skill_view', line=1) + word(16, 400, 120, 20, 'skill_view', line=2)
        first = self.run_locator(tsv, 'skill_view', '--sidebar-width', '4000')
        second = self.run_locator(tsv, 'skill_view', '--sidebar-width', '4000', '--index', '1')
        self.assertEqual(first.stdout.strip(), '16 300 120 20')
        self.assertEqual(second.stdout.strip(), '16 400 120 20')

    def test_an_unknown_word_exits_nonzero(self):
        tsv = word(16, 300, 120, 20, 'skill_view')
        r = self.run_locator(tsv, 'Copy', '--sidebar-width', '4000', '--word')
        self.assertEqual(r.returncode, 1)
        self.assertEqual(r.stdout.strip(), '')


if __name__ == '__main__':
    unittest.main()
