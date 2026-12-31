// Use actual wheel events, including a scroll that moves a card under a stationary mouse.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

const files = [
  'a/client/index.ts', 'a/server/index.ts',
  'b/cache.ts', 'b/expiry.ts', 'c/alerts.ts', 'c/log.ts',
  ...Array.from({ length: 17 }, (_, i) => 'd/rule-' + String(i).padStart(2, '0') + '.ts'),
  'd/rule-17-with-a-long-name-that-requires-truncation-on-narrow-screens.ts',
];

function fixture(dir) {
  for (const file of files) {
    const target = path.join(dir, file);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.writeFileSync(target, 'register("' + file + '")\n' + (file === 'b/cache.ts' ? 'updateCache()\n'.repeat(50) : ''));
  }
  return () => fs.appendFileSync(path.join(dir, files[2]), 'externalEdit()\n');
}

function reply(items) {
  // Quick mode presents 12 samples of two files each.
  return ['Connect clients', 'Expire cache', 'Log alerts', 'Apply rules'].map((title, index) => ({
    title, impact: 'Register the matching handlers for this feature.',
    ids: items.slice(index, index === 3 ? undefined : index + 1).map(item => item.id),
  }));
}

// Hold one local read at a deterministic point instead of racing the disk.
async function delayPatch(page, name, open) {
  const url = new URL('/api/patch', page.url()).href;
  let release;
  const hold = new Promise(resolve => { release = resolve; });
  await page.route(url, async route => { await hold; await route.continue(); }, { times: 1 });
  const [request] = await Promise.all([page.waitForRequest(url), open()]);
  assert.equal(request.postDataJSON().path, name);
  return { request, release };
}

