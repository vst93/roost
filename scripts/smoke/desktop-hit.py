#!/usr/bin/env python3
"""M261-V13: how tall a control is where a person presses it, read off the screen.

The round's claim is a number: on a desk the window had two of them. `theme.hitMin()`
answers 44 and twenty-five call sites asked it, but 37 rows said `hit: 48`, five said
`minHeight: 48`, and the two shared components defaulted to `44` in their own
signature — so the same kind of control sat 4 points taller depending on which round
wrote it.

The reading is the composer's Send pill, because it is the one button in the window
whose fill is bright and whose height *is* the hit floor (`GlyphLabel` puts
`minHeight: hit` on the row and zero vertical padding around it): the bright pixels'
bounding box in the button's own box is the button's box. The before build (the parent
commit) is built by the same `asuka build app -p linux`, and the same build is read
twice as a control.

The empty composer draws no pill at all (M246-U12), so the reading types a word first:
`hello` in the field brings the pill back.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import json
import sys
from importlib import import_module
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
ink = import_module('desktop-type-ink')
dd = import_module('desktop-disabled')

SCALE = 1.0          # screenshot pixels per point in the 1280x900 window

# The pill's own outer 4 points on each side fall below the bright floor: the
# liquid fill is a gradient and its ends fade into the pane, so the measured box
# is the pill's *core*, exactly INSET points inside the control's box. The
# constant is measured, not assumed: on the parent commit the core reads 40 for a
# 48-point row, and the round moved it to 36 for a 44-point one — the floor moved
# 4, the rim did not.
INSET = 4.0


def pill_height(readings, label):
    box = readings.get('typed', {}).get('box')
    if not box:
        raise SystemExit('%s: no bright pixels in the composer button box' % label)
    h = (box[3] - box[1] + 1) / SCALE
    print('%s typed pill %s -> height %.1f pt' % (label, box, h), flush=True)
    return h


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    ink.run(['go', 'build', '-o', str(args.output / 'fakehub'), './scripts/fakehub'])

    port = ink.free_port()
    after = dd.one(args, 'after', args.binary, port)
    before = dd.one(args, 'before', args.before, port)
    again = dd.one(args, 'again', args.binary, port)
    heights = {'after': pill_height(after, 'after'),
               'before': pill_height(before, 'before'),
               'again': pill_height(again, 'again')}
    (args.output / 'hit.json').write_text(json.dumps({'heights': heights, 'raw': {
        'after': after, 'before': before, 'again': again}}, indent=2))

    problems = []
    if after != again:
        problems.append('the control run of the same build differs: %s vs %s' % (after, again))
    if abs(heights['after'] - heights['again']) > 0.5:
        problems.append('the same build measured twice differs: %.1f vs %.1f'
                        % (heights['after'], heights['again']))
    if abs(heights['after'] + 2 * INSET - 44) > 0.5:
        problems.append('after is %.1f pt tall: with the %0.f-point rim that is a %.0f-point row, '
                        'and the desk floor in theme.hitMin() is 44'
                        % (heights['after'], INSET, heights['after'] + 2 * INSET))
    if abs(heights['before'] + 2 * INSET - 48) > 0.5:
        problems.append('before is %.1f pt tall: with the rim that is a %.0f-point row, '
                        'and the literal the round removed was 48'
                        % (heights['before'], heights['before'] + 2 * INSET))
    if not (3.0 <= heights['before'] - heights['after'] <= 5.0):
        problems.append('the two builds differ by %.1f pt: the literal and the step are 4 apart'
                        % (heights['before'] - heights['after']))
    if problems:
        print('DESKTOP_HIT=FAIL', file=sys.stderr)
        for p in problems:
            print('  ' + p, file=sys.stderr)
        raise SystemExit(1)
    print('DESKTOP_HIT=PASS (the composer button: %.0f pt before, %.0f pt after, one step)'
          % (heights['before'], heights['after']))


if __name__ == '__main__':
    main()
