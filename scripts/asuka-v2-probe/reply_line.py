#!/usr/bin/env python3
"""Does the window show this reply as its own token?

    reply_line.py OCR.txt 42     → exit 0 when a line is the reply, 1 otherwise

Why this is a file and not a grep: the R4 probe asserts that the agent's answer
reached the screen, and the answer is short enough to collide with the prompt
("42" must not match the "6 and 7" prompt line, nor a "142" in some other text).
The first version was `grep -E "[^0-9]42[^0-9]"` and it failed on the very run it
was written for: tesseract gives the bubble's body its own line, so the answer has
a line start before it and a line end after it — no neighbouring character at all.
So the rule is "the whole line is the reply", which a shell regex spells with
`(^|[^0-9])42($|[^0-9])` and a reader has to work out. Here it is one line of code
and the tests in scripts/test_asuka_v2_probe.py pin the three cases.

Only the standard library.
"""
import sys


def seen(text, reply):
    """True when some line of text is reply, ignoring surrounding space."""
    want = reply.strip()
    if not want:
        return False
    return any(line.strip() == want for line in text.splitlines())


def main(argv):
    if len(argv) < 3:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    with open(argv[1], encoding="utf-8", errors="replace") as f:
        text = f.read()
    return 0 if seen(text, argv[2]) else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))