async function review(page, edit, mock) {
  await page.setViewportSize({ width: 1440, height: 480 });
  const click = selector => page.locator(selector).click();
  await click('#live[aria-pressed="true"]');
  await page.locator('#files .file').first().waitFor();
  await click('#ai-demand');
  await mock.configure();
  await click('#ai-all');
  await click('#ai-generate');
  const topics = page.locator('.topic');
  const file = name => page.locator('.topic-file[data-path="' + name + '"]');
  const linked = page.locator('.topic.linked');
  const current = page.locator('.topic.current');
  const scroll = page.locator('#ai-scroll');
  const selectFromRail = async name => {
    await click('#files .file[title$="' + name + '"]');
    await file(name).waitFor();
    assert.equal(await file(name).getAttribute('aria-current'), 'true');
  };
  const selected = async name => {
    await page.locator('#patch .pointed').filter({ hasText: name }).waitFor();
    assert.equal(await page.locator('.toolbar .path').textContent(), name);
    assert.equal(await file(name).getAttribute('aria-current'), 'true');
    assert.equal(await page.locator('.topics > li').count(), 4);
    assert.ok(await page.locator('#ai-back').isHidden());
    mock.count(1);
  };
  await topics.nth(3).waitFor();
  assert.equal(await current.count(), 1);
  assert.equal(await page.locator('.topic .impact:visible').count(), 1);
  const clients = topics.first();
  const toggleClients = clients.locator('.topic-more');
  assert.equal(await toggleClients.getAttribute('aria-expanded'), 'false');
  assert.match(await toggleClients.textContent(), /2 files/);
  assert.equal(await clients.locator('.topic-file').count(), 1);
  assert.ok(await file(files[2]).isVisible(), 'a collapsed topic keeps a direct link');
  const secondFile = file(files[2]);
  await secondFile.hover();
  await page.waitForTimeout(270); // Longer than the preview delay.
  assert.ok(await secondFile.evaluate(el => el.matches(':hover')), 'the link moved away before the click');
  await secondFile.click();
  await selected(files[2]);
  assert.equal(await current.locator('.topic-copy b').textContent(), 'Expire cache');
  await toggleClients.press('Enter');
  assert.equal(await toggleClients.getAttribute('aria-expanded'), 'true');
  assert.equal(await clients.locator('.topic-file').count(), 2);
  assert.ok(await clients.locator('.topic-pager').isHidden());
  for (const name of files.slice(0, 2)) {
    assert.equal(await file(name).getAttribute('title'), name);
    assert.ok((await file(name).textContent()).includes(name.split('/')[1]), 'same basename needs a visible qualifier');
  }
  // A click is an explicit selection. Moving away before the local read
  // completes may clear the hover state but must not cancel line location.
  await file(files[0]).click();
  await selected(files[0]);
  const clicked = await delayPatch(page, files[1], () => file(files[1]).click());
  await page.locator('#settings').hover();
  clicked.release();
  await selected(files[1]);
  await file(files[0]).press('Enter');
  await selected(files[0]);
  await toggleClients.click();
  assert.equal(await toggleClients.getAttribute('aria-expanded'), 'false');
  assert.equal(await clients.locator('.topic-file').count(), 1);
  await selected(files[0]);
  for (const name of [files[1], files[0]]) {
    await selectFromRail(name);
    assert.equal(await toggleClients.getAttribute('aria-expanded'), 'false');
    assert.equal(await clients.locator('.topic-file').textContent(), name, 'disambiguate index.ts in the preview');
  }

  // One detent advances exactly one topic even if scrolling to reveal it
  // puts a different card underneath the pointer.
  await topics.first().locator('.drill').hover();
  await linked.filter({ hasText: 'Connect clients' }).waitFor();
  const step = async (delta, name, title) => {
    await page.mouse.wheel(0, delta);
    await linked.filter({ hasText: title }).waitFor();
    await selected(name);
    assert.equal(await linked.count(), 1);
    assert.equal(await current.locator('.topic-copy b').textContent(), title);
    assert.ok(await current.locator('.impact').isVisible());
    assert.equal(await page.locator('.topic:not(.current) .impact:visible').count(), 0);
  };
  await step(120, files[2], 'Expire cache');
  const raised = await scroll.evaluate(async el => {
    await Promise.all(el.getAnimations({ subtree: true }).map(animation => animation.finished));
    return [...el.querySelectorAll('.topic')].filter(row => getComputedStyle(row).boxShadow !== 'none')
      .map(row => row.querySelector('b').textContent);
  });
  assert.deepEqual(raised, ['Expire cache'], 'an earlier keyboard selection should not also be raised');
  // A second detent supersedes a slow request. Its response must not
  // replace the most recently selected file.
  const stale = await delayPatch(page, files[4], () => page.mouse.wheel(0, 120));
  await linked.filter({ hasText: 'Log alerts' }).waitFor();
  await Promise.all([
    page.waitForEvent('requestfailed', request => request === stale.request),
    step(120, files[6], 'Apply rules').finally(stale.release),
  ]);
  await selected(files[6]);
  assert.ok(await scroll.evaluate(el => el.scrollTop > 0));
  await step(-120, files[4], 'Log alerts');
  await step(-120, files[2], 'Expire cache');
  const passthrough = await linked.evaluate(el => [
    { deltaY: 120, ctrlKey: true }, { deltaY: 120, metaKey: true }, { deltaX: 120, deltaY: 1 },
  ].every(init => el.dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, ...init }))));
  assert.ok(passthrough, 'preserve zoom and horizontal gestures');
  await selected(files[2]);

  // A wheel over the diff or the original text still scrolls long code.
  await page.locator('#settings').hover();
  await linked.waitFor({ state: 'hidden' });
  assert.equal(await current.locator('.topic-copy b').textContent(), 'Expire cache');
  await page.locator('#patch').hover();
  await page.mouse.wheel(0, 120);
  await page.waitForFunction(() => document.getElementById('patch').scrollTop > 0);
  await selected(files[2]);
  await topics.nth(1).locator('.source').click();
  await page.locator('#ai-lines').filter({ hasText: 'updateCache' }).waitFor();
  await scroll.hover();
  await page.mouse.wheel(0, 120);
  await page.waitForFunction(() => document.getElementById('ai-scroll').scrollTop > 0);
  await click('#ai-back');

  // A large group stays compact yet offers a route to every associated file.
  const rules = topics.nth(3);
  const more = rules.locator('.topic-more');
  const links = rules.locator('.topic-file');
  assert.equal(await more.getAttribute('aria-expanded'), 'false');
  assert.match(await more.textContent(), /18 files/);
  assert.equal(await links.count(), 1);
  await more.click();
  assert.equal(await more.getAttribute('aria-expanded'), 'true');
  assert.equal(await links.count(), 9);
  for (const [name, boundary] of [[files.at(-1), 'next'], [files[6], 'prev']]) {
    await selectFromRail(name);
    assert.equal(await more.getAttribute('aria-expanded'), 'true');
    assert.equal(await links.count(), 9);
    assert.ok(await rules.locator('.topic-' + boundary).isDisabled(), 'follow rail selection across pages');
  }
  await rules.locator('.topic-next').click();
  assert.equal(await links.count(), 9);
  await file(files.at(-1)).click();
  await selected(files.at(-1));
  await rules.locator('.source').click();
  await page.locator('.source-path').filter({ hasText: files.at(-1) }).waitFor();
  await click('#ai-back');
  await selected(files.at(-1));
  await more.click();
  assert.equal(await links.count(), 1);
  await selected(files.at(-1));
  await more.click();
  assert.equal(await links.count(), 9);
  assert.ok(await rules.locator('.topic-next').isDisabled(), 'reopen on the selected file’s page');
  await selected(files.at(-1));
  await rules.locator('.topic-prev').click();
  await file(files[6]).click();
  await selected(files[6]);
  await more.click();
  assert.equal(await more.getAttribute('aria-expanded'), 'false');
  const hidden = files[9];
  assert.equal(await file(hidden).count(), 0);
  await selectFromRail(hidden);
  assert.equal(await more.getAttribute('aria-expanded'), 'false');
  assert.equal(await links.count(), 1);
  assert.equal(await links.getAttribute('title'), hidden);
  assert.ok((await links.getAttribute('aria-label')).includes(hidden));
  mock.count(1);

  // On narrow screens the panel covers the diff. Open that exact file in
  // the Source view and come back to the same level in either color scheme.
  await page.setViewportSize({ width: 390, height: 844 });
  for (const colorScheme of ['light', 'dark']) {
    await page.emulateMedia({ colorScheme });
    const light = colorScheme === 'light';
    const name = light ? files[1] : files.at(-1);
    const toggle = light ? toggleClients : more;
    await toggle.click();
    assert.equal(await toggle.getAttribute('aria-expanded'), 'true');
    assert.equal(await (light ? more : toggleClients).getAttribute('aria-expanded'), 'false');
    if (!light) await rules.locator('.topic-next').click();
    await file(name).click();
    await page.locator('.source-path').filter({ hasText: name }).waitFor();
    await click('#ai-back');
    await selected(name);
    assert.equal(await toggle.getAttribute('aria-expanded'), 'true');
    const inside = await scroll.evaluate(async el => {
      await Promise.all(el.getAnimations({ subtree: true }).map(anim => anim.finished));
      const panel = el.getBoundingClientRect();
      return [...el.querySelectorAll('.topic-file, .topic-more, .source')].every(button => {
        const box = button.getBoundingClientRect();
        return box.left >= panel.left && box.right <= panel.right;
      });
    });
    assert.ok(inside, colorScheme + ' file controls should fit inside the panel');
  }

  // A concurrent edit leaves the unaffected topics usable. Skip the stale
  // second topic in both directions, with no automatic model requests.
  await page.setViewportSize({ width: 1440, height: 800 });
  edit();
  await click('#refresh');
  await page.locator('.outdated').filter({ hasText: 'Expire cache' }).waitFor();
  await topics.first().locator('.drill').hover();
  await linked.filter({ hasText: 'Connect clients' }).waitFor();
  await step(120, files[4], 'Log alerts');
  await step(-120, files[0], 'Connect clients');
}

test('wheel through topics and open associated files without spending more tokens', () =>
  runModelBrowser(fixture, reply, review));
