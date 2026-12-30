import { element, icon, language, t } from './ui.mjs';
import { stats } from './rail.mjs';

export const tr = (zh, en) => language === 'zh' ? zh : en;
export const fileCount = n => tr(`${n} 个文件`, `${n} file${n === 1 ? '' : 's'}`);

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
export function topics(tree, read, related) {
  const list = element('ol', 'topics');
  tree.current.groups.forEach((node, index) => {
    const row = element('li', 'topic');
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
    drill.title = !next ? t('Source') : node.groups ? tr('查看子主题', 'Show subtopics') :
      tr('展开并总结这一组', 'Summarize this group');
    drill.onclick = () => next ? tree.visit(node) : read(node);
    const meta = element('div', 'topic-meta');
    const line = node.new || node.old;
    const where = node.path + (node.files === 1 && line ? ':' + line : '');
    const location = element('span', 'mono', node.files === 1 ? where : where.split('/').at(-1));
    location.title = node.files === 1 ? where : paths.join('\n') + (paths.length < node.files ? '\n…' : '');
    meta.append(location);
    if (node.files > 1) {
      const total = element('span', 'multi', tr('等 ', '· ') + fileCount(node.files));
      total.title = location.title;
      meta.append(total);
    }
    if (!node.incomplete) meta.append(stats(node.added, node.deleted));
    if (node.partial) {
      const sample = element('span', 'sample', tr('抽样', 'Sampled'));
      sample.title = tr('只总结了代表片段，点原文查看完整改动。', 'Only excerpts were summarized. Open Source for the full change.');
      meta.append(sample);
    }
    const source = element('button', 'source', t('Source'));
    source.prepend(icon('code'));
    source.title = tr('在本机查看原文，不消耗 token', 'View local changes without using tokens');
    source.onclick = () => read(node);
    meta.append(element('span', 'spacer'), source);
    row.append(drill, meta);
    if (node.error) row.append(element('span', 'topic-error', node.error));
    list.append(row);
  });
  return list;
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
    bar.append(element('span', '', tr(`${data.total} 条改动`, `${data.total} changes`)), element('div', 'spacer'),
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
  const lines = element('div');
  lines.id = 'ai-lines';
  lines.tabIndex = 0;
  let previous;
  for (const line of data.lines) {
    if (previous && !line.continued && (line.hunk || (line.old && previous.old && line.old !== previous.old + 1) ||
      (line.new && previous.new && line.new !== previous.new + 1))) {
      lines.append(element('div', 'line-gap', '…'));
    }
    const cell = element('div', 'source-line ' + (line.new ? 'add' : 'del'));
    cell.append(element('span', 'ln', line.continued ? '…' : line.new || line.old),
      element('span', 'sign', line.new ? '+' : '−'), element('code', '', line.text));
    lines.append(cell);
    previous = line;
  }
  if (!data.lines.length) lines.append(element('p', 'ai-status', t(data.unavailable ? 'Text preview unavailable.' : 'No line changes')));
  panel.append(lines);
  return panel;
}
