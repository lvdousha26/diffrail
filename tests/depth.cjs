const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

const file = i => 'rule-' + String(i).padStart(3, '0') + '.js';
const code = i => 'applyRule(' + i + ')';
const title = i => 'Apply rule ' + i;

function fixture(dir) {
  for (let i = 1; i <= 130; i++) fs.writeFileSync(path.join(dir, file(i)), code(i) + '\n');
}

function reply(items, number, system) {
  const group = (title, children) => ({
    title, ids: children.map(item => item.id), impact: 'Changes the selected rules.',
  });
  if (system.includes('BLOCKS')) return items.map(item =>
    group(title(/applyRule\((\d+)\)/.exec(item.evidence)[1]), [item]));
  // Preserve source order through 130 -> 44 -> 16 -> 8 -> 4. The first
  // third-level topic then has six leaves across two intermediate branches.
  const count = Math.min(4, Math.ceil(items.length / 2));
  const boundary = i => Math.floor(i * items.length / count);
  return Array.from({ length: count }, (_, i) =>
    group('Section ' + number + '.' + i, items.slice(boundary(i), boundary(i + 1))));
}

async function review(page, _, mock) {
  const click = selector => page.locator(selector).click();
  const rows = page.locator('.topic');
  const labels = rows.locator('.topic-copy b');
  const scope = page.locator('#ai-scope');
  const trail = page.locator('#ai-trail button');
  const usage = page.locator('#ai-usage');
  await page.locator('#files .file').first().waitFor();
  await click('#live[aria-pressed="true"]');
  await click('#ai-toggle');
  await click('#ai-full');
  await page.locator('#ai-base').fill(mock.endpoint);
  await page.locator('#ai-model').fill('local-mock');
  await page.locator('#ai-key').fill(mock.key);
  await click('#ai-all');
  await click('#ai-generate');
  await page.locator('#full-progress').filter({ hasText: '0 / 130' }).waitFor();
  mock.count(0);
  await click('#full-run');
  await rows.first().waitFor();
  assert.match(await page.locator('#full-progress').textContent(), /130 \/ 130/);
  const calls = mock.calls.length;
  const tokens = await usage.textContent();
  assert.equal(mock.calls.filter(c => c.system.includes('BLOCKS')).flatMap(c => c.items).length, 130);
  assert.ok(mock.calls.some(c => c.system.includes('MERGE')));

  const pathTitles = [];
  async function level(depth) {
    await rows.first().waitFor();
    assert.equal(await scope.textContent(), depth === 1 ? '130 files' : 'Level ' + depth);
    assert.deepEqual(await trail.allTextContents(), ['All topics', ...pathTitles].slice(0, depth - 1));
    assert.equal(await scope.getAttribute('title'), ['130 files', ...pathTitles.slice(0, depth - 1)].join(' / '));
    assert.ok(await rows.count() <= 4);
    mock.count(calls);
    assert.equal(await usage.textContent(), tokens);
  }
  async function descend(start) {
    for (let depth = start; depth < 4; depth++) {
      const first = await labels.first().textContent();
      pathTitles[depth - 1] ??= first;
      assert.equal(first, pathTitles[depth - 1]);
      await rows.first().locator('.drill').click();
      await level(depth + 1);
    }
  }
  async function blocks(index) {
    await level(4);
    const ids = index === 1 ? [1, 2, 3, 4] : [5, 6];
    assert.deepEqual(await labels.allTextContents(), ids.map(title));
    assert.equal(await page.locator('.block-pages input').inputValue(), String(index));
    assert.equal(await page.locator('#block-prev').isDisabled(), index === 1);
    assert.equal(await page.locator('#block-next').isDisabled(), index === 2);
    assert.equal(await rows.locator('.drill[title="Source"]').count(), ids.length);
    assert.equal(await rows.locator('.source').count(), ids.length);
  }
  async function source(row, id, button) {
    await rows.nth(row).locator(button).click();
    await page.locator('#ai-lines').waitFor();
    assert.equal(await page.locator('.source-path').textContent(), file(id));
    assert.deepEqual(await page.locator('#ai-lines code').allTextContents(), [code(id)]);
    await click('#ai-back');
  }

  await level(1);
  await descend(1);
  await blocks(1);
  await source(3, 4, '.drill');
  await blocks(1);
  await click('#block-next');
  await blocks(2);
  await source(0, 5, '.source');
  await blocks(2);
  await click('#block-prev');
  await blocks(1);
  await click('#block-next');
  await blocks(2);
  await trail.nth(1).click();
  await level(2);
  await descend(2);
  await blocks(2);
  await trail.first().click();
  await level(1);
  await descend(1);
  await blocks(2);
  await source(1, 6, '.drill');
  await blocks(2);
}

test('page through fourth-level source blocks and revisit ancestors without model calls', () =>
  runModelBrowser(fixture, reply, review));
