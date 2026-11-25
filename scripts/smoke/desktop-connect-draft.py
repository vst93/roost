#!/usr/bin/env python3
"""V18: native hub drafts stay separate from the active connection.

Use isolated loopback hubs and synthetic credentials. The parent build must
expose premature reconnects/lost input; the fixed build must wait for Connect
and then send the complete edited values, in both themes.
"""
import argparse
from importlib import import_module
import json
from pathlib import Path
import time

fields = import_module('desktop-connect-fields')
ink, column = fields.ink, fields.column


def wait_for(predicate, message):
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline:
        if predicate():
            return
        time.sleep(.05)
    raise AssertionError(message)


def capture(args, binary, label, theme):
    original, alternate = fields.server(), fields.server()
    p = ink.Probe(args.output, f'{label}-{theme}', binary)
    p.port, p.token = original.server_port, 'original-fixture-token'
    cfg = p.write_settings(theme)
    doc = json.loads(cfg.read_text())
    doc['hermes'] = {'url': '', 'token': ''}
    cfg.write_text(json.dumps(doc))
    p.env['HERDR_SOCKET_PATH'] = str(args.output / 'absent-herdr.sock')
    p.env['DISPLAY'] = column.free_display()
    changed_url = f'http://127.0.0.1:{alternate.server_port}'
    try:
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1000x24'], 'xvfb')
        time.sleep(1)
        p.start(['openbox'], 'openbox')
        time.sleep(.5)
        proc = p.start([str(binary)], 'window')
        wid = p.wait_window(proc, args.output / (p.label + '-window.log'))
        points = fields.form(p, wid, 'ready')
        assert original.state['reads'], 'initial hub never loaded'
        count = len(original.state['reads'])
        points = fields.edit(p, wid, points, changed_url, 'edited-fixture-token')
        p.shot(wid, 'edited')
        assert not alternate.state['reads'], 'editing must not connect before a click'
        fields.click(p, points['connect'])
        if label == 'before':
            time.sleep(1)
            assert not alternate.state['reads'], 'parent no longer reproduces lost edits'
            print(f'{p.label} EDITED_REQUEST_MISSING=YES', flush=True)
        else:
            wait_for(lambda: bool(alternate.state['reads']),
                     'edited click did not reach the new hub')
            time.sleep(.3)
            assert len(original.state['reads']) == count, 'edited connect reused the old hub'
            assert alternate.state['reads'][-1] == 'Bearer edited-fixture-token'
            print(f'{p.label} EDITED_URL_AND_TOKEN=PASS', flush=True)

            # A failed refresh keeps the form editable and retry uses its new
            # credentials. Hold the server response while attempting edits to
            # verify the preceding V16 guard with the now-working callbacks.
            points = fields.form(p, wid, 'connected')
            alternate.state.update(hold=True, code=503)
            fields.click(p, points['connect'])
            assert alternate.state['entered'].wait(4), 'refresh never reached hub'
            points = fields.form(p, wid, 'pending')
            fields.edit(p, wid, points,
                        f'http://127.0.0.1:{original.server_port}', 'blocked-fixture-token')
            p.shot(wid, 'pending-attempted-edit')
            alternate.state['hold'] = False
            alternate.state['release'].set()
            time.sleep(.6)
            points = fields.form(p, wid, 'offline')
            offline = ink.run(['tesseract', str(p.shot(wid, 'failed')), 'stdout',
                               '--psm', '11']).stdout.lower()
            assert 'offline' in offline, 'failed refresh did not show offline'
            assert 'input probe session' not in offline, 'failed refresh retained stale rows'
            count_after = len(alternate.state['reads'])
            fields.click(p, points['connect'])
            wait_for(lambda: len(alternate.state['reads']) > count_after,
                     'pending edits changed the retry destination')
            assert alternate.state['reads'][-1] == 'Bearer edited-fixture-token'
            assert len(original.state['reads']) == count
            print(f'{p.label} PENDING_EDITS_BLOCKED=PASS', flush=True)
            time.sleep(.3)
            points = fields.form(p, wid, 'recovered')
            recovered = ink.run(['tesseract', str(p.shot(wid, 'retry')), 'stdout',
                                 '--psm', '11']).stdout.lower()
            assert 'input probe session' in recovered, 'retry did not restore the session'
            points = fields.edit(p, wid, points,
                                 f'http://127.0.0.1:{original.server_port}', 'restored-fixture-token')
            fields.click(p, points['connect'])
            wait_for(lambda: len(original.state['reads']) > count, 'form stayed locked after recovery')
            assert original.state['reads'][-1] == 'Bearer restored-fixture-token'
            print(f'{p.label} EDITING_RESTORED=PASS', flush=True)
        p.shot(wid, 'finished')
    finally:
        for hub in (original, alternate):
            hub.state['hold'] = False
            hub.state['release'].set()
        p.stop()
        for hub in (original, alternate):
            hub.shutdown()
            hub.server_close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--before', type=Path, required=True)
    parser.add_argument('--after', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--phase', choices=('all', 'before', 'after'), default='all')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    for label, binary in (('before', args.before), ('after', args.after)):
        if args.phase not in ('all', label):
            continue
        for theme in ('black', 'white'):
            capture(args, binary.resolve(), label, theme)
    print(f'DESKTOP_CONNECT_DRAFT_{args.phase.upper()}=PASS', flush=True)


if __name__ == '__main__':
    main()
