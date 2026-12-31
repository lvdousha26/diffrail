const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runBrowser } = require('./harness.cjs');

function fixture(dir) {
  fs.writeFileSync(path.join(dir, 'a.txt'), 'ordinary change\n');
  fs.writeFileSync(path.join(dir, 'large.txt'), 'first\n' + 'line\n'.repeat(100001) + 'last\n');
}

test('ordinary review skips model modules and the first settings action can retry', () =>
  runBrowser(fixture, async page => {
    const requested = [];
    page.on('request', req => requested.push(new URL(req.url()).pathname));
    await page.reload();
    await page.locator('#patch .ink').filter({ hasText: 'ordinary change' }).first().waitFor();
    await page.locator('#review').click();
    await page.locator('#refresh').click();
    await page.locator('#refresh.busy').waitFor({ state: 'hidden' });
    assert.ok(requested.includes('/app.mjs'));
    assert.deepEqual(requested.filter(p => /^\/(summary|summary-tree|hover|ask|full|risks|profile)\.mjs$/.test(p)), []);
    const modelRequests = () => requested.filter(p => p.startsWith('/api/ai/'));
    assert.deepEqual(modelRequests(), []);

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
  }));

test('a delayed panel respects file navigation and local paging never reads model settings', () =>
  runBrowser(fixture, async page => {
    const modelRequests = [];
    page.on('request', req => {
      const name = new URL(req.url()).pathname;
      if (name.startsWith('/api/ai/')) modelRequests.push(name);
    });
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
    assert.deepEqual(modelRequests, []);
    await page.locator('#ai-close').click();
    await Promise.all([page.waitForResponse('**/api/ai/profile'),
      page.locator('#message button').filter({ hasText: 'Summarize file' }).click()]);
    await page.locator('#ai-setup').waitFor();
    assert.equal(await page.locator('#ai-selected').textContent(), 'large.txt');
    assert.deepEqual(modelRequests, ['/api/ai/profile']);
  }));
