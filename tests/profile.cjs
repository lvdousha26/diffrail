// Use the real Windows protection API in a throwaway LOCALAPPDATA directory.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

function fixture(dir) {
  for (const file of ['one.js', 'two.js']) fs.writeFileSync(path.join(dir, file), 'run()\n');
  return path.join(dir, '.git', 'cache', 'Diffrail', 'model.dpapi');
}

function reply(items, n, system) {
  const groups = items.map(({ id }) => ({ ids: [id], title: 'Change ' + id, impact: 'Runs the action.' }));
  return system.startsWith('TREE.') ? { groups, topics: groups.map(g => ({ ...g, title: 'Goal ' + g.ids[0] })) } : groups;
}

const opening = new WeakMap();
function watchProfile(page) {
  opening.set(page, page.waitForResponse('**/api/ai/profile'));
}

async function settings(page, mock, action = 'read') {
  const response = action === 'read' ? await opening.get(page) :
    (await Promise.all([page.waitForResponse('**/api/ai/profile'), page.click('#ai-' + action + '-profile')]))[0];
  assert.equal(response.request().postDataJSON().action, action);
  assert.equal(response.status(), 200);
  const info = await response.json();
  assert.ok(info.supported);
  assert.ok(!('key' in info) && !JSON.stringify(info).includes(mock.key));
  if (info.savedId) {
    await page.locator('#ai-delete-profile').waitFor();
    await page.locator('#ai-key[placeholder="Saved"]').waitFor();
    assert.ok(info.hasKey);
    assert.equal(await page.inputValue('#ai-base'), mock.endpoint);
    assert.equal(await page.inputValue('#ai-model'), info.model);
  } else {
    await page.locator('#ai-delete-profile').waitFor({ state: 'hidden' });
    assert.notEqual(await page.getAttribute('#ai-key', 'placeholder'), 'Saved');
  }
  assert.equal(await page.inputValue('#ai-key'), '');
  const storage = await page.evaluate(() => JSON.stringify([localStorage, sessionStorage, location.href]));
  for (const text of [mock.key, mock.endpoint, 'local-mock']) assert.ok(!storage.includes(text));
  return info;
}

async function save(page, file, mock) {
  assert.ok(!(await settings(page, mock)).savedId);
  await mock.configure();
  await page.fill('#ai-model', 'initial-model');
  await page.uncheck('#ai-auto-open');
  const saved = await settings(page, mock, 'save');
  assert.equal(saved.autoOpen, false);
  assert.equal(saved.model, 'initial-model');
  assert.ok(saved.savedId);
  const blob = fs.readFileSync(file);
  for (const text of [mock.key, mock.endpoint, saved.model]) {
    assert.ok(!blob.includes(text) && !blob.includes(text, 'utf16le'));
  }
  mock.count(0);
}

async function restore(page, file, mock) {
  const saved = await settings(page, mock);
  assert.equal(saved.model, 'initial-model');
  assert.ok(!await page.isChecked('#ai-auto-open'));
  // Changing just the model is safe without asking for the key again.
  await page.fill('#ai-model', 'local-mock');
  assert.ok(!await page.isChecked('#ai-auto-open'));
  const updated = await settings(page, mock, 'save');
  assert.equal(updated.model, 'local-mock');
  assert.equal(updated.autoOpen, false);
  mock.count(0);

  // A different path on the same host must not receive either a pasted
  // credential or the saved ID. The harness blocks this second endpoint.
  await page.fill('#ai-key', mock.key);
  const other = mock.endpoint + '/other';
  await page.fill('#ai-base', other);
  assert.equal(await page.inputValue('#ai-key'), '');
  assert.notEqual(await page.getAttribute('#ai-key', 'placeholder'), 'Saved');
  const [blocked] = await Promise.all([page.waitForRequest('**/api/ai/start'), page.click('#ai-generate')]);
  const body = blocked.postDataJSON();
  assert.equal(body.baseUrl, other);
  assert.ok(!body.savedId && !body.key && !body.session);
  await page.locator('#ai-notice').waitFor();
  mock.count(0);

  watchProfile(page);
  await page.reload();
  const reloaded = await settings(page, mock);
  assert.equal(reloaded.savedId, updated.savedId);
  const [start] = await Promise.all([page.waitForResponse('**/api/ai/start'), page.click('#ai-generate')]);
  const request = start.request().postDataJSON();
  assert.ok(!request.key);
  assert.equal(request.savedId, updated.savedId);
  await page.locator('.topic').first().waitFor();
  mock.count(1); // Checks the Authorization header on the loopback server.

  // An expired session must re-read the profile, not reuse the stale
  // placeholder or automatically send a second model request.
  await page.click('#ai-config');
  await page.route('**/api/ai/start', route => route.fulfill({
    status: 410, json: { error: 'AI session expired' },
  }), { times: 1 });
  const [read] = await Promise.all([page.waitForResponse('**/api/ai/profile'), page.click('#ai-generate')]);
  assert.equal(read.request().postDataJSON().action, 'read');
  await page.locator('#ai-key[placeholder="Saved"]').waitFor();
  await page.locator('#ai-notice').filter({ hasText: 'AI session expired' }).waitFor();
  mock.count(1);
  await page.click('#ai-generate');
  await page.locator('.topic').first().waitFor();
  mock.count(2);

  await page.click('#ai-config');
  page.once('dialog', dialog => dialog.accept());
  assert.ok(!(await settings(page, mock, 'delete')).savedId);
  assert.ok(!fs.existsSync(file));
  mock.count(2);
}

async function onceOnly(page, file, mock) {
  assert.ok(!(await settings(page, mock)).savedId);
  assert.equal(await page.inputValue('#ai-model'), '');
  assert.notEqual(await page.inputValue('#ai-base'), mock.endpoint);
  await mock.configure();
  await page.click('#ai-generate');
  await page.locator('.topic').first().waitFor();
  mock.count(3);
  assert.ok(!fs.existsSync(file));
  watchProfile(page);
  await page.reload();
  assert.ok(!(await settings(page, mock)).savedId);
  mock.count(3);
}

test('save and restore encrypted settings across viewer restarts, remove or use once',
  { skip: process.platform !== 'win32' }, () =>
    runModelBrowser(fixture, reply, [save, restore, onceOnly], { beforeOpen: watchProfile }));
