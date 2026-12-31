import { $, element, icon, t, readPref, remember, toast } from './ui.mjs';
import { ReadingOffsets } from './diff.mjs';

const compact = matchMedia('(max-width: 820px)');
const files = $('files');
const statuses = {
  '?': 'New file', A: 'Added', D: 'Deleted', M: 'Modified', R: 'Renamed', T: 'Type changed', U: 'Conflict',
};
const statusLabel = file => t(statuses[file.status] ?? file.status);

export function stats(add, del) {
  const group = element('span', 'stats');
  if (add) group.append(element('span', 'plus', '+' + add));
  if (del) group.append(element('span', 'minus', '−' + del));
  return group;
}

function directory(path) {
  return path.substring(0, path.lastIndexOf('/'));
}

const narrow = matchMedia('(max-width: 1230px)');
function overlay() {
  return compact.matches || (narrow.matches && !$('summary').hidden);
}

function railVisible(visible) {
  document.body.classList.toggle('hide-rail', !visible);
  $('shade').hidden = !(overlay() && visible);
  $('toggle-rail').setAttribute('aria-expanded', visible);
}

export class Rail {
  all = [];
  shown = [];
  folders = new Set();
  viewed = new Map();
  hideReviewed = false;
  buttons = new Map();
  relatedPaths = new Set();

  constructor(onSelect) {
    this.onSelect = onSelect;
    $('filter').oninput = () => this.draw(true);
    $('filter').onkeydown = e => {
      if (e.isComposing) return;
      if (e.key === 'Escape') {
        e.preventDefault();
        $('filter').value = '';
        this.draw(true);
        $('filter').blur();
        if (overlay()) railVisible(false);
      } else if (e.key === 'Enter' && this.shown.length) {
        this.select(this.shown[0]);
        $('filter').blur();
      }
    };
    $('unread').onclick = () => {
      this.hideReviewed = !this.hideReviewed;
      $('unread').setAttribute('aria-pressed', this.hideReviewed);
      this.draw();
    };
    $('toggle-rail').onclick = () => railVisible(document.body.classList.contains('hide-rail'));
    $('shade').onclick = $('close-rail').onclick = () => railVisible(false);
    files.onscroll = () => this.drawWindow();
    new ResizeObserver(() => {
      if (this.pending && files.clientHeight) this.reveal(this.pending);
      this.drawWindow();
    }).observe(files);
    files.onkeydown = event => {
      if (!this.window || event.key !== 'Tab' || event.altKey || event.metaKey || event.ctrlKey) return;
      const index = this.positions.get(event.target.dataset.entry);
      const next = this.rows[index + (event.shiftKey ? -1 : 1)];
      // Preserve native tab order when scrolling has left focus far away.
      if (next && !this.buttons.has(next.key)) {
        event.preventDefault();
        this.reveal(next.key);
        this.buttons.get(next.key)?.focus();
      }
    };
    compact.onchange = narrow.onchange = () => this.fit();
    this.fit();

    const resizer = $('resizer');
    const resize = size => {
      document.body.style.setProperty('--rail', Math.min(540, Math.max(220, size)) + 'px');
    };
    resize(Number(readPref('width', 294)));
    resizer.onpointerdown = e => {
      resizer.setPointerCapture(e.pointerId);
      document.body.classList.add('dragging');
      resizer.onpointermove = ev => resize(ev.clientX);
    };
    resizer.onlostpointercapture = () => {
      document.body.classList.remove('dragging');
      resizer.onpointermove = null;
      remember('width', $('rail').offsetWidth);
    };
    resizer.ondblclick = () => resize(294);
  }

  fit() {
    const next = overlay();
    if (next !== this.overlay) {
      this.overlay = next;
      document.body.classList.toggle('float-rail', next);
      railVisible(!next && !this.singleDocument);
    }
    if (next) railVisible(false);
  }

