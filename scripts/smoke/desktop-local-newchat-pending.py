#!/usr/bin/env python3
"""V23: compare LocalNewChat input locking in real GTK windows.

Only a loopback HTTP/WebSocket fixture is used; no agent is started. Requires
Python aiohttp/Pillow, Xvfb, openbox, xdotool, ImageMagick and tesseract.
"""
import argparse
import asyncio
import csv
from importlib import import_module
import io
import json
from pathlib import Path
import threading
import time

from aiohttp import web
from PIL import Image, ImageChops, ImageOps, ImageStat

fields = import_module('desktop-connect-fields')
ink, column = fields.ink, fields.column
FIRST, WHERE = 'Release notes', '/tmp/release'
EDIT, MOVED = 'Changed draft', '/tmp/changed'
STORED, RUNTIME = 'pending-fixture-session', 'fixture-runtime'


class Fixture:
    def __init__(self, outcome):
        self.outcome = outcome
        self.frames, self.reads = [], []
        self.entered, self.release, self.ready = (threading.Event() for _ in range(3))
        self.created = False
        self.loop = asyncio.new_event_loop()
        self.thread = threading.Thread(target=self.serve, daemon=True)
        self.thread.start()
        assert self.ready.wait(5), 'fixture did not start'

    def serve(self):
        asyncio.set_event_loop(self.loop)
        app = web.Application()
        app.router.add_get('/api/ws', self.websocket)
        app.router.add_get('/{path:.*}', self.get)
        self.runner = web.AppRunner(app)

        async def start():
            await self.runner.setup()
            site = web.TCPSite(self.runner, '127.0.0.1', 0)
            await site.start()
            self.port = site._server.sockets[0].getsockname()[1]
            self.ready.set()

        self.loop.run_until_complete(start())
        self.loop.run_forever()
        self.loop.close()

    async def websocket(self, request):
        ws = web.WebSocketResponse()
        await ws.prepare(request)
        await ws.send_json({'jsonrpc': '2.0', 'method': 'gateway.ready', 'params': {}})
        async for message in ws:
            if message.type != web.WSMsgType.TEXT:
                continue
            frame = json.loads(message.data)
            self.frames.append(frame)
            reply = {'jsonrpc': '2.0', 'id': frame['id'], 'result': {}}
            if frame['method'] == 'session.create':
                self.entered.set()
                if not await asyncio.to_thread(self.release.wait, 45):
                    await ws.close()
                    break
                if self.outcome == 'failure':
                    reply.pop('result')
                    reply['error'] = {'code': -32000, 'message': 'Fixture refused creation'}
                else:
                    self.created = True
                    reply['result'] = {'session_id': RUNTIME, 'stored_session_id': STORED}
            await ws.send_json(reply)
            if frame['method'] == 'prompt.submit':
                await ws.send_json({'jsonrpc': '2.0', 'method': 'event',
                                    'params': {'type': 'message.complete', 'session_id': RUNTIME}})
        return ws

    async def get(self, request):
        self.reads.append(request.path)
        if request.path == '/api/sessions':
            rows = [dict(id=STORED, title=FIRST, message_count=2)] if self.created else []
            return web.json_response({'sessions': rows, 'total': len(rows)})
        if request.path == f'/api/sessions/{STORED}/messages':
            return web.json_response({'session_id': STORED, 'messages': [
                {'id': 1, 'role': 'user', 'content': FIRST},
                {'id': 2, 'role': 'assistant', 'content': 'Fixture reply complete'}]})
        return web.json_response({}, status=404)

    def stop(self):
        self.release.set()
        asyncio.run_coroutine_threadsafe(self.runner.cleanup(), self.loop).result(timeout=10)
        self.loop.call_soon_threadsafe(self.loop.stop)
        self.thread.join(timeout=5)


def ocr(path, rect=None):
    image = Image.open(path)
    left, top, right, bottom = rect or (0, 0, image.width, image.height)
    crop = path.with_name(path.stem + f'-ocr-{left}-{top}.png')
    image.crop((left, top, right, bottom)).resize(((right-left)*3, (bottom-top)*3)).save(crop)
    raw = ink.run(['tesseract', str(crop), 'stdout', '--psm', '11', 'tsv']).stdout
    crop.with_suffix('.tsv').write_text(raw)
    words = []
    for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
        if row['text'].strip():
            words.append(dict(text=row['text'].lower(),
                              x=left+(int(row['left'])+int(row['width'])/2)/3,
                              y=top+(int(row['top'])+int(row['height'])/2)/3))
    text = ' '.join(w['text'] for w in words)
    crop.with_suffix('.txt').write_text(text)
    return words, text


