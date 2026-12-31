const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

function fixture(dir) {
  for (let i = 0; i < 6; i++) fs.writeFileSync(path.join(dir, i + '.js'), 'cacheProbe(' + i + ')\n');
  return path.join(dir, '.git', 'cache', ...(process.platform === 'darwin' ? ['Library', 'Caches'] : []), 'diffrail-topics');
}

function reply(items, _, system) {
  const topic = ids => ({ title: 'Apply rules ' + ids[0], impact: 'Changes the matching order.', ids });
  const topics = [topic([1, 2, 3]), topic([4, 5, 6])];
  if (system.startsWith('TREE.')) return { groups: items.map(item => topic([item.id])), topics };
  return topics;
}

async function verify(page, dir, mock) {
  const click = selector => page.locator(selector).click();
  const toggle = page.locator('#ai-persist');
  const review = async (full, reuse) => {
    await page.locator('#files .file').first().waitFor();
    await click('#ai-toggle');
    await toggle.waitFor();
    assert.equal(await toggle.isChecked(), false);
    assert.equal(await page.locator('#ai-key').inputValue(), '');
    await mock.configure();
    await toggle.check();
    if (full) await click('#ai-full');
    await click('#ai-generate');
    if (full) {
      await page.locator('#full-stage').filter({ hasText: reuse ? 'Ready from cache' : 'Single-request tree' }).waitFor();
      await click('#full-run');
    }
    const row = page.locator('.topic').first();
    await row.waitFor();
    if (full) {
      await row.locator('.drill').click();
      await page.locator('.topic-parent').waitFor();
      await page.locator('.topic-file').nth(2).click();
      await page.locator('#name').filter({ hasText: '2.js' }).waitFor();
    }
  };

  await review(true, false);
  mock.count(1);
  const entries = () => fs.readdirSync(dir);
  assert.equal(entries().length, 1, 'cache must be inside the test fixture');
  const raw = fs.readFileSync(path.join(dir, entries()[0]), 'utf8');
  for (const text of [mock.key, mock.endpoint, 'cacheProbe', '0.js', 'private-marker']) assert.ok(!raw.includes(text));
  await page.reload();
  await review(true, true);
  mock.count(1);
  await page.reload();
  await review(false, false);
  mock.count(2);
  assert.equal(entries().length, 2);
  await page.reload();
  await review(false, true);
  mock.count(2);
  await click('#ai-config');
  await Promise.all([page.waitForResponse('**/api/ai/forget'), click('#ai-forget')]);
  assert.deepEqual(entries(), []);

  await page.reload();
  await review(true, false);
  mock.count(3);
  await click('#ai-config');
  page.once('dialog', dialog => dialog.accept());
  await click('#ai-clear-cache');
  await page.locator('#ai-notice').filter({ hasText: 'Disk cache cleared' }).waitFor();
  assert.deepEqual(entries(), []);
  assert.equal(await toggle.isChecked(), false);
  mock.count(3);
}

test('opt-in quick and full caches survive reloads, rebind files and support removal', () =>
  runModelBrowser(fixture, reply, verify, { cacheHome: true }));
