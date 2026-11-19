#!/usr/bin/env python3
"""Does the v0.2 window read the same document roost's own renderer does?

Two files go in: what `app/markdown.go` shows for
`app/testdata/markdown-parity.md` (dumped by `go test ./app -run
TestMarkdownParityDump`, one visible line per line) and what OCR reads off the
Asuka v0.2 window showing the same file through `std/markdown`.

The comparison is by **words in order**, not by characters: a bullet's "•", a
table's "─" rule and a checkbox's "☑" are drawing, not text, and OCR turns them
into noise (or nothing). What matters is that every word roost puts on screen is
on the v0.2 screen too, and that the Markdown syntax is on neither.

    md_parity.py GOLDEN OCR   → prints a per-line table, exits 1 on a miss

Words are compared after case folding and with all punctuation dropped, so
"a link." and "a link" match; CJK has no word breaks, so a run of CJK is one
word and must appear whole.

A line that is not found word for word is retried against each OCR line with
difflib's ratio (>= 0.8): 10pt text under a strikethrough OCRs as "geRe" for
"gone", and that is the reader's problem, not the renderer's. The two are
reported apart — "ok" is an exact run, "ok (ocr)" is the tolerance — so a
renderer that really drops a word cannot hide behind it.
"""

import difflib
import re
import sys
import unicodedata

# Syntax that must never reach the screen: the whole point of rendering Markdown
# is that the markers are not content (docs/M153-S1.md measured the same rule in
# the Go renderer).
SYNTAX = ['##', '**', '](', '~~', '```', '| --- |']


def words(text):
    """The words of text, case folded, punctuation dropped, in order."""
    out = []
    for token in text.split():
        token = unicodedata.normalize('NFKC', token).casefold()
        # keep letters and digits (CJK counts as letters)
        token = ''.join(c for c in token if c.isalnum())
        if token:
            out.append(token)
    return out


def contains_run(haystack, needle):
    """True when needle appears as a consecutive run inside haystack."""
    if not needle:
        return True
    n = len(needle)
    for i in range(len(haystack) - n + 1):
        if haystack[i:i + n] == needle:
            return True
    return False


def squash(line):
    return ''.join(words(line))


def best_ratio(needle, ocr_lines):
    """The closest OCR line to needle, as a difflib ratio."""
    n = squash(needle)
    best = 0.0
    for line in ocr_lines:
        o = squash(line)
        if not o:
            continue
        best = max(best, difflib.SequenceMatcher(None, n, o).ratio())
    return best


def compare(golden, ocr):
    """Returns (rows, ok). rows is (golden line, status) for the table."""
    hay = words(ocr)
    ocr_lines = ocr.splitlines()
    rows = []
    ok = True
    for line in golden.splitlines():
        if not line.strip():
            continue
        needle = words(line)
        if not needle:
            # a rule line ("─────  ─────") has no words: it is drawing
            rows.append((line, 'drawing, skipped'))
            continue
        if contains_run(hay, needle):
            rows.append((line, 'ok'))
            continue
        ratio = best_ratio(line, ocr_lines)
        if ratio >= 0.8:
            rows.append((line, 'ok (ocr %.2f)' % ratio))
            continue
        rows.append((line, 'MISSING (closest %.2f)' % ratio))
        ok = False
    return rows, ok


def syntax_on_screen(ocr):
    """The syntax markers OCR actually read (case and spacing ignored)."""
    flat = re.sub(r'\s+', '', ocr)
    return [s for s in SYNTAX if re.sub(r'\s+', '', s) in flat]


def main(argv):
    if len(argv) != 3:
        print('usage: md_parity.py GOLDEN OCR', file=sys.stderr)
        return 2
    golden = open(argv[1], encoding='utf-8').read()
    ocr = open(argv[2], encoding='utf-8').read()

    rows, ok = compare(golden, ocr)
    width = max((len(line) for line, _ in rows), default=0)
    for line, status in rows:
        print('  %-*s  %s' % (min(width, 60), line[:60], status))

    bad = syntax_on_screen(ocr)
    if bad:
        print('  syntax on screen: %s' % ', '.join(bad))
        ok = False
    else:
        print('  syntax on screen: none')
    return 0 if ok else 1


if __name__ == '__main__':
    sys.exit(main(sys.argv))
