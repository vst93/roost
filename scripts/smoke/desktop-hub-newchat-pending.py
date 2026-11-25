#!/usr/bin/env python3
"""V46: hub creation ownership in real GTK windows with isolated HTTP fixtures.

The ownership matrix uses loopback HTTP fixtures and native GTK snapshots.
Legacy fakehub helpers remain available to the separate channel-locking probe.
All settings, windows and credential-redacted request ledgers are isolated.
"""
import argparse
import asyncio
import http.client
from importlib import import_module
import json
from pathlib import Path
import threading
import time

from aiohttp import ClientError, ClientSession, ClientTimeout, web
from PIL import Image, ImageChops, ImageOps

local = import_module('desktop-local-newchat-pending')
ink, column, fields = local.ink, local.column, local.fields
screen, ocr, point = local.screen, local.ocr, local.point
type_into, field_text, assert_draft = local.type_into, local.field_text, local.assert_draft
FIRST, WHERE, EDIT, MOVED = local.FIRST, local.WHERE, local.EDIT, local.MOVED


def fixture_state(port):
    connection = http.client.HTTPConnection('127.0.0.1', port, timeout=3)
    try:
        connection.request('GET', '/__fake/state')
        response = connection.getresponse()
        assert response.status == 200, response.status
        return json.loads(response.read())
    finally:
        connection.close()


class Gate:
    def __init__(self, port, outcome):
        self.upstream, self.outcome = port, outcome
        self.requests = []
        self.closing = False
        self.entered, self.release, self.ready = (threading.Event() for _ in range(3))
        self.loop = asyncio.new_event_loop()
        self.thread = threading.Thread(target=self.serve, daemon=True)
        self.thread.start()
        assert self.ready.wait(5), 'gate did not start'

    def serve(self):
        asyncio.set_event_loop(self.loop)
        app = web.Application()
        app.router.add_route('*', '/{path:.*}', self.forward)
        self.runner = web.AppRunner(app, shutdown_timeout=1)

        async def start():
            self.client = ClientSession(timeout=ClientTimeout(total=180), trust_env=False)
            await self.runner.setup()
            site = web.TCPSite(self.runner, '127.0.0.1', 0)
            await site.start()
            self.port = site._server.sockets[0].getsockname()[1]
            self.ready.set()

        self.loop.run_until_complete(start())
        self.loop.run_forever()
        self.loop.close()

    async def forward(self, request):
        body = await request.read()
        entry = dict(method=request.method, path=request.path, query=request.query_string)
        if body:
            entry['body'] = json.loads(body)
        self.requests.append(entry)
        creating = request.method == 'POST' and request.path == '/api/v1/agents/fake/sessions'
        if creating:
            self.entered.set()
            if not await asyncio.to_thread(self.release.wait, 90):
                return web.json_response({'error': 'fixture gate timed out'}, status=504)
            if self.outcome == 'failure':
                entry['status'] = 503
                return web.json_response({'error': 'unavailable'}, status=503)
        url = f'http://127.0.0.1:{self.upstream}{request.rel_url}'
        headers = {key: request.headers[key] for key in ('Authorization', 'Content-Type')
                   if key in request.headers}
        async with self.client.request(request.method, url, data=body, headers=headers) as upstream:
            entry['status'] = upstream.status
            content_type = upstream.headers.get('Content-Type', 'application/json')
            if 'text/event-stream' in content_type:
                response = web.StreamResponse(status=upstream.status, headers={'Content-Type': content_type})
                await response.prepare(request)
                try:
                    async for chunk in upstream.content.iter_any():
                        await response.write(chunk)
                except (ConnectionError, asyncio.CancelledError):
                    pass
                except ClientError:
                    if not self.closing:
                        raise
                return response
            data = await upstream.read()
            if creating:
                entry['response'] = json.loads(data)
            return web.Response(status=upstream.status, body=data, headers={'Content-Type': content_type})

    def stop(self):
        self.release.set()

        async def close():
            await self.client.close()
            await self.runner.cleanup()

        asyncio.run_coroutine_threadsafe(close(), self.loop).result(timeout=8)
        self.loop.call_soon_threadsafe(self.loop.stop)
        self.thread.join(timeout=5)


def assert_form(shot, draft):
    # Measured hub form heading is ~149px above the first-message baseline.
    _, heading = ocr(shot, (55, round(draft[1])-180, 340, round(draft[1])-125))
    assert 'new conversation' in heading, (shot, 'new form disappeared', heading)


def status_text(shot, draft):
    # Hub failure status wraps below Start. Isolate its red glyphs from the
    # neutral glass gradient, which otherwise hides the last lines from OCR
    # on the white theme. Keep the entire message in both themes.
    top = round(draft[1]) + 74
    red, green, blue = Image.open(shot).crop((55, top, 345, top+60)).convert('RGB').split()
    crop = ImageOps.invert(ImageOps.autocontrast(ImageChops.subtract(red, ImageChops.lighter(green, blue))))
    path = shot.with_name(shot.stem + '-status.png')
    ImageOps.expand(crop.resize((crop.width*4, crop.height*4)), border=20, fill=255).save(path)
    text = ink.run(['tesseract', str(path), 'stdout', '--psm', '6']).stdout.lower()
    path.with_suffix('.txt').write_text(text)
    return text


