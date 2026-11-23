// web-smoke.mjs drives the *built* Web bundle in a real headless browser — the
// one thing `asuka build -p web` cannot prove and `go test ./app/` (fake host)
// never touches. It answers: does dist/web load, reach a real `roostd serve`
// through the settings panel, render sessions + a transcript, switch between
// the hub's agents, and say the honest thing when an adapter has no index?
//
//   NODE_PATH=/usr/lib/node_modules node scripts/web-smoke.mjs [--web-dir DIR]
//
// `--agents codex,claude` (default `codex`) starts the hub with more than one
// adapter; then the multi-agent and search sections run. The agents must be
// local and read-only (codex jsonl, claude transcripts) — D0 rule 5.
//
// `--fake-hub` swaps the agent for scripts/fakehub: the real hub with a scripted
// backend that has a blocked turn and a working session. That is the only way to
// reach the approval panel, the clarify form and the Stop button in a browser —
// a pending approval is a turn standing still, which no real agent does on
// demand — and those three shipped with uitest-only proof (M21-A1, M24-A2,
// M25-I1). The fixture is in scripts/, not in cmd/roostd: nothing in the shipped
// binary can open it.
//
// `--fake-hub --fake-hub-second other` mounts a second scripted agent on the
// same hub: two surfaces, two feeds, one window. The extra section asks which
// feed a frame belongs to — a status pushed on the agent nobody is looking at
// must move nothing, and the request that landed while the window was away must
// come back from the agent's own state, not from the feed (M37-B6).
//
// `--hermes-url URL` starts the hub over a real Hermes service instead of a
// local adapter (`--agents hermes --hermes-url …`). The credential is *not* in
// argv: the hub reads $ROOST_HERMES_USERNAME / $ROOST_HERMES_PASSWORD, so the
// browser's session list and transcript are the first browser evidence that the
// account + password mode works end to end (M59-B8). scripts/web-hermes.sh
// stands up a password-gated instance for exactly this.
//
// It writes nothing durable: the hub gets an explicit --token (so no
// ~/.config/roost/token), the browser profile is throwaway, and the backend is
// read-only (`--agent codex` reads jsonl, never a database — D0 rule 5).
// (`--turn-marker WORD` is the exception to "read-only": it types one turn into
// the composer and sends it, which is the only way to prove the browser's write
// path against a real agent. It costs one model call, so it is opt-in.)
//
// `--approval-scan` / `--approval-allow` go one step further and let the agent
// run a command the service refuses to decide alone, then answer the card here:
// with `deny` (nothing may happen) or with `once` (the command must run, and
// says so with a value it mints itself). Each costs one model call.
//
// `--clarify-scan` is the third kind of card, and the only one no command can
// force: the agent decides whether to ask a question. The prompt asks it to use
// the clarify tool once with two questions; the browser types the open answer,
// presses the offered choice, and the criterion is that the answers come back
// keyed by the service's own ids (`q0`, `q1`) and reach the turn. A run where
// the model does not ask is an honest skip, not a pass (M69-B12).
//
// The sections themselves live in scripts/smoke/*.mjs (one file per facet, each
// inside the shard budget) and this file is the runner: it builds the config,
// starts the hub and the browser, hands both to each shard through one ctx, and
// owns the score, the run-level assertions and the exit code. Adding a case means
// adding it to the shard that owns the facet, not here (M79-S5).

import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { makeLib, makeLog } from './smoke/lib.mjs';
import { browser as browserPass } from './smoke/browser.mjs';
import { narrow as narrowPass } from './smoke/narrow.mjs';
import { mobile as mobilePass } from './smoke/mobile.mjs';
import { hermes as hermesPass } from './smoke/hermes.mjs';
import { hermesCards as hermesCardsPass } from './smoke/hermes-cards.mjs';
import { panel as panelPass } from './smoke/panel.mjs';
import { agents as agentsPass } from './smoke/agents.mjs';
import { deadagent as deadagentPass } from './smoke/deadagent.mjs';
import { cutframe as cutframePass } from './smoke/cutframe.mjs';
// playwright is installed globally on this machine (npm -g), and ESM does not
// honour NODE_PATH; fall back to the global path before giving up.
let chromium;
try {
  const m = await import('playwright');
  chromium = m.chromium ?? m.default?.chromium;
} catch {
  const m = await import('/usr/lib/node_modules/playwright/index.js');
  chromium = m.chromium ?? m.default?.chromium;
}
if (!chromium) {
  console.error('playwright not found — npm i -g playwright (or set it up in node_modules)');
  process.exit(2);
}

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '..');
const argv = process.argv.slice(2);
const arg = (name, fallback) => {
  const i = argv.indexOf(`--${name}`);
  return i >= 0 && argv[i + 1] ? argv[i + 1] : fallback;
};

