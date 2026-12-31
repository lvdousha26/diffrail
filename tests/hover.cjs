// Exercise both directions of the local code/topic links in Chromium.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { changeLanguage, runModelBrowser } = require('./harness.cjs');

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

function measure(topic) {
  return topic.evaluate(async row => {
    await Promise.all(row.getAnimations({ subtree: true }).map(animation => animation.finished));
    const panel = row.closest('#summary').getBoundingClientRect();
    const box = row.getBoundingClientRect();
    const source = row.querySelector('.source').getBoundingClientRect();
    const size = selector => parseFloat(getComputedStyle(row.querySelector(selector)).fontSize);
    return {
      panel: panel.width / innerWidth,
      sourceX: source.left + source.width / 2,
      title: size('.topic-copy b'), impact: size('.impact'),
      width: box.width, height: box.height, shadow: getComputedStyle(row).boxShadow,
      inside: box.left >= panel.left && box.right <= panel.right && box.top >= panel.top && box.bottom <= panel.bottom,
      // Layout offsets ignore transforms, unlike the displayed bounding box.
      flow: Array.from(row.parentElement.children, item => [item.offsetTop, item.offsetHeight, item.offsetWidth]),
    };
  });
}

async function review(page, _, mock) {
  await page.setViewportSize({ width: 1440, height: 900 });
  const click = selector => page.locator(selector).click();
  const topic = hasText => page.locator('.topic').filter({ hasText });
  const patch = page.locator('#patch');
  const linked = page.locator('.topic.linked');
  const highlighted = patch.locator('.cell.linked');
  const leave = () => page.locator('#settings').hover();
  const current = async title => {
    const active = page.locator('.topic.current');
    await active.filter({ hasText: title }).waitFor();
    assert.equal(await active.count(), 1);
    assert.ok(await active.locator('.impact').isVisible());
    assert.equal(await page.locator('.topic:not(.current) :is(.impact,.topic-subtopics):visible').count(), 0);
  };
  const fromCode = async (hasText, title) => {
    await patch.locator('.cell').filter({ hasText }).hover();
    await linked.filter({ hasText: title }).waitFor();
    assert.equal(await linked.count(), 1, hasText);
    await current(title);
  };

  // This browser uses en-US. Returning to auto after Chinese must switch
  // both the controls and the model instruction back to English.
  await page.locator('#files .file').first().waitFor();
  await click('#live[aria-pressed="true"]');
  const lang = page.locator('#lang');
  assert.equal(await lang.inputValue(), 'auto');
  for (const value of ['en', 'zh', 'auto']) {
    const zh = value === 'zh';
    await changeLanguage(page, value);
    assert.equal(await lang.inputValue(), value);
    assert.equal(await page.locator('html').getAttribute('lang'), zh ? 'zh-CN' : 'en');
    assert.equal(await page.locator('#split').textContent(), zh ? '并排' : 'Split');
    await page.locator('#files .file').filter({ hasText: 'alpha.js' }).click();
    await click('#ai-demand');
    await mock.configure();
    await click('#ai-all');
    await click('#ai-generate');
    await topic('All rules').waitFor();
    assert.match(mock.calls.at(-1).system, zh ? /简体中文/ : /English/);
  }
  mock.count(3);
  await fromCode('initialize()', 'Initialize');
  await leave();
  await linked.waitFor({ state: 'hidden' });
  await current('Initialize');

  // Wait for the debounced preview itself instead of sleeping for 180 ms.
  const all = topic('All rules');
  await all.hover();
  await page.locator('#name').filter({ hasText: 'beta.js' }).waitFor();
  const pointed = patch.locator('.pointed').filter({ hasText: /before\(1\)|after\(1\)/ });
  await pointed.waitFor();
  await highlighted.first().waitFor();
  await current('All rules');
  // Changing topics moves the detail section. Hovering the same topic
  // again should only lift the card, without moving its neighbours.
  await leave();
  await linked.waitFor({ state: 'hidden' });
  await current('All rules');
  const resting = await measure(all);
  const compact = await measure(topic('Initialize'));
  assert.ok(resting.panel >= 0.45, 'topic panel should occupy at least 45% of the viewport');
  assert.ok(resting.title >= 30 && resting.impact >= 17, 'current topic text is too small');
  assert.ok(compact.title >= 15 && compact.title <= 18, 'secondary titles should be compact and readable');
  assert.ok(compact.height < resting.height * 0.65, 'inactive cards should take substantially less space');
  assert.equal(await all.locator('.topic-more').count(), 0, 'single files need no disclosure');
  assert.ok(await all.locator('.topic-file').isVisible());
  await all.hover();
  await highlighted.first().waitFor();
  const raised = await measure(all);
  const scale = Math.min(raised.width / resting.width, raised.height / resting.height);
  assert.ok(scale >= 1.04, 'hover should enlarge the same topic by at least 4%');
  assert.notEqual(raised.shadow, 'none');
  assert.ok(raised.inside, 'hovered topic should fit inside the panel');
  assert.deepEqual(raised.flow, resting.flow, 'hover should not reflow the list');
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
  // The same path appears in multiple topics. Keyboard activation without
  // hovering must take us to that topic's hunk, not just the right file.
  for (const [row, rule] of [[topic('Middle rule'), 2], [outer, 1]]) {
    await row.locator('.topic-file').press('Enter');
    await patch.locator('.pointed').filter({ hasText: '(' + rule + ')' }).waitFor();
    assert.equal(await page.locator('.topic-parent b').textContent(), 'All rules');
    mock.count(4);
  }
  await page.setViewportSize({ width: 2560, height: 1440 });
  const source = outer.locator('.source');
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
    const initialX = (await measure(outer)).sourceX;
    await source.hover();
    await highlighted.filter({ hasText: 'after(3)' }).waitFor();
    const drift = Math.abs((await measure(outer)).sourceX - initialX);
    assert.ok(drift <= 2, 'source button moved horizontally by ' + drift.toFixed(1) + 'px');
    assert.ok(await source.evaluate(el => el.matches(':hover')), 'button should stay under the pointer');
    assert.equal(await highlighted.count(), 4);
    assert.equal(await highlighted.filter({ hasText: /\(2\)|audit/ }).count(), 0);
    await leave();
    await highlighted.first().waitFor({ state: 'hidden' });
    mock.count(4);
  }

  await source.click();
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

  await leave();
  // Stress the narrowest three-column layout without generating a huge patch.
  await page.setViewportSize({ width: 1231, height: 844 });
  const totalsFit = await page.locator('#totals').evaluate(totals => {
    totals.querySelector('.plus').textContent = '+133332';
    totals.querySelector('.minus').textContent = '−120012';
    const header = totals.closest('.rail-head').getBoundingClientRect();
    const counts = totals.getBoundingClientRect();
    return counts.right <= header.right && counts.bottom <= header.bottom;
  });
  assert.ok(totalsFit, 'large change counts should stay inside the file rail');

  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.setViewportSize({ width: 390, height: 844 });
  const narrow = await measure(outer);
  await outer.hover();
  await linked.filter({ hasText: 'Outer rules' }).waitFor();
  const still = await measure(outer);
  assert.ok(still.inside);
  assert.deepEqual([still.width, still.height], [narrow.width, narrow.height], 'reduced motion should suppress zoom');

  // Returning to the top exposes the previously visited children only
  // while their parent is current. The other file stays reachable.
  await page.setViewportSize({ width: 1440, height: 900 });
  await click('#ai-back');
  await all.hover();
  await current('All rules');
  await all.locator('.topic-subtopics').waitFor();
  await topic('Initialize').hover();
  await current('Initialize');
  await page.locator('#name').filter({ hasText: 'alpha.js' }).waitFor();
  const beta = all.locator('.topic-file');
  assert.ok(await beta.isVisible());
  await beta.click();
  await current('All rules');
  await all.locator('.topic-subtopics').waitFor();
  await pointed.waitFor();
  mock.count(5);
}

test('follow language settings and link disjoint changes to topics in Chromium', () =>
  runModelBrowser(fixture, reply, review));
