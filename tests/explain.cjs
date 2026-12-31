const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

function reply(items, n, system, input) {
  if (system.startsWith('EXPLAIN.')) return { answer: 'Meaning of <b data-probe>' + input.text + '</b>' };
  const split = Math.ceil(items.length / 2);
  return [
    { ids: items.slice(0, split).map(item => item.id), title: 'Prevent duplicate orders', impact: 'Retries reuse a request ID.' },
    { ids: items.slice(split).map(item => item.id), title: 'Show totals', impact: 'Keeps invoices accurate.' },
  ];
}

// Select with a real drag. In particular a topic title lives inside a button
// whose click handler would otherwise navigate away and spend another request.
async function select(page, line, text) {
  await line.hover();
  const { left, right, y } = await line.evaluate((el, text) => {
    const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    for (let node; (node = walker.nextNode());) {
      const start = node.data.indexOf(text);
      if (start < 0) continue;
      const range = document.createRange();
      range.setStart(node, start);
      range.setEnd(node, start + text.length);
      const box = range.getBoundingClientRect();
      return { left: box.left + 1, right: box.right - 1, y: box.top + box.height / 2 };
    }
    throw new Error('Missing selectable text: ' + text);
  }, text);
  await page.mouse.move(left, y);
  await page.mouse.down();
  await page.mouse.move(right, y, { steps: 8 });
  await page.mouse.up();
  assert.equal(await page.evaluate(() => getSelection().toString()), text);
  await page.locator('#explain-button').waitFor();
  assert.ok(await page.locator('#explain-popover').isHidden());
}

async function answer(page, mock, n, text) {
  await page.locator('#explain-answer').filter({ hasText: 'Meaning of <b data-probe>' + text + '</b>' }).waitFor();
  assert.equal(await page.locator('[data-probe]').count(), 0);
  mock.count(n);
  const call = mock.calls.at(-1);
  assert.match(call.system, /^EXPLAIN\./);
  assert.equal(call.input.text, text);
  return call;
}

function project(dir) {
  fs.writeFileSync(path.join(dir, 'a.js'), 'const retryLimit = 3; // token=private-marker\nrecordAttempt();\n');
  fs.writeFileSync(path.join(dir, 'b.js'), 'sendOrder();\n');
  fs.writeFileSync(path.join(dir, 'c.js'), 'invoiceTotal();');
}

async function selectTopic(page) {
  const topic = page.locator('.topic').filter({ hasText: 'Prevent duplicate orders' });
  await topic.hover();
  await page.locator('.topic.linked').waitFor();
  // Ignore the child spinner, which animates until the prefetch finishes.
  await topic.evaluate(el => Promise.all(el.getAnimations().map(a => a.finished)));
  await select(page, topic.locator('.topic-copy b'), 'duplicate');
  return topic;
}

test('explain a selection before summarizing, reuse it, cancel work and drag inside a topic', () =>
  runModelBrowser(project, reply, async (page, _, mock) => {
    const icon = page.locator('#explain-button');
    const popover = page.locator('#explain-popover');
    const shortcut = () => page.keyboard.press('Alt+e');
    const code = text => page.locator('#patch .ink').filter({ hasText: text });
    let requests = 0;
    page.on('request', request => {
      if (request.url().endsWith('/api/ai/explain')) requests++;
    });
    await page.locator('#files .file').filter({ hasText: 'a.js' }).click();
    await mock.configure();
    for (const field of ['#ai-key', '#ai-model']) {
      await page.locator(field).press('Control+a');
      await shortcut();
      assert.ok(await icon.isHidden() && await popover.isHidden());
    }
    await select(page, code('retryLimit'), 'retryLimit');
    // Exercise the browser copy command without touching the OS clipboard.
    await page.evaluate(() => document.addEventListener('copy', event => event.preventDefault(), { once: true }));
    await page.keyboard.press('Control+c');
    assert.equal(requests, 0);
    mock.count(0);
    await icon.click();
    const first = await answer(page, mock, 1, 'retryLimit');
    assert.match(await page.textContent('#explain-usage'), /124 tokens/);
    assert.equal(first.input.context, 'const retryLimit = 3; // token=[REDACTED]');
    assert.doesNotMatch(first.body, /recordAttempt|sendOrder|invoiceTotal/);
    await page.keyboard.press('Escape');
    await popover.waitFor({ state: 'hidden' });
    await page.evaluate(() => getSelection().removeAllRanges());
    await select(page, code('retryLimit'), 'retryLimit');
    await shortcut();
    await answer(page, mock, 1, 'retryLimit');
    assert.equal(requests, 1, 'a cache hit should not leave the page');
    assert.match(await page.textContent('#explain-usage'), /cache/i);
    await page.click('#explain-close');
    await select(page, code('recordAttempt'), 'recordAttempt');
    await mock.stopDuring(shortcut, 1, () => page.keyboard.press('Escape'));
    await popover.waitFor({ state: 'hidden' });
    assert.equal(mock.calls[1].input.text, 'recordAttempt');

    await page.click('#ai-demand');
    await page.click('#ai-all');
    await page.click('#ai-generate');
    const topic = await selectTopic(page);
    mock.count(3);
    await icon.click();
    const detail = await answer(page, mock, 4, 'duplicate');
    assert.equal(detail.input.context, 'Prevent duplicate orders');
    assert.doesNotMatch(detail.body, /Show totals|invoiceTotal|recordAttempt/);
    assert.ok(await topic.isVisible());
    await page.keyboard.press('Escape');
    await page.locator('.topic').filter({ hasText: 'Show totals' }).locator('.source').click();
    const source = page.locator('#ai-lines code').filter({ hasText: 'invoiceTotal' });
    await source.locator('.ending').waitFor();
    await select(page, source, 'invoiceTotal');
    await shortcut();
    const line = await answer(page, mock, 5, 'invoiceTotal');
    assert.equal(line.input.context, 'invoiceTotal();');
  }, { viewport: { width: 1540, height: 900 } }));

