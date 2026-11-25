#!/usr/bin/env python3
"""V44: local creation ownership across settings and connection changes in real GTK windows.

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


class SwitchingFixture(Fixture):
    def __init__(self, name):
        self.name, self.token, self.mode = name, 'fixture-'+name, 'complete'
        self.disconnected, self.credentials = False, []
        super().__init__('success')
    async def websocket(self, request):
        self.credentials.append(request.query.get('token') == self.token)
        if not self.credentials[-1]: return web.json_response({}, status=401)
        ws = web.WebSocketResponse(); await ws.prepare(request)
        await ws.send_json(dict(jsonrpc='2.0', method='gateway.ready', params={}))
        try:
            async for message in ws:
                if message.type != web.WSMsgType.TEXT: continue
                frame = json.loads(message.data); self.frames.append(frame); method = frame.get('method')
                reply = dict(jsonrpc='2.0', id=frame['id'], result={})
                if method == 'session.create':
                    self.entered.set()
                    if not await asyncio.to_thread(self.release.wait, 90): raise TimeoutError('creation gate')
                    if self.mode == 'refuse': reply = dict(jsonrpc='2.0', id=frame['id'], error=dict(code=-32000, message='CREATE_REFUSED'))
                    else: self.created = True; reply['result'] = dict(session_id=RUNTIME, stored_session_id=STORED)
                if method == 'session.resume': reply['result'] = dict(session_id=RUNTIME)
                await ws.send_json(reply)
                if method == 'prompt.submit':
                    await ws.send_json(dict(jsonrpc='2.0', method='event', params=dict(type='turn.failed' if self.mode == 'fail' else 'message.complete', payload=dict(message='TURN_REFUSED'))))
        except (ConnectionResetError, RuntimeError): self.disconnected = True
        return ws
    async def get(self, request):
        self.credentials.append(request.headers.get('X-Hermes-Session-Token') == self.token)
        if not self.credentials[-1]: return web.json_response({}, status=401)
        self.reads.append(request.path)
        if request.path == '/api/sessions':
            return web.json_response(dict(sessions=[dict(id=STORED, title='Chat '+self.name, message_count=2)], total=1))
        if request.path.endswith('/messages'):
            return web.json_response(dict(messages=[dict(id=1, role='user', content='TRANSCRIPT_'+self.name)]))
        return web.json_response({}, status=404)


def capture(args, phase, binary, theme):
    native = import_module('desktop-settings-probe')
    import re
    a, b = SwitchingFixture('A'), SwitchingFixture('B')
    p = ink.Probe(args.output, phase+'-'+theme, binary); result = dict(phase=phase, theme=theme, passed=False)
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'): p.env.pop(key)
        cfg = p.write_settings(theme); doc = json.loads(cfg.read_text())
        doc.update(hermes=dict(url=f'http://127.0.0.1:{a.port}', token=a.token, auth='token'), hub=dict(url='', token=''))
        cfg.write_text(json.dumps(doc)); commands = args.output/(p.label+'-commands'); commands.mkdir()
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display(), ASUKA_COMMANDS=str(commands.resolve()), ASUKA_DUMP='1')
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1700x24'], 'xvfb'); time.sleep(1)
        p.start(['openbox'], 'openbox'); time.sleep(.5)
        proc = p.start([str(binary)], 'window'); wid = p.wait_window(proc, args.output/(p.label+'-window.log'))
        ink.run(['xdotool', 'windowsize', wid, '1280', '1600'], env=p.env); time.sleep(.4)
        p.test_label, p.expected_fields, tree = 'Settings', [], ''
        def snap(name, expected=None):
            nonlocal tree
            p.expected_fields = expected or []; state, tree = native.native_frame(p, name)
            assert not expected or len(state['draft_matches']) == len(expected) and all(state['draft_matches']), (name, state)
            return tree
        snap('boot'); w, h = map(int, re.search(r'\[0,0 (\d+)x(\d+)\]', tree).groups())
        sw, sh = Image.open(p.shot(wid, 'boot')).size; p.offset = ((sw-w)//2, sh-h-(sw-w)//2)
        def click(label):
            x, y, r, bottom = native.native_rect(p, tree, label); fields.click(p, ((x+r)//2, (y+bottom)//2))
        def edit(index, text):
            click(('TextField', index)); ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
            ink.run(['xdotool', 'type', '--clearmodifiers', '--delay', '1', text] if text else ['xdotool', 'key', 'BackSpace'], env=p.env); snap('edited')
        def switch(service):
            click('Settings'); p.test_label = 'Save'; snap('settings'); edit(2, f'http://127.0.0.1:{service.port}'); edit(3, service.token)
            click('Save'); snap('saved'); click('Done'); p.test_label = 'Settings'; snap('switched-'+service.name)
        def count(service, method): return sum(f.get('method') == method for f in service.frames)
        def reads(service): return sum(path.endswith('/messages') for path in service.reads)
        edit(1, WHERE); edit(2, FIRST); click('Start'); snap('pending'); assert a.entered.wait(5)
        switch(b); click('Chat B'); snap('b-open'); edit(tree.count('TextField ')-1, 'B_DRAFT')
        a.release.set(); time.sleep(.5); snap('a-finished-in-b', ['', '', '', '', 'B_DRAFT'])
        assert 'TRANSCRIPT_B' in tree and 'TRANSCRIPT_A' not in tree
        if phase == 'before':
            assert count(a, 'prompt.submit') == 0
            switch(a); snap('lost-draft', ['', '', ''])
            result.update(passed=True, interrupted_creation=True, lost_draft=True); return result
        assert count(a, 'session.create') == count(a, 'prompt.submit') == 1 and not a.disconnected
        assert not count(b, 'session.create') and not count(b, 'prompt.submit') and reads(a) == 0
        switch(a); assert 'Open created conversation' in tree and reads(a) == 0
        click('Open created conversation'); snap('a-explicit-open'); assert 'TRANSCRIPT_A' in tree and FIRST in tree
        assert reads(a) >= 1
        for mode in ('refuse', 'fail'):
            a.mode = mode; a.entered.clear(); a.release.clear(); before = count(a, 'session.create')
            edit(2, 'RECOVER_'+mode); click('Start'); snap(mode+'-pending'); assert a.entered.wait(5)
            switch(b); click('Chat B'); snap(mode+'-b'); edit(tree.count('TextField ')-1, 'B_'+mode)
            a.release.set(); time.sleep(.5); snap(mode+'-finished-in-b', ['', '', '', '', 'B_'+mode])
            assert 'REFUSED' not in tree and 'TRANSCRIPT_B' in tree
            switch(a); assert ('CREATE_REFUSED' if mode == 'refuse' else 'TURN_REFUSED') in tree
            if mode == 'refuse':
                snap('creation-failure-draft', ['', WHERE, 'RECOVER_refuse']); a.mode = 'complete'; click('Start'); snap('explicit-create-retry')
                assert count(a, 'session.create') == before+2 and 'TRANSCRIPT_A' in tree
            else:
                assert count(a, 'session.create') == before+1; click('Open created conversation')
                snap('first-turn-failure-draft', ['', WHERE, '', '', 'RECOVER_fail'])
                a.mode = 'complete'; click('Send'); snap('explicit-resume')
                assert count(a, 'session.create') == before+1 and count(a, 'session.resume') == 1
        assert all(all(service.credentials) for service in (a, b))
        assert not a.disconnected and not count(b, 'session.create') and not count(b, 'prompt.submit')
        creates = [f for f in a.frames if f.get('method') == 'session.create']
        prompts = [f for f in a.frames if f.get('method') == 'prompt.submit']
        assert all(f['params']['cwd'] == WHERE for f in creates)
        assert [f['params']['text'] for f in prompts] == [FIRST, 'RECOVER_refuse', 'RECOVER_fail', 'RECOVER_fail']
        result.update(passed=True, create_count=len(creates), prompt_count=len(prompts), resumed=1, source_snapshot=True, explicit_result=True, failure_recovery=True, b_draft_preserved=True)
        return result
    finally:
        p.stop()
        for service in (a, b):
            service.stop()
            (args.output/(p.label+'-'+service.name+'-requests.json')).write_text(json.dumps(dict(frames=service.frames, reads=service.reads, credentials_match=service.credentials, disconnected=service.disconnected), indent=2))
        (args.output/(p.label+'-measurements.json')).write_text(json.dumps(result, indent=2))
        print('CASE='+p.label+' '+json.dumps(result), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True); parser.add_argument('--before', type=Path)
    parser.add_argument('--after-only', action='store_true'); parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args(); args.output.mkdir(parents=True, exist_ok=False); rows = []
    try:
        for phase, binary in ([('after', args.binary)] if args.after_only else [('before', args.before), ('after', args.binary)]):
            if phase == 'after':
                manifest = binary.resolve().parents[2]/'build.json'; deadline = time.monotonic()+660
                while not (manifest.exists() and json.loads(manifest.read_text()).get('status') == 'passed'):
                    assert time.monotonic() < deadline, 'after build missing'; time.sleep(.5)
            for theme in ('black', 'white'): rows.append(capture(args, phase, binary.resolve(), theme))
        print('DESKTOP_LOCAL_NEWCHAT_OWNERSHIP=PASS', flush=True)
    finally: (args.output/'summary.json').write_text(json.dumps(rows, indent=2))


if __name__ == '__main__': main()
