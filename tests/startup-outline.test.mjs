import test from 'node:test';
import assert from 'node:assert/strict';

// The same file counts and line stats are shared with the browser's file rail.
globalThis.document = { getElementById: () => null };
globalThis.matchMedia = () => ({ matches: false });
const { outlineGroups, outlineTargets } = await import('../web/startup-outline.mjs');
delete globalThis.document;
delete globalThis.matchMedia;

test('the startup outline stays bounded, prioritizes the open file and omits binaries', () => {
  const files = Array.from({ length: 5000 }, (_, n) => ({ path: 'dir' + n % 10 + '/' + n + '.txt' }));
  files.unshift({ path: 'cover.png', binary: true });
  const active = files.at(-1);
  const groups = outlineGroups(files, active);
  assert.equal(groups.length, 4);
  assert.equal(groups[0].files[0], active);
  assert.deepEqual(groups.map(g => g.count), [500, 500, 500, 500]);
  for (const g of groups) assert.equal(g.files.length, 4);
  assert.deepEqual(outlineGroups([files[0]], files[0]), []);
  const top = { path: 'README.md' };
  assert.deepEqual(outlineGroups([top], active), [{ dir: '', count: 1, files: [top] }]);
  assert.deepEqual(outlineGroups([top], top), [{ dir: '', count: 1, files: [top] }]);
});

const lines = (...texts) => texts.map((text, i) => ({ text, line: { new: i + 1 } }));

test('document outlines recognize paper headings without promoting code fences or prose', () => {
  const found = outlineTargets(lines('# A short paper', '```md', '# Not a section', '```', '摘要',
    'We implement a new model.', '2.1 Experiments', '\\section*{局限性}', 'References'), true);
  assert.deepEqual(found, [
    { name: 'A short paper', line: { new: 1 } }, { name: '摘要', line: { new: 5 } },
    { name: '2.1 Experiments', line: { new: 7 } }, { name: '局限性', line: { new: 8 } },
  ]);
  assert.deepEqual(outlineTargets(lines('第一章 研究问题', '第2节 数据', '摘要应概括全文。', '## 参考文献 ##'), true)
    .map(item => item.name), ['第一章 研究问题', '第2节 数据', '参考文献']);
});

test('code anchors keep old coordinates for deletions and prefer the live definition', () => {
  const found = outlineTargets([
    { text: 'def run(old):', line: { old: 3 } },
    { text: 'def retired():', line: { old: 14 } },
    ...lines('run();', 'export async function run() {', 'func (r *Repo) Read() error {',
      'const write = async (path) => save(path);', 'pub fn skipped() {'),
  ], false);
  assert.deepEqual(found, [
    { name: 'run', line: { new: 2 } }, { name: 'retired', line: { old: 14 } },
    { name: 'Read', line: { new: 3 } }, { name: 'write', line: { new: 4 } },
  ]);
  assert.deepEqual(outlineTargets(lines('pub fn main() {', 'f()', 'class 示例 {', '# A comment'), false)
    .map(item => item.name), ['main', '示例']);
});