// dist/web is what `./scripts/dist.sh web` writes. `app/dist/web` is asuka's own
// default output dir and is only filled by hand — a run that defaulted there once
// tested a bundle from before M78 and its narrow-window rules looked absent (M80-B16).
const webDir = path.resolve(arg('web-dir', path.join(repo, 'dist/web')));
const webPort = Number(arg('port', 8479));
const hubPort = Number(arg('hub-port', webPort + 1));
const agent = arg('agent', 'codex');
// One hub, several adapters: the bare paths stay the first one (the primary),
// the rest hang off /api/v1/agents/{name}. Commas and repeats both work.
const agents = arg('agents', agent)
  .split(',')
  .map((s) => s.trim())
  .filter(Boolean);
const fakeHub = argv.includes('--fake-hub');
// --fake-hub-second NAME mounts a second scripted agent (scripts/fakehub
// --second-agent): two surfaces, two feeds, one window. It is how the browser
// can be asked whose feed a frame belongs to (M37-B6).
const fakeSecond = fakeHub ? arg('fake-hub-second', '') : '';
// --fake-hub-dead NAME mounts an agent that could not be opened (M87-B19): the
// sidebar row, the 503 and the opener's sentence, all in the browser.
const fakeDead = fakeHub ? arg('fake-hub-dead', '') : '';
// servedAgents is what the hub really serves — the --agents list, or the
// fixture's primary plus its mounted agent. Sidebar row pickers must skip all
// of them: they are pressable, so grabbing one switches agents instead of
// opening a session.
const servedAgents = fakeHub ? ['fake', ...[fakeSecond, fakeDead].filter(Boolean)] : agents;
const token = `smoke-${process.pid}`;
const origin = `http://127.0.0.1:${webPort}`;
// A real Hermes endpoint for the hub to serve (--hermes-url). The credential
// comes from the environment (ROOST_HERMES_USERNAME/PASSWORD): a password on
// argv is visible in `ps` to every user on the machine.
const hermesURL = arg('hermes-url', '');
// --turn-marker WORD asks for one real turn through the composer (M63-H33):
// New session → type "reply with exactly WORD" → Send → the answer in the
// transcript. Only meaningful against a real agent: the fixture's turn is
// scripted, and the point of this section is that a browser's keystrokes reach a
// service roost did not write.
const turnMarker = arg('turn-marker', '');
// --approval-scan asks the real agent behind --hermes-url for one command whose
// quoting exhausts Hermes' approval scanners, and answers the card in the
// browser (M64-H34). A scan the service cannot finish is human-only regardless
// of `approvals.mode`, which is the one door that does not need the person's
// config touched (D0 rule 1).
const approvalScan = argv.includes('--approval-scan');
// --approval-allow is the other half of --approval-scan: the same card, but
// answered with the choice that lets the command run (M65-H35). Until now only
// the refusing choice had real evidence, and "deny is respected" says nothing
// about whether answering a card releases anything at all. The command mints a
// value with the shell and both prints it and writes it to /tmp, so the value
// can only exist if the command really ran — a refuse leaves both witnesses
// empty. The two runs are the criterion, not two anecdotes.
const approvalAllow = argv.includes('--approval-allow');
// --clarify-scan is the third card the panel can draw, and the only one that
// has never been in a real browser: M49-H21 proved it from the CLI/hub, M53-H25
// added the choices, and every UI report since then has said "clarify card in a
// real browser: not run". Unlike an approval it cannot be forced by a command —
// the agent decides whether to ask — so the prompt asks for the tool and this
// section is allowed to report an honest skip when the model does not oblige
// (the same shape as scripts/hermes-smoke.sh step 7).
const clarifyScan = argv.includes('--clarify-scan');

