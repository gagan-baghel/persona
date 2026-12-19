import assert from 'node:assert/strict';
import { existsSync, writeFileSync } from 'node:fs';
import { setTimeout } from 'node:timers/promises';
import { chromium } from 'playwright-core';

const browser = await chromium.launch({ executablePath: process.argv[2] });
try {
  const page = await browser.newPage();
  const traffic = [];
  page.on('pageerror', error => { throw error; });
  page.on('response', response => {
    if (response.url().endsWith('/read-settings')) traffic.push([response.request().method(), response.status()]);
  });
  await page.goto(process.argv[3]);
  const hello = JSON.parse(process.env.DRILL_HELLO);
  if (hello) {
    assert(await page.evaluate(value => window.probe.legacy(value), hello));
  } else {
    await page.route('**/api/v1/**', async route => {
      const headers = await route.request().allHeaders();
      await route.continue({ headers: { ...headers, 'x-persona-client-protocol': '1' } });
    });
    await page.evaluate(token => window.probe.prepare(token), process.env.CUTOVER_DRILL_TOKEN);
    writeFileSync('tab-ready', '');
    while (!existsSync('tab-resume')) await setTimeout(100);
    assert(await page.evaluate(() => window.probe.exercise()));
    assert.deepEqual(traffic, [['GET', 200], ['GET', 409]]);
    await page.getByRole('button', { name: 'Reload' }).waitFor();
    await page.getByText('Your unsent draft is saved.', { exact: false }).waitFor();
  }
} finally {
  await browser.close();
}