  update(snapshot, mode) {
    this.all = snapshot.files;
    this.singleDocument = snapshot.kind === 'document';
    if (this.singleDocument) railVisible(false);
    const reading = document.body.classList.contains('reading');
    files.setAttribute('aria-label', t(reading ? 'Files' : 'Changed files'));
    if (this.mode !== mode) {
      this.mode = mode;
      this.viewed = new Map(JSON.parse(readPref('reviewed-' + mode, '[]')));
    }
    const revisions = new Map(this.all.map(file => [file.path, file.revision]));
    for (const [path, rev] of this.viewed) {
      if (revisions.get(path) !== rev) this.viewed.delete(path);
    }
    this.saveReviews();
    $('total').textContent = this.all.length;
    let add = 0, del = 0;
    for (const file of this.all) {
      add += file.added;
      del += file.deleted;
    }
    $('totals').hidden = reading;
    $('totals').replaceChildren(stats(add, del));
    this.draw();
  }

  saveReviews() {
    remember('reviewed-' + this.mode, JSON.stringify([...this.viewed]));
    $('fraction').textContent = this.viewed.size + ' / ' + this.all.length;
    $('progress').max = Math.max(1, this.all.length);
    $('progress').value = this.viewed.size;
  }

  toggleReview(file) {
    if (this.viewed.has(file.path)) this.viewed.delete(file.path);
    else this.viewed.set(file.path, file.revision);
    this.saveReviews();
    if (this.hideReviewed) {
      this.draw();
      if (this.viewed.has(file.path) && this.shown.length) this.select(this.shown[0]);
    } else {
      const button = this.buttons.get(file.path);
      if (button) this.paintReview(button, file);
      this.highlight(file.path);
    }
  }

  paintReview(button, file) {
    const viewed = this.viewed.has(file.path);
    button.classList.toggle('viewed', viewed);
    const code = /\.(go|ts|js|cjs|mjs|jsx|tsx|vue|html|rs|c|cpp|py|rb|java|cs|php|css)$/.test(file.path);
    const glyph = icon(viewed ? 'check-circle' : code ? 'code' : 'file');
    if (button.firstElementChild) button.firstElementChild.replaceWith(glyph);
    else button.append(glyph);
  }

  draw(filterChanged = false) {
    const query = $('filter').value.trim().toLowerCase();
    const focused = files.contains(document.activeElement) && document.activeElement.dataset.entry;
    const groups = new Map();
    for (const file of this.all) {
      if (this.hideReviewed && this.viewed.has(file.path)) continue;
      if (query && !file.path.toLowerCase().includes(query) && !file.oldPath?.toLowerCase().includes(query)) continue;
      const dir = directory(file.path);
      if (!groups.has(dir)) groups.set(dir, []);
      groups.get(dir).push(file);
    }
    this.rows = [];
    this.shown = [];
    this.buttons.clear();
    for (const [dir, group] of groups) {
      if (dir) {
        const collapsed = !query && this.folders.has(dir);
        this.rows.push({ key: dir + '/', dir, collapsed });
        if (collapsed) continue;
      }
      for (const file of group) {
        this.shown.push(file);
        this.rows.push({ key: file.path, dir, file });
      }
    }
    this.window = this.positions = this.offsets = null;
    if (filterChanged && query) files.scrollTop = 0;
    if (this.rows.length > 300) {
      this.positions = new Map(this.rows.map(({ key }, i) => [key, i]));
      // #files buttons are 32px high, with 6px above and 2px below folders.
      this.offsets = new ReadingOffsets(this.rows.length, 32);
      this.offsets.measure(0, this.rows.map(row => row.file ? 32 : 40));
      this.window = element('div', 'file-window');
      this.window.style.height = this.offsets.at(this.rows.length) + 'px';
      files.replaceChildren(this.window);
      this.drawWindow();
    } else {
      const list = document.createDocumentFragment();
      for (const row of this.rows) list.append(this.button(row));
      if (!this.rows.length && (this.all.length || query)) {
        const done = this.hideReviewed && this.viewed.size === this.all.length && this.all.length;
        list.append(element('div', 'empty-files', t(done ? 'Everything reviewed' : 'No matching files')));
      }
      files.replaceChildren(list);
    }
    this.highlight(this.path, filterChanged && !query);
    if (focused) this.buttons.get(focused)?.focus({ preventScroll: true });
  }

