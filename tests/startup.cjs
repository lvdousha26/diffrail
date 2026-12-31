const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

// Each stage gets a new process, port and browser context. Only the
// disposable Windows profile and the opt-in topic cache survive.
const windows = { skip: process.platform !== 'win32' };
function fixture(dir) {
  for (let i = 0; i < 6; i++) fs.writeFileSync(path.join(dir, i + '.js'), 'check(' + i + ')\n');
  return dir;
}

function reply(items, n, system) {
  const row = ids => ({ ids, title: 'Review ' + n + '.' + ids[0], impact: 'Check the result.' });
  const half = Math.ceil(items.length / 2);
  const ids = items.map(item => item.id);
  const topics = [row(ids.slice(0, half)), row(ids.slice(half))];
  if (system.startsWith('TREE.')) return { groups: ids.map(id => row([id])), topics };
  return topics;
}

async function save(page, mock) {
  await page.locator('#ai-save-profile').waitFor();
  assert.equal(await page.getAttribute('#ai-prefetch', 'aria-pressed'), 'true');
  assert.equal(await page.isChecked('#ai-persist'), false);
  mock.count(0);
  await mock.configure();
  await page.click('#ai-save-profile');
  await page.locator('#ai-key[placeholder="Saved"]').waitFor();
  await page.check('#ai-persist');
}

function watch(page) {
  page.restore = page.waitForResponse('**/api/ai/restore');
}

test('desktop opens topics, prefetches one level only after generation and restores without spending', windows, () => {
  let stage = 0;
  return runModelBrowser(fixture, reply, [
    async (page, dir, mock) => {
      await save(page, mock);
      await page.click('#ai-generate');
      await page.locator('#ai-usage').filter({ hasText: '372 tokens' }).waitFor();
      await page.locator('#ai-stop').waitFor({ state: 'hidden' });
      mock.count(3);
      assert.deepEqual(mock.calls.map(c => c.items.length), [6, 3, 3]);
    },
    async (page, dir, mock) => {
      const hit = await (await page.restore).json();
      assert.equal(hit.cached, true);
      await page.locator('.topic').first().waitFor();
      assert.match(await page.innerText('#ai-usage'), /0 requests/);
      await page.locator('.drill').first().click();
      await page.locator('.topic-parent').waitFor();
      await page.locator('.drill').first().click();
      await page.locator('#ai-generate-branch').waitFor();
      await page.click('#ai-demand');
      await page.click('#ai-prefetch');
      mock.count(3);
      await page.click('#ai-generate-branch');
      await page.locator('.topic').first().waitFor();
      mock.count(4);
      fs.appendFileSync(path.join(dir, '0.js'), 'changed()\n');
    },
    async (page, _, mock) => {
      const miss = await (await page.restore).json();
      assert.deepEqual(miss, { cached: false });
      await page.locator('#ai-setup:not([aria-busy])').waitFor();
      assert.equal(await page.locator('.topic').count(), 0);
      assert.equal(await page.isEnabled('#ai-generate'), true);
      mock.count(4);
    },
  ], { beforeOpen(page) { if (stage++) watch(page); } });
});

for (const mode of ['smart', 'full']) {
  test('restoring ' + mode + ' topics never starts a paid step', windows, () =>
    runModelBrowser(fixture, reply, [
      async (page, _, mock) => {
        await save(page, mock);
        await page.click('#ai-' + mode);
        if (mode === 'smart') await page.selectOption('#ai-context', '8192');
        await page.click('#ai-generate');
        await page.locator('#full-run').waitFor();
        mock.count(0);
        await page.click('#full-run');
        await page.locator('.topic').first().waitFor();
        mock.count(1);
      },
      async (page, dir, mock) => {
        await page.locator('.topic').first().waitFor();
        assert.equal(await page.isVisible('#full-progress'), true);
        await page.locator('.drill').first().click();
        await page.locator(mode === 'smart' ? '#ai-generate-branch' : '.topic').first().waitFor();
        if (mode === 'smart') {
          // A free restore must not bypass the confirmation for an
          // automatic update that would change from direct to batched.
          await page.click('#ai-back');
          await page.click('#live[aria-pressed="true"]');
          await page.clock.install();
          page.once('dialog', dialog => dialog.accept());
          await page.check('#ai-auto-update');
          for (let i = 0; i < 16; i++) {
            fs.writeFileSync(path.join(dir, i + '.js'), 'check(' + i + ', "' + 'row '.repeat(500) + '")\n');
          }
          await page.click('#refresh');
          await page.locator('#ai-changes').waitFor();
          await page.clock.fastForward(3200);
          await page.locator('#full-note').filter({ hasText: 'Check the batch estimate' }).waitFor();
          assert.equal(await page.isChecked('#ai-auto-update'), false);
        }
        mock.count(1);
      },
    ]));
}
