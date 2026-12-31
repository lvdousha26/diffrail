import { $, t, copy, readPref, remember, setupUI, toast } from './ui.mjs';
import { list, fileRequest, post, sourceID, switchSource } from './api.mjs';
import { setupSources, showSource } from './sources.mjs';
import { Rail } from './rail.mjs';
import { Viewer } from './viewer.mjs';
import { Editor } from './editor.mjs';
import { overlay, selectTopicFile, tr } from './summary-view.mjs';
import { updateCommits } from './commits.mjs';
import { setupExplain } from './explain.mjs';

setupUI();
const viewer = new Viewer(() => openPanel('source'), () => openPanel('file'));
const rail = new Rail(file => {
  // Startup follows the latest selection. Only manual file actions
  // belong to the file that was selected before the modules loaded.
  if (opening?.action !== 'startup') cancelOpening();
  summary?.leaveSource();
  select(file);
});
let returnToSummary = false;
const editor = new Editor(async reopen => {
  const restore = returnToSummary;
  returnToSummary = false;
  await refresh(true);
  returnToSummary ||= restore;
  if (reopen && active?.path === reopen) edit();
  restoreSummary();
});
let mode = sourceID ? 'all' : readPref('mode', 'all'), snapshot, active, loadingList, loadingPatch;
const pathKey = () => 'path-' + (sourceID || mode);
setupSources(() => !editor.active && !editor.busy);
// Load topic controls alongside the first patch on wide screens. The empty
// chooser and small screens still pay nothing until the panel is requested.
let summary, links, opening, retries = 0;
const dismissExplanation = setupExplain(() => ({
  mode, snapshot, active, summary, loadingPatch, editing: editor.active || editor.busy,
}), () => openPanel('settings'));
$('ai-toggle').onclick = () => opening ? cancelOpening() : openPanel('toggle');
$('ai-settings').onclick = () => {
  $('options').hidePopover();
  openPanel('settings');
};
$('options').addEventListener('toggle', async event => {
  if (event.newState !== 'open' || snapshot?.kind !== 'welcome') return;
  try {
    const { welcomeSettings } = await import('./profile.mjs');
    await welcomeSettings();
  } catch (e) { toast(e.message); }
});

function cancelOpening() {
  opening = null;
  $('ai-toggle').removeAttribute('aria-busy');
}

async function openPanel(action) {
  if (!summary) {
    const ticket = opening = { file: active, action };
    $('ai-toggle').setAttribute('aria-busy', 'true');
    // Some embedded browsers cache a failed import until its URL changes.
    const suffix = retries ? '?retry=' + retries : '';
    const modules = await Promise.all([import('./summary.mjs' + suffix), import('./hover.mjs' + suffix)])
      .catch(() => { retries++; });
    if (ticket !== opening) return;
    cancelOpening();
    if (!modules) return toast(retries === 1 ?
      tr('侧栏加载失败，请重试。', 'Could not load the panel. Try again.') :
      tr('侧栏仍无法加载，请刷新页面。', 'Could not load the panel. Reload this page.'));
    if (editor.busy || editor.active || $('source-dialog').open ||
        action === 'startup' && (!active || overlay.matches && !snapshot?.startup)) return;
    if ((action === 'file' || action === 'source') && active !== ticket.file) return;
    const [{ Summary }, { HoverLinks }] = modules;
    summary = new Summary(() => ({ mode, snapshot, active }), locate, () => rail.fit(), paths => rail.related(paths), () => refresh(true));
    links = new HoverLinks($('patch'), $('ai-content'), preview, summary.related);
    links.bindScroll($('ai-scroll'));
    summary.openReference = openReference;
    summary.openPDF = showPDF;
    summary.closePDF = closePDF;
    summary.onRendered = syncTopics;
    syncFile();
  }
  if (action === 'source') return summary.source();
  if (action === 'startup') return summary.open(false, true);
  summary.open(action !== 'toggle');
  if (action === 'file') summary.choose(true);
}

function syncFile() {
  if (!summary) return;
  links.select(active?.path);
  selectTopicFile(active?.path);
  summary.update();
}

