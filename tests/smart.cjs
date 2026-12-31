const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

// Larger than a 12-item packet or an 8K context, but easy to read in 64K.
const rows = Array.from({ length: 16 }, (_, i) => 'renderRow(' + i + ', "' + 'cell '.repeat(400) + '")');
const file = i => 'row-' + String(i).padStart(2, '0') + '.js';

function writeRows(dir, lines) {
  lines.forEach((line, i) => fs.writeFileSync(path.join(dir, file(i)), line + '\n'));
}

const fixture = dir => writeRows(dir, rows);

function reply(items, number, system) {
  const group = (part, index) => ({
    title: 'Rows ' + number + '.' + index, impact: 'Renders matching rows.', ids: part.map(item => item.id),
  });
  if (system.startsWith('BLOCKS.')) return items.map((item, i) => group([item], i));
  if (system.startsWith('MERGE.')) {
    return Array.from({ length: Math.ceil(items.length / 4) }, (_, i) => group(items.slice(4 * i, 4 * i + 4), i));
  }
  // Put nonadjacent files together and rely on their content, not scan order.
  return [0, 1].map(i => group(items.filter(item =>
    Math.floor(Number(/renderRow\((\d+)/.exec(item.evidence)[1]) / number) % 2 === i), i));
}

async function estimate(page, mock, contextTokens, persist = false) {
  await page.locator('#files .file').first().waitFor();
  await page.locator('#ai-quick[aria-pressed="true"]').waitFor();
  const context = page.locator('#ai-context');
  assert.ok(await context.isHidden());
  await page.locator('#ai-smart').click();
  await context.waitFor();
  assert.equal(await context.inputValue(), '65536');
  if (contextTokens !== 65536) await context.selectOption(String(contextTokens));
  await mock.configure();
  if (persist) await page.locator('#ai-persist').check();
  const [request, response] = await Promise.all([
    page.waitForRequest('**/api/ai/start'),
    page.waitForResponse(async r => r.url().endsWith('/api/ai/plan') && (await r.json()).phase === 'ready'),
    page.locator('#ai-generate').click(),
  ]);
  const settings = request.postDataJSON();
  assert.ok(settings.full && settings.smart);
  assert.equal(settings.contextTokens, contextTokens);
  const plan = await response.json();
  await page.locator('#full-run').waitFor();
  return plan;
}

function checkLines(items, expected) {
  assert.ok(items.every(item => !item.partial));
  assert.equal(items.length, expected.length);
  const lines = new Set(items.map(item => item.evidence));
  for (const line of expected) assert.ok(lines.has('+' + line), 'missing full input for ' + line.split(',')[0]);
}

async function direct(page, _, mock) {
  const restart = mock.calls.length > 0;
  const plan = await estimate(page, mock, 65536, true);
  assert.equal(plan.strategy, 'direct');
  assert.equal(plan.total, rows.length);
  const run = () => page.locator('#full-run').click();
  const budget = page.locator('#full-budget');
  if (restart) {
    assert.equal(plan.estimate, 0);
    assert.ok(await budget.isHidden());
    mock.count(2);
  } else {
    assert.ok(plan.estimate > 0 && plan.estimate < 65536);
    assert.match(await page.locator('#full-note').textContent(), /Expanding a topic may cost extra/);
    mock.count(0);
    await budget.fill('1');
    const [step] = await Promise.all([page.waitForResponse('**/api/ai/step'), run()]);
    assert.equal((await step.json()).phase, 'budget');
    mock.count(0);
    await budget.fill('');
  }
  await run();
  const overview = page.locator('.topic').filter({ hasText: 'Rows 1.0' });
  await overview.waitFor();
  assert.match(await page.locator('#full-progress').textContent(), /16 blocks included.*Expanding new topics may cost extra/);
  mock.count(restart ? 2 : 1);
  checkLines(mock.calls[0].items, rows);
  assert.equal(await overview.locator('.topic-file').count(), 1);
  await overview.locator('.topic-more').click();
  assert.equal(await overview.locator('.topic-file').count(), rows.length / 2);
  await overview.locator('.topic-file[data-path="' + file(2) + '"]').click();
  await page.locator('#patch .pointed').filter({ hasText: 'renderRow(2,' }).waitFor();
  await overview.locator('.source').click();
  await page.locator('#ai-lines').filter({ hasText: 'renderRow(2,' }).waitFor();
  await page.locator('#ai-back').click();
  mock.count(restart ? 2 : 1);

  // Drill-down reads only the chosen half. Backtracking and a fresh process
  // with the same opted-in cache must both return the original detail.
  for (let i = 0; i < 2; i++) {
    await overview.locator('.drill').click();
    await page.locator('.topic').filter({ hasText: 'Rows 2.0' }).waitFor();
    mock.count(2);
    await page.locator('#ai-trail button').click();
  }
  checkLines(mock.calls[1].items, rows.filter((_, i) => i % 2 === 0));
  if (!restart) assert.match(await page.locator('#ai-usage').textContent(), /248/);
}

test('smart overview requires approval, drills into one branch and restores it after restart', () =>
  runModelBrowser(fixture, reply, [direct, direct], { cacheHome: true }));

test('smart overview switches to batched summaries for a smaller context window', () =>
  runModelBrowser(fixture, reply, async (page, _, mock) => {
    const plan = await estimate(page, mock, 8192);
    assert.equal(plan.strategy, 'batch');
    assert.equal(plan.total, rows.length);
    mock.count(0);
    await page.locator('#full-run').click();
    await page.locator('.topic').first().waitFor();
    const batches = mock.calls.filter(call => call.system.startsWith('BLOCKS.'));
    const merges = mock.calls.filter(call => call.system.startsWith('MERGE.'));
    assert.ok(batches.length > 1 && merges.length > 0);
    mock.count(batches.length + merges.length);
    checkLines(batches.flatMap(call => call.items), rows);
    for (const call of merges) assert.doesNotMatch(call.body, /renderRow/);
  }));

function autoUpdate(intermediate) {
  return runModelBrowser(dir => {
    const grow = count => writeRows(dir, rows.slice(0, count));
    grow(4);
    return grow;
  }, reply, async (page, grow, mock) => {
    await page.locator('#live[aria-pressed="true"]').click();
    await page.clock.install();
    const plan = await estimate(page, mock, 8192);
    assert.equal(plan.strategy, 'direct');
    const budget = page.locator('#full-budget');
    await budget.fill('100000');
    await page.locator('#full-run').click();
    await page.locator('.topic').first().waitFor();
    const auto = page.locator('#ai-auto-update');
    page.once('dialog', dialog => dialog.accept());
    await auto.check();
    const change = async count => {
      grow(count);
      await page.locator('#refresh').click();
      await page.locator('#ai-changes').waitFor();
      await page.clock.fastForward(3200);
    };
    if (intermediate === 'scan') {
      // Another write arrives while this automatic review has no strategy yet.
      const pending = Promise.withResolvers();
      await page.route('**/api/ai/plan', route => pending.resolve(route), { times: 1 });
      await change(5);
      await page.locator('#full-stage').filter({ hasText: 'Scanning locally' }).waitFor();
      const route = await pending.promise;
      await change(rows.length);
      await route.abort();
    } else {
      if (intermediate === 'cached') {
        // A free cache hit cannot authorize paid batch requests later.
        const hit = { ...plan, strategy: 'cached', estimate: 0, nextCost: 0, total: 5, reused: 5, covered: 5 };
        await page.route('**/api/ai/plan', route => route.fulfill({ json: hit }), { times: 1 });
        await page.route('**/api/ai/step', route => route.fulfill({
          json: { ...hit, phase: 'done', groups: [{ id: 'saved', title: 'Saved rows', path: file(0) }] },
        }), { times: 1 });
        await change(5);
        await page.locator('.topic').filter({ hasText: 'Saved rows' }).waitFor();
      }
      await change(rows.length);
    }
    await page.locator('#full-note').filter({ hasText: 'Check the batch estimate' }).waitFor();
    await page.locator('#full-run').waitFor();
    assert.ok(!await auto.isChecked());
    assert.equal(await budget.inputValue(), '99876');
    mock.count(1);
  });
}

test('an automatic update that outgrows the selected window pauses for confirmation', () => autoUpdate());
test('an interrupted automatic scan retains the last approval and remaining budget', () => autoUpdate('scan'));
test('a free cached update retains the last approval and remaining budget', () => autoUpdate('cached'));