def screen(probe, wid, name):
    ink.run(['xdotool', 'mousemove', '1250', '850'], env=probe.env)
    time.sleep(.15)
    shot = probe.shot(wid, name)
    assert Image.open(shot).size == (1280, 900)
    return shot


def point(words, needle):
    matches = [w for w in words if w['text'].strip('.,:;') == needle]
    assert matches, f'{needle} absent: {words}'
    word = matches[0]
    return word['x'], word['y']


def type_into(probe, pos, text):
    fields.click(probe, pos)
    ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=probe.env)
    ink.run(['xdotool', 'type', '--clearmodifiers', '--delay', '1', text], env=probe.env)


def field_text(shot, pos, left=66, right=275):
    y = round(pos[1])
    # Keep the GTK outline out of single-line OCR: it can turn '/' into 'f'.
    crop = shot.with_name(shot.stem + f'-field-{left}-{y}.png')
    inkline = ImageOps.autocontrast(Image.open(shot).crop((left, y-11, right, y+11)).convert('L'))
    if inkline.getpixel((0, 0)) < 128:
        inkline = ImageOps.invert(inkline)
    ImageOps.expand(inkline.resize((inkline.width*4, inkline.height*4)),
                    border=20, fill=255).save(crop)
    raw = ink.run(['tesseract', str(crop), 'stdout', '--psm', '7', 'tsv']).stdout
    crop.with_suffix('.tsv').write_text(raw)
    words = csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE)
    text = ' '.join(word['text'].strip().lower() for word in words if word['text'].strip())
    crop.with_suffix('.txt').write_text(text)
    return text


def start_point(shot, draft):
    # GTK's grey primary button confuses raw OCR. Extract its bright lettering
    # without its outline, then click the recognised word's actual bounds.
    left, top, right = 94, round(draft[1])+28, 128
    scale, border = 4, 20
    button = shot.with_name(shot.stem + '-start-label.png')
    mask = Image.open(shot).crop((left, top, right, top+25)).convert('L')
    # Both themes use bright glyphs, but white-theme text is dimmer. Derive the
    # split from this crop's button fill and highlight instead of a fixed 210.
    threshold = (ImageStat.Stat(mask).median[0] + mask.getextrema()[1]) / 2
    mask = mask.point(lambda value: 0 if value > threshold else 255)
    ImageOps.expand(mask.resize((mask.width*scale, mask.height*scale)),
                    border=border, fill=255).save(button)
    raw = ink.run(['tesseract', str(button), 'stdout', '--psm', '7', 'tsv']).stdout
    button.with_suffix('.tsv').write_text(raw)
    words = list(csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE))
    matches = [word for word in words if word['text'].strip().lower() == 'start']
    assert len(matches) == 1, (button, [word['text'] for word in words])
    word = matches[0]
    pos = (left+(int(word['left'])+int(word['width'])/2-border)/scale,
           top+(int(word['top'])+int(word['height'])/2-border)/scale)
    print(f'{shot.stem} START_OCR={word["text"]} POSITION={pos} THRESHOLD={threshold}', flush=True)
    return pos


def assert_draft(shot, where, draft, expected_where=WHERE, expected_draft=FIRST):
    actual = {'where': field_text(shot, where), 'draft': field_text(shot, draft)}
    assert expected_where in actual['where'], (shot, actual)
    assert expected_draft.lower() in actual['draft'], (shot, actual)
    return actual


def assert_new_form(shot):
    # Check page identity before reusing field coordinates or typing into an
    # unknown Tab target. Search/Settings navigation invalidates these points.
    _, heading = ocr(shot, (45, 345, 345, 395))
    assert 'new conversation' in heading, (shot, 'new form disappeared', heading)


