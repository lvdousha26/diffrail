const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

const count = 2400;
const file = i => 'pkg' + String(Math.floor(i / 24)).padStart(2, '0') + '/file-' + String(i).padStart(4, '0') + '.js';

function fixture(dir) {
  const patch = path.join(dir, 'rail.diff');
  fs.writeFileSync(patch, Array.from({ length: count }, (_, i) =>
    '--- /dev/null\n+++ b/' + file(i) + '\n@@ -0,0 +1 @@\n+apply(' + i + ')\n').join(''));
  return patch;
}

function reply(items) {
  return [0, 1, 2, 3].map(i => ({
    title: 'Package changes ' + i, impact: 'Register the matching rules.',
    ids: items.slice(i * 3, (i + 1) * 3).map(item => item.id),
  }));
}

async function review(page, _, mock) {
  const list = page.locator('#files');
  const filter = page.locator('#filter');
  const row = i => list.locator('.file[title$="' + file(i) + '"]');
  const key = value => page.keyboard.press(value);
  const selected = async i => {
    await row(i).and(list.locator('[aria-current=true]')).waitFor();
    await page.locator('#patch').filter({ hasText: 'apply(' + i + ')' }).waitFor();
    assert.ok(await row(i).evaluate(el => {
      const rect = el.getBoundingClientRect(), pane = el.closest('nav').getBoundingClientRect();
      return rect.top >= pane.top - 1 && rect.bottom <= pane.bottom + 1;
    }), 'active file is in the viewport');
    assert.ok(await list.locator('button').count() < 100, 'only a window of rows should be mounted');
  };
  await selected(0);
  assert.equal(await page.locator('#total').textContent(), String(count));
  const first = list.locator('.folder[title=pkg00]');
  await first.click();
  assert.equal(await row(0).count(), 0);
  await key('Enter');
  await selected(0);

  // A focused row survives manual scrolling. Tab resumes at the next
  // logical row, even when that row was outside the mounted range.
  await row(0).focus();
  await list.evaluate(el => { el.scrollTop = el.scrollHeight; });
  await row(count - 1).waitFor();
  await key('Tab');
  await row(1).and(list.locator(':focus')).waitFor();
  await key('Enter');
  await selected(1);
  await key('k');
  await key('k');
  await selected(count - 1);
  await row(count - 1).and(list.locator(':focus')).waitFor();
  await key('v');
  await key('j');
  await selected(0);
  await key('k');
  await selected(count - 1);
  assert.ok(await row(count - 1).and(list.locator('.viewed')).isVisible());

  await page.locator('#unread').click();
  await filter.fill(file(count - 1));
  await list.locator('.empty-files').waitFor();
  await page.locator('#unread').click();
  assert.equal(await list.locator('.file').count(), 1);
  await filter.fill(file(1200));
  await filter.press('Enter');
  await filter.press('Escape');
  await selected(1200);

  await page.setViewportSize({ width: 420, height: 740 });
  await list.waitFor({ state: 'hidden' });
  await key('j');
  await key('b');
  await selected(1201);
  await page.setViewportSize({ width: 1500, height: 520 });
  mock.count(0);
  await page.locator('#ai-toggle').click();
  await mock.configure();
  await page.locator('#ai-all').click();
  await page.locator('#ai-generate').click();
  const target = page.locator('.topic-file[data-path="' + file(1800) + '"]');
  await target.click();
  await selected(1800);
  await row(1800).and(list.locator('.related')).waitFor();
  mock.count(1);
}

test('window the file rail across keyboard, filters, viewport and topic navigation', () =>
  runModelBrowser(fixture, reply, review, { git: false, args: (_, patch) => [patch] }));
