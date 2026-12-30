import { $, language, readPref, remember, t, toast } from './ui.mjs';
import { sourceID, post, openSource, switchSource } from './api.mjs';

const tr = (zh, en) => language === 'zh' ? zh : en;
const choices = [$('choose-first'), $('choose-second')];
const dialog = $('source-dialog');
const run = $('load-source');
const comparing = $('source-compare');
const link = $('pr-url');
const labels = { pr: 'GitHub PR', patch: 'Patch', compare: 'Comparison', project: 'Project', document: 'Document' };
const tooLarge = 'patch exceeds 32 MiB, 10000 files or 500000 lines';
let kind = 'file', slot = 0, sets = [], pending;

export function showSource(data) {
  const welcome = data.kind === 'welcome';
  const reading = data.kind === 'project' || data.kind === 'document';
  document.body.classList.toggle('reading', reading);
  document.body.classList.toggle('static-source', !!data.kind);
  document.body.classList.toggle('welcome', welcome);
  $('home').hidden = !welcome;
  $('workspace').hidden = welcome;
  $('return-source').hidden = !sourceID;
  $('source-label').hidden = !data.kind;
  $('source-label').textContent = t(labels[data.kind] || '');
  if (reading) $('files').setAttribute('aria-label', t('Files'));
  $('source-skipped').hidden = !data.skipped;
  if (data.skipped) {
    $('source-skipped').textContent = tr(`已跳过 ${data.skipped} 项不可读或已过滤的内容`,
      `Skipped ${data.skipped} filtered or unreadable items`);
  }
  if (welcome) $('home').append($('source-panel'));
  if (readPref('expired-source')) {
    remember('expired-source', '');
    toast('source expired');
  }
}

function error(message = '') {
  $('open-error').textContent = t(message);
  $('open-error').hidden = !message;
}

function draw() {
  const pr = kind === 'pr', folder = kind === 'folder';
  $('source-panel').setAttribute('aria-busy', !!pending);
  $('local-source').hidden = pr;
  $('pull-source').hidden = !pr;
  $('source-tabs').querySelectorAll('button').forEach(b => b.setAttribute('aria-pressed', b.dataset.kind === kind));
  const placeholder = t(folder ? 'Choose a folder' : 'Choose a file or drop it here');
  const detail = folder ? t('Read a project without Git history') : 'TXT · Markdown · LaTeX · DOCX · PDF · .diff · .patch';
  choices[1].hidden = !comparing.checked;
  choices.forEach((button, i) => {
    const set = sets[i];
    button.classList.toggle('chosen', !!set);
    button.querySelector('b').textContent = comparing.checked ? t(i ? 'After' : 'Before') : set?.name || placeholder;
    button.querySelector('span').textContent = comparing.checked ? set?.name || placeholder : set ? placeholder : detail;
    button.title = set?.name || placeholder;
  });
  for (const control of $('source-panel').querySelectorAll('#source-tabs button,.choose,input')) control.disabled = !!pending;
  run.textContent = t(pending ? 'Opening…' : 'Open');
  run.disabled = !!pending || (pr ? !link.value.trim() : !sets[0] || (comparing.checked && !sets[1]));
}

function choose(kindName) {
  kind = kindName;
  sets = [];
  comparing.checked = false;
  error();
  draw();
  if (kind === 'pr') link.focus();
}

