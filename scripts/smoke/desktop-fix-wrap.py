#!/usr/bin/env python3
"""Measure Fix command wrapping and Copy visibility in the real settings window.

Uses only temporary roost settings and a loopback URL. Records the parent,
changed build, identical-build control, and 320/720-point windows in both themes.
"""
import argparse
import json
import sys
import time
from importlib import import_module
from pathlib import Path
from PIL import Image

sys.path.insert(0, str(Path(__file__).resolve().parent))
ink = import_module('desktop-type-ink')
col = import_module('desktop-column')
URL = 'http://127.0.0.1:1/' + '/'.join(['longsegment'] * 6) + '/wrapend'


def words(probe, shot, tag):
    big = probe.out / (tag + '-ocr.png')
    Image.open(shot).resize((Image.open(shot).width * 2, 1800)).save(big)
    raw = ink.run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  env=probe.env).stdout.splitlines()
    result = []
    for line in raw[1:]:
        row = dict(zip(raw[0].split('\t'), line.split('\t')))
        if row.get('level') == '5' and row.get('text', '').strip():
            result.append(dict(text=row['text'], x=int(row['left']) // 2,
                               y=int(row['top']) // 2, w=int(row['width']) // 2,
                               h=int(row['height']) // 2))
    return result


def one(args, binary, label, theme, width):
    tag = '%s-%s-%d' % (label, theme, width)
    probe = ink.Probe(args.output, tag, binary)
    path = probe.write_settings(theme)
    config = json.loads(path.read_text())
    config['hermes'] = {'url': URL}
    path.write_text(json.dumps(config))
    display = col.free_display()
    try:
        probe.start(['Xvfb', display, '-screen', '0', '1400x1000x24'], 'xvfb')
        probe.env['DISPLAY'] = display
        time.sleep(1)
        probe.start(['openbox'], 'openbox')
        time.sleep(.5)
        proc = probe.start([str(binary)], 'window')
        wid = probe.wait_window(proc, args.output / (tag + '-window.log'))
        ink.run(['xdotool', 'windowsize', wid, str(width), '900'], env=probe.env)
        time.sleep(.5)
        spot = col.find_word(probe, probe.shot(wid, 'boot'), 'settings', tag)
        if spot is None:
            raise RuntimeError(tag + ': Settings missing')
        ink.run(['xdotool', 'mousemove', str(spot[0]), str(spot[1]), 'click', '1'], env=probe.env)
        time.sleep(.7)
        found = []
        for step in range(12):
            shot = probe.shot(wid, 'sheet')
            found = words(probe, shot, tag)
            starts = [w for w in found if w['text'].lower() == 'roostd' and any('connect' in n['text'].lower() and abs(n['y'] - w['y']) < 5 for n in found)]
            if starts and starts[0]['y'] < 650:
                break
            ink.run(['xdotool', 'mousemove', str(width // 2), '650', 'click',
                     '--repeat', '3', '--delay', '30', '5'], env=probe.env)
            time.sleep(.2)
        starts = [w for w in found if w['text'].lower() == 'roostd' and any('connect' in n['text'].lower() and abs(n['y'] - w['y']) < 5 for n in found)]
        tails = [w for w in found if 'wrapend' in w['text'].lower() and starts and w['y'] >= starts[0]['y'] - 3]
        copies = [w for w in found if w['text'].lower() == 'copy']
        start = starts[0] if starts else None
        tail = tails[-1] if tails else None
        copy = min(copies, key=lambda w: abs(w['y'] - start['y'])) if copies and start else None
        command_words = [w for w in found if start and tail and
                         start['y'] - 3 <= w['y'] <= tail['y'] + 3 and
                         w['x'] >= start['x'] - 2 and w is not copy]
        baselines = []
        for w in sorted(command_words, key=lambda w: w['y'] + w['h']):
            y = w['y'] + w['h']
            if not baselines or y - baselines[-1] > 5:
                baselines.append(y)
        reading = dict(window=Image.open(shot).width, scroll_steps=step, start=start, tail=tail, copy=copy,
                       lines=len(baselines), screenshot=str(shot))
        print(tag, json.dumps(reading), flush=True)
        return reading
    finally:
        probe.stop()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--before', type=Path)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--baseline-only', action='store_true')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    readings, problems = {}, []
    for theme in ('black', 'white'):
        variants = [('baseline', args.binary, 1280)] if args.baseline_only else [
            ('after', args.binary, 1280), ('control', args.binary, 1280),
            ('narrow', args.binary, 720), ('narrow', args.binary, 320)]
        if args.before:
            variants.append(('before', args.before, 1280))
        for label, binary, width in variants:
            tag = '%s-%s-%d' % (label, theme, width)
            r = one(args, binary.resolve(), label, theme, width)
            readings[tag] = r
            if label in ('before', 'baseline'):
                continue
            if not r['tail'] or not r['copy'] or r['lines'] < 2:
                problems.append(tag + ': command must wrap completely with Copy visible')
            if r['copy'] and r['copy']['x'] + r['copy']['w'] >= r['window']:
                problems.append(tag + ': Copy extends beyond the window')
        if not args.baseline_only:
            a, c = [readings['%s-%s-1280' % (l, theme)] for l in ('after', 'control')]
            if any(a[k] != c[k] for k in ('start', 'tail', 'copy', 'lines', 'scroll_steps')):
                problems.append(theme + ': identical-build control moved')
            if args.before:
                b = readings['before-%s-1280' % theme]
                if all(b[k] == a[k] for k in ('start', 'tail', 'copy', 'lines')):
                    problems.append(theme + ': parent and changed command geometry are identical')
    (args.output / 'readings.json').write_text(json.dumps(readings, indent=2) + '\n')
    if args.baseline_only:
        print('DESKTOP_FIX_WRAP=BASELINE')
    else:
        print('DESKTOP_FIX_WRAP=' + ('FAIL' if problems else 'PASS'))
    for p in problems:
        print('  - ' + p)
    return bool(problems)


if __name__ == '__main__':
    sys.exit(main())
