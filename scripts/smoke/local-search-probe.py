#!/usr/bin/env python3
"""The protocol facts a *local* (no hub) search box would rest on, measured on a
real `hermes serve`.

Why this probe exists: the desktop's default connection model reads this
computer's own `hermes serve` directly (docs/M222-D1.md), and each section keeps
its own list. "Open the chat" — the second step of the experience axis,
docs/POSITIONING.md §1 — is done through a hub's `GET /api/v1/search`, so on the
*default* model (two local runtimes, no hub) a hundred conversations can only be
read by scrolling. Whether the service itself can answer that question is a
protocol fact, and this probe measures it instead of assuming it:

  1. an isolated `hermes serve` answers with a conversation in it whose text
     carries a codeword this probe chose;
  2. `GET /api/sessions/search?q=<codeword>` answers 200 with a row whose
     `session_id` is the conversation's own stored id and whose `snippet`
     contains the codeword — i.e. a hit a window can open;
  3. a query that matches nothing is `200 {"results": []}` — "nothing matched"
     is an answer, not an error, and not the same thing as a service that
     cannot search;
  4. an empty query is `200 {"results": []}` too, which means the window must
     never send one (a box that sent it could not tell "I searched for nothing"
     from "nothing matched");
  5. the route is authenticated: the same GET without the header is 401, so the
     window's own credential is load-bearing on this path.

Every answer is printed and written to `search.json` verbatim, because the Asuka
side is written from this output rather than from a guess about the shape.

    scripts/smoke/local-search-probe.py --output /tmp/roost-search

Exit 0 when the checks hold, 1 otherwise. Nothing of the person's is read or
written: the instance owns a throwaway HERMES_HOME and token (the model config is
a *copy*), and it is killed at the end unless `--keep` is given.
"""

import argparse
import json
import os
from pathlib import Path
import shutil
import socket
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parent))
local = __import__('importlib').import_module('desktop-local')


