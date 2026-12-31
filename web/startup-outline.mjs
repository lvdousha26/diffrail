import { $, element, icon } from './ui.mjs';
import { stats } from './rail.mjs';
import { fileCount, tr } from './summary-view.mjs';

// A first screen, not a second file rail. Keep the open file first and
// bound both the DOM and the temporary collections, even on huge imports.
export function outlineGroups(files, active) {
  const dirs = new Map();
  function add(file) {
    const dir = file.path.slice(0, file.path.lastIndexOf('/') + 1);
    if (!dirs.has(dir) && dirs.size < 4) dirs.set(dir, { dir, files: [], count: 0 });
    const group = dirs.get(dir);
    if (!group) return;
    group.count++;
    if (group.files.length < 4) group.files.push(file);
  }
  const current = active && files.find(f => f.path === active.path && !f.binary);
  if (current) add(current);
  for (const file of files) {
    if (!file.binary && file !== current) add(file);
  }
  return [...dirs.values()];
}

const paperHeading = /^(?:abstract|introduction|background|related work|methods?|methodology|experiments?|results?(?: and discussion)?|discussion|limitations|conclusions?|references|摘要|引言|绪论|研究背景|相关工作|方法|研究方法|实验|实验结果|结果与讨论|讨论|局限性|结论|参考文献)$/i;
const numberedHeading = /^(?:第[零一二三四五六七八九十百\d]+[章节]|(?:\d+\.){0,4}\d+\.?\s+[\p{Lu}\p{Script=Han}])/u;
const declaration = /^(?:(?:export|default|public|private|protected|async|static|pub|abstract)\s+)*(?:func(?:\s*\([^)]*\))?|function\s*\*?|def|fn|class|struct|interface|type|enum|impl)\s+([\p{L}_$][\p{L}\p{N}_$]*)/u;
const arrow = /^(?:export\s+)?(?:const|let|var)\s+([\w$]+)\s*=\s*(?:async\s+)?(?:function\b|(?:\([^)]*\)|[\w$]+)\s*=>)/;

function heading(text) {
  const title = /^#{1,6}\s+(.+?)(?:\s+#+)?$/.exec(text) ||
    /^\\(?:part|chapter|(?:sub){0,2}section|paragraph)\*?\{(.+)\}$/.exec(text);
  if (title) return title[1];
  if (paperHeading.test(text) || numberedHeading.test(text)) return text;
}

// Inspect only text already in the viewport render buffer. No source
// fetches, hidden lines, generated headings or model requests.
export function outlineTargets(lines, prose) {
  const targets = new Map();
  let fence = '';
  for (const { text, line } of lines) {
    if (text.length > 256) continue;
    const value = text.trim();
    if (prose) {
      const marker = /^(?:\x60{3,}|~{3,})/.exec(value)?.[0];
      if (marker && !fence) fence = marker;
      else if (fence && value === marker && marker.startsWith(fence)) fence = '';
      if (marker || fence) continue;
    }
    const name = prose ? heading(value) : (declaration.exec(value) || arrow.exec(value))?.[1];
    if (!name || targets.get(name)?.new || targets.size === 4 && !targets.has(name)) continue;
    targets.set(name, line);
    if (targets.size === 4 && [...targets.values()].every(target => target.new)) break;
  }
  return [...targets].map(([name, line]) => ({ name, line }));
}

function* renderedLines(rows) {
  for (const ink of rows.querySelectorAll('.cell[data-line] .ink, .cell[data-old] .ink')) {
    const cell = ink.closest('.cell');
    const line = cell.dataset.line ? { new: +cell.dataset.line } : { old: +cell.dataset.old };
    yield { text: ink.textContent, line };
  }
}

function jump(name, detail, onClick) {
  const btn = element('button');
  btn.append(element('span', 'outline-label', name), detail);
  btn.onclick = onClick;
  return btn;
}

export function renderOutline(container, snapshot, active, locate) {
  const root = element('div', 'startup-outline');
  const groups = outlineGroups(snapshot.files, active);
  container.replaceChildren();
  if (!groups.length) return () => {};
  const caption = element('div', 'outline-caption', tr('本机提纲', 'Local outline'));
  caption.prepend(icon('outline'));
  root.append(caption);
  const points = element('div', 'outline-points');
  for (const { dir, count, files } of groups) {
    const section = element('section');
    if (snapshot.files.length > 1) {
      const title = element('header');
      title.append(element('b', 'outline-label', dir || tr('根目录', 'Root folder')), element('small', '', fileCount(count)));
      section.append(title);
    }
    for (const file of files) {
      const n = file.lines || 0;
      const detail = file.reading ? element('small', '', tr(n + ' 行', n + (n === 1 ? ' line' : ' lines'))) :
        stats(file.added, file.deleted);
      const row = jump(file.path.slice(dir.length), detail, () => locate(file.path));
      row.title = file.path;
      section.append(row);
      if (file.path === active?.path) {
        row.setAttribute('aria-current', 'true');
        section.append(points);
      }
    }
    root.append(section);
  }
  container.append(root);

  let observer, timer;
  function stop() {
    observer?.disconnect();
    clearTimeout(timer);
  }
  function read() {
    if (!points.isConnected || $('name').parentElement.title !== active.path) return stop();
    const patch = $('patch');
    const rows = patch.querySelector('.rows');
    if (patch.hidden || $('viewer').classList.contains('changing') || !rows.childElementCount) {
      if (!observer) {
        observer = new MutationObserver(read);
        observer.observe(rows, { childList: true });
        timer = setTimeout(stop, 10000);
      }
      return;
    }
    stop();
    const prose = snapshot.kind === 'document' || /\.(?:md|markdown|rst|txt|docx|tex|pdf)$/i.test(active.path);
    for (const { name, line } of outlineTargets(renderedLines(rows), prose)) {
      const ref = line.new ? tr('第 ' + line.new + ' 行', 'L' + line.new) :
        tr('原第 ' + line.old + ' 行', 'Before L' + line.old);
      const row = jump(name, element('small', '', ref), () => locate(active.path, line));
      row.title = name;
      points.append(row);
    }
  }
  // select() updates the active file before replacing the previous patch.
  const frame = requestAnimationFrame(read);
  return () => {
    cancelAnimationFrame(frame);
    stop();
    root.remove();
  };
}