def blocked_edits(probe, wid, ready, where, draft, steps):
    # Establish and prove focus in an enabled, harmless text field. A click on
    # a disabled field must leave it here, rather than silently focusing Settings.
    words, _ = ocr(ready, (45, 260, 250, 310))
    search = point(words, 'search')
    # Separate the caret from the last glyph; otherwise OCR reads the touching
    # "r|" as "l]". Spaces affect only the harmless focus marker.
    type_into(probe, search, 'Focus anchor  ')
    anchored = screen(probe, wid, 'focus-anchor')
    assert 'focus anchor' in field_text(anchored, search, 52, 245)
    assert_draft(anchored, where, draft)
    for name, pos, value in [('where', where, MOVED), ('draft', draft, EDIT)]:
        type_into(probe, pos, value + '  ')
        shot = screen(probe, wid, 'mouse-edit-' + name)
        actual = assert_draft(shot, where, draft)
        retained = field_text(shot, search, 52, 245)
        assert value.lower() in retained, (shot, 'focus anchor lost', retained)
        steps.append({'step': shot.stem, 'fields': actual, 'focused_search': retained})

    # Walk Tab order from the proven search focus to the next enabled entry
    # (hub URL). Capture each step, and use only non-activating edit keys: Enter
    # on an unknown button used to open Settings and invalidate the old crops.
    words, _ = ocr(ready, (438, 254, 1000, 300))
    # OCR can join the scheme's slashes as "l/". Identify the unique hostname
    # inside the URL-entry crop; its measured bounds still determine the point.
    matches = [word for word in words if word['text'].endswith('hub.example.com')]
    assert len(matches) == 1, (ready, 'hub URL entry absent or ambiguous', words)
    hub = matches[0]['x'], matches[0]['y']
    reached_hub = False
    for index in range(1, 7):
        ink.run(['xdotool', 'key', '--clearmodifiers', 'Tab'], env=probe.env)
        focused = screen(probe, wid, f'tab-{index}-focus')
        assert_new_form(focused)
        steps.append({'step': focused.stem, 'new_form_visible': True})
        ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=probe.env)
        # xdotool types key events: a space activates a focused GTK button.
        # Dots separate the caret without activating Search during traversal.
        ink.run(['xdotool', 'type', '--clearmodifiers', 'keyprobe...'], env=probe.env)
        shot = screen(probe, wid, f'tab-{index}-edit')
        assert_new_form(shot)
        actual = assert_draft(shot, where, draft)
        hub_text = field_text(shot, hub, 445, 800)
        steps.append({'step': shot.stem, 'fields': actual, 'hub_url': hub_text})
        print(f'{probe.label} TAB_STEP={index} FIELDS={actual} HUB_URL={hub_text!r}', flush=True)
        if 'keyprobe' in hub_text:
            reached_hub = True
            break
    assert reached_hub, 'Tab never reached the enabled hub URL after the disabled form'
    print(f'{probe.label} FOCUS_RETAINED_ON_SEARCH=PASS TAB_SKIPS_DISABLED_FIELDS={index}', flush=True)


