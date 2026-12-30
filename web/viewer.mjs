import { parsePatch, ReadingOffsets, splitRows } from './diff.mjs';
import { sourceLines, tr } from './summary-view.mjs';
import { $, element, icon, t, copy, readPref, remember } from './ui.mjs';

const patch = $('patch');
const rows = element('div', 'rows');
const width = element('div', 'width');
patch.append(width, rows);
const rowHeight = 24;
const keywords = new Set(('abstract as async await break case catch class const continue def default defer do else enum ' +
  'export extends finally fn for from func function go if implements import in interface let match new package ' +
  'private protected pub public raise range return static struct switch throw try type var while with yield').split(' '));
const lexeme = /(?:\/\/|#\s).*|\/\*.*?\*\/|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`|[a-zA-Z_$]\w*|\b\d+(?:\.\d+)?\b/g;
const proseFiles = /\.(?:txt|md|markdown|rst|docx|pdf)$/i;
const plainFiles = /\.(?:csv|log|lock|svg)$/i;

// Token colors and changed-word backgrounds are independent. Intersect their
// ranges without interpreting a single character of a patch as markup.
function paintText(line, syntax, reading) {
  const ink = element('span', 'ink');
  const { text, marks = [] } = line;
  let offset = 0, mark = 0;
  function write(end, cls) {
    while (offset < end) {
      const [left, right] = marks[mark] ?? [Infinity, Infinity];
      const inside = offset >= left;
      const until = Math.min(end, inside ? right : left);
      const value = text.slice(offset, until);
      if (cls || inside) ink.append(element('span', (cls ?? '') + (inside ? ' marked' : ''), value));
      else ink.append(value);
      offset = until;
      if (until === right) mark++;
    }
  }
  if (syntax && text.length <= 1600) {
    for (const m of text.matchAll(lexeme)) {
      const s = m[0];
      let cls;
      if (s[0] === '/' || s[0] === '#') cls = 'comment';
      else if (s[0] === '"' || s[0] === "'" || s[0] === '`') cls = 'string';
      else if (keywords.has(s)) cls = 'keyword';
      else if (/^(\d|true$|false$|nil$|null$|undefined$|None$|True$|False$)/.test(s)) cls = 'number';
      else if (text[m.index + s.length] === '(') cls = 'fn';
      else if (/^[A-Z]/.test(s)) cls = 'type';
      if (cls) {
        write(m.index);
        write(m.index + s.length, cls);
      }
    }
  }
  write(text.length);
  if (line.noNewline && !reading) {
    const eof = element('i', 'eof');
    eof.append(icon('eof'));
    eof.title = t('No newline at end of file');
    ink.append(eof);
  }
  return ink;
}

function cell(line, side, syntax) {
  if (!line) return element('div', 'cell gap');
  const reading = side === 'read';
  const el = element('div', 'cell ' + (reading ? 'read-line' : line.kind));
  if (line.text === '\f') el.classList.add('page-break');
  if (reading && /^#{1,6}\s/.test(line.text)) el.classList.add('heading');
  if (line.kind === 'del') el.dataset.old = line.old;
  const numbers = side === 'both' ? [line.old, line.new] : [reading ? line.new : line[side]];
  for (const n of numbers) el.append(element('span', 'ln', n));
  if (line.new != null && side !== 'old') {
    el.dataset.line = line.new;
    el.lastChild.title = t('Copy line reference');
  }
  if (!reading) el.append(element('span', 'sign', {add: '+', del: '−', context: ''}[line.kind]));
  const code = element('code');
  if (line.pdfPage) code.append(element('span', 'page-number', tr(`第 ${line.pdfPage} 页`, `Page ${line.pdfPage}`)));
  code.append(paintText(line, syntax, reading));
  el.append(code);
  return el;
}

function columns(file, mode, head, split, permissions) {
  const imported = document.body.classList.contains('static-source');
  const left = imported ? t('Before') : mode === 'unstaged' && file.status !== 'U' ? t('Index') : head ? 'HEAD · ' + head.slice(0, 7) : t('Empty tree');
  const right = imported ? t('After') : mode === 'staged' ? t('Index') : t('Working tree');
  const before = element('div', 'before', left);
  const after = element('div', 'after', right);
  if (permissions) {
    before.append(element('span', 'permission', permissions[1]));
    after.append(element('span', 'permission', permissions[2]));
  }
  if (file.oldPath) before.append(element('span', 'old-path', file.oldPath));
  before.append(element('b', 'minus', '−' + file.deleted));
  after.append(element('b', 'plus', '+' + file.added));
  $('labels').replaceChildren(before, after);
  $('labels').classList.toggle('unified', !split);
  $('labels').hidden = false;
}

export class Viewer {
  preferredSplit = readPref('layout', innerWidth >= 940 ? 'split' : 'unified') === 'split';
  wrapDiff = readPref('wrap', 'yes') === 'yes';
  wrapText = readPref('wrap-text', 'yes') === 'yes';
  data = [];
  heads = [];
  active = 0;
  hunks = [];

  get reading() {
    return document.body.classList.contains('reading');
  }

  get split() {
    return !this.reading && this.preferredSplit;
  }

  get wrap() {
    return this.reading ? this.wrapText : this.wrapDiff;
  }

  constructor(browse, summarize) {
    this.browse = browse;
    this.summarize = summarize;
    $('split').onclick = () => this.layout(true);
    $('unified').onclick = () => this.layout(false);
    $('wrap').onclick = () => {
      if (this.reading) this.wrapText = !this.wrapText;
      else this.wrapDiff = !this.wrapDiff;
      remember(this.reading ? 'wrap-text' : 'wrap', this.wrap ? 'yes' : 'no');
      this.paint(true);
    };
    $('prev').onclick = () => this.jump(-1);
    $('next').onclick = () => this.jump(1);
    patch.onclick = e => {
      const n = e.target.closest('.cell > .ln');
      if (n?.title && n.parentNode.dataset.line) {
        copy(this.file.path + ':' + n.parentNode.dataset.line, 'Line reference copied');
      }
    };
    patch.onscroll = () => {
      if (!this.heads.length) return;
      if (!this.wrapping) rows.style.setProperty('--pan', -patch.scrollLeft + 'px');
      if (this.virtual) this.drawWindow();
      if (Math.abs(patch.scrollTop - this.target) < 1) return;
      this.target = NaN;
      const y = patch.scrollTop + 16;
      let low = 0, high = this.heads.length;
      while (low + 1 < high) {
        const mid = (low + high) >> 1;
        if (this.offset(mid) <= y) low = mid;
        else high = mid;
      }
      if (low !== this.active) this.setActive(low);
    };
    new ResizeObserver(() => {
      if (this.virtual) this.drawWindow(!!this.sizes);
      this.measure();
    }).observe(patch);
    this.controls();
  }

  layout(split) {
    if (this.reading || this.split === split) return;
    this.preferredSplit = split;
    remember('layout', split ? 'split' : 'unified');
    this.paint(true);
  }

  controls() {
    patch.setAttribute('aria-label', t(this.reading ? 'Text' : 'Diff'));
    $('split').setAttribute('aria-pressed', this.split);
    $('unified').setAttribute('aria-pressed', !this.split);
    $('wrap').setAttribute('aria-pressed', this.wrap && !this.large);
    $('wrap').disabled = !!this.large;
    $('wrap').title = this.large ? t('Large patches use horizontal scrolling') : t('Wrap lines') + '  (W)';
    $('prev').disabled = $('next').disabled = this.heads.length < 2;
    $('hunk-index').textContent = this.heads.length ? (this.active + 1) + ' / ' + this.heads.length : '—';
  }

  message(title, detail = '', glyph = 'diff') {
    this.clearExcerpt();
    this.oversized = false;
    this.hunks = [];
    this.data = [];
    this.heads = [];
    this.active = 0;
    this.large = this.virtual = false;
    this.sizes = null;
    rows.replaceChildren();
    rows.style.paddingTop = rows.style.paddingBottom = '';
    width.style.width = '';
    patch.hidden = $('labels').hidden = true;
    $('message').hidden = false;
    $('message').replaceChildren(icon(glyph), element('b', '', t(title)), element('span', '', t(detail)));
    this.controls();
  }

  tooLarge() {
    this.message('Preview unavailable', this.reading ? 'This text exceeds 4 MiB or 100,000 lines.' :
      'Preview exceeds 4 MiB or 100,000 lines.', 'file');
    this.oversized = true;
    const actions = element('div', 'ai-actions');
    const browse = element('button', 'bordered', t(this.reading ? 'Browse text' : 'Browse changed lines'));
    browse.onclick = this.browse;
    const summarize = element('button', 'bordered', t('Summarize file'));
    summarize.onclick = this.summarize;
    actions.append(browse, summarize);
    $('message').append(actions);
  }

  // For oversized patches keep the topic list visible and show only the
  // first local page in the code pane. The full reader stays available.
  excerpt(data) {
    this.clearExcerpt();
    if (!this.oversized) return;
    const lines = sourceLines(data);
    lines.className = 'hover-lines';
    const label = this.reading ? t('Text') : data.pages > 1 ? tr(`前 ${data.lines.length} 条改动 · 点击原文查看全部`,
      `First ${data.lines.length} changes · Open Source to see all`) : t('Changed lines');
    lines.prepend(element('div', 'hover-caption', label));
    lines.querySelector('.source-line')?.classList.add('pointed');
    $('message').hidden = true;
    patch.hidden = false;
    patch.append(lines);
    patch.scrollTop = patch.scrollLeft = 0;
  }

  clearExcerpt() {
    if (!this.oversized) return;
    patch.querySelector('.hover-lines')?.remove();
    patch.hidden = true;
    $('message').hidden = false;
  }

  load(file, raw, mode, head, restore) {
    this.clearExcerpt();
    this.oversized = false;
    let count = 0;
    for (let i = 0; i < raw.length; i++) {
      if (raw.charCodeAt(i) === 10 && ++count > 100000) {
        this.tooLarge();
        return;
      }
    }
    this.hunks = parsePatch(raw);
    if (this.reading && /\.pdf$/i.test(file.path)) {
      let page = 1;
      for (const hunk of this.hunks) {
        for (const line of hunk.lines) if (line.text === '\f') line.pdfPage = ++page;
      }
    }
    if (!this.hunks.length) {
      if (this.reading) return this.message('Empty file', '', 'file');
      const info = raw.split('\n').filter(s => /^(old mode|new mode|new file mode|deleted file mode|rename |similarity |[*] Unmerged)/.test(s));
      if (file.status === 'U') this.message('Conflict', info.join('\n'), 'alert');
      else if (file.oldPath) this.message('Renamed', file.oldPath + ' → ' + file.path);
      else this.message('No line changes', info.join('\n'));
      return;
    }
    this.file = file;
    this.mode = mode;
    this.head = head;
    this.permissions = /^old mode (\d+)\nnew mode (\d+)$/m.exec(raw);
    this.prose = proseFiles.test(file.path);
    this.syntax = !this.prose && !plainFiles.test(file.path);
    this.paint(restore);
  }

  paint(restore) {
    if (!this.hunks.length) return this.controls();
    this.point = -1;
    const reading = this.reading;
    const split = this.split;
    const prevTop = patch.scrollTop;
    const prevLeft = patch.scrollLeft;
    const visibleLine = restore && this.virtual && reading ? this.rowAt(prevTop) : -1;
    const anchor = this.heads.length ? this.offset(this.active) : 0;
    this.data = [];
    this.heads = [];
    this.longest = 0;
    let last = 0;
    for (const hunk of this.hunks) {
      this.heads.push(this.data.length);
      if (!reading) this.data.push({ header: hunk.header, index: this.heads.length - 1 });
      for (const line of hunk.lines) {
        last = Math.max(last, line.old, line.new);
        // Tabs and wide characters can take up more than one code column.
        const length = /[\t\u2e80-\uffff]/.test(line.text)
          ? line.text.replace(/\t/g, '    ').replace(/[\u2e80-\uffff]/g, '  ').length
          : line.text.length;
        this.longest = Math.max(this.longest, length);
      }
      const content = split ? splitRows(hunk) : hunk.lines;
      for (const row of content) this.data.push(row);
    }
    this.virtual = this.data.length > 1200;
    this.large = !reading && (this.virtual || this.longest > 12000);
    this.wrapping = !this.large && this.wrap;
    this.sizes = this.virtual && this.wrapping ? new ReadingOffsets(this.data.length, rowHeight) : null;
    this.active = restore ? Math.min(this.active, this.heads.length - 1) : 0;
    this.digits = Math.max(2, String(last).length);
    if (reading) {
      $('labels').replaceChildren();
      $('labels').hidden = true;
    } else columns(this.file, this.mode, this.head, split, this.permissions);
    $('message').hidden = true;
    patch.hidden = false;
    rows.className = 'rows' + (split ? ' split' : '') + (this.wrapping ? ' wrap' : '');
    rows.classList.toggle('prose', reading && this.prose);
    rows.style.setProperty('--digits', this.digits);
    rows.style.setProperty('--pan', '0px');
    rows.style.setProperty('--row', rowHeight + 'px');
    this.start = -1;
    this.drawWindow(true);
    this.measure();
    const top = visibleLine >= 0 ? this.rowOffset(Math.min(visibleLine, this.data.length - 1)) :
      restore ? this.offset(this.active) + prevTop - anchor : 0;
    patch.scrollTop = Math.max(0, top);
    patch.scrollLeft = restore ? prevLeft : 0;
    rows.style.setProperty('--pan', -patch.scrollLeft + 'px');
    this.target = patch.scrollTop;
    if (this.virtual) this.drawWindow();
    this.controls();
  }

  measure() {
    if (!this.heads.length || this.wrapping) {
      width.style.width = '';
      return;
    }
    const gutter = (this.digits + 2.5) * (this.split || this.reading ? 1 : 2) + 5;
    width.style.width = 'calc(' + (this.longest + gutter) + 'ch + ' + (this.split ? 50 : 0) + '%)';
  }

  rowAt(y) {
    return this.sizes ? this.sizes.rowAt(y) : Math.floor(y / rowHeight);
  }

  rowOffset(i) {
    return this.sizes ? this.sizes.at(i) : i * rowHeight;
  }

  drawWindow(force = false) {
    const top = patch.scrollTop;
    const first = this.rowAt(top);
    const last = first + Math.ceil(patch.clientHeight / rowHeight);
    if (!force && first >= this.start + 12 && last <= this.end - 12) return;
    const start = this.virtual ? Math.max(0, first - 60) : 0;
    const end = this.virtual ? Math.min(this.data.length, last + 60) : this.data.length;
    if (!force && start === this.start && end === this.end) return;
    const atEnd = this.sizes && top > 0 && patch.scrollHeight - top - patch.clientHeight < 1;
    this.start = start;
    this.end = end;
    const split = this.split;
    const side = this.reading ? 'read' : 'both';
    const block = document.createDocumentFragment();
    for (let i = start; i < end; i++) {
      const entry = this.data[i];
      if (entry.header) {
        const header = element('div', 'hunk', entry.header);
        header.dataset.index = entry.index;
        header.classList.toggle('current', entry.index === this.active);
        block.append(header);
      } else if (split) {
        const row = element('div', 'pair');
        row.append(cell(entry[0], 'old', this.syntax), cell(entry[1], 'new', this.syntax));
        block.append(row);
      } else {
        block.append(cell(entry, side, this.syntax));
      }
      if (i === this.point) block.lastChild.classList.add('pointed');
    }
    rows.style.paddingTop = this.rowOffset(start) + 'px';
    rows.style.paddingBottom = this.rowOffset(this.data.length) - this.rowOffset(end) + 'px';
    rows.replaceChildren(block);
    if (this.sizes && patch.clientWidth) {
      // Correct estimates above the viewport without moving the text the
      // reader was following. Resizing either side panel can reflow a page.
      const before = this.rowOffset(first);
      this.sizes.measure(start, Array.from(rows.children, el => el.offsetHeight));
      patch.scrollTop = atEnd ? patch.scrollHeight : top + this.rowOffset(first) - before;
    }
  }

  offset(i) {
    const index = this.heads[i];
    return this.virtual ? this.rowOffset(index) : rows.children[index]?.offsetTop ?? 0;
  }

  setActive(index) {
    rows.querySelector('.current')?.classList.remove('current');
    this.active = index;
    rows.querySelector('[data-index="' + index + '"]')?.classList.add('current');
    this.controls();
  }

  jump(delta) {
    if (!this.heads.length || this.reading) return;
    this.point = -1;
    rows.querySelector('.pointed')?.classList.remove('pointed');
    const index = (this.active + delta + this.heads.length) % this.heads.length;
    this.setActive(index);
    patch.scrollTop = this.offset(index);
    this.target = patch.scrollTop;
  }

  locate(line) {
    if (!line || !this.heads.length) return;
    const side = line.new ? 'new' : 'old';
    const split = this.split;
    const index = this.data.findIndex(row => {
      const cell = split ? row[line.new ? 1 : 0] : row;
      return cell?.[side] === line[side];
    });
    if (index < 0) return;
    this.setActive(this.heads.findLastIndex(head => head <= index));
    this.point = index;
    patch.scrollTop = (this.virtual ? this.rowOffset(index) : rows.children[index].offsetTop) - 52;
    if (this.virtual) this.drawWindow();
    if (this.sizes) patch.scrollTop = this.rowOffset(index) - 52;
    this.target = patch.scrollTop;
    rows.querySelector('.pointed')?.classList.remove('pointed');
    rows.children[index - this.start]?.classList.add('pointed');
  }

  editLine() {
    if (this.point > this.heads[this.active] && this.point < (this.heads[this.active + 1] ?? this.data.length)) {
      const row = this.data[this.point];
      const focused = this.split ? row[1] : row;
      if (focused?.new) return focused.new;
    }
    const hunk = this.hunks[this.active];
    return hunk?.lines.find(l => l.kind === 'add')?.new ?? hunk?.newStart ?? 1;
  }
}
