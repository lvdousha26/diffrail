import { $, t, copy, readPref, remember, setupUI, language } from './ui.mjs';
import { list, fileRequest } from './api.mjs';
import { Rail } from './rail.mjs';
import { Viewer } from './viewer.mjs';
import { Editor } from './editor.mjs';
import { Summary } from './summary.mjs';

setupUI();
const viewer = new Viewer(() => summary.source(), () => {
  summary.open(true);
  summary.choose(true);
});
const rail = new Rail(file => {
  summary.leaveSource();
  select(file);
});
const editor = new Editor(async reopen => {
  await refresh(true);
  if (reopen && active?.path === reopen) edit();
});
let mode = readPref('mode', 'all'), snapshot, active, loadingList, loadingPatch;
const summary = new Summary(() => ({ mode, snapshot, active }), async (path, line) => {
  const target = snapshot?.files.find(file => file.path === path);
  if (!target || editor.busy || editor.active) return;
  if (target !== active || loadingPatch) await select(target);
  if (target !== active) return;
  viewer.locate(line);
  return viewer.oversized;
}, () => rail.fit(), paths => rail.related(paths));
$('mode').value = mode;
let live = readPref('live', 'yes') !== 'no';
let timer;
// Keep a bounded working set in this tab only. Revision includes the file,
// mode and comparison base. Large patches never enter the cache.
const patches = new Map();

function updateLive() {
  $('live').setAttribute('aria-pressed', live);
  $('live').querySelector('span').textContent = t(live ? 'Live' : 'Paused');
  remember('live', live ? 'yes' : 'no');
  clearTimeout(timer);
  if (live && !document.hidden) timer = setTimeout(() => refresh(false), 2000);
}

async function refresh(force, retryPatch = true) {
  if (loadingList && !force) return;
  clearTimeout(timer);
  loadingList?.abort();
  const request = new AbortController();
  loadingList = request;
  if (force) $('refresh').classList.add('busy');
  try {
    const next = await list(mode, snapshot?.tag, force, request.signal);
    if (request.signal.aborted) return;
    $('alert').hidden = true;
    if (!next) return;
    if (editor.active) {
      editor.check(next.files);
      // Preserve the selected version, even if the file has been removed.
      if (snapshot) snapshot.tag = next.tag;
      return;
    }
    if (editor.busy) return;
    const previous = active;
    const headChanged = snapshot?.head !== next.head;
    const index = snapshot?.files.findIndex(f => f.path === previous?.path) ?? 0;
    snapshot = next;
    summary.update();
    patches.clear();
    $('repo').textContent = next.name;
    $('branch').textContent = next.branch === '(detached)' ? next.head.slice(0, 7) : next.branch;
    $('read-only').hidden = !next.readOnly;
    rail.update(next, mode);
    const targetPath = previous?.path ?? readPref('path-' + mode);
    const selected = next.files.find(f => f.path === targetPath)
      ?? next.files[Math.min(Math.max(index, 0), next.files.length - 1)];
    if (!selected || force || loadingPatch || headChanged || previous?.revision !== selected.revision || selected.path !== previous?.path) {
      await select(selected, !!selected && previous?.path === selected.path, retryPatch);
    }
  } catch (e) {
    if (request.signal.aborted) return;
    if (e.status === 401) live = false;
    if (!snapshot && !editor.active) viewer.message('Unable to refresh', e.message, 'alert');
    else {
      $('alert').textContent = e.message;
      $('alert').hidden = false;
    }
  } finally {
    if (loadingList === request) {
      loadingList = null;
      $('refresh').classList.remove('busy');
      updateLive();
    }
  }
}