def capture(args, phase, binary, theme, outcome):
    service = Fixture(outcome)
    p = ink.Probe(args.output, f'{phase}-{theme}-{outcome}', binary)
    for key in list(p.env):
        if key.startswith('ROOST_'):
            p.env.pop(key)
    cfg = p.write_settings(theme)
    doc = json.loads(cfg.read_text())
    doc.update(hermes={'url': f'http://127.0.0.1:{service.port}', 'token': ''},
               hub={'url': '', 'token': ''})
    cfg.write_text(json.dumps(doc))
    p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent-herdr.sock'), DISPLAY=column.free_display())
    measurement = {'phase': phase, 'theme': theme, 'outcome': outcome, 'passed': False}
    try:
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1000x24'], 'xvfb')
        time.sleep(1)
        p.start(['openbox'], 'openbox')
        time.sleep(.5)
        process = p.start([str(binary)], 'window')
        wid = p.wait_window(process, args.output/(p.label+'-window.log'))
        empty = screen(p, wid, 'empty')
        # Exclude the help sentence's "directory" and the herdr error below.
        words, _ = ocr(empty, (45, 440, 340, 545))
        where, draft = point(words, 'directory'), point(words, 'message')
        type_into(p, where, WHERE)
        type_into(p, draft, FIRST)
        # Remove field focus so the visual comparison excludes a caret/selection.
        fields.click(p, (600, 275))
        ready = screen(p, wid, 'ready')
        start = start_point(ready, draft)
        assert WHERE in field_text(ready, where)
        assert FIRST.lower() in field_text(ready, draft)
        fields.click(p, start)
        assert service.entered.wait(4), 'create did not reach WebSocket fixture'
        pending = screen(p, wid, 'pending')
        changed = {}
        for name, pos in [('where', where), ('draft', draft)]:
            y = round(pos[1])
            rect = (30, y-12, 250, y+12)
            diff = ImageChops.difference(Image.open(ready).crop(rect), Image.open(pending).crop(rect))
            changed[name] = sum(pixel != (0, 0, 0) for pixel in diff.convert('RGB').getdata())
        measurement['input_changed_pixels'] = changed
        if phase == 'after':
            measurement['focus_steps'] = []
            blocked_edits(p, wid, ready, where, draft, measurement['focus_steps'])
        else:
            type_into(p, where, MOVED)
            type_into(p, draft, EDIT)
        # Repeated Start clicks must not issue another create. No Return is
        # sent to an unverified focus target after clicking disabled controls.
        fields.click(p, start)
        fields.click(p, start)
        attempted = screen(p, wid, 'attempted-edit')
        expected_where, expected_draft = (MOVED, EDIT) if phase == 'before' else (WHERE, FIRST)
        measurement['attempted_fields'] = assert_draft(attempted, where, draft, expected_where, expected_draft)
        pending_creates = [f for f in service.frames if f['method'] == 'session.create']
        assert len(pending_creates) == 1, pending_creates
        if phase == 'after':
            assert all(value > 0 for value in changed.values()), changed
        print(f'{p.label} INPUT_CHANGED_PIXELS={changed} PENDING_EDITS={"BLOCKED" if phase == "after" else "REPRODUCED"}', flush=True)
        service.release.set()
        time.sleep(1)
        completed = screen(p, wid, 'completed')
        if outcome == 'failure':
            # Whole-sidebar OCR drops this small red status beside Start.
            # Read its own line with the same contrast normalization as fields.
            status = field_text(completed, (150, draft[1]+50), 145, 335)
            measurement['failure_status'] = status
            assert 'fixture refused creation' in status, (completed, status)
            assert WHERE in field_text(completed, where)
            assert FIRST.lower() in field_text(completed, draft)
            type_into(p, where, MOVED)
            type_into(p, draft, EDIT)
            edited = screen(p, wid, 'editing-restored')
            measurement['restored_fields'] = assert_draft(edited, where, draft, MOVED, EDIT)
            print(f'{p.label} FAILURE_DRAFT_PRESERVED_AND_EDITING_RESTORED=PASS', flush=True)
        else:
            _, transcript = ocr(completed, (390, 40, 1280, 900))
            assert 'fixture reply complete' in transcript, transcript
            assert f'/api/sessions/{STORED}/messages' in service.reads, service.reads
            if phase == 'after':
                assert FIRST.lower() in transcript and EDIT.lower() not in transcript, transcript
            print(f'{p.label} OPENED_SESSION={STORED}', flush=True)
        creates = [f for f in service.frames if f['method'] == 'session.create']
        prompts = [f for f in service.frames if f['method'] == 'prompt.submit']
        assert '/api/sessions/search' not in service.reads, service.reads
        assert len(creates) == 1 and creates[0]['params']['cwd'] == WHERE, creates
        if outcome == 'success':
            assert len(prompts) == 1 and prompts[0]['params'] == {'session_id': RUNTIME, 'text': FIRST}, prompts
        else:
            assert not prompts, prompts
        print(f'{p.label} CREATE_REQUESTS={len(creates)} PROMPT_REQUESTS={len(prompts)}', flush=True)
        measurement.update(passed=True, create_requests=len(creates), prompt_requests=len(prompts))
    finally:
        service.release.set()
        p.stop()
        service.stop()
        (args.output/(p.label+'-requests.json')).write_text(json.dumps(
            {'frames': service.frames, 'reads': service.reads}, indent=2))
        (args.output/(p.label+'-measurements.json')).write_text(json.dumps(measurement, indent=2))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--before', type=Path)
    parser.add_argument('--after-only', action='store_true',
                        help='reuse recorded baseline; run only the four modified-build cases')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    if not args.after_only and args.before is None:
        parser.error('--before is required unless --after-only is set')
    args.output.mkdir(parents=True, exist_ok=True)
    phases = [('after', args.binary)] if args.after_only else [('before', args.before), ('after', args.binary)]
    for phase, binary in phases:
        for theme in ('black', 'white'):
            for outcome in (('success',) if phase == 'before' else ('success', 'failure')):
                capture(args, phase, binary.resolve(), theme, outcome)
        print(f'DESKTOP_LOCAL_NEWCHAT_PENDING_{phase.upper()}=PASS', flush=True)


if __name__ == '__main__':
    main()