class Probe(local.Probe):
    """desktop-local's fixture (isolated serve, real conversation, helpers) plus
    the one read this probe is about."""

    def search(self, port, query, token=None, limit=None):
        """One GET on the service's own search route; the status and the raw body
        come back as they arrived (a 4xx is an answer here, not an exception)."""
        params = {'q': query}
        if limit is not None:
            params['limit'] = str(limit)
        url = self.hermes_url(port, '/api/sessions/search?' + urllib.parse.urlencode(params))
        headers = {} if token is None else {'X-Hermes-Session-Token': token}
        request = urllib.request.Request(url, headers=headers)
        try:
            with urllib.request.urlopen(request, timeout=15) as r:
                return r.status, r.read().decode()
        except urllib.error.HTTPError as e:
            return e.code, e.read().decode()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--hermes', default=os.environ.get('HERMES_BIN', 'hermes'))
    parser.add_argument('--keep', action='store_true', help='leave the isolated instance up')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-search-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka)
    local.ENV = probe.env
    home = None
    records = []
    try:
        # ---- an instance of our own ----
        disk = Path('/var/tmp') if Path('/var/tmp').is_dir() else out
        home = disk / ('roost-search-hermes-' + str(os.getpid()))
        if home.exists():
            shutil.rmtree(home)
        home.mkdir(parents=True, exist_ok=True)
        (home / 'tmp').mkdir(exist_ok=True)
        machine = Path.home() / '.hermes' / 'config.yaml'
        if machine.is_file():
            shutil.copy2(machine, home / 'config.yaml')
            os.chmod(home / 'config.yaml', 0o600)
        port = local.free_port()
        env = dict(probe.env, HERMES_HOME=str(home), TMPDIR=str(home / 'tmp'),
                   HERMES_DASHBOARD_SESSION_TOKEN=probe.token)
        probe.start([args.hermes, 'serve', '--port', str(port), '--isolated',
                     '--skip-build'], 'hermes', env=env)
        probe.wait_hermes(port, 'the isolated hermes answers', timeout=300)
        probe.log('the isolated hermes answers',
                  'port %d, its own HERMES_HOME and token' % port)

        # ---- one real conversation, carrying a word only this probe knows ----
        stamp = '%04x' % (int(time.time()) & 0xffff)
        codeword = 'zebraquill%s' % stamp
        created = probe.make_conversation(
            port, 'Remember this codeword for later: %s. Reply with the single word OK.'
            % codeword)
        stored = created.get('stored') or ''
        if not stored:
            probe.fail('a real conversation exists', str(created))
        probe.log('a real conversation exists',
                  'stored id %s, the model said %r' % (stored, (created.get('text') or '')[:40]))

        # ---- the four answers the window has to be written against ----
        status, body = probe.search(port, codeword, token=probe.token, limit=5)
        records.append({'step': 'hit', 'query': codeword, 'limit': 5,
                        'status': status, 'body': body})
        print('  hit    HTTP %d %s' % (status, body[:600]), flush=True)
        if status != 200:
            probe.fail('the service searches its own messages',
                       'HTTP %d: %s' % (status, body[:300]))
        hits = (json.loads(body) or {}).get('results')
        if not isinstance(hits, list) or not hits:
            probe.fail('the service searches its own messages',
                       'no results for a word that is in a message: %s' % body[:300])
        first = hits[0]
        if first.get('session_id') != stored:
            probe.fail('the service searches its own messages',
                       'result session_id %r, the conversation is %r'
                       % (first.get('session_id'), stored))
        if codeword not in (first.get('snippet') or ''):
            probe.fail('the service searches its own messages',
                       'the snippet does not carry the word: %r' % first.get('snippet'))
        probe.log('the service searches its own messages',
                  'HTTP 200, session_id %s, snippet %r'
                  % (first.get('session_id'), (first.get('snippet') or '')[:80]))

        status, body = probe.search(port, 'nothingmatchesthisword' + stamp, token=probe.token)
        records.append({'step': 'miss', 'query': 'nothingmatchesthisword' + stamp,
                        'status': status, 'body': body})
        print('  miss   HTTP %d %s' % (status, body[:300]), flush=True)
        if status != 200 or (json.loads(body) or {}).get('results') != []:
            probe.fail('a query that matches nothing is an empty answer',
                       'HTTP %d: %s' % (status, body[:300]))
        probe.log('a query that matches nothing is an empty answer',
                  'HTTP 200 {"results": []}')

        status, body = probe.search(port, '', token=probe.token)
        records.append({'step': 'empty', 'query': '', 'status': status, 'body': body})
        print('  empty  HTTP %d %s' % (status, body[:300]), flush=True)
        if status != 200 or (json.loads(body) or {}).get('results') != []:
            probe.fail('an empty query is never sent',
                       'HTTP %d: %s' % (status, body[:300]))
        probe.log('an empty query is never sent',
                  'the service answers 200 [] for it too, so a box that sent one '
                  'could not tell it from a miss')

        status, body = probe.search(port, codeword, token=None)
        records.append({'step': 'no-token', 'query': codeword, 'status': status,
                        'body': body})
        print('  anon   HTTP %d %s' % (status, body[:300]), flush=True)
        if status != 401:
            probe.fail('the route needs this window\'s credential',
                       'HTTP %d without the header' % status)
        probe.log('the route needs this window\'s credential', 'HTTP 401 without it')

        # Recorded, not asserted: how the service bounds `limit`. A window that
        # asked for more than it allows would be writing a status it caused.
        status, body = probe.search(port, codeword, token=probe.token, limit=200)
        records.append({'step': 'limit-200', 'query': codeword, 'limit': 200,
                        'status': status, 'body': body[:400]})
        print('  limit  HTTP %d %s' % (status, body[:200]), flush=True)
        probe.log('limit=200 is answered, not refused',
                  'HTTP %d (the list route refuses >100 with 422; this one clamps)'
                  % status)

        (out / 'search.json').write_text(json.dumps(records, indent=2))
        print('LOCAL_SEARCH_PROBE=PASS %d checks' % len(probe.results), flush=True)
        return 0
    finally:
        if not args.keep:
            for proc, log in probe.procs:
                local.stop(proc)
                log.close()
            if home is not None and home.exists():
                shutil.rmtree(home, ignore_errors=True)


if __name__ == '__main__':
    sys.exit(main())
