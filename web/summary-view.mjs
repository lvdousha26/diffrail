import { element, icon, language, t } from './ui.mjs';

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
  if (id) btn.id = id;
  btn.title = t(label);
  btn.setAttribute('aria-label', btn.title);
  btn.append(icon(glyph));
  btn.onclick = click;
  btn.disabled = disabled;
  return btn;
}

const filePages = new WeakMap();
const filePickers = new WeakMap();
export const overlay = matchMedia('(max-width: 880px)');
let activePath;

export function selectTopicFile(path) {
  if (activePath !== path) {
    activePath = path;
    for (const root of document.querySelectorAll('.topic-files')) filePickers.get(root)?.();
  }
  for (const link of document.querySelectorAll('.topic-file')) {
    link.setAttribute('aria-current', link.dataset.path === path);
  }
}

// Keep just one page of buttons in the DOM, even for repository-wide
// topics. Remember the page through a prefetch redraw or a trip to Source.
function topicFiles(node, paths, read) {
  const size = 9;
  function labelFile(btn, path, label = path) {
    const line = paths.length === 1 && !node.reading && (node.new || node.old);
    btn.textContent = label + (line ? ':' + line : '');
    btn.title = btn.dataset.path = path;
    btn.setAttribute('aria-label', tr('定位到 ', 'Go to ') + path + (line ? ':' + line : ''));
    btn.setAttribute('aria-current', path === activePath);
  }
  function link(path) {
    const btn = element('button', 'topic-file');
    labelFile(btn, path);
    btn.onclick = event => {
      if (!overlay.matches) return;
      event.stopPropagation();
      read(node, paths.indexOf(btn.dataset.path));
    };
    return btn;
  }
  if (paths.length === 1) return link(paths[0]);

  const root = element('div', 'topic-files');
  const list = element('div', 'topic-links');
  const more = element('button', 'topic-more');
  more.append(icon('right'), fileCount(paths.length));
  const pages = element('div', 'topic-pager');
  const count = element('span');
  const prev = action(null, 'left', 'Previous page', () => draw(filePages.get(node).page - 1));
  const next = action(null, 'right', 'Next page', () => draw(filePages.get(node).page + 1));
  prev.classList.add('topic-prev');
  next.classList.add('topic-next');
  pages.append(prev, count, next);
  root.append(more, list, pages);
  const selectedPage = () => Math.floor(paths.indexOf(activePath) / size);
  more.onclick = () => draw(filePages.has(node) ? null : Math.max(0, selectedPage()));
  root.addEventListener('collapse', () => draw(null));

  // Keep the direct shortcut in sync with the file rail, including files
  // beyond the first page. Only mount the full paths when requested.
  const fallback = paths.includes(node.path) ? node.path : paths[0];
  const preview = link(fallback);
  const updatePreview = () => {
    const path = paths.includes(activePath) ? activePath : fallback;
    if (preview.dataset.path === path && preview.isConnected) return;
    const name = path.slice(path.lastIndexOf('/') + 1);
    const duplicate = paths.some(p => p !== path && (p === name || p.endsWith('/' + name)));
    labelFile(preview, path, duplicate ? path : name);
  };

  // Preserve manual paging through a redraw. Follow a new selection from
  // the rail or Source, even when its link wasn't on the previous page.
  function currentPage() {
    const saved = filePages.get(node);
    if (!saved || saved.path === activePath) return saved?.page;
    saved.path = activePath;
    const selected = selectedPage();
    return selected >= 0 ? selected : saved.page;
  }
  filePickers.set(root, () => {
    const page = currentPage();
    if (page == null) updatePreview();
    else if (page !== filePages.get(node).page) draw(page);
  });

  function draw(page) {
    const open = page != null;
    root.classList.toggle('expanded', open);
    more.setAttribute('aria-expanded', open);
    more.title = (open ? tr('收起 ', 'Hide ') : tr('展开 ', 'Show ')) + fileCount(paths.length);
    more.setAttribute('aria-label', more.title);
    pages.hidden = !open || paths.length <= size;
    if (!open) {
      filePages.delete(node);
      updatePreview();
      list.replaceChildren(preview);
      return;
    }
    filePages.set(node, { page, path: activePath });
    const start = page * size;
    const shown = paths.slice(start, start + size);
    list.replaceChildren(...shown.map(link));
    count.textContent = `${start + 1}–${start + shown.length} / ${paths.length}`;
    prev.disabled = !start;
    next.disabled = start + size >= paths.length;
  }
  draw(currentPage());
  return root;
}