function select(files, index) {
  sets[index] = undefined;
  error();
  draw();
  const folder = kind === 'folder';
  if (!files.length || (!folder && files.length !== 1)) {
    error('select one file, one folder, or two of the same kind');
    return;
  }
  const name = folder ? files[0].webkitRelativePath?.split('/')[0] : files[0].name;
  if (!name) return error(tr('请选择文件夹，或用命令行打开目录。', 'Choose a folder or open the directory from the command line.'));
  if (folder && /^(\.ssh|\.aws|\.kube|\.docker|\.azure|\.gnupg|\.?credentials|\.?secrets?)$/i.test(name)) return error('credential directories cannot be imported');
  const set = { name, folder, paths: [], files: [], skipped: 0 };
  let bytes = 0;
  for (const file of files) {
    const path = folder ? file.webkitRelativePath.slice(name.length + 1) : name;
    if (!path || (folder && !file.webkitRelativePath.startsWith(name + '/'))) return error('invalid or duplicate source path');
    // Leave bulky generated trees and common private files out of the
    // loopback upload. The server enforces its own full path policy.
    if (folder && /(^|\/)(\.git|\.hg|\.svn|node_modules|vendor|\.?venv|dist|build|target|\.cache|\.next|__pycache__|\.env(?:\.[^/]*)?|\.ssh|\.aws|\.kube|\.gnupg)(\/|$)|\.(exe|dll|so|obj|pdb|lib|zip|tar|gz|7z|rar|bin|png|jpe?g|gif|webp|mp[34]|wav|mov|webm|woff2?)$/i.test(path)) {
      set.skipped++;
      continue;
    }
    bytes += file.size;
    if (bytes > 32 * 1024 * 1024 || set.files.length >= 10000) return error(tooLarge);
    set.paths.push(path);
    set.files.push(file);
  }
  sets[index] = set;
  draw();
  return true;
}

function upload() {
  const data = new FormData();
  const active = sets.slice(0, comparing.checked ? 2 : 1);
  data.append('manifest', JSON.stringify(active.map(({ name, folder, paths, skipped }) => ({ name, folder, paths, skipped }))));
  for (const set of active) for (const file of set.files) data.append('data', file, 'content');
  return data;
}

function cancel() {
  pending?.abort();
  pending = null;
  sets = [];
  link.value = '';
  if (dialog.open) dialog.close();
  draw();
}

export function setupSources(allowed) {
  const show = () => {
    if (!allowed()) {
      toast(tr('请先保存或关闭当前编辑。', 'Save or close the editor first.'));
      return false;
    }
    if (!$('home').hidden || dialog.open) return true;
    dialog.showModal();
    choose('file');
    return true;
  };
  $('open-source').onclick = show;
  $('return-source').onclick = async () => {
    if (!allowed()) return;
    try {
      await post('close', {});
      switchSource();
    } catch (e) { toast(e.message); }
  };
  $('cancel-source').onclick = cancel;
  dialog.oncancel = event => {
    event.preventDefault();
    cancel();
  };
  $('source-tabs').onclick = e => {
    const next = e.target.closest('button')?.dataset.kind;
    if (next && next !== kind) choose(next);
  };
  link.oninput = () => { error(); draw(); };
  link.onkeydown = e => { if (e.key === 'Enter' && !e.isComposing) run.click(); };
  comparing.onchange = () => { sets.length = Math.min(1, sets.length); error(); draw(); };
  for (const name of ['file', 'folder']) {
    const picker = $('source-' + name);
    picker.onchange = () => {
      if (picker.files.length) select(picker.files, slot);
      picker.value = '';
    };
  }
  choices.forEach((button, index) => {
    button.onclick = () => {
      slot = index;
      $('source-' + kind).click();
    };
  });
  document.addEventListener('dragover', e => {
    if (e.dataTransfer.types.includes('Files')) e.preventDefault();
  });
  document.addEventListener('drop', e => {
    if (!e.dataTransfer.types.includes('Files')) return;
    e.preventDefault();
    if (pending || $('help').open || !show()) return;
    if (kind !== 'file') choose('file');
    const files = e.dataTransfer.files;
    if ([...e.dataTransfer.items].some(item => item.webkitGetAsEntry?.()?.isDirectory)) {
      choose('folder');
      return error(tr('请点击上方按钮选择文件夹。', 'Use the folder picker above to open a directory.'));
    }
    if (files.length === 2) {
      comparing.checked = true;
      sets = [];
      if (select([files[0]], 0)) select([files[1]], 1);
    } else {
      select(files, comparing.checked && choices[1].contains(e.target) ? 1 : 0);
    }
  });
  run.onclick = async () => {
    if (pending || !allowed()) return;
    error();
    const task = new AbortController();
    pending = task;
    draw();
    try {
      const id = await openSource(kind === 'pr' ? link.value.trim() : upload(), task.signal);
      if (task.signal.aborted) return;
      switchSource(id);
    } catch (e) {
      if (!task.signal.aborted) error(e.message);
    } finally {
      if (pending === task) {
        pending = null;
        draw();
      }
    }
  };
  draw();
}
