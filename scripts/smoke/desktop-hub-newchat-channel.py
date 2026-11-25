#!/usr/bin/env python3
"""V29: native multi-channel new-chat pending state, isolated loopback only.

Reuses V28's forwarding gate and window helpers. Calibrate both selector states
in each actual window; keep pixel samples, OCR and HTTP ledgers with screenshots.
"""
import argparse
from importlib import import_module
from pathlib import Path
import json
import time

from PIL import Image, ImageChops, ImageStat

hub = import_module('desktop-hub-newchat-pending')
local, ink, column, fields = hub.local, hub.ink, hub.column, hub.fields
screen, ocr, point = hub.screen, hub.ocr, hub.point


def surfaces(shot, positions):
    image = Image.open(shot).convert('RGB')
    return [round(ImageStat.Stat(image.crop((round(x)-8, round(y)-13,
                                            round(x)+8, round(y)-10))).mean[0], 3)
            for x, y in positions]


def selected(shot, positions, polarity, steps):
    values = surfaces(shot, positions)
    delta = values[0] - values[1]
    assert abs(delta) > 2, (shot, 'selection indistinguishable', values)
    label = 'fake' if delta * polarity > 0 else 'other'
    steps.append(dict(shot=shot.name, selected=label, surfaces=values))
    return label