// Jump to the child's own source range without opening a deeper, possibly
// billable level. The server chooses the representative file of a sample.
function subtopics(groups, openReference) {
  const rows = element('div', 'topic-subtopics');
  for (const child of groups) {
    const button = element('button', 'topic-subitem');
    button.dataset.node = child.id;
    button.append(element('span', 'sub-title', child.title));
    const path = child.path;
    const file = Math.max(0, child.paths?.indexOf(path) ?? 0);
    const range = child.ranges?.[file]?.[0];
    const old = range?.[0] ?? child.old;
    const added = range?.[2] ?? child.new;
    const line = added || old;
    button.title = child.impact + '\n' + path + (line ? ':' + line : '');
    button.onclick = () => openReference(child, { path, file, page: 0, old, new: added, end: range?.[3] });
    rows.append(button);
  }
  return rows;
}

// Insert newly available children without replacing the selected text or
// the question composer as background requests finish.
export function topicProgress(list, tree, openReference = null) {
  tree.current.groups.forEach((node, index) => {
    if (node.outdated) return;
    const row = list.children[index];
    const drill = row.querySelector('.drill');
    const arrow = drill.querySelector('i');
    const active = tree.job?.node === node;
    arrow.classList.toggle('busy', active);
    if (node.expandable) arrow.replaceChildren(icon(active ? 'refresh' : 'right'));
    drill.title = !node.expandable ? t('Source') : node.groups || tree.local ? tr('查看子主题', 'Show subtopics') :
      tr('展开并总结这一组', 'Summarize this group');
    if (node.partial) drill.title += tr(' · 仅含抽样片段', ' · Sampled excerpts only');
    if (openReference && tree.trail.length === 1 && node.groups?.length && !row.querySelector('.topic-subtopics')) {
      row.querySelector('.impact').after(subtopics(node.groups, openReference));
    }
    row.querySelector('.topic-error')?.remove();
    if (node.error) row.append(element('span', 'topic-error', node.error));
  });
}

// The model only supplies plain text. Paths, counts and source navigation
// are derived from the local repository and never interpreted as markup.
export function topics(tree, read, related, singleDocument = false, openReference = null) {
  const list = element('ul', 'topics');
  tree.current.groups.forEach(node => {
    const row = element('li', 'topic');
    row.dataset.node = node.id;
    if (node.outdated) {
      row.className = 'outdated';
      row.append(element('b', '', node.title), element('span', '', tr('待更新', 'Out of date')));
      list.append(row);
      return;
    }
    const paths = node.paths || [node.path];
    row.addEventListener('focusin', () => related(paths));
    row.addEventListener('focusout', () => related());
    const drill = element('button', 'drill');
    const next = node.expandable;
    const text = element('span', 'topic-copy');
    text.append(element('b', '', node.title));
    drill.append(text, element('i'));
    drill.onclick = () => next ? tree.visit(node) : read(node);
    const meta = element('div', 'topic-meta');
    meta.append(topicFiles(node, paths, read));
    if (!node.incomplete && node.reading && node.lines && !node.paper?.page) {
      meta.append(element('span', 'line-count', singleDocument ? readingLocation(node) : lineCount(node.lines)));
    }
    const source = element('button', 'source');
    source.append(icon('code'));
    source.title = tr('查看原文', 'View source');
    source.setAttribute('aria-label', source.title);
    source.onclick = () => read(node, paths.includes(activePath) ? paths.indexOf(activePath) : undefined);
    meta.append(element('span', 'spacer'), source);
    row.append(drill, meta, element('span', 'impact', node.impact));
    list.append(row);
  });
  topicProgress(list, tree, openReference);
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

// Paged source views share the same old/new line coordinates as the diff.
export function pointSource(container, line) {
  const number = line?.new || line?.old;
  if (!number) return;
  const side = line.new ? 'line' : 'old';
  const cell = container.querySelector(`.source-line[data-${side}="${number}"]`);
  if (cell) {
    cell.classList.add('pointed');
    cell.scrollIntoView({ block: 'center' });
  }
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
    const code = element('code');
    // Keep synthetic line-ending labels outside the selectable source text.
    if (line.continued) code.textContent = line.text;
    else code.append(element('span', 'source-text', line.text));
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
