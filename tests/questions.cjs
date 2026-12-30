// Check the actual model payload, including the scope and history of a follow-up.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

function fixture(dir) {
  const service = path.join(dir, 'service.js');
  fs.writeFileSync(service, 'function applyDiscount(total) { return total * 0.9 }\n');
  fs.writeFileSync(path.join(dir, 'client.js'), 'applyDiscount(total)\nconst apiKey = "private-marker"\n');
  for (let i = 0; i < 3; i++) fs.writeFileSync(path.join(dir, 'chart-' + i + '.js'), 'renderChart(' + i + ')\n');
  return (name = 'service.js') => fs.appendFileSync(path.join(dir, name), 'recordDiscount()\n');
}

function reply(items, n, system, input) {
  if (system.startsWith('ASK.')) {
    const ref = items.find(item => item.evidence.includes('function applyDiscount'));
    return { answer: 'Answer ' + n + ' <em data-probe>' + input.title + '</em>', ids: [ref?.id ?? items[0].id] };
  }
  const ids = matches => items.filter(item => item.evidence.includes('applyDiscount') === matches).map(item => item.id);
  const topics = [
    { ids: ids(true), title: 'Discounts', impact: 'Lowers the invoice total.' },
    { ids: ids(false), title: 'Charts', impact: 'Displays sales trends.' },
  ];
  if (!system.startsWith('TREE.')) return topics;
  const groups = items.map(({ id }) => ({ ids: [id], title: 'Change ' + id, impact: 'Updates the page.' }));
  return { groups, topics };
}

async function review(page, edit, mock, full) {
  const click = selector => page.locator(selector).click();
  const topic = title => page.locator('.topic').filter({ hasText: title });
  const discounts = topic('Discounts');
  const charts = topic('Charts');
  const input = page.locator('.ask-input:visible');
  const usage = page.locator('.ask-usage:visible');
  const ask = async (question, expected) => {
    await input.fill(question);
    await input.press('Enter');
    await page.locator('.ask-answer:visible').filter({ hasText: 'Answer ' + expected }).waitFor();
    mock.count(expected);
    assert.match(mock.calls.at(-1).system, /^ASK\./);
    return mock.calls.at(-1);
  };
  await page.locator('#files .file').first().waitFor();
  await click('#live[aria-pressed="true"]');
  await click('#ai-toggle');
  await mock.configure();
  if (full) await click('#ai-full');
  await click('#ai-all');
  await click('#ai-generate');
  if (full) await click('#full-run');
  await discounts.waitFor();
  mock.count(1);
  const initial = mock.calls[0].items;
  const caller = initial.find(item => item.label.includes('client.js'));
  const callee = initial.find(item => item.label.includes('service.js'));
  assert.ok(caller.label.includes('calls #' + callee.id), 'send a local call hint with the summary');
  const summary = await page.locator('#ai-usage').textContent();
  assert.match(summary, /124/);
  assert.ok(await input.isHidden());
  await discounts.locator('.ask-toggle').click();
  await input.fill('x'.repeat(501));
  assert.ok(await page.locator('.ask-send:visible').isDisabled());
  await input.press('Enter');
  const question = 'Which function changed? token=private-marker';
  await input.fill(question);
  await input.press('Escape');
  assert.ok(await input.isHidden());
  await discounts.locator('.ask-toggle').click();
  assert.equal(await input.inputValue(), question);
  mock.count(1);
  // Scrolling a question or answer must not trigger topic navigation.
  const scrollsNormally = el => el.dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, deltaY: 120 }));
  assert.ok(await input.evaluate(scrollsNormally));
  await click('.ask-send:visible');
  const answer = page.locator('.ask-answer:visible');
  await answer.filter({ hasText: 'Answer 2' }).waitFor();
  assert.ok(await answer.evaluate(scrollsNormally));
  assert.equal(await page.locator('[data-probe]').count(), 0);
  mock.count(2);
  const first = mock.calls[1];
  assert.match(first.system, /^ASK\./);
  assert.equal(first.input.title, 'Discounts');
  assert.equal(first.input.question, 'Which function changed? token=[REDACTED]');
  assert.ok(!first.input.previousQuestion && !first.input.previousAnswer);
  assert.match(first.body, /function applyDiscount/);
  assert.ok(first.items.some(item => /apiKey = \[REDACTED\]/.test(item.evidence)));
  assert.doesNotMatch(first.body, /renderChart|chart-\d|Charts/);
  assert.match(await usage.textContent(), /124/);
  await click('.ask-ref:visible');
  await page.locator('#patch .pointed').filter({ hasText: 'function applyDiscount' }).waitFor();
  assert.equal(await page.locator('#name').textContent(), 'service.js');
  mock.count(2);

  await input.fill(question);
  await input.press('Enter');
  await usage.filter({ hasText: /cache/i }).waitFor();
  assert.match(await usage.textContent(), /124/);
  mock.count(2);
  const second = await ask('Which callers are affected?', 3);
  assert.equal(second.input.previousQuestion, first.input.question);
  assert.match(second.input.previousAnswer, /Answer 2/);
  const third = await ask('How much is deducted?', 4);
  assert.equal(third.input.previousQuestion, second.input.question);
  assert.match(third.input.previousAnswer, /Answer 3/);
  assert.doesNotMatch(third.body, /Which function changed|Answer 2/);
  assert.match(await usage.textContent(), /372/);
  assert.equal(await page.locator('#ai-usage').textContent(), summary);

  await input.fill('Explain the calculation.');
  await mock.stopDuring(() => click('.ask-send:visible'), 1, () => click('.ask-stop:visible'));
  await usage.filter({ hasText: /interrupted/i }).waitFor();
  assert.match(await usage.textContent(), /372/);
  await charts.locator('.ask-toggle').click();
  const other = await ask(question, 6);
  assert.equal(other.input.title, 'Charts');
  assert.match(other.body, /renderChart/);
  assert.doesNotMatch(other.body, /applyDiscount|Discounts|previousQuestion|previousAnswer/);
  assert.equal(await page.locator('#ai-usage').textContent(), summary);

  await discounts.locator('.ask-toggle').click();
  await input.fill('What about rounding?');
  await mock.stopDuring(() => click('.ask-send:visible'), 1, async () => {
    edit();
    await click('#refresh');
    await page.locator('.outdated').filter({ hasText: 'Discounts' }).waitFor();
  });
  assert.ok(await input.isHidden());
  await charts.locator('.ask-toggle').click();
  await input.waitFor();
  const persisted = await page.evaluate(() => JSON.stringify([localStorage, sessionStorage, location.href]));
  assert.doesNotMatch(persisted, /Which function changed|private-marker|data-probe/);
  mock.count(7);
  // With polling paused, a cached question detects a new revision itself.
  edit('chart-0.js');
  await input.fill(question);
  await input.press('Enter');
  await page.locator('.outdated').filter({ hasText: 'Charts' }).waitFor();
  assert.ok(await input.isHidden());
  mock.count(7);
}