def capture(args, phase, binary, theme):
    native = import_module('desktop-settings-probe')
    import re
    a, b = native.Fixture('200', title='Hub A'), native.Fixture('200', title='Hub B')
    for name, service in (('A', a), ('B', b)):
        service.creation, service.token = True, 'isolated-hub-'+name
    p = ink.Probe(args.output, phase+'-'+theme, binary); result = dict(phase=phase, theme=theme, passed=False)
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'): p.env.pop(key)
        p.port, p.token = a.port, a.token
        cfg = p.write_settings(theme); doc = json.loads(cfg.read_text()); doc['hermes'] = dict(url='', token=''); cfg.write_text(json.dumps(doc))
        commands = args.output/(p.label+'-commands'); commands.mkdir()
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display(), ASUKA_COMMANDS=str(commands.resolve()), ASUKA_DUMP='1')
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1700x24', '-nolisten', 'tcp'], 'xvfb'); time.sleep(1)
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
            click('Settings'); p.test_label = 'Save'; snap('settings'); edit(0, f'http://127.0.0.1:{service.port}'); edit(1, service.token)
            click('Save'); snap('saved'); click('Done'); p.test_label = 'Settings'; snap('switched-'+service.title)
        def writes(service): return [r for r in service.requests if r.get('method') == 'POST']
        def reads(service): return [r for r in service.requests if r['path'].endswith('/transcript')]
        def start(text):
            a.write_gate = (threading.Event(), threading.Event()); edit(1, WHERE); edit(2, text)
            click('Start'); click('Start'); snap('pending'); assert a.write_gate[0].wait(5)
        start(FIRST); switch(b); click('Hub B'); snap('b-open'); edit(tree.count('TextField ')-1, 'B_DRAFT')
        a.write_gate[1].set(); time.sleep(.5); snap('a-finished-in-b', ['', '', '', '', 'B_DRAFT'])
        assert 'Hub B transcript' in tree and 'Hub A transcript' not in tree and len(writes(a)) == 1 and not writes(b)
        if phase == 'before':
            switch(a); snap('lost-draft', ['', '', '']); assert 'Open created conversation' not in tree
            result.update(passed=True, lost_result=True, lost_draft=True); return result
        assert not reads(a) and not writes(a)[0].get('disconnected')
        switch(a); assert 'Open created conversation' in tree and not reads(a)
        click('Open created conversation'); snap('explicit-open'); assert 'Hub A transcript' in tree and FIRST in tree
        # Searching removes the form too. Finish behind results, then explicitly reopen.
        start('SEARCH_CREATE'); edit(0, 'needle'); click('Search'); snap('searching'); assert 'New conversation' not in tree
        a.write_gate[1].set(); time.sleep(.5); snap('search-finished'); assert 'Open created conversation' not in tree
        click('Clear search'); snap('search-return'); assert 'Open created conversation' in tree
        click('Open created conversation'); snap('search-open'); assert 'SEARCH_CREATE' in tree
        for status in (503, 0):
            a.create_status = status; before = len(writes(a)); message = 'RECOVER_'+str(status)
            start(message); switch(b); click('Hub B'); snap('failure-b'); edit(tree.count('TextField ')-1, 'B_'+str(status))
            a.write_gate[1].set(); time.sleep(.5); snap('failure-hidden', ['', '', '', '', 'B_'+str(status)])
            assert 'CREATE_REFUSED' not in tree and 'Hub B transcript' in tree and len(writes(a)) == before+1
            switch(a); snap('failure-'+str(status), ['', WHERE, message])
            assert ('CREATE_REFUSED' if status else 'The hub refused to start a conversation:') in tree
            a.create_status = 201; click('Start'); snap('retry-'+str(status))
            assert len(writes(a)) == before+2 and 'Hub A transcript' in tree
        assert not writes(b) and all(r['credential_matches'] for service in (a, b) for r in service.requests)
        assert all(r['path'].split('?')[0] == '/api/v1/agents/fake/sessions' and r['cwd'] == WHERE for r in writes(a))
        assert [r['text'] for r in writes(a)] == [FIRST, 'SEARCH_CREATE', 'RECOVER_503', 'RECOVER_503', 'RECOVER_0', 'RECOVER_0']
        assert all('/agents/fake/' in r['path'] for r in reads(a))
        result.update(passed=True, creates=len(writes(a)), b_writes=0, credentials_match=True, search_survived=True, explicit_result=True, failure_recovery=True)
        return result
    finally:
        for service in (a, b):
            if service.write_gate: service.write_gate[1].set()
        p.stop()
        for service in (a, b):
            service.stop(); (args.output/(p.label+'-'+service.title+'-requests.json')).write_text(json.dumps(service.requests, indent=2))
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
        print('DESKTOP_HUB_NEWCHAT_OWNERSHIP=PASS', flush=True)
    finally: (args.output/'summary.json').write_text(json.dumps(rows, indent=2))


if __name__ == '__main__': main()