// Original pages are also available before configuring a provider. Keep
// both the renderer and its stylesheet out of the ordinary reading path.
let pdfViewer, pdfLoad, pdfTicket, pdfRetries = 0;
function loadPDF() {
  const link = document.createElement('link');
  link.rel = 'stylesheet';
  link.href = 'paper-pdf.css';
  const styles = new Promise((resolve, reject) => {
    link.onload = resolve;
    link.onerror = reject;
    document.head.append(link);
  });
  const suffix = pdfRetries ? '?retry=' + pdfRetries : '';
  return Promise.all([import('./paper-pdf.mjs' + suffix), styles]).then(([viewer]) => {
    pdfViewer = viewer;
  }).catch(error => {
    link.remove();
    pdfLoad = null;
    pdfRetries++;
    throw error;
  });
}

function closePDF() {
  pdfTicket = null;
  pdfViewer?.closePDF();
}

async function showPDF({ line, end, page, note } = {}) {
  if ($('pdf-open').hidden || !active) return;
  const ticket = pdfTicket = { file: active };
  try {
    await (pdfLoad ??= loadPDF());
    if (ticket !== pdfTicket || ticket.file !== active || $('source-dialog').open) return;
    const session = summary?.selection?.review.paper && !summary.starting ? summary.session : undefined;
    await pdfViewer.openPDF({ file: active, mode, session, line, end, page, context: note });
  } catch {
    if (ticket === pdfTicket) toast(tr('无法打开原版 PDF，请重试。', 'Could not open the original PDF. Try again.'));
  }
}

$('pdf-open').onclick = () => {
  const patch = $('patch');
  const rect = patch.getBoundingClientRect();
  const cell = document.elementFromPoint(rect.left + rect.width / 2, rect.top + 24)?.closest('.read-line');
  showPDF({ line: Number(cell?.dataset.line) || 1 });
};

function openReference(node, ref) {
  if (overlay.matches) {
    const busy = summary.full?.request || summary.tree?.job || summary.questions.request;
    if (busy && !confirm(tr('打开原文将中断当前请求，已发送的内容仍可能计费。继续吗？',
      'Opening the source will interrupt a request that may still be billed. Continue?'))) return;
    return summary.source(ref.documentSource ? null : node, ref.file, ref.page, null, ref);
  }
  const { path, file, page, old, new: added } = ref;
  links.enter({ node, path, file, page, line: old || added ? ref : undefined,
    matches: (kind, n) => !!n && (kind === 'del' ? n === old : n >= added && n <= (ref.end || added)) }, true);
}

function syncTopics() {
  const groups = !$('summary').hidden && summary.page === 'tree' ? summary.tree?.current.groups : null;
  if (groups !== links.groups) viewer.clearExcerpt();
  links.render(groups);
}

async function locate(path, line, signal) {
  const target = snapshot?.files.find(file => file.path === path);
  if (!target || editor.busy || editor.active) return;
  if (target !== active || loadingPatch) await select(target);
  if (signal?.aborted || target !== active || loadingPatch || editor.busy || editor.active) return;
  if (signal && !line) line = viewer.hunks[0]?.lines.find(l => l.kind !== 'context');
  viewer.locate(line);
  return viewer.oversized;
}

async function preview({ path, node, file, line, page = 0 }, signal) {
  try {
    if (!await locate(path, line, signal) || signal.aborted) return;
    viewer.clearExcerpt();
    // A citation may belong to a different claim's primary partition.
    const data = line?.documentSource ? await fileRequest('lines', active, mode, { page }, signal) :
      await post('ai/source', { session: summary.session, node: node.id, file, page }, signal);
    if (!signal.aborted && data.path === active?.path && !loadingPatch) viewer.excerpt(data, line, page);
  } catch (e) {
    if (signal.aborted) return;
    if (e.status === 409 || e.status === 410) summary.invalidate(e);
    else toast(e.message);
  }
}

$('mode').value = mode;
let live = readPref('live', 'yes') !== 'no';
let timer;
// Keep a bounded working set in this tab only. Revision includes the file,
// mode and comparison base. Large patches never enter the cache.
const patches = new Map();

function updateLive() {
  clearTimeout(timer);
  if (snapshot?.kind) return;
  $('live').setAttribute('aria-pressed', live);
  $('live').querySelector('span').textContent = t(live ? 'Live' : 'Paused');
  remember('live', live ? 'yes' : 'no');
  if (live && !document.hidden) timer = setTimeout(() => refresh(false), 2000);
}

