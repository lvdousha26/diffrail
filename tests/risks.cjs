// Review signals must survive a model that only talks about routine updates.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runModelBrowser } = require('./harness.cjs');

const file = i => 'migration-' + String(i).padStart(2, '0') + '.sql';
const risky = file(13);
const initial = 'TRUNCATE TABLE cache_entries;';
const revised = 'DROP TABLE old_sessions;';

function fixture(dir) {
  // Quick mode takes one sample per pair. Put the sole risk in the
  // smaller second file and later edit it without changing the samples.
  for (let i = 0; i < 24; i++) fs.writeFileSync(path.join(dir, file(i)), 'SELECT 1;\n'.repeat(5));
  const write = sql => fs.writeFileSync(path.join(dir, risky), 'BEGIN;\n' + sql + '\nCOMMIT;\n');
  write(initial);
  return () => write('SELECT 2;\n' + revised);
}

function reply(items) {
  const half = Math.ceil(items.length / 2);
  return [items.slice(0, half), items.slice(half)].filter(part => part.length).map((part, i) => ({
    ids: part.map(item => item.id), title: 'Query ' + i, impact: 'Reports the current value.',
  }));
}

async function review(page, edit, mock) {
  const click = selector => page.locator(selector).click();
  const panel = page.locator('#review-risks');
  const toggle = panel.locator('.risk-toggle');
  const item = panel.locator('.risk-item');
  const topics = page.locator('.topic');
  const verify = async sql => {
    await topics.nth(1).waitFor();
    await toggle.waitFor();
    assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
    await toggle.click();
    await item.filter({ hasText: risky }).click();
    await page.locator('#patch .pointed').filter({ hasText: sql }).waitFor();
    assert.equal(await page.locator('#name').textContent(), risky);
    assert.deepEqual(await topics.locator('.topic-copy b').allTextContents(), ['Query 0', 'Query 1']);
    assert.equal(await page.locator('.topic.current .impact:visible').count(), 1);
    await toggle.click();
    assert.ok(await item.isHidden());
    mock.count(1);
  };
  await page.locator('#files .file').first().waitFor();
  await click('#live[aria-pressed="true"]');
  await click('#ai-demand');
  await mock.configure();
  await click('#ai-all');
  await click('#ai-generate');
  await verify(initial);
  assert.equal(mock.calls[0].items.length, 12);
  assert.doesNotMatch(mock.calls[0].body, /cache_entries|old_sessions/);
  await toggle.click();
  edit();
  await click('#refresh');
  await page.locator('.outdated').waitFor();
  assert.ok(await item.isHidden());
  mock.count(1);
  await click('#ai-update');
  await verify(revised);
}

test('quick review flags and locates an unsampled risk even when the topic tree is cached', () =>
  runModelBrowser(fixture, reply, review));

test('every-block review shows local risks for the current file before spending tokens', () =>
  runModelBrowser(fixture, reply, async (page, _, mock) => {
    const click = selector => page.locator(selector).click();
    await click('#live[aria-pressed="true"]');
    await page.locator('#files .file').filter({ hasText: risky }).click();
    await mock.configure();
    await click('#ai-full');
    await click('#ai-current');
    await click('#ai-generate');
    await page.locator('#full-budget').waitFor();
    await click('#review-risks .risk-toggle');
    await click('#review-risks .risk-item');
    await page.locator('#patch .pointed').filter({ hasText: initial }).waitFor();
    mock.count(0);
    await click('#full-run');
    await page.locator('.topic').waitFor();
    await page.locator('#review-risks .risk-toggle').waitFor();
    mock.count(1);
    assert.match(mock.calls[0].body, /cache_entries/);
  }));
