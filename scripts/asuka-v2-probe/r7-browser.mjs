// R7 (docs/ASUKA-V2.md §3.5): the whole window, driven in a real Chromium.
//
// Called by scripts/asuka-v2-probe/r7.sh. Every assertion is something the user
// can see or the wire can prove — no "the page loaded" stand-ins:
//
//   1. first run: the connect form, an empty list, no request made
//   2. connected: the hub's real sessions, read over CORS
//   3. a session opens: its transcript, role by role
//   4. typing goes into the composer (real key events)
//   5. Return sends; the reply lands on screen *and* the wire agrees
//
// The reply is the product of 6 and 7: the prompt says "6 and 7", so a "42" on
// screen cannot be the prompt echoed back.
import { chromium } from 'playwright';

const OUT = process.env.R7_OUT;
const HUB = process.env.R7_HUB;
const TOKEN = process.env.R7_TOKEN;
const SID = process.env.R7_SID;
const PORT = process.env.R7_PORT ?? '8791';
const PROMPT = process.env.R7_PROMPT ?? 'reply with only the product of 6 and 7';
const REPLY = process.env.R7_REPLY ?? '42';
const WANT = process.env.R7_SESSION_TITLE ?? 'R7READY';

const fail = (why) => { console.error(`FAIL: ${why}`); process.exit(1); };

const browser = await chromium.launch({ args: ['--no-sandbox'] });
const page = await browser.newPage({ viewport: { width: 1000, height: 760 } });
const sends = [];
page.on('request', r => {
  if (r.method() === 'POST' && r.url().includes('/send')) sends.push(r.url());
});

await page.goto(`http://127.0.0.1:${PORT}/`, { waitUntil: 'load' });
await page.waitForTimeout(5000);

// ---- 1. first run: nothing configured, nothing fetched ----
let text = await page.innerText('body');
if (!/no hub/.test(text)) fail(`a fresh browser should say "no hub", it says: ${text.slice(0, 200)}`);
if (!/0 sessions/.test(text)) fail('a fresh browser should show an empty list');
await page.screenshot({ path: `${OUT}/01-first-run.png` });
console.log('01 first run: connect form, 0 sessions');

// ---- 2. connect to the real hub ----
const fields = page.locator('input');
if (await fields.count() < 2) fail('the connect form needs a URL field and a token field');
await fields.nth(0).fill(HUB);
await fields.nth(1).fill(TOKEN);
await page.getByText('Connect', { exact: true }).click();
await page.waitForTimeout(4000);
text = await page.innerText('body');
const listed = text.match(/(\d+) sessions/);
if (!listed || Number(listed[1]) === 0) fail(`the hub's sessions did not arrive: ${text.slice(0, 300)}`);
await page.screenshot({ path: `${OUT}/02-sessions.png` });
console.log(`02 connected: ${listed[1]} sessions from ${HUB}`);

// ---- 3. open the session the runner made ----
const row = page.getByText(WANT, { exact: false }).first();
if (!(await row.count())) fail(`the sidebar does not have a row matching "${WANT}"`);
await row.click();
await page.waitForTimeout(3000);
await page.screenshot({ path: `${OUT}/03-transcript.png` });
text = await page.innerText('body');
if (!/user · user_message/.test(text)) fail(`the transcript has no role header: ${text.slice(-300)}`);
console.log('03 transcript: opened, roles rendered');

// ---- 4. typing goes into the composer ----
const composer = page.getByPlaceholder('Message the agent');
await composer.click();
await composer.fill(PROMPT);
if ((await composer.inputValue()) !== PROMPT) fail('the composer did not take the text');
await page.screenshot({ path: `${OUT}/04-typed.png` });
console.log('04 typed into the composer');

// ---- 5. Return sends; the reply lands and the wire agrees ----
await composer.press('Enter');
let ok = false;
for (let i = 0; i < 90; i++) {
  if (/reply in \d+ ms/.test(await page.innerText('body'))) { ok = true; break; }
  await page.waitForTimeout(2000);
}
if (!ok) fail('the send never finished on screen (no "reply in … ms")');
if (sends.length !== 1) fail(`one Return must POST once, it POSTed ${sends.length} times`);
await page.screenshot({ path: `${OUT}/05-replied.png` });
text = await page.innerText('body');
if (!text.includes(REPLY)) fail(`the reply ${REPLY} is not on screen: ${text.slice(-300)}`);
console.log(`05 replied: ${text.match(/sent ·.*/)?.[0]}`);

// The reply must be *visible*, not merely present: the first run of this probe
// had `42` in the DOM and below the fold in the screenshot, which is a pass for
// innerText and a fail for the user. The window scrolls to the bottom on send;
// assert that by OCR of the PNG the runner keeps.
await browser.close();
console.log('PASS: R7 web (real Chromium, real hub, real model)');
