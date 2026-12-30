// Exercise both directions of the local code/topic links in Chromium.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

function fixture(dir, git) {
  const beta = path.join(dir, 'beta.js');
  const rules = prefix => [1, 2, 3].map(i =>
    'function rule' + i + '() {\n' + prefix + '(' + i + ')\n}\n' + '// unchanged\n'.repeat(8)).join('');
  fs.writeFileSync(beta, rules('before'));
  git('add', 'beta.js');
  git('-c', 'user.name=Diffrail', '-c', 'user.email=test@example.invalid', 'commit', '-qm', 'base');
  fs.writeFileSync(beta, rules('after').replace('after(2)', 'after(2)\naudit()'));
  fs.writeFileSync(path.join(dir, 'alpha.js'), 'initialize()\n');
}

function reply(items) {
  const group = (title, ...ids) => ({ ids, title, impact: 'Changes the selected rules.' });
  if (items[0].label.includes('alpha.js')) return [group('Initialize', 1), group('All rules', 2)];
  // Deliberately skip the middle hunk. A single bounding range would
  // highlight the wrong topic for both the addition and deletion there.
  if (items.length === 3) return [group('Outer rules', 1, 3), group('Middle rule', 2)];
  return [group('First rule', 1), group('Last rule', 2)];
}

async function review(page, _, mock) {
  const click = selector => page.locator(selector).click();
  const topic = hasText => page.locator('.topic').filter({ hasText });
  const patch = page.locator('#patch');
  const linked = page.locator('.topic.linked');
  const highlighted = patch.locator('.cell.linked');
  const leave = () => page.locator('#settings').hover();
  const fromCode = async (hasText, title) => {
    await patch.locator('.cell').filter({ hasText }).hover();
    await linked.filter({ hasText: title }).waitFor();
    assert.equal(await linked.count(), 1, hasText);
  };

  // This browser uses en-US. Returning to auto after Chinese must switch
  // both the controls and the model instruction back to English.
  await page.locator('#files .file').first().waitFor();
  await click('#live[aria-pressed="true"]');
  const lang = page.locator('#lang');
  assert.equal(await lang.inputValue(), 'auto');
  for (const value of ['en', 'zh', 'auto']) {
    const zh = value === 'zh';
    await click('#settings');
    await Promise.all([page.waitForResponse('**/api/files?mode=all&force=1'), lang.selectOption(value)]);
    assert.equal(await lang.inputValue(), value);
    assert.equal(await page.locator('html').getAttribute('lang'), zh ? 'zh-CN' : 'en');
    assert.equal(await page.locator('#split').textContent(), zh ? '并排' : 'Split');
    await page.locator('#files .file').filter({ hasText: 'alpha.js' }).click();
    await click('#ai-toggle');
    await page.locator('#ai-base').fill(mock.endpoint);
    await page.locator('#ai-model').fill('local-mock');
    await page.locator('#ai-key').fill(mock.key);
    await click('#ai-all');
    await click('#ai-generate');
    await topic('All rules').waitFor();
    assert.match(mock.calls.at(-1).system, zh ? /简体中文/ : /English/);
  }
  mock.count(3);
  await fromCode('initialize()', 'Initialize');
  await leave();
  await linked.waitFor({ state: 'hidden' });

  // Wait for the debounced preview itself instead of sleeping for 180 ms.
  const all = topic('All rules');
  await all.hover();
  await page.locator('#name').filter({ hasText: 'beta.js' }).waitFor();
  const pointed = patch.locator('.pointed').filter({ hasText: /before\(1\)|after\(1\)/ });
  await pointed.waitFor();
  await highlighted.first().waitFor();
  const raised = await all.evaluate(el => {
    const { transform, translate, scale, boxShadow } = getComputedStyle(el);
    return [transform, translate, scale].some(value => value !== 'none') && boxShadow !== 'none';
  });
  assert.ok(raised, 'hovered topic should lift and cast a shadow');
  const top = await patch.evaluate(el => el.scrollTop);
  await leave();
  await highlighted.first().waitFor({ state: 'hidden' });
  assert.equal(await page.locator('#name').textContent(), 'beta.js');
  assert.equal(await patch.evaluate(el => el.scrollTop), top);
  assert.ok(await pointed.isVisible());
  mock.count(3);

  await all.locator('.drill').click();
  const outer = topic('Outer rules');
  await outer.waitFor();
  mock.count(4);
  for (const layout of ['unified', 'split']) {
    await click('#' + layout);
    await patch.locator('.rows.split').waitFor({ state: layout === 'split' ? 'visible' : 'hidden' });
    await fromCode('before(1)', 'Outer rules');
    await fromCode('after(2)', 'Middle rule');
    await fromCode('before(2)', 'Middle rule');
    await fromCode('after(3)', 'Outer rules');
    await patch.locator('.cell.context').first().hover();
    await linked.waitFor({ state: 'hidden' });
    if (layout === 'split') {
      await fromCode('audit()', 'Middle rule');
      await patch.locator('.cell.gap').first().hover();
      await linked.waitFor({ state: 'hidden' });
    }
    await outer.hover();
    await highlighted.filter({ hasText: 'after(3)' }).waitFor();
    assert.equal(await highlighted.count(), 4);
    assert.equal(await highlighted.filter({ hasText: /\(2\)|audit/ }).count(), 0);
    await leave();
    await highlighted.first().waitFor({ state: 'hidden' });
    mock.count(4);
  }

  await outer.locator('.source').click();
  await page.locator('#ai-lines').filter({ hasText: 'after(3)' }).waitFor();
  assert.doesNotMatch(await page.locator('#ai-lines').textContent(), /\(2\)|audit/);
  await click('#ai-back');
  await outer.waitFor();
  mock.count(4);
  await outer.locator('.drill').click();
  await topic('Last rule').waitFor();
  await fromCode('before(3)', 'Last rule');
  await fromCode('after(1)', 'First rule');
  await click('#ai-back');
  await fromCode('after(1)', 'Outer rules');
  mock.count(5);
}

test('follow language settings and link disjoint changes to topics in Chromium', () =>
  runModelBrowser(fixture, reply, review));