test('a parent title selection survives completion of the default child prefetch', () =>
  runModelBrowser(project, reply, async (page, _, mock) => {
    const pending = Promise.withResolvers();
    let calls = 0;
    await page.route('**/api/ai/summarize', route => ++calls === 2 ? pending.resolve(route) : route.continue());
    await mock.configure();
    await page.click('#ai-all');
    await page.click('#ai-generate');
    await page.locator('.ai-status').filter({ hasText: 'Prefetching' }).waitFor();
    await selectTopic(page);
    mock.count(1);
    await (await pending.promise).continue();
    await page.locator('#ai-usage').filter({ hasText: '248 tokens' }).waitFor();
    await page.locator('#ai-stop').waitFor({ state: 'hidden' });
    assert.deepEqual(mock.calls.map(call => call.items.length), [3, 2]);
    assert.equal(await page.evaluate(() => getSelection().toString()), 'duplicate');
    assert.ok(await page.isVisible('#explain-button'));
    await page.click('#explain-button');
    const detail = await answer(page, mock, 3, 'duplicate');
    assert.equal(detail.input.context, 'Prevent duplicate orders');
  }));

function study(dir) {
  const file = path.join(dir, 'study.md');
  fs.writeFileSync(file, '# Unrelated heading\n通过消融实验检验贡献。\nUnrelated finding\n');
  return file;
}

const documentOptions = { git: false, args: (_, file) => [file], locale: 'zh-CN' };
const selectTerm = page => select(page, page.locator('#patch .read-line .ink').filter({ hasText: '消融实验' }), '消融实验');

test('a repeated term on a long Unicode line uses the context of the selected occurrence', () => {
  // Non-BMP characters use two UTF-16 units but only one code point on the wire.
  const prefix = '首次术语定义。' + '𠮷'.repeat(800) + '最终定义的';
  return runModelBrowser(dir => {
    const file = path.join(dir, 'long.txt');
    fs.writeFileSync(file, prefix + '术语指控制路径。\n');
    return file;
  }, reply, async (page, _, mock) => {
    await mock.configure();
    const line = page.locator('#patch .read-line .ink').filter({ hasText: '控制路径' });
    await line.click();
    await line.evaluate(el => {
      const node = el.firstChild;
      const start = node.data.lastIndexOf('术语');
      getSelection().setBaseAndExtent(node, start, node, start + 2);
    });
    await page.locator('#explain-button').waitFor();
    const [request] = await Promise.all([page.waitForRequest('**/api/ai/explain'), page.keyboard.press('Alt+e')]);
    const { input } = await answer(page, mock, 1, '术语');
    assert.ok(input.context.includes('最终定义的术语指控制路径'), 'missing context of the second occurrence');
    assert.ok(!input.context.includes('首次') && [...input.context].length <= 768);
    assert.equal(request.postDataJSON().offset, [...prefix].length);
  }, documentOptions);
});

test('Alt+E explains a document term with only same-line context and no topic session', () =>
  runModelBrowser(study, reply, async (page, _, mock) => {
    await mock.configure();
    await selectTerm(page);
    mock.count(0);
    await page.keyboard.press('Alt+e');
    const call = await answer(page, mock, 1, '消融实验');
    assert.match(call.system, /简体中文/);
    assert.match(call.input.context, /检验贡献/);
    assert.doesNotMatch(call.body, /Unrelated/);
    assert.ok(await page.locator('#ai-setup').isVisible());
  }, documentOptions));

test('a narrow viewer asks for settings once and uses a saved profile after restart without opening topics',
  { skip: process.platform !== 'win32' }, () =>
    runModelBrowser(study, reply, [
      async (page, _, mock) => {
        await selectTerm(page);
        assert.ok(await page.isHidden('#summary'));
        await page.keyboard.press('Alt+e');
        await page.locator('#ai-save-profile').waitFor();
        await mock.configure();
        await page.click('#ai-save-profile');
        await page.locator('#ai-key[placeholder="Saved"]').waitFor();
        mock.count(0);
      },
      async (page, _, mock) => {
        await selectTerm(page);
        assert.ok(await page.isHidden('#summary'));
        mock.count(0);
        const [request] = await Promise.all([page.waitForRequest('**/api/ai/explain'), page.keyboard.press('Alt+e')]);
        const { key, session, savedId } = request.postDataJSON();
        assert.ok(savedId && !key && !session);
        await answer(page, mock, 1, '消融实验');
        assert.ok(await page.isHidden('#summary'));
      },
    ], { ...documentOptions, locale: 'en-US', viewport: { width: 390, height: 780 } }));
