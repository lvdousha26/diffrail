const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runBrowser } = require('./harness.cjs');

const panel = title => ['<b data-sample>' + title + '</b>', ...Array(24).fill('<br>'), title, ''].join('\n');
const onDisk = title => '\uFEFF' + panel(title).replaceAll('\n', '\r\n');

function fixture(dir, git) {
  const file = path.join(dir, 'panel.html');
  fs.writeFileSync(file, onDisk('base'));
  git('add', 'panel.html');
  git('-c', 'user.name=Diffrail', '-c', 'user.email=test@example.invalid', 'commit', '-qm', 'base');
  fs.writeFileSync(file, onDisk('alpha'));
  fs.writeFileSync(path.join(dir, 'many.txt'), Array.from({ length: 1600 }, (_, i) => 'item ' + i + '\n').join(''));
  return file;
}

async function review(page, file) {
  const files = page.locator('#files .file');
  const patch = page.locator('#patch');
  const code = value => patch.locator('.ink').filter({ hasText: value }).first().waitFor();
  const key = value => page.keyboard.press(value);
  const editor = page.locator('#text');

  await files.nth(1).waitFor();
  assert.equal(await files.count(), 2);
  await page.locator('#filter').fill('panel');
  await files.filter({ hasText: 'many.txt' }).waitFor({ state: 'hidden' });
  await files.filter({ hasText: 'panel.html' }).click();
  await page.locator('#filter').press('Escape');
  await files.nth(1).waitFor();
  await code('<b data-sample>alpha</b>');
  await code('<b data-sample>base</b>');
  assert.equal(await patch.locator('[data-sample]').count(), 0);

  await key('n');
  await page.locator('.hunk.current[data-index="1"]').waitFor();
  await key('p');
  await page.locator('.hunk.current[data-index="0"]').waitFor();
  const split = patch.locator('.rows.split');
  const initial = await split.isVisible();
  await key('d');
  await split.waitFor({ state: initial ? 'hidden' : 'visible' });
  await key('d');
  await split.waitFor({ state: initial ? 'visible' : 'hidden' });

  await key('j');
  await code('item 0');
  assert.ok(await patch.locator('.cell').count() < 1600, 'large patches should be windowed');
  await patch.evaluate(el => { el.scrollTop = el.scrollHeight; });
  await code('item 1599');
  await key('k');
  await code('alpha');
  await key('v');
  const reviewed = page.locator('#review[aria-pressed="true"]');
  await reviewed.waitFor();
  assert.equal(new URL(page.url()).hash, '');
  await page.reload();
  await code('alpha');
  await reviewed.waitFor();

  // If an assistant writes between listing and opening, don't cache the
  // intermediate patch under the old revision. Restore the original content.
  await page.locator('#live').click();
  const many = path.join(path.dirname(file), 'many.txt');
  const original = fs.readFileSync(many);
  fs.writeFileSync(many, 'intermediate text\n');
  await key('j');
  await code('intermediate text');
  await key('v');
  await reviewed.waitFor();
  fs.writeFileSync(many, original);
  await page.locator('#live').click();
  await code('item 0');
  await page.locator('#review[aria-pressed="false"]').waitFor();
  await key('k');
  await code('alpha');
  await reviewed.waitFor();

  // Same byte and line counts. A second edit must invalidate this review.
  fs.writeFileSync(file, onDisk('bravo'));
  await code('bravo');
  await page.locator('#review[aria-pressed="false"]').waitFor();

  // A slow read must not let a user switch to the read-only staged
  // comparison while opening a working-tree editor.
  let releaseRead;
  const pending = new Promise(resolve => { releaseRead = resolve; });
  await page.route('**/api/read', async route => { await pending; await route.continue(); }, { times: 1 });
  const reading = page.waitForRequest('**/api/read');
  await key('e');
  await reading;
  assert.ok(await page.locator('#mode').isDisabled());
  releaseRead();
  await editor.waitFor();
  assert.equal(await editor.inputValue(), panel('bravo'));
  await editor.fill(panel('saved'));
  await editor.press('Control+s');
  await code('saved');
  assert.ok(await page.locator('#mode').isEnabled());
  assert.equal(fs.readFileSync(file, 'utf8'), onDisk('saved'));

  await key('e');
  await editor.fill(panel('draft'));
  fs.writeFileSync(file, onDisk('other'));
  await editor.press('Control+s');
  await page.locator('#conflict').waitFor();
  assert.equal(await editor.inputValue(), panel('draft'));
  assert.equal(fs.readFileSync(file, 'utf8'), onDisk('other'));
}

test('review live Git changes and edit safely in Chromium', () => runBrowser(fixture, review));