// The config the helpers and the shards share. One run, one hub, one token.
const cfg = {
  repo, webDir, webPort, hubPort, token, origin, agents, servedAgents, fakeHub, fakeSecond, fakeDead, hermesURL,
};
const { log, failed } = makeLog();
const lib = makeLib(cfg);
const {
  serve, tcpProxy, startHub, waitHealthz, hubJSON, bodyText, press, pressLabel, pressFold,
  foldLabels, pressRow, pressAgent, waitGone, waitForText, hasLine,
} = lib;

if (!fs.existsSync(path.join(webDir, 'index.html'))) {
  console.error(`no web build at ${webDir} — run ./scripts/dist.sh web first`);
  process.exit(2);
}

const srv = await serve(webDir);
const hub = await startHub();
// The browser talks to the hub through a proxy this test can reset at the socket
// level. Only the scripted-hub run mounts it: the real-adapter runs (codex,
// claude) keep one hop less between the window and the hub.
const proxy = fakeHub ? await tcpProxy(hubPort) : null;
const browserHub = `http://127.0.0.1:${proxy ? proxy.port : hubPort}`;
let browser;
try {
  if (!(await waitHealthz())) {
    log(false, 'hub answers /healthz', hub.out.join('').slice(-400));
    throw new Error('hub never came up');
  }
  log(true, 'hub answers /healthz', `127.0.0.1:${hubPort}`);

  // What each served agent can do is the hub's answer, not this script's
  // assumption: /api/v1/agents is the same list the window reads to decide
  // whether to draw "Full output" and whether a search field has an index.
  // Two real adapters that disagree about "expand" (codex cuts tool bodies,
  // Hermes never does) are how the per-agent half gets a browser run instead of
  // a name-based guess (M60-B9 §6.2).
  const hubCaps = new Map();
  try {
    const r = await fetch(`http://127.0.0.1:${hubPort}/api/v1/agents`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    if (r.ok) {
      for (const a of (await r.json()).agents || []) hubCaps.set(a.name, a);
    }
  } catch {}
  console.log(
    `     hub agents: ${
      [...hubCaps.values()].map((a) => `${a.name}${a.primary ? '*' : ''} expand=${a.expand} search=${a.search}`).join(' | ') || '(no /api/v1/agents answer)'
    }`,
  );
  const primaryExpands = hubCaps.get(agents[0])?.expand === true;

  browser = await chromium.launch({ headless: true });
  // The locale is pinned, not inherited (M234-B1). Every assertion below compares
  // English copy from app/locales/en.json, and the window follows the browser's
  // language on a first run (`ui.language` is "" = follow the system). On a
  // zh_CN machine the same bundle renders 设置 / 会话 and every criterion about a
  // word went red for a reason that had nothing to do with the code under test.
  const page = await browser.newPage({ viewport: { width: 1280, height: 860 }, locale: 'en-US' });
  // Copy is a real clipboard write (ui.Copy → ops.CmdCopy → the web host's
  // navigator.clipboard.writeText). Without the grant the read back below is
  // refused by the browser, not by roost, so ask once here (M67-B11).
  try {
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  } catch {}
  const pageErrors = [];
  const consoleErrors = [];
  // The reset section takes the browser's sockets away on purpose; Chromium
  // reports every fetch killed that way (including the app's own retries) at
  // error level. Those lines are the test's own doing, so they are counted apart
  // instead of being allowed to pass as "the app is broken".
  const netNoise = [];
  const appLogs = [];
  const responses = [];
  page.on('pageerror', (e) => {
    // A fetch killed by an RST rejects without a handler on the JS side, and the
    // browser reports that as an uncaught error even though the app handled it
    // (app/live.go logs and retries). Same reason as netNoise below: which lines
    // this run is allowed to create is decided by the run, not by the pattern.
    if (/^(network error|Failed to fetch|Load failed)/.test(e.message)) {
      netNoise.push(e.message);
      return;
    }
    pageErrors.push(e.message);
  });
  const seen = [];
  // Answers to a pending request carry the thing being proven: which request id,
  // which choice. The body is captured here because a status alone cannot tell
  // "deny" from "once" (M64-H34).
  const approvalAnswers = [];
  page.on('response', (r) => {
    // The method matters: /api/v1/sessions is both "list" (GET, 200) and
    // "create" (POST, 201), and a criterion that only reads the status cannot
    // tell a refused write from a refresh that followed it (M63-H33 §3).
    const hit = { status: r.status(), url: r.url(), method: r.request().method() };
    seen.push(hit);
    if (hit.status >= 400) responses.push(hit);
    if (hit.method === 'POST' && /\/api\/v1\/approvals\/[^/]+$/.test(hit.url)) {
      approvalAnswers.push({ ...hit, body: r.request().postData() || '' });
    }
  });
  page.on('console', (m) => {
    if (m.type() !== 'error') return;
    const t = m.text();
    // A 501 is the hub saying "this agent has no such capability" — an answer.
    if (/status of 501/.test(t)) return;
    // Go's log writes to stderr, which the browser reports as an error-level
    // console line. Those are the app saying where it connected, not failures.
    if (/^\d{4}\/\d\d\/\d\d .*\broost: /.test(t)) {
      appLogs.push(t);
      return;
    }
    if (/net::ERR_(INTERNET_DISCONNECTED|CONNECTION_RESET|CONNECTION_CLOSED|EMPTY_RESPONSE|FAILED)/.test(t)) {
      netNoise.push(t);
      return;
    }
    consoleErrors.push(t);
  });

  await page.goto(origin + '/', { waitUntil: 'load' });
  // The wasm module compiles and the first frame lands. The signal is the
  // window's own first-run copy, read from the catalog this run pinned (see the
  // locale below): `Set a hub to continue` was the M147-era wording and has not
  // existed since M170-R1, so this criterion could not fail — it reported a live
  // app as dead for 64 milestones (M234-B1).
  const alive = await waitForText(page, /Read sessions from your running hub/, 25000);
  log(alive, 'wasm app rendered its first frame', alive ? '' : (await bodyText(page)).slice(0, 200));

  // Everything a shard may touch. The score (log), the wire (seen/responses), the
  // noise this run is allowed to create (netNoise/appLogs) and the browser page are
  // one object, so no shard has to reach back into this file for a port or a token.
  const ctx = {
    page, log, seen, responses, netNoise, approvalAnswers, pageErrors, consoleErrors, appLogs,
    hubCaps, primaryExpands, sessionText: '', hub, proxy, browserHub,
    token, origin, agents, servedAgents, fakeHub, fakeSecond, fakeDead, hermesURL,
    hubPort, webPort, repo, webDir,
    turnMarker, approvalScan, approvalAllow, clarifyScan, output: arg('shots', ''),
    flags: { brokeSockets: false },
    ...lib,
  };

  // The sections, in the order they have always run: the generic browser pass,
  // then (--hermes-url) the gated gate + feed + one real turn, then its two real
  // cards, then (--fake-hub) the blocked turn, then the other adapters + search.
  await browserPass(ctx);
  // The one viewport the run's own page never has: a 393-point phone (M80-B16).
  await narrowPass(ctx);
  // U3: the phone's touch targets, its backdrop and its hover rule (M156-U3).
  await mobilePass(ctx);
  await hermesPass(ctx);
  await hermesCardsPass(ctx);
  await panelPass(ctx);
  // A frame cut in half at its `id:` line (M101-T4): the one socket shape the
  // whole-socket reset in panel.mjs cannot produce.
  await cutframePass(ctx);
  await agentsPass(ctx);
  await deadagentPass(ctx);
  // The feed says "(retrying)" whenever a connection dies without a clean end —
  // which is exactly what the reset section does on purpose. Those lines are
  // checked as a fact instead: they must not appear unless this run broke a
  // socket itself.
  const retryLogs = appLogs.filter((l) => /live events: .*\(retrying\)/.test(l));
  log(
    retryLogs.length === 0 || ctx.flags.brokeSockets,
    'the only feed errors were the resets this run created',
    `${retryLogs.length} line(s)`,
  );
  const badLogs = appLogs.filter(
    (l) => /error|failed|refused|panic/i.test(l) && !/live events: .*\(retrying\)/.test(l),
  );
  log(badLogs.length === 0, `app log says nothing failed (${appLogs.length} lines)`, badLogs.slice(0, 2).join(' | '));
} catch (e) {
  log(false, 'smoke run', e.message);
} finally {
  if (browser) await browser.close();
  srv.close();
  hub.child.kill('SIGTERM');
  if (proxy) proxy.close();
  // The binary's temp dir goes too: a smoke run must leave nothing behind.
  const t = lib.tmpDir();
  if (t) fs.rmSync(t, { recursive: true, force: true });
}

console.log(failed() === 0 ? 'WEB_SMOKE=PASS' : `WEB_SMOKE=FAIL (${failed()})`);
process.exit(failed() === 0 ? 0 : 1);
