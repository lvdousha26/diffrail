import { $, element, icon, t, readPref, remember, toast } from './ui.mjs';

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

  constructor(onSelect) {
    this.onSelect = onSelect;
    $('filter').oninput = () => this.draw();
    $('filter').onkeydown = e => {
      if (e.isComposing) return;
      if (e.key === 'Escape') {
        e.preventDefault();
        $('filter').value = '';
        this.draw();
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

  draw() {
    const query = $('filter').value.trim().toLowerCase();
    const groups = new Map();
    for (const file of this.all) {
      if (this.hideReviewed && this.viewed.has(file.path)) continue;
      if (query && !file.path.toLowerCase().includes(query) && !file.oldPath?.toLowerCase().includes(query)) continue;
      const dir = directory(file.path);
      if (!groups.has(dir)) groups.set(dir, []);
      groups.get(dir).push(file);
    }
    const list = document.createDocumentFragment();
    this.shown = [];
    this.buttons.clear();
    for (const [dir, group] of groups) {
      if (dir) {
        const collapsed = !query && this.folders.has(dir);
        const folder = element('button', 'folder');
        folder.title = dir;
        folder.setAttribute('aria-expanded', !collapsed);
        folder.append(icon(collapsed ? 'right' : 'down'), icon('folder'), element('span', '', dir));
        folder.onclick = () => {
          if (collapsed) this.folders.delete(dir);
          else this.folders.add(dir);
          this.draw();
        };
        list.append(folder);
        if (collapsed) continue;
      }
      for (const file of group) {
        this.shown.push(file);
        const btn = element('button', 'file' + (dir ? ' nested' : ''));
        btn.title = file.reading ? file.path : statusLabel(file) + ' · ' + (file.oldPath ? file.oldPath + ' → ' : '') + file.path;
        const label = element('span', 'filename', file.path.slice(dir ? dir.length + 1 : 0));
        this.paintReview(btn, file);
        btn.append(label);
        if (!file.reading) {
          const type = file.status === 'U' ? '!' : file.status;
          const badge = element('span', 'status s-' + file.status.replace('?', 'new'), type);
          badge.title = statusLabel(file);
          btn.append(stats(file.added, file.deleted), badge);
        }
        btn.onclick = () => this.select(file);
        list.append(btn);
        this.buttons.set(file.path, btn);
      }
    }
    if (!this.shown.length) {
      const text = this.hideReviewed && this.viewed.size === this.all.length && this.all.length
        ? 'Everything reviewed' : 'No matching files';
      if (this.all.length || query) list.append(element('div', 'empty-files', t(text)));
    }
    files.replaceChildren(list);
    this.highlight(this.path);
  }

  highlight(path, scroll = false) {
    this.buttons.get(this.path)?.removeAttribute('aria-current');
    this.path = path;
    const active = this.buttons.get(path);
    active?.setAttribute('aria-current', 'true');
    $('review').setAttribute('aria-pressed', this.viewed.has(path));
    if (scroll) active?.scrollIntoView({ block: 'nearest' });
  }

  related(paths = []) {
    for (const el of files.querySelectorAll('.related')) el.classList.remove('related');
    for (const path of paths) this.buttons.get(path)?.classList.add('related');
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
      if (!unread || (!this.viewed.has(file.path) && file.path !== this.path)) return this.select(file);
    }
    toast('No other unread files');
  }

  focusFilter() {
    railVisible(true);
    $('filter').focus();
    $('filter').select();
  }
}
