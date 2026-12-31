// Exercise both loading modes against a synthetic repository and a loopback
// model. No provider account, real key, browser extension or paid calls.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

function fixture(dir) {
  for (let n = 1; n <= 7; n++) {
    fs.writeFileSync(path.join(dir, '0' + n + '.js'), 'emit(' + n + ')\n');
  }
  const large = path.join(dir, 'generated.txt');
  fs.writeFileSync(large, 'first-marker\n' +
    'add a generated entry with a descriptive label\n'.repeat(100000) + 'last-marker\n');
  assert.ok(fs.statSync(large).size > 4 * 1024 * 1024);
  return large;
}

function reply(items, number) {
  // Both halves have descendants. An accidental recursive prefetch would
  // issue more calls than the two immediately below the first screen.
  const middle = Math.ceil(items.length / 2);
  return [items.slice(0, middle), items.slice(middle)].filter(part => part.length).map((part, i) => ({
    ids: part.map(item => item.id),
    title: 'Edit ' + number + '.' + (i + 1),
    impact: 'Callers see <b data-probe>new behavior</b>.',
  }));
}

async function review(page, large, mock) {
  const { endpoint, key, calls, count } = mock;
  const click = selector => page.locator(selector).click();
  const topics = page.locator('.topic');
  const visible = n => topics.filter({ hasText: 'Edit ' + n + '.1' }).waitFor();
  const source = n => topics.nth(n).locator('.source').click();
  const drill = n => topics.nth(n).locator('.drill').click();
  const lines = hasText => page.locator('#ai-lines').filter({ hasText }).waitFor();
  async function change(file, extra = 'external edit\n') {
    fs.appendFileSync(file, extra);
    await Promise.all([page.waitForResponse('**/api/files?mode=all&force=1'), click('#refresh')]);
    await page.locator('#refresh.busy').waitFor({ state: 'hidden' });
  }
  const largeFile = page.locator('#files .file').filter({ hasText: 'generated.txt' });
  let release;
  mock.pause = new Promise(resolve => { release = resolve; });
  // Oversized files must remain readable offline. Leaving the full-width
  // reader via the file rail must reveal the newly selected patch.
  await largeFile.click();
  const browse = page.locator('#message button').filter({ hasText: 'Browse changed lines' });
  await Promise.all([page.waitForResponse('**/api/lines'), browse.click()]);
  await lines('first-marker');
  await click('#ai-last');
  await lines('last-marker');
  await page.locator('#files .file').filter({ hasText: '07.js' }).click();
  await page.locator('#patch .ink').filter({ hasText: 'emit(7)' }).waitFor();
  assert.ok(!await page.locator('#ai-lines').isVisible());
  count(0);

  if (!await page.locator('#summary').isVisible()) await click('#ai-toggle');
  await click('#ai-demand');
  await page.locator('#ai-base').fill(endpoint);
  await page.locator('#ai-model').fill('local-mock');
  await page.locator('#ai-key').fill(key);
  await click('#ai-all');
  count(0);
  await click('#ai-generate');
  await page.locator('#ai-setup[inert]').waitFor();
  assert.ok(await page.locator('#ai-controls').evaluate(el => el.inert));
  release();
  await visible(1);
  count(1);
  assert.equal(await topics.count(), 2);
  assert.match(await topics.first().textContent(), /Callers see <b data-probe>/);
  assert.equal(await page.locator('[data-probe]').count(), 0);
  assert.match(await page.locator('#ai-usage').textContent(), /124/);
  assert.equal(calls[0].items.length, 8);
  await topics.first().hover();
  assert.equal(await page.locator('#files .related').count(), 4);
  await topics.nth(1).locator('.drill').focus();
  assert.equal(await page.locator('#files .related').filter({ hasText: 'generated.txt' }).count(), 1);
  const stored = await page.evaluate(() => JSON.stringify([localStorage, sessionStorage, location.href]));
  assert.ok(!stored.includes(key));

  await source(0);
  await lines('emit(1)');
  await page.locator('#patch .pointed').filter({ hasText: 'emit(1)' }).waitFor();
  await page.locator('#name').filter({ hasText: '01.js' }).waitFor();
  await click('#ai-back');
  await visible(1);
  count(1);
  await drill(0);
  await visible(2);
  await click('#ai-back');
  await visible(1);
  await drill(0);
  await visible(2);
  await click('#ai-back');
  await visible(1);
  count(2);

  // Only the unvisited half is missing. Switching back to on-demand and
  // entering that half should consume the prefetched response.
  await click('#ai-prefetch');
  await page.locator('#ai-usage').filter({ hasText: '372' }).waitFor();
  await page.locator('#ai-stop').waitFor({ state: 'hidden' });
  await click('#ai-demand');
  await drill(1);
  await visible(3);
  count(3);
  assert.deepEqual(calls.slice(1).map(call => call.items.length), [4, 4]);

  // Hold the first child request open. Stop must interrupt it and discard
  // the queued sibling, even while the panel stays open.
  await mock.stopDuring(() => click('#ai-prefetch'));
  await click('#ai-demand');
  await click('#ai-close');
  count(4);

  await largeFile.click();
  await click('#ai-toggle');
  if (!await page.locator('#ai-generate').isVisible()) await click('#ai-config');
  await click('#ai-current');
  await click('#ai-generate');
  await visible(5);
  assert.equal(await page.locator('#ai-scope').textContent(), 'generated.txt');
  assert.equal(await page.locator('#ai-content .ai-status').count(), 0);
  const samples = calls[4].items;
  assert.ok(samples.length <= 12 && samples.every(item => item.label.includes('generated.txt')));
  assert.ok(Buffer.byteLength(JSON.stringify(samples)) < 32000);
  assert.match(samples[0].evidence, /first-marker/);
  assert.match(samples.at(-1).evidence, /last-marker/);
  await topics.first().hover();
  const excerpt = page.locator('#patch .hover-lines .source-line').filter({ hasText: 'first-marker' });
  await excerpt.waitFor();
  await excerpt.hover();
  await page.locator('.topic.linked').first().waitFor();
  count(5);
  await source(0);
  await lines('first-marker');
  await click('#ai-next-page');
  await page.locator('#ai-lines').filter({ hasText: 'first-marker' }).waitFor({ state: 'hidden' });
  await lines('generated entry');
  await click('#ai-back');
  await source(1);
  await click('#ai-last');
  await lines('last-marker');
  await click('#ai-back');
  await visible(5);
  count(5);

  // A change outside this scope must preserve the tree and its server-side
  // references. Editing the selected file must discard both without a retry.
  await click('#live[aria-pressed="true"]');
  await change(path.join(path.dirname(large), '01.js'));
  await visible(5);
  await source(0);
  await lines('first-marker');
  await click('#ai-back');
  await visible(5);
  count(5);
  await change(large);
  await topics.first().waitFor({ state: 'hidden' });
  if (!await page.locator('#ai-forget').isVisible()) await click('#ai-config');
  await Promise.all([page.waitForResponse('**/api/ai/forget'), click('#ai-forget')]);
  assert.equal(await page.locator('#ai-key').inputValue(), '');
  count(5);

  // A source reference deep in a virtualized hunk should position the
  // editor on that line, even when the entire new file is one hunk.
  await change(path.join(path.dirname(large), '07.js'),
    Array.from({ length: 2000 }, (_, n) => 'log(' + (n + 2) + ')\n').join(''));
  await page.locator('#files .file').filter({ hasText: '07.js' }).click();
  await page.locator('#ai-key').fill(key);
  await click('#ai-current');
  await click('#ai-generate');
  await visible(6);
  await source(1);
  await click('#ai-last');
  await lines('log(2001)');
  const firstLine = Number(await page.locator('#ai-lines .ln').first().textContent());
  assert.ok(firstLine > 1900);
  await page.locator('#patch .pointed').filter({ hasText: 'log(' + firstLine + ')' }).waitFor();
  await page.keyboard.press('e');
  await page.locator('#text').waitFor();
  assert.equal(await page.locator('#text').evaluate(el => el.value.slice(0, el.selectionStart).split('\n').length), firstLine);
  await click('#cancel');
  count(6);
}

test('summarize a large diff on demand or one level ahead in Chromium', () =>
  runModelBrowser(fixture, reply, review));
