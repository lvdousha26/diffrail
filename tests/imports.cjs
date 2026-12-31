// Exercise the actual browser file controls and local multipart reader.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { changeLanguage, runBrowser } = require('./harness.cjs');

const file = (name, text) => ({ name, mimeType: 'text/plain', buffer: Buffer.from(text) });
async function choose(page, input, slot = 'first') {
  const [picker] = await Promise.all([
    page.waitForEvent('filechooser'),
    page.click('#choose-' + slot),
  ]);
  await picker.setFiles(input);
}
async function open(page, selector, paper = false) {
  const [snapshot] = await Promise.all([
    page.waitForResponse('**/api/files?mode=all&force=1&initial=1'),
    page.waitForEvent('domcontentloaded'),
    page.locator('#load-source').click(),
  ]);
  await page.locator(selector).first().waitFor();
  assert.equal(!!(await snapshot.json()).paper, paper);
  assert.equal(await page.locator('#ai-paper').count(), 0);
  assert.equal(new URL(page.url()).hash, '');
  assert.equal(await page.isVisible('#edit'), false);
  assert.equal(await page.isVisible('#live'), false);
}
async function back(page) {
  await Promise.all([
    page.waitForEvent('domcontentloaded'),
    page.click('#return-source'),
  ]);
}

test('detect each imported document by content, compare versions and return to the live draft-safe worktree', () =>
  runBrowser(dir => fs.writeFileSync(path.join(dir, 'notes.md'), 'worktree\n'), async page => {
    await page.locator('#patch .add').first().waitFor();
    await page.click('#review');
    await page.click('#edit');
    await page.fill('#text', 'unsaved');
    await page.click('#open-source');
    assert.ok(!await page.isVisible('#source-dialog'));
    assert.equal(await page.inputValue('#text'), 'unsaved');
    await page.fill('#text', 'worktree\n');
    await page.click('#cancel');
    await page.click('#open-source');
    await page.click('#source-tabs [data-kind=pr]');
    await page.fill('#pr-url', 'https://example.invalid/owner/repo/pull/1');
    await page.click('#load-source');
    await page.locator('#open-error').filter({hasText:'invalid GitHub'}).waitFor();
    await page.click('#source-tabs [data-kind=file]');
    await choose(page, file('notes.md', '# Paper\n<script>not executable</script>'));
    await open(page, '#patch .read-line');
    assert.match(await page.innerText('#patch'), /<script>not executable<\/script>/);
    assert.equal(await page.locator('#patch script').count(), 0);
    await changeLanguage(page, 'zh');
    await page.locator('html[lang=zh-CN] #patch .read-line').first().waitFor();
    assert.equal(await page.textContent('#source-label'), '文档');
    // Replacing the contents under the same name must update detection in both directions.
    await page.click('#open-source');
    await choose(page, file('notes.md', '## 摘要\n研究解码速度\n## 研究方法\n固定主干网络\n## 实验结果\n延迟下降'));
    await open(page, '#patch .read-line', true);
    await page.click('#open-source');
    await choose(page, file('notes.md', '# 使用指南\n安装和启动步骤'));
    await open(page, '#patch .read-line');
    assert.match(await page.innerText('#patch'), /安装和启动步骤/);
    await page.click('#open-source');
    await page.check('#source-compare');
    await choose(page, file('原稿.tex', 'old text\r\n'));
    await choose(page, file('新稿.tex', 'new text\r\n'), 'second');
    await page.evaluate(() => {
      const transfer = new DataTransfer();
      transfer.items.add(new File([new Uint8Array(32 * 1024 * 1024 + 1)], 'oversize.txt'));
      const input = document.getElementById('source-file');
      input.files = transfer.files;
      input.dispatchEvent(new Event('change'));
    });
    assert.equal(await page.isDisabled('#load-source'), true, 'invalid selection kept a stale file');
    await choose(page, file('新稿.tex', 'new text\r\n'), 'second');
    await open(page, '#patch .del');
    assert.match(await page.innerText('#patch'), /old text/);
    assert.match(await page.innerText('#patch'), /new text/);
    assert.match(await page.textContent('#repo'), /原稿\.tex → 新稿\.tex/);
    await back(page);
    await page.locator('#patch .add').filter({hasText:'worktree'}).first().waitFor();
    assert.equal(await page.isVisible('#live'), true);
    assert.equal(await page.getAttribute('#review','aria-pressed'), 'true');
  }));

test('start outside Git, import folders, skip private files and compare by relative path', () =>
  runBrowser(dir => {
    const before = path.join(dir,'first'), after = path.join(dir,'second');
    for (const root of [before,after]) {
      fs.mkdirSync(path.join(root,'src'), {recursive:true});
      fs.writeFileSync(path.join(root,'src','main.js'), root === before ? 'let count = 2\n' : 'let count = 3\n');
      fs.writeFileSync(path.join(root,'common.txt'), 'unchanged');
      fs.writeFileSync(path.join(root,'.env.local'), 'private');
      fs.writeFileSync(path.join(root,'secrets.json'), 'do not review');
    }
    fs.writeFileSync(path.join(before,'remove.txt'), 'old');
    fs.writeFileSync(path.join(after,'add.txt'), 'new');
    return {before,after};
  },async (page,{before,after})=>{
    await page.locator('#home #source-panel').waitFor();
    await page.setViewportSize({width:390, height:844});
    await page.click('[data-kind=folder]');
    await choose(page,before);
    await open(page,'#patch .read-line');
    assert.equal(await page.locator('#files .file').count(),3);
    assert.doesNotMatch(await page.textContent('#files'),/env|secrets/);
    assert.match(await page.textContent('#source-skipped'),/2/);
    await back(page);
    await page.click('#home [data-kind=folder]');
    await page.check('#source-compare');
    await choose(page,before);
    await choose(page,after,'second');
    await open(page,'#patch .add');
    assert.equal(await page.locator('#files .file').count(),3);
    assert.doesNotMatch(await page.textContent('#files'),/common|env|secrets/);
    await page.click('#toggle-rail');
    await page.locator('#files .file').filter({hasText:'main.js'}).click();
    await page.locator('#patch .del').filter({hasText:'let count = 2'}).waitFor();
    assert.match(await page.innerText('#patch'),/let count = 3/);
    assert.equal(await page.evaluate(()=>document.body.scrollWidth <= innerWidth),true);
  },{git:false,args:()=>[]}));

test('invalid patch is rejected without replacing a previously opened document', () =>
  runBrowser(dir=>{
    const source=path.join(dir,'small.txt');
    fs.writeFileSync(source,'original');
    return source;
  },async page=>{
    await page.locator('#patch .read-line').waitFor();
    await page.click('#open-source');
    await choose(page,file('changes.patch','--- a/truncated\n+++ b/truncated\n@@ -1 +1 @@\n-no next line\n'));
    await page.click('#load-source');
    await page.locator('#open-error').filter({hasText:'invalid unified diff'}).waitFor();
    await page.keyboard.press('Escape');
    assert.equal(await page.isVisible('#source-dialog'),false);
    assert.match(await page.innerText('#patch'),/original/);
    await page.click('#open-source');
    await choose(page,file('valid.diff','--- a/one\n+++ b/one\n@@ -1 +1 @@\n-alpha\n+beta\n'));
    await open(page,'#patch .del');
    assert.match(await page.innerText('#patch'),/beta/);
  },{git:false,args:(_,source)=>[source]}));
