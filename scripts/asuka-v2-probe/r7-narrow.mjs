// R7's phone-width slice: the same page at 393x852, in a real browser.
//
// The point is not "it does not crash" — it is to find out what a phone actually
// sees, because R6 (the mobile layout) depends on it. Two things were measured
// the first time this ran, and both are why this file exists:
//
//   1. the composer collapses to ~65px wide at 393 (the sidebar keeps its fixed
//      300 and the two fields and the Send button take the rest), so R6 has real
//      work to do — `environment()` is tracked and can branch on width.
//   2. a send still completes at that width, so the data path is not the problem.
import { chromium } from 'playwright';

const OUT = process.env.R7_OUT;
const HUB = process.env.R7_HUB;
const TOKEN = process.env.R7_TOKEN;
const PORT = process.env.R7_PORT ?? '8791';
const WANT = process.env.R7_SESSION_TITLE ?? 'R7READY';
const PROMPT = process.env.R7_PROMPT ?? 'reply with only the product of 6 and 7';
const REPLY = process.env.R7_REPLY ?? '42';

const fail = (why) => { console.error(`FAIL: ${why}`); process.exit(1); };

const browser = await chromium.launch({ args: ['--no-sandbox'] });
const page = await browser.newPage({
  viewport: { width: 393, height: 852 }, isMobile: true, hasTouch: true,
});
const sends = [];
page.on('request', r => {
  if (r.method() === 'POST' && r.url().includes('/send')) sends.push(r.url());
});

await page.goto(`http://127.0.0.1:${PORT}/`, { waitUntil: 'load' });
await page.waitForTimeout(4500);
const f = page.locator('input');
await f.nth(0).fill(HUB);
await f.nth(1).fill(TOKEN);
await page.getByText('Connect', { exact: true }).click();
await page.waitForTimeout(3500);
await page.getByText(WANT, { exact: false }).first().click();
await page.waitForTimeout(2500);

const composer = page.getByPlaceholder('Message the agent');
const box = await composer.boundingBox();
const send = await page.getByText('Send', { exact: true }).boundingBox();
console.log(`393x852: composer ${box.width.toFixed(0)}x${box.height.toFixed(0)}, send ${send.width.toFixed(0)}x${send.height.toFixed(0)}`);

// Nothing may overflow horizontally: a phone browser would scroll the whole page
// sideways, which is the classic tell of a desktop layout squeezed.
const scrollW = await page.evaluate(() => document.documentElement.scrollWidth);
if (scrollW > 393) fail(`the page is ${scrollW}px wide at a 393px viewport`);
console.log(`393x852: no horizontal overflow (scrollWidth ${scrollW})`);

await composer.click();
await composer.fill(PROMPT);
await page.screenshot({ path: `${OUT}/08-narrow-typed.png` });
await composer.press('Enter');
let ok = false;
for (let i = 0; i < 90; i++) {
  if (/reply in \d+ ms/.test(await page.innerText('body'))) { ok = true; break; }
  await page.waitForTimeout(2000);
}
if (!ok) fail('a send at 393px never finished');
if (sends.length !== 1) fail(`one Return must POST once, it POSTed ${sends.length} times`);
await page.screenshot({ path: `${OUT}/09-narrow-replied.png` });
const text = await page.innerText('body');
if (!text.includes(REPLY)) fail(`the reply ${REPLY} is not on screen at 393px`);
console.log(`393x852: ${text.match(/sent ·.*/)?.[0]}`);
await browser.close();
console.log('PASS: R7 narrow (393x852, real browser, real model)');
