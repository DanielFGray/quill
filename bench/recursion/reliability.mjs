// Reliability test runner for design.md#stack-safe-recursion stack-safety candidates.
// Launches Chromium, Firefox, and WebKit via Playwright,
// injects the browser-side test code, and collects results.
// Run with: node bench/recursion/reliability.mjs
// WebKit needs libicu/libflite on this Arch host; set LD_LIBRARY_PATH to
// ~/.cache/quill-webkit-libs/x86_64-linux-gnu before launching WebKit.

import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { readFileSync } from 'node:fs';
import { execSync } from 'node:child_process';

const __dirname = dirname(fileURLToPath(import.meta.url));
const playgroundDir = join(__dirname, '../../playground');
const require = createRequire(join(playgroundDir, 'package.json'));
const { chromium, firefox, webkit } = require('playwright');

const testCode = readFileSync(join(__dirname, 'reliability-page.mjs'), 'utf-8');

const LD_LIBRARY_PATH = '/home/dan/.cache/quill-webkit-libs/x86_64-linux-gnu';

async function testEngine(browserType, engineName) {
  const start = process.hrtime.bigint();
  const browser = await browserType.launch({ headless: true });
  const page = await browser.newPage();

  // Inject the test code as a classic script (not a module).
  await page.setContent('<html><body></body></html>');
  await page.addScriptTag({ content: testCode });

  const results = await page.evaluate(() => window.__reliabilityResults);
  await browser.close();

  const elapsed = Number(process.hrtime.bigint() - start) / 1e6;
  const uptime = execSync('uptime', { encoding: 'utf8' }).trim();

  return { engine: engineName, elapsedMs: +elapsed.toFixed(1), load: uptime, ...results };
}

async function main() {
  console.log(`Reliability tests started at ${new Date().toISOString()}`);
  console.log(`node=${process.version} playwright=${require('playwright/package.json').version}`);

  // --- Chromium (V8) ---
  console.log('\n=== Chromium (V8) ===');
  const chromiumResults = await testEngine(chromium, 'chromium/v8');
  console.log(JSON.stringify(chromiumResults, null, 2));

  // --- Firefox (SpiderMonkey) ---
  console.log('\n=== Firefox (SpiderMonkey) ===');
  const firefoxResults = await testEngine(firefox, 'firefox/spidermonkey');
  console.log(JSON.stringify(firefoxResults, null, 2));

  // --- WebKit (JavaScriptCore) ---
  console.log('\n=== WebKit (JavaScriptCore) ===');
  const oldLd = process.env.LD_LIBRARY_PATH;
  process.env.LD_LIBRARY_PATH = LD_LIBRARY_PATH + (oldLd ? ':' + oldLd : '');
  const webkitResults = await testEngine(webkit, 'webkit/javascriptcore');
  process.env.LD_LIBRARY_PATH = oldLd;
  console.log(JSON.stringify(webkitResults, null, 2));

  // --- Combined summary ---
  const all = [chromiumResults, firefoxResults, webkitResults];
  const summary = {
    engines: all.map(r => r.engine),
    overflowDepth: Object.fromEntries(all.map(r => [r.engine, r.overflowDepth])),
    catch1000: Object.fromEntries(all.map(r => [r.engine, r.catch1000])),
    reliability: Object.fromEntries(all.map(r => [r.engine, r.reliability])),
    postOverflow: Object.fromEntries(all.map(r => [r.engine, r.postOverflow])),
    tryFinally: Object.fromEntries(all.map(r => [r.engine, r.tryFinally])),
  };
  console.log('\n=== Summary ===');
  console.log(JSON.stringify(summary, null, 2));
}

main().catch(err => {
  console.error('Fatal error:', err.message || err);
  process.exit(1);
});
