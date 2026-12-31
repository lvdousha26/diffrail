// Every stage starts a fresh browser and binary. Only the throwaway
// Windows profile and topic cache can carry state between stages.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

const windows = { skip: process.platform !== 'win32' };

function project(dir) {
  const write = (i, value) => fs.writeFileSync(path.join(dir, 'rule' + i + '.js'), 'applyRule(' + value + ')\n');
  for (let i = 1; i <= 6; i++) write(i, i);
  return write;
}

function projectCache(dir) {
  project(dir);
  return path.join(dir, '.git', 'cache');
}

function topicFiles(cache) {
  const dir = path.join(cache, 'diffrail-topics');
  return fs.existsSync(dir) ? fs.readdirSync(dir).filter(name => name.endsWith('.drt')) : [];
}

function reply(items, number) {
  const groups = items.map(({ id }) => ({
    ids: [id], title: 'Detail ' + id, impact: 'Check the source of this result.',
  }));
  if (groups.length === 1) return groups;
  // Interleave IDs and reverse the leaves to catch navigation by array index.
  const topics = [0, 1].map(i => ({
    ids: items.filter((_, j) => j % 2 === i).map(item => item.id),
    title: 'Goal ' + number + '.' + i, impact: 'Explains the intended outcome.',
  }));
  return { groups: groups.reverse(), topics };
}

async function freshSettings(page, mock) {
  if (page.viewportSize().width <= 880) await page.click('#ai-toggle');
  await page.locator('#ai-save-profile').waitFor();
  assert.ok(await page.isChecked('#ai-auto-open'));
  assert.ok(!await page.isChecked('#ai-persist'));
  await mock.configure();
  assert.ok(await page.isChecked('#ai-auto-open'));
  assert.ok(!await page.isChecked('#ai-persist'));
}

async function save(page, autoOpen) {
  const [response] = await Promise.all([
    page.waitForResponse('**/api/ai/profile'), page.click('#ai-save-profile'),
  ]);
  assert.equal(response.request().postDataJSON().action, 'save');
  assert.equal(response.request().postDataJSON().autoOpen, autoOpen);
  assert.equal((await response.json()).autoOpen, autoOpen);
}

async function enable(page, _, mock) {
  await freshSettings(page, mock);
  await save(page, true);
  await page.locator('#ai-delete-profile').waitFor();
  assert.ok(await page.isChecked('#ai-persist'));
  mock.count(0);
}

async function disable(page, selector) {
  await page.locator(selector).waitFor();
  assert.ok(await page.isChecked(selector));
  const [response] = await Promise.all([
    page.waitForResponse('**/api/ai/profile'), page.uncheck(selector),
  ]);
  assert.equal(response.request().postDataJSON().action, 'startup');
  assert.equal(response.status(), 200);
  assert.ok(!(await response.json()).autoOpen);
}

async function expectTree(page, mock, number) {
  const top = page.locator('.topic').filter({ hasText: 'Goal ' + number + '.0' });
  await top.locator('.topic-subitem').first().waitFor();
  await page.locator('#ai-stop').waitFor({ state: 'hidden' });
  assert.ok(await page.isHidden('#startup-outline'));
  assert.ok(await page.isChecked('#ai-persist'));
  assert.equal(await page.locator('.topic').count(), 2);
  assert.equal(await page.locator('.topic-subitem').count(), 6);
  assert.equal(await top.locator('.topic-subitem').count(), 3);
  const detail = top.locator('.topic-subitem').filter({ hasText: 'Detail 5' });
  await detail.click();
  await page.locator('#name').filter({ hasText: 'rule5.js' }).waitFor();
  await page.locator('#patch .ink').filter({ hasText: 'applyRule(5)' }).waitFor();
  assert.ok(await top.isVisible());
  mock.count(number);
  assert.match(mock.calls.at(-1).system, /^TREE\./);
}

async function generate(page) {
  const [request] = await Promise.all([
    page.waitForRequest('**/api/ai/start'), page.click('#ai-generate'),
  ]);
  await page.locator('.topic-subitem').first().waitFor();
  await page.locator('#ai-stop').waitFor({ state: 'hidden' });
  return request.postDataJSON();
}

