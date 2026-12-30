const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runBrowser, runModelBrowser } = require('./harness.cjs');

function fixture(dir, git) {
  const write = (file, value) => fs.writeFileSync(path.join(dir, file), value + '\n');
  const commit = () => git('-c', 'user.name=Diffrail', '-c', 'user.email=test@example.invalid', 'commit', '-qm', 'step');
  fs.mkdirSync(path.join(dir, 'nested'));
  write('partial.js', 'initial');
  write('nested/full.js', 'initial');
  git('add', '.');
  commit();
  write('partial.js', 'staged');
  write('nested/full.js', 'completed');
  git('add', '.');
  write('partial.js', 'working');
  return { write, git, commit };
}

async function review(page, { write, git, commit }) {
  const click = selector => page.locator(selector).click();
  const notice = page.locator('#commits');
  const refresh = async (mode = 'all', action = () => click('#refresh')) => {
    await Promise.all([page.waitForResponse('**/api/files?mode=' + mode + '&force=1'), action()]);
    await page.locator('#refresh:not(.busy)').waitFor();
  };
  const changeMode = mode => refresh(mode, () => page.locator('#mode').selectOption(mode));
  await page.locator('#files .file').nth(1).waitFor();
  await click('#live[aria-pressed="true"]');
  assert.ok(await notice.isHidden());
  commit();
  await refresh();
  await notice.waitFor();
  assert.match(await notice.locator('summary').textContent(), /2 files.*1 still in this diff/);
  await click('#commits summary');
  assert.deepEqual(await notice.locator('code').allTextContents(), ['partial.js', 'nested/full.js']);
  assert.match(await page.locator('#patch').textContent(), /staged/);
  await refresh();
  assert.ok(await notice.locator('code').first().isVisible(), 'refresh collapsed the list');
  await click('#commits button');
  await refresh();
  assert.ok(await notice.isHidden(), 'dismissed notice replayed');
  await changeMode('staged');
  await changeMode('all');
  assert.ok(await notice.isHidden(), 'comparison switch replayed a notice');

  await click('#settings');
  await refresh('all', () => page.locator('#lang').selectOption('zh'));
  await page.locator('#patch .ink').filter({ hasText: 'working' }).waitFor();
  assert.ok(await notice.isHidden(), 'new tab state replayed a notice');
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.setViewportSize({ width: 390, height: 740 });
  git('add', 'partial.js');
  write('partial.js', 'later');
  commit();
  await refresh();
  assert.match(await notice.locator('summary').textContent(), /新提交涉及 partial\.js.*仍有本地改动/);
  assert.ok(await notice.evaluate(el => el.scrollWidth <= el.clientWidth), 'mobile notice overflow');
  await page.setViewportSize({ width: 1360, height: 800 });
  await click('#commits button');

  // An external commit must not replace an open editor or discard the summary panel.
  await click('#ai-toggle');
  await page.locator('#summary').waitFor();
  await click('#edit');
  await page.locator('#editor').waitFor();
  assert.ok(await page.locator('#summary').isHidden());
  git('add', 'partial.js');
  commit();
  await refresh();
  await notice.waitFor();
  await page.locator('#conflict').waitFor();
  assert.equal(await page.locator('#text').inputValue(), 'later\n');
  await click('#cancel');
  await page.locator('#summary').waitFor();
  assert.ok(await notice.isVisible(), 'editor close lost the notice');
  assert.equal(await page.locator('#files .file').count(), 0);
}

test('follow new commits without replaying notices or interrupting the editor', () =>
  runBrowser(fixture, review));

function reply(items, n) {
  return items.map(item => ({ ids: [item.id], title: 'Revision ' + n, impact: 'Updates the working line.' }));
}

async function resume(page, { commit }, mock) {
  const click = selector => page.locator(selector).click();
  const auto = page.locator('#ai-auto-update');
  const text = page.locator('#text');
  await page.locator('#files .file').filter({ hasText: 'partial.js' }).click();
  await click('#live[aria-pressed="true"]');
  await click('#ai-toggle');
  await page.locator('#ai-base').fill(mock.endpoint);
  await page.locator('#ai-model').fill('local-mock');
  await page.locator('#ai-key').fill(mock.key);
  await click('#ai-current');
  await click('#ai-generate');
  await page.locator('.topic').filter({ hasText: 'Revision 1' }).waitFor();
  page.once('dialog', dialog => dialog.accept());
  await auto.check();
  await click('#edit');
  await text.waitFor();
  commit();
  await click('#refresh');
  await page.locator('#conflict').waitFor();
  await Promise.all([page.waitForResponse('**/api/read'), click('#reload')]);
  await text.waitFor();
  assert.ok(await page.locator('#summary').isHidden());
  mock.count(1);

  await text.fill('after commit\n');
  await click('#save');
  await page.locator('#ai-changes').waitFor();
  assert.ok(await auto.isChecked());
  await page.locator('.topic').filter({ hasText: 'Revision 2' }).waitFor();
  mock.count(2);
  assert.match(mock.calls[1].items[0].evidence, /after commit/);
  await click('#ai-close');
  await click('#ai-toggle');
  assert.ok(!await auto.isChecked(), 'explicit close must stop automatic updates');
}

test('resume an opted-in summary only after the editor closes', () =>
  runModelBrowser(fixture, reply, resume));
