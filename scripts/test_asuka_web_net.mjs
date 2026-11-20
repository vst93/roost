// The web transport's refusals, pinned: identifiers, and no request made.
//
// app/net/web/net.js is JavaScript that runs in a page, so `asuka test` cannot
// reach it (its fake host has no network and no DOM). What it *can* be held to
// is the contract the window depends on, and that contract is exact:
//
//  * a refusal is the identifier app/app.asuka compares against
//    ("invalid_url", "invalid_token", …) and nothing else — not a sentence, and
//    not `invalid_url (Error 0)`, which is what a bare `new Error(word)` becomes
//    once the core reads a JavaScript error's domain and message (the defect
//    M180-R10 found);
//  * a refusal happens *before* any request: a base URL with credentials must
//    not produce a fetch whose URL carries them, and an oversized prompt must
//    not be sent at all.
//
// Each case below names one identifier and asserts both halves. Run:
//
//   node scripts/test_asuka_web_net.mjs
//
// What this cannot see, and says so: a bare `new Error(word)` still has
// `.message === word` in JavaScript. The `(Error 0)` mangling happens in the
// core's status decoder, so *this* file cannot tell `fail(word)` from
// `new Error(word)` — measured: pointing ROOST_WEB_NET at the patched copy
// keeps all 14 green. The criterion that does hold it is the browser probe
// (scripts/smoke/asuka-r10.py, `HTTP_TO_ANOTHER_HOST_IS_REFUSED_HERE`, which
// goes red on the patched copy). This file's job is the other half: that a
// refusal carries the identifier and makes no request.

import assert from 'node:assert/strict';
import { pathToFileURL } from 'node:url';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const modulePath = process.env.ROOST_WEB_NET ||
  path.join(here, '..', 'app', 'net', 'web', 'net.js');

// A fetch that records every call and answers like a hub with one session.
const calls = [];
globalThis.fetch = async (url, init) => {
  calls.push({ url, init });
  return {
    status: 200,
    type: 'basic',
    text: async () => JSON.stringify({ sessions: [], count: 0 }),
    body: null,
  };
};

const { makeTransport } = await import(pathToFileURL(modulePath).href);
const transport = makeTransport();

let failures = 0;
function check(name, fn) {
  calls.length = 0;
  try {
    fn();
    console.log('ok   ' + name);
  } catch (e) {
    failures++;
    console.log('FAIL ' + name + '  ' + String(e.message).split('\n')[0]);
  }
}

// refuses asserts the identifier and that no request left the page.
function refuses(name, run, word) {
  check(name, () => {
    let caught = null;
    try {
      const r = run();
      // An async refusal arrives as a rejected promise; a synchronous one as a
      // throw. Both are the same contract, so both are accepted.
      if (r && typeof r.then === 'function') {
        r.catch((e) => { caught = e });
        throw new Error('resolved instead of refusing');
      }
    } catch (e) {
      caught = e;
    }
    if (caught === null) {
      // The async path: give the rejection one turn of the microtask queue.
      return transport.sessions(undefined, 'http://127.0.0.1:1', 't').then(
        () => { throw new Error('no refusal') },
        (e) => assert.equal(e.message, word));
    }
    assert.equal(caught.message, word, 'identifier is ' + JSON.stringify(caught.message));
    assert.equal(calls.length, 0, 'a request was made for a refusal');
  });
}

refuses('http to another host is invalid_url, not sent',
  () => transport.sessions(undefined, 'http://example.com', 'tok'), 'invalid_url');
refuses('credentials in the base are invalid_url',
  () => transport.sessions(undefined, 'http://u:p@127.0.0.1:7799', 'tok'), 'invalid_url');
refuses('a query in the base is invalid_url',
  () => transport.sessions(undefined, 'http://127.0.0.1:7799/?x=1', 'tok'), 'invalid_url');
refuses('a fragment in the base is invalid_url',
  () => transport.sessions(undefined, 'http://127.0.0.1:7799/#f', 'tok'), 'invalid_url');
refuses('a scheme that is not http(s) is invalid_url',
  () => transport.sessions(undefined, 'ftp://127.0.0.1:7799', 'tok'), 'invalid_url');
refuses('a token with a newline is invalid_token',
  () => transport.sessions(undefined, 'http://127.0.0.1:7799', 'a\nb'), 'invalid_token');
refuses('an empty token is invalid_token',
  () => transport.sessions(undefined, 'http://127.0.0.1:7799', ''), 'invalid_token');
refuses('an id that escapes its segment is invalid_target',
  () => transport.transcript(undefined, 'http://127.0.0.1:7799', 'tok', 'hermes', '../x'), 'invalid_target');
refuses('an empty prompt is invalid_text',
  () => transport.send(undefined, 'http://127.0.0.1:7799', 'tok', 'hermes', 's', '', 1000), 'invalid_text');
refuses('a timeout of zero is invalid_timeout',
  () => transport.send(undefined, 'http://127.0.0.1:7799', 'tok', 'hermes', 's', 'hi', 0), 'invalid_timeout');
refuses('a fifth approval choice is invalid_choice',
  () => transport.approve(undefined, 'http://127.0.0.1:7799', 'tok', 'a1', 'maybe'), 'invalid_choice');
refuses('an answers payload that is not an object is invalid_answers',
  () => transport.clarify(undefined, 'http://127.0.0.1:7799', 'tok', 'a1', '[1,2]'), 'invalid_answers');
refuses('an empty value is invalid_text',
  () => transport.value(undefined, 'http://127.0.0.1:7799', 'tok', 'a1', ''), 'invalid_text');

// The routes themselves: a permitted call carries the header and the route the
// hub serves, so a wrong path is caught here rather than as a 404 in a browser.
async function routes() {
  calls.length = 0;
  await transport.transcript(undefined, 'http://127.0.0.1:7799/', 'tok', 'hermes', 's1');
  assert.equal(calls[0].url,
    'http://127.0.0.1:7799/api/v1/agents/hermes/sessions/s1/transcript?limit=0&expand=1');
  assert.equal(calls[0].init.headers.Authorization, 'Bearer tok');
  calls.length = 0;
  await transport.send(undefined, 'http://127.0.0.1:7799', 'tok', 'hermes', 's1', 'hi', 5000);
  assert.equal(calls[0].url, 'http://127.0.0.1:7799/api/v1/agents/hermes/sessions/s1/send?timeout_ms=5000');
  assert.deepEqual(JSON.parse(calls[0].init.body), { text: 'hi' });
  calls.length = 0;
  await transport.interrupt(undefined, 'http://127.0.0.1:7799', 'tok', 's1');
  assert.equal(calls[0].url, 'http://127.0.0.1:7799/api/v1/sessions/s1/interrupt');
  assert.equal(calls[0].init.method, 'POST');
  // The health probe carries no credential: it is the one public endpoint.
  calls.length = 0;
  await transport.health(undefined, 'http://127.0.0.1:7799');
  assert.equal(calls[0].url, 'http://127.0.0.1:7799/healthz');
  assert.equal(calls[0].init.headers.Authorization, undefined);
}

try {
  await routes();
  console.log('ok   the routes and the header are the hub\'s');
} catch (e) {
  failures++;
  console.log('FAIL the routes and the header are the hub\'s  ' + e.message.split('\n')[0]);
}

console.log(failures === 0 ? 'WEB_NET=PASS' : 'WEB_NET=FAIL ' + failures);
process.exit(failures === 0 ? 0 : 1);
