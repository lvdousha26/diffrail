const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runBrowser } = require('./harness.cjs');

function fixture(dir) {
  fs.writeFileSync(path.join(dir, 'a.txt'), 'ordinary change\n');
  fs.writeFileSync(path.join(dir, 'large.txt'), 'first\n' + 'line\n'.repeat(100001) + 'last\n');
}

const narrow = { width: 880, height: 760 };

function observe(input, review, viewport) {
  const requested = [];
  const modelRequests = () => requested.filter(p => p.startsWith('/api/ai/'));
  const unloaded = () => {
    assert.ok(requested.includes('/app.mjs'));
    assert.deepEqual(requested.filter(p => /^\/(summary|summary-tree|hover|ask|full|risks|profile)\.mjs$/.test(p)), []);
    assert.deepEqual(modelRequests(), []);
  };
  return runBrowser(input, page => review(page, modelRequests, unloaded), {
    viewport,
    beforeOpen(page) {
      page.on('request', req => requested.push(new URL(req.url()).pathname));
    },
  });
}

test('a clean desktop workspace skips model modules and profile loading', () =>
  observe(() => {}, async (page, _, unloaded) => {
    await page.locator('#message').filter({ hasText: 'Working tree clean' }).waitFor();
    assert.ok(await page.locator('#summary').isHidden());
    unloaded();
  }));

test('desktop changes open topics with prefetch selected and refresh respects closing the panel', () =>
  observe(fixture, async (page, modelRequests) => {
    await page.locator('#ai-setup').waitFor();
    assert.equal(await page.locator('#ai-toggle').getAttribute('aria-expanded'), 'true');
    assert.equal(await page.locator('#ai-prefetch').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('#ai-demand').getAttribute('aria-pressed'), 'false');
    await page.locator('#ai-close').click();
    await Promise.all([page.waitForResponse('**/api/files?mode=all&force=1'), page.locator('#refresh').click()]);
    await page.locator('#refresh.busy').waitFor({ state: 'hidden' });
    assert.ok(await page.locator('#summary').isHidden());
    assert.deepEqual(modelRequests(), ['/api/ai/profile']);
  }));

test('a file switch during startup opens topics for the latest selection', () => {
  const pending = Promise.withResolvers();
  return runBrowser(fixture, async page => {
    const route = await pending.promise;
    await page.locator('#files .file').filter({ hasText: 'large.txt' }).click();
    await route.continue();
    await page.click('#ai-current');
    assert.equal(await page.textContent('#ai-selected'), 'large.txt');
  }, {
    beforeOpen: page => page.route('**/summary.mjs', route => pending.resolve(route), { times: 1 }),
  });
});

test('narrow review skips model modules and the first settings action can retry', () =>
  observe(fixture, async (page, modelRequests, unloaded) => {
    await page.locator('#patch .ink').filter({ hasText: 'ordinary change' }).first().waitFor();
    await page.locator('#review').click();
    await page.locator('#refresh').click();
    await page.locator('#refresh.busy').waitFor({ state: 'hidden' });
    assert.ok(await page.locator('#summary').isHidden());
    unloaded();

    await page.route('**/summary.mjs', route => route.abort(), { times: 1 });
    await page.locator('#ai-toggle').click();
    await page.locator('#toast').filter({ hasText: 'Try again' }).waitFor();
    assert.ok(await page.locator('#summary').isHidden());
    assert.deepEqual(modelRequests(), []);

    await page.locator('#settings').click();
    await Promise.all([page.waitForResponse('**/api/ai/profile'), page.locator('#ai-settings').click()]);
    await page.locator('#ai-setup').waitFor();
    await page.locator('#ai-current').click();
    assert.equal(await page.locator('#ai-selected').textContent(), 'a.txt');
    await page.locator('#ai-close').click();
    await page.locator('#ai-toggle').click();
    await page.locator('#ai-setup').waitFor();
    assert.deepEqual(modelRequests(), ['/api/ai/profile']);
  }, narrow));

test('a delayed panel respects file navigation and local paging never reads model settings', () =>
  observe(fixture, async (page, modelRequests) => {
    const file = name => page.locator('#files .file').filter({ hasText: name });
    const browse = () => page.locator('#message button').filter({ hasText: 'Browse changed lines' }).click();
    let release;
    const held = new Promise(resolve => { release = resolve; });
    await page.route('**/summary.mjs', async route => { await held; await route.continue(); });
    await file('large.txt').click();
    await Promise.all([page.waitForRequest('**/summary.mjs'), browse()]);
    await page.locator('#ai-toggle[aria-busy="true"]').waitFor();
    await file('a.txt').click();
    release();
    await page.locator('#patch .ink').filter({ hasText: 'ordinary change' }).first().waitFor();
    assert.ok(await page.locator('#summary').isHidden());
    await file('large.txt').click();
    await browse();
    await page.locator('#ai-lines').filter({ hasText: 'first' }).waitFor();
    await page.locator('#ai-last').click();
    await page.locator('#ai-lines').filter({ hasText: 'last' }).waitFor();
    assert.deepEqual(modelRequests(), []);
    await page.locator('#ai-close').click();
    await Promise.all([page.waitForResponse('**/api/ai/profile'),
      page.locator('#message button').filter({ hasText: 'Summarize file' }).click()]);
    await page.locator('#ai-setup').waitFor();
    assert.equal(await page.locator('#ai-selected').textContent(), 'large.txt');
    assert.deepEqual(modelRequests(), ['/api/ai/profile']);
  }, narrow));