async function select(file, restore = false, retry = true) {
  if (editor.active || editor.busy) return;
  loadingPatch?.abort();
  loadingPatch = null;
  $('viewer').classList.remove('changing');
  $('review').disabled = false;
  active = file;
  summary.update();
  remember('path-' + mode, file?.path ?? '');
  rail.highlight(file?.path, !restore);
  $('tools').hidden = $('copy').hidden = !file;
  $('parent').textContent = $('name').textContent = '';
  $('name').parentNode.title = file?.path ?? '';
  document.title = (file ? file.path.split('/').pop() + ' · ' : '') + snapshot.name + ' — Diffrail';
  if (!file) {
    const title = { all: 'Working tree clean', staged: 'No staged changes', unstaged: 'No unstaged changes' }[mode];
    viewer.message(title, live ? 'New changes will appear here.' : '', 'check-circle');
    return;
  }
  const slash = file.path.lastIndexOf('/');
  $('parent').textContent = file.path.slice(0, slash + 1);
  $('name').textContent = file.path.slice(slash + 1);
  $('edit').disabled = snapshot.readOnly || mode === 'staged' || file.status === 'D' || file.binary;
  if (file.binary) {
    viewer.message('Binary file', 'Text preview unavailable.', 'file');
    return;
  }
  const context = Number($('context').value);
  const key = file.revision + ':' + context;
  const request = new AbortController();
  loadingPatch = request;
  $('review').disabled = true;
  const loading = setTimeout(() => {
    if (!request.signal.aborted) viewer.message('Loading changes…');
  }, restore ? 800 : 150);
  if (!restore) $('viewer').classList.add('changing');
  try {
    const raw = patches.get(key) ?? await fileRequest('patch', file, mode, { context }, request.signal);
    if (request.signal.aborted) return;
    viewer.load(file, raw, mode, snapshot.head, restore);
    if (raw.length <= 64 * 1024) {
      patches.delete(key);
      patches.set(key, raw);
      if (patches.size > 24) patches.delete(patches.keys().next().value);
    }
  } catch (e) {
    if (request.signal.aborted) return;
    // A file can change between the list and the patch requests. Re-read
    // the list once, even when periodic polling has been paused.
    if (e.status === 409 && retry) return refresh(true, false);
    if (e.status === 413) return viewer.tooLarge();
    viewer.message('Preview unavailable', e.message, 'alert');
  } finally {
    clearTimeout(loading);
    if (loadingPatch === request) {
      loadingPatch = null;
      $('viewer').classList.remove('changing');
      $('review').disabled = false;
    }
  }
}

function edit() {
  if (!active || $('edit').disabled || loadingPatch || editor.active || editor.busy) return;
  summary.close();
  editor.open(active, mode, viewer.editLine());
}

$('mode').onchange = () => {
  if (editor.busy || editor.active) {
    $('mode').value = mode;
    return;
  }
  $('mode').blur();
  mode = $('mode').value;
  remember('mode', mode);
  loadingPatch?.abort();
  snapshot = null;
  active = null;
  summary.update();
  $('tools').hidden = $('copy').hidden = true;
  $('parent').textContent = $('name').textContent = '';
  rail.update({files: []}, 'switching');
  viewer.message('Loading changes…');
  refresh(true);
};
$('live').onclick = () => {
  live = !live;
  updateLive();
  if (live) refresh(false);
};
$('refresh').onclick = () => refresh(true);
$('copy').onclick = () => copy(active.path, 'Path copied');
$('review').onclick = () => { if (active) rail.toggleReview(active); };
$('edit').onclick = edit;
$('context').value = readPref('context', '3');
$('context').onchange = () => {
  remember('context', $('context').value);
  if (active) select(active, true);
};
$('theme').value = readPref('theme', 'auto');
$('theme').onchange = () => {
  document.documentElement.dataset.theme = $('theme').value;
  remember('theme', $('theme').value);
};
$('theme').onchange();
$('lang').value = language;
$('lang').onchange = () => {
  remember('lang', $('lang').value);
  location.reload();
};
$('keys').onclick = $('shortcut-help').onclick = () => $('help').showModal();
$('close-help').onclick = () => $('help').close();

const keys = {
  j: () => rail.move(1), k: () => rail.move(-1), u: () => rail.move(1, true),
  n: () => viewer.jump(1), p: () => viewer.jump(-1),
  v: () => $('review').click(), w: () => $('wrap').click(),
  b: () => $('toggle-rail').click(), d: () => viewer.layout(!viewer.split),
  '/': () => rail.focusFilter(), r: () => refresh(true), e: edit, '?': () => $('help').showModal(),
};
document.addEventListener('keydown', event => {
  if (event.isComposing || event.defaultPrevented || $('help').open || $('options').matches(':popover-open')) return;
  const key = event.key.toLowerCase();
  if (editor.active) {
    if ((event.ctrlKey || event.metaKey) && key === 's') {
      event.preventDefault();
      editor.save();
    } else if (key === 'escape') editor.close();
    return;
  }
  if (editor.busy) return;
  if (event.metaKey || event.ctrlKey || event.altKey) return;
  if (key === 'escape') {
    if (!$('shade').hidden) $('close-rail').click();
    else if (!$('summary').hidden) summary.close();
    return;
  }
  if (event.target.matches('input, textarea, select')) return;
  if (Object.hasOwn(keys, key)) {
    event.preventDefault();
    keys[key]();
  }
});
document.addEventListener('visibilitychange', () => {
  clearTimeout(timer);
  if (!document.hidden && live) refresh(false);
});
refresh(true);
