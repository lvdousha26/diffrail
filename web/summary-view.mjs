import { element, icon, language, t } from './ui.mjs';
import { stats } from './rail.mjs';

export const tr = (zh, en) => language === 'zh' ? zh : en;
export const fileCount = n => tr(`${n} 个文件`, `${n} file${n === 1 ? '' : 's'}`);
function lineCount(n) {
  const count = n.toLocaleString(language);
  return tr(`${count} 行`, `${count} line${n === 1 ? '' : 's'}`);
}

function readingLocation(node) {
  const ranges = node.ranges?.[0];
  if (!ranges?.length) return lineCount(node.lines);
  const first = ranges[0][2];
  const last = ranges[0][3];
  if (ranges.length > 1) return tr(`第 ${first} 行起 · 共 ${node.lines} 行`, `Line ${first} · ${lineCount(node.lines)} total`);
  const lines = first === last ? first : `${first}–${last}`;
  return tr(`第 ${lines} 行`, `Line${first === last ? '' : 's'} ${lines}`);
}

function action(id, glyph, label, click, disabled = false) {
  const btn = element('button', 'square');
  btn.id = id;
  btn.title = t(label);
  btn.setAttribute('aria-label', btn.title);
  btn.append(icon(glyph));
  btn.onclick = click;
  btn.disabled = disabled;
  return btn;
}

// The model only supplies plain text. Paths, counts and source navigation
// are derived from the local repository and never interpreted as markup.
export function topics(tree, read, related, singleDocument = false) {
  const list = element('ol', 'topics');
  tree.current.groups.forEach((node, index) => {
    const row = element('li', 'topic');
    if (node.outdated) {
      row.className = 'outdated';
      row.append(element('b', '', node.title), element('span', '', tr('待更新', 'Out of date')));
      list.append(row);
      return;
    }
    const paths = node.paths || [node.path];
    const highlight = () => related(paths);
    const clear = () => related();
    row.onmouseenter = highlight;
    row.onmouseleave = clear;
    row.addEventListener('focusin', highlight);
    row.addEventListener('focusout', clear);
    const drill = element('button', 'drill');
    const next = node.expandable;
    const active = tree.job?.node === node;
    const text = element('span', 'topic-copy');
    text.append(element('b', '', node.title), element('span', 'impact', node.impact));
    const arrow = element('i', active ? 'busy' : '');
    if (next) arrow.append(icon(active ? 'refresh' : 'right'));
    drill.append(element('span', 'ordinal', String(index + 1).padStart(2, '0')), text, arrow);
    drill.title = !next ? t('Source') : node.groups || tree.local ? tr('查看子主题', 'Show subtopics') :
      tr('展开并总结这一组', 'Summarize this group');
    drill.onclick = () => next ? tree.visit(node) : read(node);
    const meta = element('div', 'topic-meta');
    const line = node.new || node.old;
    const where = node.path + (node.files === 1 && line ? ':' + line : '');
    const location = element('span', 'mono', node.files === 1 ? where : where.split('/').at(-1));
    const examples = paths.slice(0, 12);
    location.title = node.files === 1 ? where : examples.join('\n') + (examples.length < node.files ? '\n…' : '');
    if (!singleDocument) meta.append(location);
    if (node.files > 1) {
      const total = element('span', 'multi', tr('等 ', '· ') + fileCount(node.files));
      total.title = location.title;
      meta.append(total);
    }
    if (!node.incomplete && !node.reading) meta.append(stats(node.added, node.deleted));
    if (!node.incomplete && node.reading && node.lines) {
      meta.append(element('span', 'line-count', singleDocument ? readingLocation(node) : lineCount(node.lines)));
    }
    if (node.partial) {
      const sample = element('span', 'sample', tr('抽样', 'Sampled'));
      sample.title = tr('仅总结了抽样片段，点原文查看完整内容。', 'Only excerpts were summarized. Open Source for the full text.');
      meta.append(sample);
    }
    const source = element('button', 'source', t('Source'));
    source.prepend(icon('code'));
    source.title = tr('在本机查看原文，不消耗 token', 'View source locally without using tokens');
    source.onclick = () => read(node);
    meta.append(element('span', 'spacer'), source);
    row.append(drill, meta);
    if (node.error) row.append(element('span', 'topic-error', node.error));
    list.append(row);
  });
  return list;
}

