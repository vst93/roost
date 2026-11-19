// R7's negative control: the same window, a hub started *without* --allow-origin.
//
// If this still listed sessions then the main run's assertions would prove
// nothing about CORS — the browser would have been reading a hub it should not
// be able to read. The failure that must appear is the browser's own CORS
// refusal, in the app's own error line (not a fake one we printed).
import { chromium } from 'playwright';

const OUT = process.env.R7_OUT;
const HUB = process.env.R7_NOCORS;
const TOKEN = process.env.R7_TOKEN;
const PORT = process.env.R7_PORT ?? '8791';

const browser = await chromium.launch({ args: ['--no-sandbox'] });
const page = await browser.newPage({ viewport: { width: 1000, height: 760 } });
const console_ = [];
page.on('console', m => console_.push(m.text()));

await page.goto(`http://127.0.0.1:${PORT}/`, { waitUntil: 'load' });
await page.waitForTimeout(4500);
const fields = page.locator('input');
await fields.nth(0).fill(HUB);
await fields.nth(1).fill(TOKEN);
await page.getByText('Connect', { exact: true }).click();
await page.waitForTimeout(4000);
await page.screenshot({ path: `${OUT}/06-cors-off.png` });

const text = await page.innerText('body');
await browser.close();

if (/\d+ sessions/.test(text)) {
  console.error(`FAIL: a hub without --allow-origin was still readable — CORS is not what blocked it: ${text.slice(0, 300)}`);
  process.exit(1);
}
if (!/cannot list:/.test(text)) {
  console.error(`FAIL: the app did not report the refusal: ${text.slice(0, 300)}`);
  process.exit(1);
}
const cors = console_.find(l => l.includes('CORS'));
if (!cors) {
  console.error('FAIL: no CORS refusal in the browser console — nothing proves this was CORS');
  process.exit(1);
}
console.log(`PASS: a hub without --allow-origin is refused by the browser (${cors.slice(0, 120)}…)`);
