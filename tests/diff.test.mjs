import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import test from 'node:test';
import { parsePatch, ReadingOffsets, splitRows } from '../web/diff.mjs';

function gitPatch(paths, input) {
  const result = spawnSync('git', [
    'diff', '--no-index', '--no-ext-diff', '--no-color', '--text', '--', ...paths,
  ], { input, encoding: 'utf8', timeout: 5_000 });
  assert.ifError(result.error);
  assert.equal(result.status, 1, result.stderr); // --no-index exits 1 for differences.
  return result.stdout;
}

function marks(line) {
  return (line.marks ?? []).map(([start, end]) => line.text.slice(start, end));
}

function numbers(hunk) {
  return splitRows(hunk).map(([a, b]) => [a?.old ?? null, b?.new ?? null]);
}

test('wrapped virtual rows keep physical line positions after measuring and reflow', () => {
  const rows = new ReadingOffsets(8, 24);
  assert.equal(rows.rowAt(24), 1);
  rows.measure(1, [24, 96, 48]);
  rows.measure(5, [48, 72]);
  rows.measure(2, [48, 24, 24, 72]);
  const heights = [24, 24, 48, 24, 24, 72, 72, 24];
  let y = 0;
  for (const [n, height] of heights.entries()) {
    assert.equal(rows.at(n), y);
    assert.equal(rows.rowAt(y), n);
    assert.equal(rows.rowAt(y + height - 1), n);
    y += height;
  }
  assert.equal(rows.at(heights.length), y);
  assert.equal(rows.rowAt(y), heights.length - 1);
});

test('new file from Git preserves code, CRLF blank lines and missing final newline', () => {
  const patch = gitPatch(['/dev/null', '-'], '@@ -1 +1 @@\r\n\r\n++ b/x\r\n\t末行  ');
  const [h] = parsePatch(patch);
  assert.deepEqual(h, {
    header: '@@ -0,0 +1,4 @@', oldStart: 0, newStart: 1,
    lines: [
      { kind: 'add', old: null, new: 1, text: '@@ -1 +1 @@' },
      { kind: 'add', old: null, new: 2, text: '' },
      { kind: 'add', old: null, new: 3, text: '++ b/x' },
      { kind: 'add', old: null, new: 4, text: '\t末行  ', noNewline: true },
    ],
  });
  assert.deepEqual(numbers(h), [[null, 1], [null, 2], [null, 3], [null, 4]]);
});

test('deleted file from Git retains old line numbers and text resembling metadata', () => {
  const [h] = parsePatch(gitPatch(['-', '/dev/null'], '-- a/a\n   \n'));
  assert.deepEqual(h.lines, [
    { kind: 'del', old: 1, new: null, text: '-- a/a' },
    { kind: 'del', old: 2, new: null, text: '   ' },
  ]);
  assert.deepEqual(numbers(h), [[1, null], [2, null]]);
});

test('resets counters at hunk headers and skips binary, mode and rename metadata', () => {
  const meta = [
    'diff --git a/a b/b', 'old mode 100644', 'new mode 100755',
    'similarity index 95%', 'rename from a', 'rename to b',
    'Binary files a/a and b/b differ',
  ];
  assert.deepEqual(parsePatch(meta.join('\n')), []);
  const hunks = parsePatch([
    ...meta, '--- a/a', '+++ b/b',
    '@@ -2,3 +2,4 @@ function fn() {', ' one', '-two', '+2a', '+2b', ' ',
    '@@ -30 +31 @@ fn()', '-@@ code', '+@@ edited',
    '--- a/c', '+++ b/c',
  ].join('\r\n'));
  assert.equal(hunks.length, 2);
  assert.equal(hunks[0].header, '@@ -2,3 +2,4 @@ function fn() {');
  assert.deepEqual(numbers(hunks[0]), [[2, 2], [3, 3], [null, 4], [4, 5]]);
  assert.deepEqual(numbers(hunks[1]), [[30, 31]]);
  assert.equal(hunks[0].lines.at(-1).text, '');
  const [left, right] = splitRows(hunks[0])[0];
  assert.equal(left, right);
});

test('EOF notices attach independently on both sides and on trailing context', () => {
  const [a, b] = parsePatch([
    '@@ -2 +2 @@', '-a', '\\ No newline at end of file', '+b', '\\ 文件尾没有换行符',
    '@@ -5,2 +5,2 @@', '-c', '+d', ' end', '\\ No newline at end of file',
  ].join('\n'));
  assert.deepEqual(a.lines.map(l => l.noNewline), [true, true]);
  assert.deepEqual(b.lines.map(l => l.noNewline), [undefined, undefined, true]);
});

test('unified ranges highlight separate identifiers, CJK and whole astral characters', () => {
  const [h] = parsePatch([
    '@@ -8 +7 @@', '-return oldName("𠮷 旧值", 10);', '+return newName("𠮸 新值", 20);',
  ].join('\n'));
  assert.deepEqual(marks(h.lines[0]), ['oldName', '𠮷', '旧', '10']);
  assert.deepEqual(marks(h.lines[1]), ['newName', '𠮸', '新', '20']);
  assert.equal(splitRows(h)[0][0], h.lines[0]);
});

test('does not mark unchanged tokens when a single argument is added', () => {
  const [h] = parsePatch('@@ -1 +1 @@\n-use(a);\n+use(a, b);\n');
  assert.deepEqual(marks(h.lines[0]), []);
  assert.deepEqual(marks(h.lines[1]), [', b']);
});

test('inserted and deleted lines between replacements stay on their own side', () => {
  const [h] = parsePatch([
    '@@ -1,6 +1,6 @@',
    '-const start = 1;', '-const end = 2;',
    '+const start = 3;', '+const middle = 4;', '+const end = 5;',
    ' divider',
    '-run(a)', '-debug(a)', '-stop(a)',
    '+run(b)', '+stop(b)',
  ].join('\n'));
  assert.deepEqual(numbers(h), [
    [1, 1], [null, 2], [2, 3], [3, 4], [4, 5], [5, null], [6, 6],
  ]);
  assert.deepEqual(marks(h.lines[1]), ['2']);
  assert.deepEqual(marks(h.lines[3]), []);
  assert.deepEqual(marks(h.lines.at(-1)), ['b']);
});

test('large replacement uses positional fallback and retains every line', () => {
  const count = 8_000;
  const [h] = parsePatch('@@ -1,8000 +1,8000 @@\n' + '-a\n'.repeat(count) + '+b\n'.repeat(count));
  const rows = splitRows(h);
  assert.equal(rows.length, count);
  assert.equal(rows.at(-1)[0].old, count);
  assert.equal(rows.at(-1)[1].new, count);
});

test('oversized lines and token matrices skip marks without truncating text', () => {
  for (const n of [500, 200_000]) {
    const old = 'a,'.repeat(n);
    const next = 'b,'.repeat(n);
    const [h] = parsePatch('@@ -1 +1 @@\n-' + old + '\n+' + next);
    assert.deepEqual(h.lines.map(l => l.text), [old, next]);
    assert.deepEqual(h.lines.map(marks), [[], []]);
  }
});
