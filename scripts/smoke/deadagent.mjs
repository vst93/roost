// An agent that could not be opened, in a real browser (--fake-hub
// --fake-hub-dead NAME; M87-B19). M84-C18 taught the hub to keep serving what
// opened, M85-S6 made every endpoint answer 503 in the opener's words, and
// M86-B18 made the sidebar row say so — but all three shipped with uitest-only
// proof, because scripts/fakehub had no way to mount a dead agent. The one thing
// a fake host cannot fake is exactly this half: a backend that really refuses
// with its own sentence.
//
// The criterion is not a copy in this file. The hub is asked for the dead
// agent's `error` (the same read the window makes) and that exact string is then
// looked for on screen: hub's words == pixels.
export async function deadagent(ctx) {
  const {
    page, log, seen, bodyText, waitForText, pressAgent, hubJSON, fakeHub, fakeDead, servedAgents,
  } = ctx;
  // The primary's row label: the fixture's own name under --fake-hub, otherwise
  // the first --agents entry. Either way it is the one the hub calls primary.
  const primary = servedAgents[0];
  if (!fakeHub || !fakeDead) return;

  // The sentence the fixture's opener gave up on, read from the hub rather than
  // repeated here: if the hub stopped carrying it, this section fails at the
  // first assertion instead of comparing two stale strings.
  let deadError = '';
  let deadCaps = {};
  let liveCaps = {};
  try {
    const answer = JSON.parse((await hubJSON('/api/v1/agents')).body);
    const rows = answer.agents || [];
    const row = rows.find((a) => a.name === fakeDead) || {};
    deadError = row.error || '';
    deadCaps = row;
    // A live row from the same answer: the witness that the silence below is
    // about one agent, not a hub that stopped answering capabilities at all.
    liveCaps = rows.find((a) => a.name !== fakeDead && a.error === undefined) || {};
  } catch {}
  log(deadError !== '', `the hub names ${fakeDead} with the opener's own error`, deadError || '(no /api/v1/agents answer)');
  // No invented capabilities (M90-S7): a backend that never opened cannot claim
  // search or expand, and `/agents` writes **none** of the six keys — not even
  // `false`, which would be the claim "asked and it cannot".
  const capKeys = ['send', 'watch', 'approvals', 'interrupt', 'search', 'expand'];
  const claimed = capKeys.filter((k) => Object.prototype.hasOwnProperty.call(deadCaps, k));
  const liveWrote = capKeys.filter((k) => Object.prototype.hasOwnProperty.call(liveCaps, k));
  log(
    deadCaps.error !== undefined && claimed.length === 0,
    `the dead agent claims no capability of its own`,
    claimed.length ? `claims ${claimed.join(',')}` : `keys=${Object.keys(deadCaps).join(',')}`,
  );
  log(
    liveWrote.length === capKeys.length,
    `a live agent in the same answer still writes every capability bit`,
    `wrote ${liveWrote.join(',') || '(none)'}`,
  );

  const suffix = ' (unavailable)';
  const label = fakeDead + suffix;
  const rowShown = await waitForText(page, new RegExp(label.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
  log(rowShown, `the sidebar marks ${fakeDead} as unavailable`, rowShown ? label : (await bodyText(page)).slice(0, 160));

  // The list on screen before the switch belongs to the primary. Its count is
  // this section's witness: switching to a dead agent must not leave it behind
  // (M86-B18 found exactly that — claude's name over codex's "2 sessions").
  const before = (await bodyText(page)).match(/(\d+) sessions?/);
  const primaryCount = before ? before[1] : '';
  log(primaryCount !== '', 'the primary agent has a session count to lose', `count=${primaryCount || '?'}`);

  const pressed = await pressAgent(page, label);
  log(pressed, `the unavailable row is still pressable`, pressed ? label : 'nothing pressable says that');
  if (pressed) {
    // The read really happened and really failed: a 503 on that agent's own
    // prefix, not an empty list an offline hub also draws.
    let refused = null;
    const until = Date.now() + 20000;
    while (Date.now() < until) {
      refused = seen.find((r) => r.status === 503 && r.url.includes(`/api/v1/agents/${fakeDead}/`));
      if (refused) break;
      await page.waitForTimeout(150);
    }
    log(!!refused, `switching to ${fakeDead} was refused with a 503`, refused ? `503 ${refused.url.replace(/.*agents\//, '')}` : 'no 503 seen');

    const explained = await waitForText(page, new RegExp(deadError.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
    log(explained, "the screen shows the hub's own sentence, verbatim", explained ? deadError : (await bodyText(page)).slice(0, 200));

    // Neither the old count nor a made-up "0 sessions": nothing answered, so
    // there is nothing to count (M86-B18 §2).
    const now = await bodyText(page);
    log(
      !/\d+ sessions?/.test(now),
      `no session count is carried over to the dead agent`,
      (now.match(/\d+ sessions?/) || ['(none)'])[0],
    );
  }

  // ...and back: the primary's own list returns, and the marker stayed with the
  // dead row. Otherwise "the switch worked" and "the window is stuck" look alike.
  const back = await pressAgent(page, primary);
  log(back, `the primary agent row is still there (${primary})`);
  if (back) {
    const returned = await waitForText(page, new RegExp(`${primaryCount} sessions?`));
    log(returned, "the primary agent's sessions came back", returned ? `${primaryCount} session(s)` : (await bodyText(page)).slice(0, 200));
    const after = await bodyText(page);
    log(
      after.includes(label) && !after.includes(`${primary}${suffix}`),
      'the marker stayed on the dead row only',
      after.split('\n').filter((l) => l.includes('unavailable')).join(' | ') || '(no marker on screen)',
    );
  }
}
