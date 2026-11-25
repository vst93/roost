#!/usr/bin/env python3
"""Search ownership in GTK: settings, same-id sources, Clear and explicit retry.

Replaces the old OCR/disabled-Clear probe: Clear now invalidates pending reads.
Eight-case matrix: hub black/local white controls, four afters, two row answers.
"""
import argparse
from importlib import import_module
import json
from pathlib import Path
import re
import threading
import time
from PIL import Image

native = import_module('desktop-settings-probe')
ink, column, fields, local = native.ink, native.column, native.fields, native.local


class Service(local.Fixture):
    def __init__(self, title):
        self.title, self.token, self.requests = title, 'isolated-search-'+title.replace(' ', '-'), []
        self.gate, self.status, self.read_status = None, 200, 200
        super().__init__('success')

    async def get(self, request):
        path, q = request.path, request.query.get('q', '')
        matched = request.headers.get('Authorization') == 'Bearer '+self.token if path.startswith('/api/v1/') else request.headers.get('X-Hermes-Session-Token') == self.token
        entry = dict(path=path, query=q, agent=request.query.get('agent'), credential_matches=matched)
        self.requests.append(entry); status, body = 200, {}
        if path.endswith('/search'):
            status = self.status
            if self.gate: self.gate[0].set(); await local.asyncio.to_thread(self.gate[1].wait, 30)
            hit = dict(session_id=local.STORED, title=self.title, snippet=self.title+' snippet '+q, message_count=2, message_id=1, role='assistant')
            body = dict(results=[] if q == 'empty' else [hit]) if path == '/api/sessions/search' else dict(hits=[] if q == 'empty' else [hit])
        elif path.endswith('/agents'):
            body = dict(agents=[dict(name='fake', primary=True, search=True, send=True)])
        elif path.endswith('/sessions'):
            row = dict(id=local.STORED, agent='fake', title=self.title, cwd='/tmp', message_count=2, status='idle')
            body = dict(sessions=[row], count=1, total=1)
        elif path.endswith('/messages') or path.endswith('/transcript'):
            status = self.read_status
            body = dict(messages=[dict(id=1, role='user', content=self.title+' transcript')], events=[dict(id=1, role='user', type='user_message', text=self.title+' transcript')])
        elif path.endswith('/approvals'): body = dict(approvals=[])
        else: status = 404
        if not matched: status = 401
        entry['status'] = status
        return local.web.json_response(body if status == 200 else dict(error='search refused'), status=status)


def capture(args, phase, binary, theme, source):
    a, b = Service('Service A'), Service('Service B')
    p = ink.Probe(args.output, phase+'-'+theme+'-'+source, binary)
    result = dict(phase=phase, theme=theme, source=source, passed=False)
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'): p.env.pop(key)
        p.port, p.token = a.port, a.token
        cfg = p.write_settings(theme); doc = json.loads(cfg.read_text())
        doc['hermes'] = dict(url=f'http://127.0.0.1:{a.port}' if source == 'local' else '', token=a.token, auth='token')
        if source == 'local': doc['hub'] = dict(url='', token='')
        cfg.write_text(json.dumps(doc)); commands = args.output/(p.label+'-commands'); commands.mkdir()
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
        def switch(service, token=None):
            click('Settings'); p.test_label = 'Save'; snap('settings'); i = 2 if source == 'local' else 0
            edit(i, f'http://127.0.0.1:{service.port}'); edit(i+1, service.token if token is None else token)
            click('Save'); snap('saved'); click('Done'); p.test_label = 'Settings'; snap('switched')
        def searches(service): return [r for r in service.requests if r['path'].endswith('/search')]
        def reads(service): return [r for r in service.requests if r['path'].endswith(('/messages', '/transcript'))]
        def start(q, held=False):
            a.gate = (threading.Event(), threading.Event()) if held else None
            edit(0, q); click('Search')
            if held: assert a.gate[0].wait(5)
            snap('searching')
        start('  origin  ', True); switch(b); edit(0, 'B draft'); a.gate[1].set(); time.sleep(.3)
        snap('late-in-b', ['B draft']); assert 'Service A snippet' not in tree and not reads(b) and not searches(b)
        switch(a)
        if phase == 'before':
            snap('lost-query', ['']); assert 'Service A snippet' not in tree
            result.update(passed=True, lost_query=True); return result
        snap('restored', ['origin']); assert 'Service A snippet origin' in tree and not reads(a)
        click('Service A'); snap('opened'); assert 'Service A transcript' in tree and len(reads(a)) == 1
        # Same URL, changed credentials must not inherit results or silently open.
        switch(a, a.token+'-other'); snap('changed-token'); assert 'Service A snippet' not in tree and len(reads(a)) == 1
        switch(a); snap('restored-token', ['origin'])
        start('discard', True); click('Clear search'); snap('cleared', ['']); a.gate[1].set(); time.sleep(.3)
        snap('late-cleared', ['']); assert 'Service A snippet discard' not in tree
        a.gate = None
        for status in (401, 503):
            a.status = status; start('recover'); n = len(searches(a)); assert 'Search could not run' in tree
            switch(b); snap('other-clean', ['B draft']); assert 'Search could not run' not in tree
            switch(a); snap('failure-restored', ['recover']); assert len(searches(a)) == n
            a.status = 200; click('Search'); snap('retry'); assert len(searches(a)) == n+1 and 'Service A snippet recover' in tree
        start('empty'); assert 'No message matched' in tree or 'Nothing in this service' in tree
        start('open failure'); a.read_status = 503; click('Service A'); snap('open-failed'); assert 'Service A snippet open failure' in tree and reads(a)[-1]['status'] == 503
        a.read_status = 200; switch(b); switch(a); click('Service A'); snap('open-recovered'); assert 'Service A transcript' in tree
        assert all(r['credential_matches'] for s in (a, b) for r in searches(s))
        assert all('/agents/fake/' in r['path'] for r in searches(a)) if source == 'hub' else True
        assert searches(a)[0]['query'] == 'origin' and not reads(b) and not searches(b)
        result.update(passed=True, searches=len(searches(a)), credentials_match=True, b_requests=0, clear_invalidates=True, retry_explicit=True)
        return result
    finally:
        if a.gate: a.gate[1].set()
        p.stop()
        for s in (a, b): s.stop(); (args.output/(p.label+'-'+s.title+'-requests.json')).write_text(json.dumps(s.requests, indent=2))
        (args.output/(p.label+'-measurements.json')).write_text(json.dumps(result, indent=2))
        print('CASE='+p.label+' '+json.dumps(result), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True); parser.add_argument('--before', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True); parser.add_argument('--after-only', action='store_true')
    args = parser.parse_args(); args.output.mkdir(parents=True, exist_ok=False); rows = []
    try:
        if not args.after_only:
            for theme, source in [('black', 'hub'), ('white', 'local')]: rows.append(capture(args, 'before', args.before, theme, source))
        manifest = args.binary.parents[2]/'build.json'
        deadline = time.monotonic()+360
        while not manifest.is_file() or json.loads(manifest.read_text()).get('status') != 'passed':
            assert time.monotonic() < deadline, 'after build missing'; time.sleep(.5)
        for theme in ('black', 'white'):
            for source in ('hub', 'local'): rows.append(capture(args, 'after', args.binary, theme, source))
        print('DESKTOP_SEARCH_OWNERSHIP=PASS', flush=True)
    finally: (args.output/'summary.json').write_text(json.dumps(rows, indent=2))


if __name__ == '__main__': main()