def capture(args, phase, binary, theme, outcome):
    p = ink.Probe(args.output, f'{phase}-{theme}-{outcome}', binary)
    for key in list(p.env):
        if key.startswith('ROOST_'):
            p.env.pop(key)
    upstream = ink.free_port()
    p.token = 'v29-fixture-token'
    service = None
    measure = dict(phase=phase, theme=theme, outcome=outcome, passed=False, selection_steps=[])
    steps = measure['selection_steps']
    try:
        p.start([str(args.fakehub), '--listen', f'127.0.0.1:{upstream}', '--token', p.token,
                 '--indexed', '--no-pending', '--second-agent', 'other'], 'fakehub')
        for _ in range(30):
            try:
                hub.fixture_state(upstream)
                break
            except OSError:
                time.sleep(.1)
        else:
            raise AssertionError('fakehub did not start')
        service = hub.Gate(upstream, outcome)
        p.port = service.port
        cfg = p.write_settings(theme)
        doc = json.loads(cfg.read_text())
        doc['hermes'] = {'url': '', 'token': ''}
        cfg.write_text(json.dumps(doc))
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display())
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1000x24', '-nolisten', 'tcp'], 'xvfb')
        time.sleep(1)
        p.start(['openbox'], 'openbox')
        time.sleep(.5)
        proc = p.start([str(binary)], 'window')
        wid = p.wait_window(proc, args.output/(p.label+'-window.log'))
        ink.run(['xdotool', 'mousemove', '200', '700', 'click', '--repeat', '12', '--delay', '50', '5'], env=p.env)
        empty = screen(p, wid, 'empty')
        words, _ = ocr(empty, (60, 510, 280, 600))
        where, draft = point(words, 'directory'), point(words, 'message')
        # Measured two-channel layout: picker above the directory. Read each
        # label independently so OCR cannot merge it with the form's help text.
        picker_y = round(where[1])-47
        positions = [(92, picker_y), (158, picker_y)]
        labels = [local.field_text(empty, pos, left, right)
                  for pos, left, right in [(positions[0], 73, 111), (positions[1], 138, 181)]]
        assert labels == ['fake', 'other'], (empty, labels)
        measure['labels'] = labels
        base = surfaces(empty, positions)
        polarity = 1 if base[0] > base[1] else -1
        assert selected(empty, positions, polarity, steps) == 'fake'
        fields.click(p, positions[1])
        other = screen(p, wid, 'calibrate-other')
        assert selected(other, positions, polarity, steps) == 'other'
        fields.click(p, positions[0])
        # Prove the native keyboard route before waiting, in this same window.
        ink.run(['xdotool', 'key', '--clearmodifiers', 'Tab', 'space'], env=p.env)
        keyboard = screen(p, wid, 'calibrate-keyboard')
        assert selected(keyboard, positions, polarity, steps) == 'other'
        fields.click(p, positions[0])
        local.type_into(p, where, hub.WHERE)
        local.type_into(p, draft, hub.FIRST)
        fields.click(p, (600, 298))
        ready = screen(p, wid, 'ready')
        local.assert_draft(ready, where, draft)
        start = local.start_point(ready, draft)
        measure['positions'] = dict(where=where, draft=draft, picker=positions, start=start)
        fields.click(p, start)
        assert service.entered.wait(4), 'create did not reach loopback gate'
        pending = screen(p, wid, 'pending')
        rect = (60, picker_y-16, 195, picker_y+17)
        diff = ImageChops.difference(Image.open(ready).crop(rect), Image.open(pending).crop(rect))
        changed = sum(pixel != (0, 0, 0) for pixel in diff.convert('RGB').getdata())
        measure['picker_changed_pixels'] = changed
        assert (changed > 0) if phase == 'after' else (changed == 0), changed
        assert selected(pending, positions, polarity, steps) == 'fake'
        fields.click(p, positions[1])
        attempted = screen(p, wid, 'mouse-other')
        assert selected(attempted, positions, polarity, steps) == ('fake' if phase == 'after' else 'other')
        if phase == 'before':
            fields.click(p, positions[0])
            ink.run(['xdotool', 'key', '--clearmodifiers', 'Tab', 'space'], env=p.env)
            attempted = screen(p, wid, 'keyboard-other')
            assert selected(attempted, positions, polarity, steps) == 'other'
        else:
            words, _ = ocr(ready, (48, 260, 245, 295))
            search = point(words, 'search')
            local.type_into(p, search, 'Focus anchor')
            # Tab from search through enabled controls. Never send space to an
            # unknown focus target: it could submit Search or change the page.
            for index in range(1, 9):
                # Right on an enabled GTK button performs spatial navigation;
                # it can jump from Search to Connect and skip the URL entirely.
                # Tab alone measures the actual sequential focus route.
                ink.run(['xdotool', 'key', '--clearmodifiers', 'Tab'], env=p.env)
                focused = screen(p, wid, f'tab-{index}')
                assert selected(focused, positions, polarity, steps) == 'fake'
                ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
                ink.run(['xdotool', 'type', '--clearmodifiers', 'keyprobe...'], env=p.env)
                attempted = screen(p, wid, f'key-{index}')
                assert selected(attempted, positions, polarity, steps) == 'fake'
                local.assert_draft(attempted, where, draft)
                if 'keyprobe' in local.field_text(attempted, (600, 298), 445, 800):
                    measure['tab_to_url'] = index
                    # Search, group fold, session row, then URL (M285): neither
                    # selector segment nor draft field may receive busy focus.
                    assert index == 4, ('disabled controls in Tab route', index)
                    break
            else:
                raise AssertionError('Tab never reached URL after disabled picker')
        fields.click(p, start)
        fields.click(p, start)
        local.assert_draft(screen(p, wid, 'attempted'), where, draft)
        creates = [r for r in service.requests if r['method'] == 'POST' and r['path'].endswith('/sessions')]
        assert len(creates) == 1 and creates[0]['path'] == '/api/v1/agents/fake/sessions', creates
        assert creates[0]['body'] == {'cwd': hub.WHERE, 'text': hub.FIRST}, creates
        print(f'{p.label} PICKER_CHANGED_PIXELS={changed} PENDING={"BLOCKED" if phase == "after" else "REPRODUCED"}', flush=True)
        service.release.set()
        time.sleep(1.5)
        completed = screen(p, wid, 'completed')
        if outcome == 'failure':
            status = hub.status_text(completed, draft)
            measure['failure_status'] = status
            expected = ("the hub's agent connection is unavailable. "
                        'check the independently running agent service, then refresh.')
            assert '503' in status and expected in ' '.join(status.split()), status
            assert selected(completed, positions, polarity, steps) == 'fake'
            local.assert_draft(completed, where, draft)
            fields.click(p, positions[1])
            restored = screen(p, wid, 'switch-restored')
            assert selected(restored, positions, polarity, steps) == 'other'
            local.assert_draft(restored, where, draft)
        else:
            opened = [r for r in service.requests if '/fx-1-new/transcript' in r['path']]
            expected_agent = 'fake' if phase == 'after' else 'other'
            assert opened and all(f'/agents/{expected_agent}/' in r['path'] for r in opened), opened
            measure['opened_transcript'] = opened
            _, transcript = ocr(completed, (390, 40, 1280, 900))
            measure['transcript_text'] = transcript
            if phase == 'after':
                assert 'fixture-created' in transcript and hub.FIRST.lower() in transcript, transcript
            else:
                assert all(r['status'] == 404 for r in opened), opened
        calls = [c for c in hub.fixture_state(upstream)['calls'] if c['kind'] == 'create']
        assert len(calls) == (1 if outcome == 'success' else 0), calls
        if calls:
            assert calls[0]['agent'] == 'fake' and calls[0]['cwd'] == hub.WHERE and calls[0]['text'] == hub.FIRST, calls
        creates = [r for r in service.requests if r['method'] == 'POST' and r['path'].endswith('/sessions')]
        assert len(creates) == 1, creates
        assert not any(r['path'].endswith('/search') for r in service.requests), service.requests
        measure.update(passed=True, create_requests=1, fixture_creates=len(calls))
        print(f'{p.label} CREATE_REQUESTS=1 COMPLETED=PASS', flush=True)
    finally:
        if service:
            service.closing = True
            service.release.set()
        p.stop()
        if service:
            service.stop()
            (args.output/(p.label+'-requests.json')).write_text(json.dumps(service.requests, indent=2))
        (args.output/(p.label+'-measurements.json')).write_text(json.dumps(measure, indent=2))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--before', type=Path)
    parser.add_argument('--after-only', action='store_true')
    parser.add_argument('--fakehub', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    if not args.after_only and args.before is None:
        parser.error('--before required unless --after-only is set')
    phases = [('after', args.binary)] if args.after_only else [('before', args.before), ('after', args.binary)]
    for binary in [args.fakehub] + [binary for _, binary in phases]:
        if not binary.is_file():
            parser.error(f'binary not built: {binary}')
    args.output.mkdir(parents=True, exist_ok=True)
    args.fakehub = args.fakehub.resolve()
    for phase, binary in phases:
        for theme in ('black', 'white'):
            for outcome in (('success',) if phase == 'before' else ('success', 'failure')):
                capture(args, phase, binary.resolve(), theme, outcome)
        print(f'DESKTOP_HUB_NEWCHAT_CHANNEL_{phase.upper()}=PASS', flush=True)
