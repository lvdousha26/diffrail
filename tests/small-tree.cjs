const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

const file = n => 'rule-' + String(n).padStart(2, '0') + '.js';
const branches = [[1, 4, 7, 10], [2, 5, 8, 11], [3, 6, 9, 12]];

function fixture(dir) {
  const write = (n, value) => fs.writeFileSync(path.join(dir, file(n)), 'applyRule(' + value + ')\n');
  for (let n = 1; n <= 12; n++) write(n, n);
  return { dir, write };
}

function reply(items, _, system) {
  const topic = (ids, i) => ({ ids, title: 'Policy ' + i, impact: 'Adjusts the matching rules.' });
  if (system.startsWith('MERGE.')) return [[1, 2, 3], [4, 5, 6]].map(topic);
  // Deliberately reverse the leaf results. Groups reference original IDs.
  const groups = items.map(({ id, evidence }) => ({
    ids: [id], title: 'Rule ' + /applyRule\((\d+)\)/.exec(evidence)[1], impact: 'Checks the input.',
  })).reverse();
  return system.startsWith('TREE.') ? { groups, topics: branches.map(topic) } : groups;
}

async function review(page, { dir, write }, mock) {
  const click = selector => page.locator(selector).click();
  const rows = page.locator('.topic');
  const titles = rows.locator('.topic-copy b');
  const run = () => click('#full-run');
  await page.locator('#files .file').first().waitFor();
  await click('#live[aria-pressed="true"]');
  await click('#ai-toggle');
  await click('#ai-full');
  await mock.configure();
  await click('#ai-all');
  await click('#ai-generate');
  await page.locator('#full-progress').filter({ hasText: '0 / 12' }).waitFor();
  mock.count(0);
  const [step] = await Promise.all([page.waitForResponse('**/api/ai/step'), run()]);
  const result = await step.json();
  assert.equal(result.strategy, 'tree');
  assert.equal(result.phase, 'done');
  assert.equal(result.covered, 12);
  await rows.first().waitFor();
  mock.count(1);
  assert.match(mock.calls[0].system, /^TREE\./);
  assert.equal(mock.calls[0].items.length, 12);
  assert.deepEqual(await titles.allTextContents(), ['Policy 0', 'Policy 1', 'Policy 2']);

  await rows.first().locator('.source').click();
  await click('#ai-next-file');
  await page.locator('#ai-lines').filter({ hasText: 'applyRule(4)' }).waitFor();
  assert.equal(await page.locator('#name').textContent(), file(4));
  await click('#ai-back');
  for (const [i, ids] of branches.entries()) {
    await rows.nth(i).locator('.drill').click();
    await page.locator('.topic-parent').filter({ hasText: 'Policy ' + i }).waitFor();
    await titles.nth(ids.length - 1).waitFor();
    assert.deepEqual(await titles.allTextContents(), ids.map(id => 'Rule ' + id));
    await click('#ai-trail button');
    mock.count(1);
  }

  // Only a single input changed. Keep the two unaffected branches intact
  // and send summaries alone for the resulting six-node merge.
  write(4, 404);
  await Promise.all([page.waitForResponse('**/api/files?mode=all&force=1'), click('#refresh')]);
  await page.locator('.outdated').filter({ hasText: 'Policy 0' }).waitFor();
  assert.deepEqual(await titles.allTextContents(), ['Policy 1', 'Policy 2']);
  await click('#ai-update');
  await page.locator('#full-progress').filter({ hasText: '11 / 12' }).waitFor();
  mock.count(1);
  await run();
  await rows.first().waitFor();
  mock.count(3);
  const [, block, merge] = mock.calls;
  assert.match(block.system, /^BLOCKS\./);
  assert.equal(block.items.length, 1);
  assert.match(block.items[0].evidence, /applyRule\(404\)/);
  assert.match(merge.system, /^MERGE\./);
  assert.doesNotMatch(merge.body, /applyRule/);
  assert.deepEqual(merge.items.map(item => item.label).sort(),
    ['Policy 1', 'Policy 2', 'Rule 1', 'Rule 10', 'Rule 404', 'Rule 7']);
  assert.ok(!fs.existsSync(path.join(dir, '.git', 'cache')), 'disk caching must be opt-in');
}

test('build twelve leaves and topics in one call, navigate locally and update one leaf', () =>
  runModelBrowser(fixture, reply, review, { cacheHome: true }));
