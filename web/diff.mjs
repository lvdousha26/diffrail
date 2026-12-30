const layouts = new WeakMap();
const hunkHeader = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/;
const maxMatrix = 16_384;

// Virtualized reading starts with one row per physical line. Only visible
// rows need measuring. Their offsets can change when a paragraph wraps.
export class ReadingOffsets {
  constructor(count, height) {
    this.offsets = new Uint32Array(count + 1);
    for (let i = 1; i <= count; i++) this.offsets[i] = i * height;
  }

  at(index) {
    return this.offsets[index];
  }

  rowAt(y) {
    let low = 0, high = this.offsets.length - 1;
    while (low + 1 < high) {
      const mid = (low + high) >> 1;
      if (this.offsets[mid] <= y) low = mid;
      else high = mid;
    }
    return low;
  }

  measure(start, heights) {
    const end = start + heights.length;
    const before = this.offsets[end];
    for (let i = start; i < end; i++) this.offsets[i + 1] = this.offsets[i] + heights[i - start];
    const delta = this.offsets[end] - before;
    if (delta) {
      for (let i = end + 1; i < this.offsets.length; i++) this.offsets[i] += delta;
    }
  }
}

export function parsePatch(patch) {
  const hunks = [];
  let hunk, old, next, oldLeft, newLeft;
  for (const raw of patch.split(/\r?\n/)) {
    const match = hunkHeader.exec(raw);
    if (match) {
      old = Number(match[1]);
      next = Number(match[3]);
      oldLeft = Number(match[2] ?? 1);
      newLeft = Number(match[4] ?? 1);
      hunk = { header: raw, oldStart: old, newStart: next, lines: [] };
      hunks.push(hunk);
      continue;
    }
    if (!hunk) continue;
    // Git localizes the EOF notice. Its prefix and position are stable.
    if (raw.startsWith('\\ ') && hunk.lines.length) {
      hunk.lines.at(-1).noNewline = true;
      continue;
    }
    const add = raw[0] === '+';
    const del = raw[0] === '-';
    if (!add && !del && raw && raw[0] !== ' ') continue;
    if ((!add && !oldLeft) || (!del && !newLeft)) continue;
    hunk.lines.push({
      kind: add ? 'add' : del ? 'del' : 'context',
      old: add ? null : old++,
      new: del ? null : next++,
      text: raw.slice(1),
    });
    if (!add) oldLeft--;
    if (!del) newLeft--;
  }

  // Compute inline marks for unified mode too. Keep one-sided hunks lazy.
  const budget = { lines: 65_536, words: 1_000_000 };
  for (const h of hunks) {
    if (h.lines.some(l => l.kind === 'add') && h.lines.some(l => l.kind === 'del')) {
      layouts.set(h, layout(h.lines, budget));
    }
  }
  return hunks;
}

export function splitRows(hunk) {
  if (!layouts.has(hunk)) {
    layouts.set(hunk, hunk.lines.map(l => [l.old === null ? null : l, l.new === null ? null : l]));
  }
  return layouts.get(hunk);
}

// Weighted longest common subsequence, shared by line pairing and token marks.
// Bound both the largest allocation and total work for a patch.
function matches(a, b, score, budget, unit) {
  const stride = b.length + 1;
  const size = (a.length + 1) * stride;
  if (size > maxMatrix || size > budget[unit]) return null;
  budget[unit] -= size;
  const dp = new Uint32Array(size);
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      const k = i * stride + j;
      dp[k] = Math.max(dp[k + stride], dp[k + 1], score(a[i], b[j]) + dp[k + stride + 1]);
    }
  }
  const pairs = [];
  let i = 0, j = 0;
  while (i < a.length && j < b.length) {
    const k = i * stride + j;
    const weight = score(a[i], b[j]);
    if (weight && dp[k] === weight + dp[k + stride + 1]) pairs.push([i++, j++]);
    else if (dp[k + stride] >= dp[k + 1]) i++;
    else j++;
  }
  return pairs;
}

function similarity(a, b) {
  if (a === b) return 100;
  const end = Math.min(a.length, b.length);
  let head = 0, tail = 0;
  while (head < end && a.charCodeAt(head) === b.charCodeAt(head)) head++;
  while (head + tail < end && a.charCodeAt(a.length - tail - 1) === b.charCodeAt(b.length - tail - 1)) tail++;
  // A small positive score pairs otherwise unrelated replacements in order.
  return 1 + Math.round(98 * (head + tail) / Math.max(a.length, b.length));
}

function layout(lines, budget) {
  const rows = [];
  let pos = 0;
  while (pos < lines.length) {
    if (lines[pos].kind === 'context') {
      rows.push([lines[pos], lines[pos]]);
      pos++;
      continue;
    }
    const left = [], right = [];
    while (pos < lines.length && lines[pos].kind !== 'context') {
      const line = lines[pos++];
      if (line.kind === 'del') left.push(line);
      else right.push(line);
    }

    // Prefer similar anchors around inserted or removed lines. For large blocks
    // and single replacements, pair in order without a matrix.
    let i = 0, j = 0;
    const work = left.length * right.length;
    if (work > 1 && work <= Math.min(maxMatrix, budget.lines)) {
      const key = l => l.text.trim().slice(0, 128);
      const pairs = matches(left.map(key), right.map(key), similarity, budget, 'lines');
      for (const [a, b] of pairs ?? []) {
        while (i < a) rows.push([left[i++], null]);
        while (j < b) rows.push([null, right[j++]]);
        rows.push([left[i++], right[j++]]);
      }
    }
    while (i < left.length || j < right.length) rows.push([left[i++] ?? null, right[j++] ?? null]);
  }
  for (const [a, b] of rows) {
    if (a && b && a !== b && budget.words > 1) markChanges(a, b, budget);
  }
  return rows;
}

function markChanges(a, b, budget) {
  if (a.text.length + b.text.length > 4096 || a.text === b.text) return;
  // Keep identifiers whole and split CJK by code point. Summing token lengths
  // gives UTF-16 offsets for String.slice without splitting surrogate pairs.
  const tokens = l => l.text.match(/[\w$]+|\s+|./gsu) ?? [];
  const left = tokens(a), right = tokens(b);
  const pairs = matches(left, right, (x, y) => x === y ? x.length : 0, budget, 'words');
  if (!pairs) return;
  function annotate(line, words, side) {
    let offset = 0, index = 0;
    const marks = [];
    for (const pair of pairs) {
      const start = offset;
      while (index < pair[side]) offset += words[index++].length;
      if (start < offset) marks.push([start, offset]);
      offset += words[index++].length;
    }
    if (offset < line.text.length) marks.push([offset, line.text.length]);
    if (marks.length) line.marks = marks;
  }
  annotate(a, left, 0);
  annotate(b, right, 1);
}