  button({ key, dir, file, collapsed }) {
    const btn = element('button', file ? (dir ? 'file nested' : 'file') : 'folder');
    btn.dataset.entry = key;
    this.buttons.set(key, btn);
    if (!file) {
      btn.title = dir;
      btn.setAttribute('aria-expanded', !collapsed);
      btn.append(icon(collapsed ? 'right' : 'down'), icon('folder'), element('span', '', dir));
      btn.onclick = () => {
        if (collapsed) this.folders.delete(dir);
        else this.folders.add(dir);
        this.draw();
      };
      return btn;
    }
    btn.title = file.reading ? key : statusLabel(file) + ' · ' + (file.oldPath ? file.oldPath + ' → ' : '') + key;
    this.paintReview(btn, file);
    btn.append(element('span', 'filename', key.slice(dir ? dir.length + 1 : 0)));
    if (!file.reading) {
      const type = file.status === 'U' ? '!' : file.status;
      const badge = element('span', 'status s-' + file.status.replace('?', 'new'), type);
      badge.title = statusLabel(file);
      btn.append(stats(file.added, file.deleted), badge);
    }
    if (key === this.path) btn.setAttribute('aria-current', 'true');
    if (this.relatedPaths.has(key)) btn.classList.add('related');
    btn.onclick = () => this.select(file);
    return btn;
  }

  drawWindow() {
    if (!this.window) return;
    const start = Math.max(0, this.offsets.rowAt(files.scrollTop) - 8);
    const end = Math.min(this.rows.length, this.offsets.rowAt(files.scrollTop + files.clientHeight) + 9);
    // Keep overlapping buttons in place so scrolling does not cancel a
    // click or drop keyboard focus. Only the focused row can stay pinned.
    let next = null;
    for (const [key, button] of this.buttons) {
      const i = this.positions.get(key);
      if (i >= start && i < end) continue;
      if (button === document.activeElement) {
        if (i >= end) next = button;
        continue;
      }
      button.remove();
      this.buttons.delete(key);
    }
    for (let i = end - 1; i >= start; i--) {
      const row = this.rows[i];
      let button = this.buttons.get(row.key);
      if (!button) {
        button = this.button(row);
        button.style.top = this.offsets.at(i) + 'px';
        this.window.insertBefore(button, next);
      }
      next = button;
    }
  }

  reveal(key) {
    this.pending = files.clientHeight ? null : key;
    if (this.pending) return;
    if (!this.window) return this.buttons.get(key)?.scrollIntoView({ block: 'nearest' });
    const index = this.positions.get(key);
    if (index === undefined) return;
    const top = this.offsets.at(index), bottom = this.offsets.at(index + 1);
    if (top < files.scrollTop) files.scrollTop = top;
    else if (bottom > files.scrollTop + files.clientHeight) files.scrollTop = bottom - files.clientHeight;
    this.drawWindow();
  }

  highlight(path, scroll = false) {
    this.buttons.get(this.path)?.removeAttribute('aria-current');
    this.path = path;
    const active = this.buttons.get(path);
    active?.setAttribute('aria-current', 'true');
    $('review').setAttribute('aria-pressed', this.viewed.has(path));
    if (scroll) this.reveal(path);
  }

  related(paths = []) {
    this.relatedPaths = new Set(paths);
    for (const [key, button] of this.buttons) button.classList.toggle('related', this.relatedPaths.has(key));
  }

  select(file) {
    if (overlay()) railVisible(false);
    this.onSelect(file);
  }

  move(delta, unread = false) {
    if (!this.shown.length) return;
    const n = this.shown.length;
    let i = this.shown.findIndex(f => f.path === this.path);
    if (i === -1 && delta < 0) i = 0;
    for (let step = 0; step < n; step++) {
      i = (i + delta + n) % n;
      const file = this.shown[i];
      if (unread && (this.viewed.has(file.path) || file.path === this.path)) continue;
      const moveFocus = this.window && files.contains(document.activeElement);
      this.select(file);
      if (moveFocus && this.path === file.path) this.buttons.get(file.path)?.focus({ preventScroll: true });
      return;
    }
    toast('No other unread files');
  }

  focusFilter() {
    railVisible(true);
    $('filter').focus();
    $('filter').select();
  }
}