async function refresh(force, retryPatch = true, initial = false) {
  if (loadingList && !force) return;
  clearTimeout(timer);
  loadingList?.abort();
  const request = new AbortController();
  loadingList = request;
  if (force) $('refresh').classList.add('busy');
  try {
    const next = await list(mode, snapshot?.tag, force, request.signal, initial);
    if (request.signal.aborted) return;
    $('alert').hidden = true;
    if (!next) return;
    updateCommits(next, mode);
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
    showSource(next);
    summary?.update();
    patches.clear();
    $('repo').textContent = $('repo').title = next.name;
    $('branch').textContent = next.branch === '(detached)' ? next.head.slice(0, 7) : next.branch;
    $('read-only').hidden = !next.readOnly;
    rail.update(next, sourceID || mode);
    const targetPath = previous?.path ?? readPref(pathKey());
    const selected = next.files.find(f => f.path === targetPath)
      ?? next.files[Math.min(Math.max(index, 0), next.files.length - 1)];
    if (!selected || force || loadingPatch || headChanged || previous?.revision !== selected.revision || selected.path !== previous?.path) {
      const patch = select(selected, !!selected && previous?.path === selected.path, retryPatch);
      if (initial && selected && next.files.some(f => !f.binary) && (!overlay.matches || next.startup) && !summary && !opening) {
        openPanel('startup');
      }
      await patch;
    }
  } catch (e) {
    if (request.signal.aborted) return;
    if (e.status === 410 && sourceID) {
      remember('expired-source', 'yes');
      switchSource();
      return;
    }
    if (e.status === 400 && !snapshot && mode !== 'all') {
      mode = $('mode').value = 'all';
      return refresh(true);
    }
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
  dismissExplanation(true);
  loadingPatch?.abort();
  loadingPatch = null;
  $('viewer').classList.remove('changing');
  $('review').disabled = false;
  active = file;
  syncFile();
  remember(pathKey(), file?.path ?? '');
  rail.highlight(file?.path, !restore);
  $('tools').hidden = $('copy').hidden = !file;
  $('pdf-open').hidden = snapshot.kind !== 'document' || !/\.pdf$/i.test(file?.path || '');
  $('parent').textContent = $('name').textContent = '';
  $('name').parentNode.title = file?.path ?? '';
  document.title = snapshot.kind === 'welcome' ? 'Diffrail' :
    (file && file.path !== snapshot.name ? file.path.split('/').pop() + ' · ' : '') + snapshot.name + ' — Diffrail';
  if (!file) {
    if (snapshot.kind) {
      viewer.message(snapshot.kind === 'compare' ? 'No text differences' : 'No readable files', '', 'file');
      return;
    }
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
    if (!request.signal.aborted) viewer.message(file.reading ? 'Loading text…' : 'Loading changes…');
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

function restoreSummary() {
  if (!returnToSummary || editor.active || editor.busy) return;
  returnToSummary = false;
  summary.open();
}

async function edit() {
  if (!active || $('edit').disabled || loadingPatch || editor.active || editor.busy) return;
  dismissExplanation();
  returnToSummary ||= !$('summary').hidden;
  cancelOpening();
  summary?.close(true);
  await editor.open(active, mode, viewer.editLine());
  // Failed reads can leave us in the viewer without an editor close event.
  restoreSummary();
}

$('mode').onchange = () => {
  if (editor.busy || editor.active) {
    $('mode').value = mode;
    return;
  }
  $('mode').blur();
  dismissExplanation();
  mode = $('mode').value;
  remember('mode', mode);
  loadingPatch?.abort();
  snapshot = null;
  updateCommits(null);
  active = null;
  cancelOpening();
  summary?.update();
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
$('lang').value = readPref('lang', 'auto');
$('lang').onchange = () => {
  remember('lang', $('lang').value);
  location.reload();
};
$('keys').onclick = () => $('help').showModal();
$('close-help').onclick = () => $('help').close();

const keys = {
  j: () => rail.move(1), k: () => rail.move(-1), u: () => rail.move(1, true),
  n: () => viewer.jump(1), p: () => viewer.jump(-1),
  v: () => $('review').click(), w: () => $('wrap').click(),
  b: () => $('toggle-rail').click(), d: () => viewer.layout(!viewer.split),
  '/': () => rail.focusFilter(), r: () => !snapshot?.kind && refresh(true), e: edit, '?': () => $('help').showModal(),
};
document.addEventListener('keydown', event => {
  if (event.isComposing || event.defaultPrevented || document.querySelector('dialog[open]') || snapshot?.kind === 'welcome' || $('options').matches(':popover-open')) return;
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
    else if (opening) cancelOpening();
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
  if (!document.hidden && live && !snapshot?.kind) refresh(false);
});
refresh(true, true, true);