for (const full of [false, true]) {
  test((full ? 'full' : 'quick') + ' topic questions stay scoped, cited, cancelable and separately metered', () =>
    runModelBrowser(fixture, reply, (page, edit, mock) => review(page, edit, mock, full)));
}

// The sample shows the call at the top. Only the second source page
// contains the definition. Over 100,000 lines also forces desktop excerpts.
function oversized(dir) {
  fs.writeFileSync(path.join(dir, 'client.js'), 'applyDiscount(total)\n' + 'log()\n'.repeat(108) +
    'function applyDiscount(total) { return total * 0.9 }\n' + 'log()\n'.repeat(100000));
  fs.writeFileSync(path.join(dir, 'chart.js'), 'renderChart()\n');
}

test('citations reveal the exact line inside a later page in both oversized and narrow views', () =>
  runModelBrowser(oversized, reply, async (page, _, mock) => {
    const click = selector => page.locator(selector).click();
    await page.locator('#files .file').first().waitFor();
    await click('#live[aria-pressed="true"]');
    await click('#ai-toggle');
    await mock.configure();
    await click('#ai-all');
    await click('#ai-generate');
    await page.locator('.topic').filter({ hasText: 'Discounts' }).locator('.ask-toggle').click();
    await page.locator('.ask-input').fill('Where is function applyDiscount defined?');
    await click('.ask-send');
    const ref = page.locator('.ask-ref').filter({ hasText: 'client.js:110' });
    for (const [width, panel] of [[1360, '#patch .hover-lines'], [390, '#ai-lines']]) {
      await page.setViewportSize({ width, height: 720 });
      await ref.click();
      const line = page.locator(panel + ' .source-line.pointed[data-line="110"]');
      await line.waitFor();
      assert.match(await line.textContent(), /function applyDiscount/);
      // Visibility in Playwright does not guarantee the line was scrolled
      // into view or that it isn't covered by the sticky page controls.
      assert.ok(await line.evaluate(el => {
        const rect = el.getBoundingClientRect();
        return el.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2));
      }), 'citation must scroll the target into view');
      mock.count(2);
    }
    assert.equal(await page.locator('.source-pages input').inputValue(), '2');
  }));
