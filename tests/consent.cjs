// Exercise authorization boundaries with the loopback model only.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

function fixture(dir) {
  const write = value => fs.writeFileSync(path.join(dir, 'state.js'), 'state(' + value + ')\n');
  write('A');
  return write;
}

function reply(items, n) {
  return items.map(({ id }) => ({ ids: [id], title: 'Revision ' + n, impact: 'Sets the state.' }));
}

function scenario(name, method, check) {
  test(name, () => runModelBrowser(fixture, reply, async (page, write, mock) => {
    const click = selector => page.locator(selector).click();
    const auto = page.locator('#ai-auto-update');
    const budget = page.locator('#full-budget');
    const changes = page.locator('#ai-changes');
    const topic = n => page.locator('.topic').filter({ hasText: 'Revision ' + n }).waitFor();
    const optIn = async () => {
      page.once('dialog', dialog => dialog.accept());
      await auto.check();
    };
    const change = async value => {
      write(value);
      await Promise.all([page.waitForResponse('**/api/files?mode=all&force=1'), click('#refresh')]);
      await page.locator('#refresh:not(.busy)').waitFor();
    };
    await click('#live[aria-pressed="true"]');
    await page.clock.install();
    const debounce = () => page.clock.fastForward(3200);
    await page.locator('#files .file').filter({ hasText: 'state.js' }).click();
    await click('#ai-toggle');
    await click('#ai-' + method);
    await click('#ai-current');
    await page.locator('#ai-base').fill(mock.endpoint);
    await page.locator('#ai-model').fill('local-mock');
    await page.locator('#ai-key').fill(mock.key);
    await check({ page, mock, click, auto, budget, changes, topic, optIn, change, debounce });
  }));
}

scenario('retrying a failed local scan still requires confirmation at the estimate', 'full',
  async ({ page, mock, click, budget }) => {
    await page.route('**/api/ai/plan', route => route.fulfill({
      status: 500, json: { error: 'Scan interrupted' },
    }), { times: 1 });
    await click('#ai-generate');
    await page.locator('#full-note').filter({ hasText: 'Scan interrupted' }).waitFor();
    assert.ok(await budget.isHidden());
    mock.count(0);
    await click('#full-run');
    await budget.waitFor();
    await page.locator('#full-run').waitFor();
    mock.count(0);
  });

scenario('a reverted change restores the quick tree and revoking a pending update prevents spending', 'quick',
  async ({ page, mock, click, auto, changes, topic, optIn, change, debounce }) => {
    await click('#ai-generate');
    await topic(1);
    await optIn();
    await change('B');
    await changes.waitFor();
    await change('A');
    await changes.waitFor({ state: 'hidden' });
    await debounce();
    await topic(1);
    await click('.topic .source');
    await page.locator('#ai-lines').filter({ hasText: 'state(A)' }).waitFor();
    await click('#ai-back');
    mock.count(1);

    let release;
    mock.pause = new Promise(resolve => { release = resolve; });
    await change('C');
    await Promise.all([page.waitForRequest('**/api/ai/start'), debounce()]);
    await auto.uncheck();
    await Promise.all([page.waitForResponse('**/api/ai/start'), release()]);
    await page.locator('#ai-setup:not([inert])').waitFor({ state: 'attached' });
    await debounce();
    assert.ok(!await auto.isChecked());
    mock.count(1);
  });

scenario('interrupting a budgeted automatic batch requires a new explicit start', 'full',
  async ({ mock, click, auto, budget, changes, topic, optIn, change, debounce }) => {
    await click('#ai-generate');
    await budget.fill('100000');
    await click('#full-run');
    await topic(1);
    await optIn();
    await change('B');
    await changes.waitFor();
    await mock.stopDuring(debounce, 1, () => change('C'));
    await changes.waitFor();
    assert.ok(!await auto.isChecked());
    await debounce();
    mock.count(2);
    await click('#ai-update');
    await budget.waitFor();
    mock.count(2);
    await click('#full-run');
    await topic(3);
    assert.match(mock.calls[2].items[0].evidence, /state\(C\)/);
    mock.count(3);
  });
