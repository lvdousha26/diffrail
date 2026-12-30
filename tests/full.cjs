// Exercise the complete review path against a loopback model.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

const changes = Array.from({ length: 37 }, (_, i) =>
  i === 12 ? 'if (!isAdmin) return denyAccess()' : 'checkedAction(' + i + ')');
const before = i => 'legacyAction(' + i + ')';

function fixture(dir, git) {
  const file = path.join(dir, 'policy.js');
  const write = lines => fs.writeFileSync(file, lines.map((line, i) =>
    'function rule' + i + '() {\n' + line + '\n}\n' + '// unchanged\n'.repeat(8)).join(''));
  write(changes.map((_, i) => before(i)));
  git('add', 'policy.js');
  git('-c', 'user.name=Diffrail', '-c', 'user.email=test@example.invalid', 'commit', '-qm', 'base');
  write(changes);
  return write;
}

function reply(items, number, system) {
  if (system.includes('BLOCKS')) return items.map(item => ({
    ids: [item.id],
    title: 'Update rule ' + /legacyAction\((\d+)\)/.exec(item.evidence)[1],
    impact: 'Changes who can invoke this action.',
  }));
  const count = Math.ceil(items.length / 4);
  const size = Math.ceil(items.length / count);
  return Array.from({ length: count }, (_, i) => ({
    ids: items.slice(i * size, (i + 1) * size).map(item => item.id),
    title: 'Combine rules ' + number + '.' + i,
    impact: 'These actions share an access policy.',
  }));
}

function checkCoverage(calls) {
  const complete = calls.filter(call => !call.interrupted);
  assert.ok(complete.every(call => /BLOCKS|MERGE/.test(call.system)));
  const blocks = complete.filter(call => call.system.includes('BLOCKS')).flatMap(call => call.items);
  assert.equal(blocks.length, changes.length);
  for (const [i, line] of changes.entries()) {
    assert.ok(blocks.some(item => !item.partial &&
      item.evidence.includes('-' + before(i)) && item.evidence.includes('+' + line)), 'missing rule ' + i);
  }
  const merges = complete.filter(call => call.system.includes('MERGE'));
  assert.ok(merges.length >= 2);
  assert.ok(merges.some(call => call.body.includes('Combine rules')), 'expected a recursive merge');
  for (const { body, items } of merges) {
    assert.ok(items.length >= 5 && items.length <= 12);
    assert.doesNotMatch(body, /legacyAction|checkedAction|denyAccess/);
  }
}

async function review(page, write, mock) {
  const { count, calls } = mock;
  const click = selector => page.locator(selector).click();
  const run = () => click('#full-run');
  const budget = page.locator('#full-budget');
  const topics = page.locator('.topic');
  const first = topics.first();
  const progress = n => page.locator('#full-progress').filter({
    hasText: new RegExp('\\b' + n + '\\s*/\\s*' + changes.length + '\\b'),
  }).waitFor();
  const noBorder = async selector => {
    const style = await page.locator(selector).first().evaluate(el => {
      const { boxShadow, borderLeftWidth, outlineStyle } = getComputedStyle(el);
      return [boxShadow, borderLeftWidth, outlineStyle];
    });
    assert.deepEqual(style, ['none', '0px', 'none'], selector);
  };

  await click('#live[aria-pressed="true"]');
  await page.locator('#files .file').filter({ hasText: 'policy.js' }).click();
  await noBorder('#patch .hunk.current');
  await page.locator('#ai-toggle svg').waitFor();
  assert.equal((await page.locator('#ai-toggle').textContent()).trim(), '');
  await click('#ai-toggle');
  await page.locator('#ai-quick[aria-pressed="true"]').waitFor();
  await click('#ai-full');
  await page.locator('#ai-full[aria-pressed="true"]').waitFor();
  assert.doesNotMatch(await page.locator('#ai-title').textContent(), /AI\s*(summary|摘要)/i);
  await mock.configure();
  await click('#ai-all');
  await click('#ai-generate');
  await progress(0);
  count(0);

  await budget.fill('1');
  const [paused] = await Promise.all([page.waitForResponse('**/api/ai/step'), run()]);
  const plan = await paused.json();
  assert.equal(plan.phase, 'budget');
  assert.equal(plan.strategy, 'batch');
  count(0);
  // A narrow budget must restrict the wave to one batch even when four
  // are ready. After lifting that limit, stop all three pending requests.
  await budget.fill(String(plan.nextCost));
  await run();
  await progress(12);
  await page.locator('#full-run').waitFor();
  count(1);
  await budget.fill('');
  await mock.stopDuring(run, 3);
  assert.deepEqual(calls.slice(1).map(call => call.items.length).sort((a, b) => a - b), [1, 12, 12]);
  await progress(12);
  await run();
  await first.waitFor();
  await progress(changes.length);
  const requests = calls.length;
  checkCoverage(calls);
  const roots = await topics.count();
  assert.ok(roots >= 2 && roots <= 4);
  await first.hover();
  await noBorder('#files .file.related');

  // Follow a branch to the exact local hunk with no more model calls.
  const title = first.locator('.topic-copy b');
  let depth = 0;
  while ((await title.textContent()).startsWith('Combine rules')) {
    assert.ok(++depth <= 5);
    const parent = await title.textContent();
    await first.locator('.drill').click();
    await page.locator('.topic-parent').filter({ hasText: parent }).waitFor();
    assert.ok(await topics.count() <= 4);
  }
  assert.ok(depth >= 2);
  const index = Number(/^Update rule (\d+)$/.exec(await title.textContent())[1]);
  await first.locator('.source').click();
  await page.locator('#ai-lines').filter({ hasText: changes[index] }).waitFor();
  assert.equal(await page.locator('#ai-lines .source-line').count(), 2);
  await noBorder('#patch .pointed');
  await click('#ai-back');
  await first.waitFor();
  count(requests);

  await click('#ai-config');
  const revised = 'if (!isOwner) return denyAccess()';
  write(changes.map((line, i) => i === 12 ? revised : line));
  await Promise.all([page.waitForResponse('**/api/files?mode=all&force=1'), click('#refresh')]);
  await page.locator('#refresh.busy').waitFor({ state: 'hidden' });
  await click('#ai-full');
  await click('#ai-generate');
  await progress(changes.length - 1);
  count(requests);
  await run();
  await first.waitFor();
  await progress(changes.length);
  const fresh = calls.slice(requests).filter(call => call.system.includes('BLOCKS')).flatMap(call => call.items);
  assert.equal(fresh.length, 1);
  assert.ok(fresh[0].evidence.includes(revised));
}

test('review all diff blocks, pause, resume and reuse unchanged work in Chromium', () =>
  runModelBrowser(fixture, reply, review));