async function useTemporaryKey(page, cache, mock) {
  // A typed key uses the temporary path even if it matches the one accepted
  // by the loopback server. The saved profile ID must not accompany it.
  await page.fill('#ai-key', mock.key);
  assert.ok(!await page.isChecked('#ai-persist'));
  const start = await generate(page);
  assert.ok(start.key === mock.key && !start.savedId && !start.session && !start.startup && !start.persist);
  await page.click('#ai-config');
  await page.locator('#ai-forget').waitFor();
  assert.ok(await page.isDisabled('#ai-key'));
  assert.ok(await page.isHidden('#ai-startup-option'));
  assert.deepEqual(topicFiles(cache), []);
}

test('the default checkbox grants nothing when generating without saving', windows, () => {
  return runModelBrowser(projectCache, reply, [
    async (page, cache, mock) => {
      await freshSettings(page, mock);
      const start = await generate(page);
      assert.ok(!start.savedId && !start.startup && !start.persist);
      mock.count(1);
      assert.ok(!fs.existsSync(cache), 'temporary generation wrote a profile, grant or topics');
    },
    async (page, cache, mock) => {
      await page.locator('#ai-save-profile').waitFor();
      assert.equal(await page.inputValue('#ai-model'), '');
      assert.ok(await page.isChecked('#ai-auto-open'));
      assert.ok(!await page.isChecked('#ai-persist'));
      assert.ok(await page.isHidden('#ai-delete-profile'));
      assert.equal(await page.locator('.topic').count(), 0);
      assert.ok(!fs.existsSync(cache));
      mock.count(1);
    },
  ]);
});

test('closing a draft key restores the saved grant, while a temporary review keeps it hidden', windows, () =>
  runModelBrowser(projectCache, reply, async (page, cache, mock) => {
    await enable(page, cache, mock);
    await page.fill('#ai-key', mock.key + '-draft');
    assert.ok(!await page.isChecked('#ai-auto-open'));
    await page.click('#ai-close');
    await page.click('#ai-toggle');
    await page.locator('#ai-startup-option').waitFor();
    assert.equal(await page.inputValue('#ai-key'), '');
    assert.ok(await page.isChecked('#ai-auto-open'));
    assert.ok(await page.isChecked('#ai-persist'));
    mock.count(0);
    await useTemporaryKey(page, cache, mock);
    mock.count(1);
  }));

for (const reload of [false, true]) {
  const state = reload ? 'restored' : 'active';
  test('ending the ' + state + ' review releases its default cache after opt-out', windows, () =>
    runModelBrowser(projectCache, reply, checkCache));

  async function checkCache(page, cache, mock) {
    await enable(page, cache, mock);
    const start = await generate(page);
    assert.ok(start.savedId && start.persist && !start.startup);
    assert.ok(topicFiles(cache).length > 0);
    await page.click('#ai-config');
    assert.ok(await page.isDisabled('#ai-persist'));
    await disable(page, '#ai-auto-open');
    if (reload) {
      const restored = page.waitForResponse('**/api/ai/restore');
      await page.reload();
      assert.ok((await (await restored).json()).cached);
      await page.locator('.topic-subitem').first().waitFor();
      await page.click('#ai-config');
      assert.ok(!await page.isChecked('#ai-auto-open'));
    }
    const [end] = await Promise.all([
      page.waitForResponse('**/api/ai/forget'), page.click('#ai-forget'),
    ]);
    assert.ok(end.ok());
    assert.ok(await page.isEnabled('#ai-persist'));
    assert.ok(!await page.isChecked('#ai-persist'));
    assert.ok(!await page.isChecked('#ai-auto-open'));
    assert.deepEqual(topicFiles(cache), []);
    mock.count(1);
    await useTemporaryKey(page, cache, mock);
    mock.count(2);
  }
}

test('a profile replaced by another viewer releases the cache default', windows, () =>
  runModelBrowser(projectCache, reply, async (page, cache, mock) => {
    await enable(page, cache, mock);
    await page.route('**/api/ai/start', route => route.fulfill({
      status: 422, json: { error: 'saved AI settings changed' },
    }), { times: 1 });
    await page.click('#ai-generate');
    await page.locator('#ai-notice').waitFor();
    assert.ok(await page.isHidden('#ai-startup-option'));
    await useTemporaryKey(page, cache, mock);
    mock.count(1);
  }));