export function blockPages(tree) {
  const { page, pages } = tree.current;
  const bar = element('div', 'source-pages block-pages');
  const jump = element('input');
  jump.type = 'number';
  jump.min = 1;
  jump.max = pages;
  jump.value = page + 1;
  jump.setAttribute('aria-label', tr('分块页码', 'Block page'));
  jump.onchange = () => {
    if (jump.value && jump.checkValidity()) tree.page(Number(jump.value) - 1);
    else jump.value = page + 1;
  };
  bar.append(element('span', '', tr('逐块查看', 'Individual blocks')), element('div', 'spacer'),
    action('block-prev', 'left', 'Previous page', () => tree.page(page - 1), page === 0),
    jump, element('span', '', '/ ' + pages),
    action('block-next', 'right', 'Next page', () => tree.page(page + 1), page + 1 === pages));
  return bar;
}

export function sourcePage(data, file, page, go) {
  const panel = element('div', 'source-view');
  const header = element('div', 'source-head');
  const name = element('b', 'source-path', data.oldPath ? data.oldPath + ' → ' + data.path : data.path);
  header.append(name);
  if (data.files > 1) {
    header.append(action('ai-prev-file', 'left', 'Previous file', () => go(file - 1, 0), !file),
      element('span', '', `${file + 1} / ${data.files}`),
      action('ai-next-file', 'right', 'Next file', () => go(file + 1, 0), file + 1 >= data.files));
  }
  panel.append(header);
  if (data.pages > 1) {
    const bar = element('div', 'source-pages');
    const count = data.reading ? lineCount(data.physicalLines ?? data.total) : tr(`${data.total} 条改动`, `${data.total} changes`);
    bar.append(element('span', '', count), element('div', 'spacer'),
      action('ai-first', 'first', 'First page', () => go(file, 0), !page),
      action('ai-prev-page', 'left', 'Previous page', () => go(file, page - 1), !page));
    const jump = element('input');
    jump.type = 'number';
    jump.min = 1;
    jump.max = data.pages;
    jump.value = page + 1;
    jump.setAttribute('aria-label', tr('页码', 'Page'));
    jump.onchange = () => {
      const next = Number(jump.value);
      if (Number.isInteger(next) && next > 0 && next <= data.pages) go(file, next - 1);
      else jump.value = page + 1;
    };
    const end = page + 1 >= data.pages;
    bar.append(jump, element('span', '', '/ ' + data.pages),
      action('ai-next-page', 'right', 'Next page', () => go(file, page + 1), end),
      action('ai-last', 'last', 'Last page', () => go(file, data.pages - 1), end));
    panel.append(bar);
  }
  const lines = sourceLines(data);
  lines.id = 'ai-lines';
  lines.tabIndex = 0;
  panel.append(lines);
  return panel;
}

export function sourceLines(data) {
  const lines = element('div');
  let previous;
  for (const line of data.lines) {
    if (previous && !line.continued && ((!data.reading && line.hunk) || (line.old && previous.old && line.old !== previous.old + 1) ||
      (line.new && previous.new && line.new !== previous.new + 1))) {
      lines.append(element('div', 'line-gap', '…'));
    }
    if (data.reading && line.header && line.header !== previous?.header && !line.text.includes(line.header)) {
      lines.append(element('div', 'source-caption', line.header));
    }
    const kind = data.reading ? 'read-line' : line.new ? 'add' : 'del';
    const cell = element('div', 'source-line ' + kind);
    if (data.reading && line.text === '\f') cell.classList.add('page-break');
    cell.dataset[line.new ? 'line' : 'old'] = line.new || line.old;
    const code = element('code', '', line.text);
    if (!data.reading && (line.noNewline || line.crlf)) {
      cell.title = line.noNewline ? t('No newline at end of file') : 'CRLF';
      if (line.noNewline || !previous?.crlf) code.append(element('span', 'ending', cell.title));
    }
    cell.append(element('span', 'ln', line.continued ? '…' : line.new || line.old));
    if (!data.reading) cell.append(element('span', 'sign', line.new ? '+' : '−'));
    cell.append(code);
    lines.append(cell);
    previous = line;
  }
  if (!data.lines.length) {
    const empty = data.reading ? tr('没有可读内容', 'No readable content') : t('No line changes');
    lines.append(element('p', 'ai-status', data.unavailable ? tr('无法预览文本。', 'Text preview unavailable.') : empty));
  }
  return lines;
}
