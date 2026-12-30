// A single file, a project, and a patch all use the same topic tree. Only
// the last one has before/after semantics. All provider traffic is local.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runBrowser, runModelBrowser } = require('./harness.cjs');

const fileArgs = (_, file) => [file];

function reply(items, number, system) {
  const width = system.includes('BLOCKS') ? 1 : Math.ceil(items.length / 2);
  const groups = [];
  for (let i = 0; i < items.length; i += width) {
    groups.push({
      ids: items.slice(i, i + width).map(item => item.id),
      title: 'Topic ' + number + '.' + i,
      impact: 'Explains the material in this section.',
    });
  }
  return groups;
}

async function reading(page) {
  await page.locator('body.reading.static-source').waitFor();
  await page.locator('#patch .read-line').first().waitFor();
  assert.equal(await page.locator('#patch .sign, #files .status').count(), 0);
  await page.locator('#ai-toggle').click();
  await noHistory(page);
}

async function noHistory(page) {
  const text = await page.locator('#summary').evaluate(el => el.innerText);
  assert.doesNotMatch(text, /\b(HEAD|changes?|added|deleted|CRLF)\b|改动|新增|删除|文件末尾/i);
  assert.equal(await page.locator('#summary :is(.add,.del,.sign,.ending,.plus,.minus)').count(), 0);
}

async function summarize(page, mock, full = false) {
  const click = selector => page.locator(selector).click();
  if (full) await click('#ai-full');
  await page.locator('#ai-base').fill(mock.endpoint);
  await page.locator('#ai-model').fill('local-mock');
  await page.locator('#ai-key').fill(mock.key);
  mock.count(0);
  await click('#ai-generate');
  if (full) {
    await page.locator('#full-run').waitFor();
    await noHistory(page);
    mock.count(0);
    await click('#full-run');
  }
  const topics = page.locator('.topic');
  await topics.first().waitFor();
  assert.equal(await page.locator('#ai-auto').isVisible(), false);
  return topics;
}

function documentFile(dir) {
  const file = path.join(dir, 'report.md');
  const lines = ['# Study', 'Opening point', '\f', '## Findings'];
  for (let n = 0; n < 215; n++) lines.push('Evidence ' + n);
  fs.writeFileSync(file, lines.join('\r\n'));
  return file;
}

test('read and summarize a Markdown file with sections, pages and linked lines', () =>
  runModelBrowser(documentFile, reply, async (page, _, mock) => {
    await reading(page);
    assert.ok(await page.locator('#ai-all').isHidden());
    assert.match(await page.locator('#ai-selected').textContent(), /report\.md/);
    const topics = await summarize(page, mock);
    assert.equal(await topics.count(), 2);
    assert.match(await topics.first().locator('.line-count').textContent(), /\d+ 行/);
    await noHistory(page);
    await page.locator('#patch .read-line').filter({ hasText: 'Opening point' }).hover();
    await page.locator('.topic.linked').first().waitFor();
    await topics.last().hover();
    await page.locator('#patch .read-line.linked').filter({ hasText: 'Evidence 214' }).waitFor();
    await topics.first().locator('.source').click();
    await page.locator('#ai-lines .read-line.page-break').waitFor();
    await noHistory(page);
    await page.locator('#ai-next-page').click();
    await page.locator('#ai-lines .source-caption').filter({ hasText: 'Findings' }).waitFor();
    await noHistory(page);
    mock.count(1);
  }, { git: false, args: fileArgs, locale: 'zh-CN' }));

function project(dir) {
  fs.writeFileSync(path.join(dir, 'alpha.js'), 'export const alpha = 1\n');
  fs.writeFileSync(path.join(dir, 'beta.js'), 'export const beta = 2\n');
}

test('read a directory without Git and scroll a wrapped document to its last line', () =>
  runBrowser(dir => {
    const lines = Array.from({ length: 2000 }, (_, n) =>
      n % 3 ? 'Entry ' + n : 'Long paragraphs take several visual rows. '.repeat(16));
    fs.writeFileSync(path.join(dir, 'guide.md'), lines.join('\n'));
  }, async page => {
    await reading(page);
    const patch = page.locator('#patch');
    await patch.evaluate(el => { el.scrollTop = el.scrollHeight; });
    await patch.locator('.read-line[data-line="2000"]').waitFor();
    const gap = await patch.evaluate(el => el.scrollHeight - el.clientHeight - el.scrollTop);
    assert.ok(Math.abs(gap) <= 1, 'measuring wrapped lines must keep the reader at the bottom');
  }, { git: false }));

test('summarize project files without inferring Git history', () =>
  runModelBrowser(project, reply, async (page, _, mock) => {
    await page.locator('#files .file').filter({ hasText: 'alpha.js' }).click();
    await reading(page);
    await page.locator('#ai-all').click();
    const topics = await summarize(page, mock, true);
    assert.equal(await topics.count(), 2);
    await noHistory(page);
    const requests = mock.calls.length;
    assert.ok(requests > 0);
    await topics.first().locator('.source').click();
    await page.locator('#ai-lines .read-line').filter({ hasText: 'export const' }).waitFor();
    await noHistory(page);
    mock.count(requests);
  }, { args: dir => ['--project', dir] }));

function patch(dir) {
  const file = path.join(dir, 'example.patch');
  fs.writeFileSync(file, '--- a/readme.txt\n+++ b/readme.txt\n@@ -1 +1 @@\n-before\n+after\n');
  return file;
}

test('retain insertions and deletions in a static patch without live controls', () =>
  runModelBrowser(patch, reply, async (page, _, mock) => {
    await page.locator('body.static-source:not(.reading)').waitFor();
    await page.locator('#patch .add').first().waitFor();
    await page.locator('#ai-toggle').click();
    assert.doesNotMatch(await page.locator('#ai-selected').textContent(), /\bHEAD\b/);
    const topics = await summarize(page, mock);
    await topics.first().locator('.source').click();
    await page.locator('#ai-lines .del').filter({ hasText: 'before' }).waitFor();
    await page.locator('#ai-lines .add').filter({ hasText: 'after' }).waitFor();
    assert.equal(await page.locator('#ai-lines .sign').count(), 2);
    mock.count(1);
  }, { git: false, args: fileArgs }));