test('replacing the endpoint, model or key does not inherit automatic generation', windows, () =>
  runModelBrowser(project, reply, async (page, _, mock) => {
    await enable(page, _, mock);
    for (const [field, replacement] of [
      ['#ai-base', mock.endpoint + '/other'], ['#ai-model', 'draft-model'], ['#ai-key', mock.key],
    ]) {
      const original = await page.inputValue(field);
      assert.ok(await page.isChecked('#ai-auto-open'));
      await page.fill(field, replacement);
      assert.ok(!await page.isChecked('#ai-auto-open'));
      await page.fill(field, original);
    }
    await page.fill('#ai-model', 'saved-replacement');
    await save(page, false);
    mock.count(0);
  }));

test('auto-open shows a local outline, builds both levels once, restores, refreshes and honors opt-out', windows, () => {
  let stage = 0;
  return runModelBrowser(project, reply, [
    enable,
    async (page, _, mock) => {
      // Hold only the first generation so the local outline can be checked
      // without relying on a timing threshold or a real provider.
      await page.pending;
      try {
        const start = page.start;
        assert.ok(start.startup && start.savedId && start.twoLevels && start.persist);
        assert.ok(!start.key && !start.session && !start.path && !start.full && !start.smart);
        assert.equal(start.baseUrl, mock.endpoint);
        await page.locator('#startup-outline').filter({ hasText: 'rule' }).waitFor();
        assert.equal(await page.locator('.topic').count(), 0);
        mock.count(0);
      } finally {
        page.release();
      }
      await expectTree(page, mock, 1);
      assert.match(await page.innerText('#ai-usage'), /124 tokens/);
    },
    async (page, write, mock) => {
      await expectTree(page, mock, 1);
      assert.match(await page.innerText('#ai-usage'), /0 requests/);
      write(1, 101);
    },
    async (page, write, mock) => {
      await expectTree(page, mock, 2);
      assert.match(mock.calls[1].body, /applyRule\(101\)/);
      await page.click('#ai-config');
      await disable(page, '#ai-auto-open');
      write(1, 202);
    },
    async (page, _, mock) => {
      assert.equal((await (await page.restore).json()).cached, false);
      await page.locator('#ai-setup:not([aria-busy])').waitFor();
      assert.ok(!await page.isChecked('#ai-auto-open'));
      assert.ok(await page.isEnabled('#ai-generate'));
      mock.count(2);
    },
  ], {
    async beforeOpen(page) {
      stage++;
      if (stage === 2) {
        page.on('request', request => {
          if (request.url().endsWith('/api/ai/start')) page.start = request.postDataJSON();
        });
        const gate = Promise.withResolvers();
        page.pending = page.waitForRequest('**/api/ai/summarize');
        page.release = gate.resolve;
        await page.route('**/api/ai/summarize', async route => {
          await gate.promise;
          await route.continue();
        }, { times: 1 });
      }
      if (stage === 5) page.restore = page.waitForResponse('**/api/ai/restore');
    },
  });
});

test('a narrow window summarizes one line once and the empty chooser permits disabling future requests', windows, () => {
  let stage = 0;
  return runModelBrowser(dir => {
    const file = path.join(dir, 'note.md');
    fs.writeFileSync(file, 'Retry only when the connection drops.\n');
    return file;
  }, reply, [
    enable,
    async (page, _, mock) => {
      await page.locator('.topic-copy').filter({ hasText: 'Detail 1' }).waitFor();
      await page.locator('#ai-stop').waitFor({ state: 'hidden' });
      assert.equal(await page.locator('.topic-subitem').count(), 0);
      mock.count(1);
      assert.match(mock.calls[0].body, /Retry only when the connection drops/);
    },
    async (page, _, mock) => {
      await page.locator('#home #source-panel').waitFor();
      await page.click('#settings');
      await disable(page, '#welcome-startup input');
      mock.count(1);
    },
  ], { git: false, args: (_, file) => ++stage === 3 ? [] : [file], viewport: { width: 390, height: 790 } });
});

test('a failed automatic generation waits for explicit retry', windows, () =>
  runModelBrowser(project, (items, n) => n === 1 ? { groups: [], topics: [] } : reply(items, n), [
    enable,
    async (page, _, mock) => {
      const retry = page.locator('#ai-content button').filter({ hasText: 'Try again' });
      await retry.waitFor();
      await page.clock.install();
      await page.clock.fastForward(10000);
      mock.count(1);
      await retry.click();
      await expectTree(page, mock, 2);
    },
  ]));
