import { $, element, icon } from './ui.mjs';
import { fileCount, tr } from './summary-view.mjs';

const panel = $('commits');
const details = element('details');
const toggle = element('summary');
const title = element('span', 'commit-title');
const state = element('span', 'commit-state');
const list = element('div', 'commit-paths');
const dismiss = element('button', 'square');

title.setAttribute('aria-live', 'polite');
toggle.title = tr('查看完整路径', 'Show full paths');
list.tabIndex = 0;
toggle.append(icon('branch'), title, state, icon('down'));
details.append(toggle, list);
dismiss.title = tr('关闭提交提示', 'Dismiss commit notice');
dismiss.setAttribute('aria-label', dismiss.title);
dismiss.append(icon('close'));
dismiss.onclick = hide;
panel.append(details, dismiss);

let seen, paths;

function hide() {
  panel.hidden = true;
  details.open = false;
  paths = null;
  list.replaceChildren();
}

// A text block per group keeps large commits out of the DOM as individual
// rows. Quote names containing line breaks to keep one path per line.
function group(label, files) {
  if (!files.length) return;
  const names = files.map(path => /[\r\n]/.test(path) ? JSON.stringify(path) : path);
  const column = element('div');
  column.append(element('b', '', label), element('code', '', names.join('\n')));
  list.append(column);
}

// Track the last HEAD this tab saw, separately from an open editor's frozen
// snapshot. A fresh tab or a different comparison has no prior observation.
export function updateCommits(next, mode) {
  const prior = seen;
  seen = next && { head: next.head, branch: next.branch, tag: next.tag, mode };
  if (!next || !prior || prior.mode !== mode || prior.branch !== next.branch) return hide();
  if (prior.tag === next.tag) return;
  if (prior.head !== next.head) {
    hide();
    if (prior.head !== (next.previous ?? '') || !next.committed?.length) return;
    paths = next.committed;
    panel.hidden = false;
    const subject = paths.length === 1 ? paths[0] : fileCount(paths.length);
    title.textContent = tr('新提交涉及 ', 'New commit activity in ') + subject;
  }
  if (!paths) return;
  const dirty = new Set();
  for (const file of next.files) {
    dirty.add(file.path);
    if (file.oldPath) dirty.add(file.oldPath);
  }
  const remaining = [], gone = [];
  for (const path of paths) (dirty.has(path) ? remaining : gone).push(path);
  const label = {
    all: tr('仍有本地改动', 'Local changes remain'),
    staged: tr('仍有暂存改动', 'Still staged'),
    unstaged: tr('仍有未暂存改动', 'Still unstaged'),
  }[mode];
  state.textContent = remaining.length && paths.length > 1 ?
    tr(`${remaining.length} 个仍有改动`, `${remaining.length} still in this diff`) :
    remaining.length ? label : '';
  const top = list.scrollTop;
  list.replaceChildren();
  group(label, remaining);
  group(tr('已移出当前差异', 'No longer in this diff'), gone);
  list.scrollTop = top;
}
