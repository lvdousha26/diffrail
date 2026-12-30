import { $, element, language, t, toast } from './ui.mjs';
import { fileRequest, post } from './api.mjs';
import { SummaryTree } from './summary-tree.mjs';
import { fileCount, sourcePage, topics, tr } from './summary-view.mjs';

const panel = $('summary');
const content = $('ai-content');
const scope = $('ai-scope');
const key = $('ai-key');
const base = $('ai-base');
const model = $('ai-model');

const usage = { calls: 0, total: 0, prompt: 0, completion: 0, unknown: 0, interrupted: 0 };

function pressed(id, value) {
  $(id).setAttribute('aria-pressed', value);
}

function notice(message = '') {
  $('ai-notice').textContent = message;
  $('ai-notice').hidden = !message;
}

function matches(selection, snapshot, mode) {
  if (!selection || !snapshot || selection.mode !== mode) return false;
  if (!selection.path) return selection.tag === snapshot.tag;
  return snapshot.files.some(f => f.path === selection.path && f.revision === selection.revision);
}

function showUsage() {
  const { calls, total, prompt, completion, unknown, interrupted } = usage;
  const pieces = [tr(`${calls} 次请求`, `${calls} request${calls === 1 ? '' : 's'}`)];
  if (!unknown || total) pieces.push(total.toLocaleString(language) + ' tokens');
  if (unknown) pieces.push(tr(`${unknown} 次用量未知`, `${unknown} unreported`));
  if (interrupted) pieces.push(tr(`${interrupted} 次中断`, `${interrupted} interrupted`));
  $('ai-usage').textContent = pieces.join(' · ');
  $('ai-usage').title = tr(`本页已报告用量，输入 ${prompt}，输出 ${completion}。中断的请求仍可能计费。`,
    `Reported in this tab, ${prompt} input and ${completion} output tokens. Interrupted requests may still be billed.`);
}

export class Summary {
  page = 'setup';
  currentFile = false;
  prefetch = false;

  constructor(state, select, fit, related) {
    this.state = state;
    this.select = select;
    this.fit = fit;
    this.related = related;
    model.placeholder = tr('填写服务商提供的模型名称', 'Model name from your provider');
    $('ai-toggle').onclick = () => panel.hidden ? this.open() : this.close();
    $('ai-close').onclick = () => this.close();
    $('ai-settings').onclick = () => {
      $('options').hidePopover();
      this.open(true);
    };
    $('ai-config').onclick = () => this.setup();
    $('ai-back').onclick = () => this.back();
    $('ai-all').onclick = () => this.choose(false);
    $('ai-current').onclick = () => this.choose(true);
    $('ai-demand').onclick = () => this.mode(false);
    $('ai-prefetch').onclick = () => this.mode(true);
    $('ai-generate').onclick = () => this.start();
    $('ai-stop').onclick = () => this.tree?.stop();
    $('ai-forget').onclick = () => this.forget();
    $('ai-prefetch').title = tr('预取当前层下的子主题，最多多发 4 次请求', 'Up to 4 extra requests for the next level');
    window.addEventListener('pagehide', () => {
      key.value = '';
      this.cancel();
      if (this.session) this.forget();
    });
    this.mode(false);
    this.lock(false);
  }

  open(settings = false) {
    panel.hidden = false;
    $('ai-toggle').setAttribute('aria-expanded', 'true');
    this.fit();
    if (settings || !this.tree && this.page !== 'source') this.setup();
    else this.display(this.page);
  }

  close() {
    if (panel.hidden) return;
    this.cancel();
    this.related();
    key.value = '';
    panel.hidden = true;
    panel.classList.remove('wide');
    $('ai-toggle').setAttribute('aria-expanded', 'false');
    if (this.page === 'source') {
      this.page = this.tree ? 'tree' : 'setup';
      content.replaceChildren();
    }
    this.fit();
    $('ai-toggle').focus();
  }

  cancel() {
    if (this.starting) {
      // A replacement may already have revoked the previous credential.
      // Discard both handles rather than display an expired configuration.
      if (this.session) post('ai/forget', { session: this.session }).catch(() => {});
      this.session = this.tree = this.selection = this.last = null;
      this.freeze(null);
      this.lock(false);
    }
    this.reading?.abort();
    this.reading = null;
    this.local = null;
    if (this.tree?.job) this.tree.stop();
  }

  freeze(ticket) {
    this.starting = ticket;
    $('ai-setup').inert = $('ai-controls').inert = $('ai-back').disabled = !!ticket;
    this.choose(this.currentFile);
  }

  lock(locked) {
    base.readOnly = model.readOnly = key.disabled = locked;
    key.placeholder = locked ? tr('已在本机会话中配置', 'Configured for this session') :
      tr('本机接口可留空', 'Optional for local servers');
    $('ai-forget').hidden = !locked;
  }

  async forget() {
    const session = this.session;
    this.cancel();
    this.session = this.tree = this.selection = this.last = null;
    key.value = '';
    this.lock(false);
    this.setup();
    if (!session) return;
    try {
      await post('ai/forget', { session });
    } catch (e) {
      if (e.status !== 410) notice(tr('无法确认已清除。关闭 Diffrail 进程可结束会话。', 'Could not confirm removal. Quit Diffrail to end the session.'));
    }
  }

  choose(current) {
    this.currentFile = current;
    pressed('ai-all', !current);
    pressed('ai-current', current);
    const { active, snapshot, mode } = this.state();
    const comparison = { all: 'HEAD', staged: t('Staged'), unstaged: t('Unstaged') }[mode];
    $('ai-selected').textContent = current ? active?.path || '—' : comparison + ' · ' + fileCount(snapshot?.files.length || 0);
    $('ai-current').disabled = !active;
    $('ai-generate').disabled = !!this.starting || !snapshot?.files.length || current && !active;
  }

  mode(enabled) {
    this.prefetch = enabled;
    pressed('ai-demand', !enabled);
    pressed('ai-prefetch', enabled);
    $('ai-cost').textContent = enabled ?
      tr('每层最多多发 4 次请求，打开子主题更快。', 'Up to 4 extra requests per level for faster navigation.') :
      tr('先请求一次，展开新主题时再计费。', 'One initial request. Opening a new topic may incur another charge.');
    if (this.page === 'tree') this.tree?.mode(enabled);
  }

  setup(message = '') {
    this.cancel();
    this.display('setup');
    this.choose(this.currentFile);
    notice(message);
  }

  update() {
    const { snapshot, mode } = this.state();
    if (this.starting && !matches(this.starting, snapshot, mode)) this.cancel();
    if (this.selection && !matches(this.selection, snapshot, mode)) {
      if (this.local) this.tree = this.selection = this.last = null;
      else this.invalidate({ status: 409 });
    }
    if (this.local && !matches(this.local, snapshot, mode)) this.localChanged();
    if (this.page === 'setup' && !this.starting) this.choose(this.currentFile);
  }

  localChanged() {
    this.close();
    toast(t('The file changed. Refresh and try again.'));
  }

  leaveSource() {
    if (this.page === 'source') this.back();
    if (this.starting && this.currentFile) this.cancel();
  }

  invalidate(e) {
    this.cancel();
    this.tree = this.selection = this.last = null;
    if (e.status === 410) {
      this.session = null;
      this.lock(false);
    }
    this.setup(e.status === 410 ? t('AI session expired') :
      tr('改动已更新。重新生成后才能继续查看摘要。', 'Changes updated. Generate a new summary to continue.'));
  }

  async start() {
    const { active, snapshot, mode } = this.state();
    if (this.starting || !snapshot || this.currentFile && !active) return;
    const path = this.currentFile ? active.path : '';
    if (!this.session && !model.value.trim()) {
      notice(t('invalid AI model'));
      model.focus();
      return;
    }
    const credentials = this.session ? { session: this.session } :
      { baseUrl: base.value.trim(), model: model.value.trim(), key: key.value.trim() };
    const ticket = { mode, path, tag: snapshot.tag, revision: active?.revision };
    this.freeze(ticket);
    notice();
    try {
      // Creating the local session is separate from spending the first request.
      const info = await post('ai/start', { ...credentials, mode, path, lang: language, tag: ticket.tag });
      if (this.starting !== ticket) {
        post('ai/forget', { session: info.session }).catch(() => {});
        return;
      }
      this.session = info.session;
      this.selection = ticket;
      this.freeze(null);
      key.value = '';
      base.value = base.value.trim();
      model.value = model.value.trim();
      this.lock(true);
      this.counts = info;
      this.tree = new SummaryTree(
        (node, signal) => post('ai/summarize', { session: info.session, node }, signal),
        () => this.render(), usage, e => this.invalidate(e));
      this.tree.prefetch = this.prefetch;
      this.display('tree');
      this.tree.resume();
    } catch (e) {
      if (this.starting !== ticket) return;
      if (e.status === 409 || e.status === 410) this.invalidate(e);
      else notice(e.message);
    } finally {
      if (this.starting === ticket) this.freeze(null);
    }
  }

  back() {
    if (this.page === 'tree') this.tree.back();
    else if (this.tree) {
      this.cancel();
      this.tree.prefetch = this.prefetch;
      this.display('tree');
    } else this.close();
  }

  display(page) {
    this.related();
    this.page = page;
    $('ai-setup').hidden = page !== 'setup';
    $('ai-controls').hidden = page === 'source';
    $('ai-config').hidden = page === 'setup';
    $('ai-back').hidden = page === 'tree' ? this.tree.trail.length <= 1 : !this.tree;
    $('ai-title').textContent = t(page === 'source' ? 'Changed lines' : page === 'setup' ? 'AI settings' : 'AI summary');
    $('ai-footer').hidden = page === 'source' && !this.tree;
    panel.classList.remove('wide');
    content.hidden = page === 'setup';
    scope.textContent = tr('生成方式', 'Loading');
    scope.title = '';
    $('ai-scroll').scrollTop = 0;
    if (page === 'tree') this.render();
    else {
      content.replaceChildren();
      $('ai-stop').hidden = true;
      showUsage();
    }
  }

  render() {
    if (this.page !== 'tree' || !this.tree) return;
    const { current, trail, job, background } = this.tree;
    $('ai-back').hidden = trail.length <= 1;
    $('ai-stop').hidden = !job;
    // In a single-file scope every group refers to a different span of the same path.
    const files = this.counts.files > 1 && trail[0].groups ?
      trail[0].groups.reduce((sum, g) => sum + g.files, 0) : this.counts.files;
    const label = this.selection.path || fileCount(files);
    const skipped = this.counts.skipped + this.counts.files - files;
    scope.textContent = trail.length === 1 ? label : tr(`第 ${trail.length} 层`, `Level ${trail.length}`);
    scope.title = [label, ...trail.slice(1).map(n => n.title)].join(' / ');
    showUsage();
    const next = document.createDocumentFragment();
    if (current.title) {
      const parent = element('div', 'topic-parent');
      parent.append(element('b', '', current.title), element('span', 'impact', current.impact));
      next.append(parent);
    }
    if (current.groups) {
      next.append(topics(this.tree, node => this.source(node, Math.max(0, node.paths?.indexOf(node.path) ?? 0)), this.related));
      if (skipped && trail.length === 1) {
        next.append(element('p', 'ai-status', tr(`已跳过 ${skipped} 个敏感或非文本文件`,
          `Skipped ${skipped} sensitive or non-text files`)));
      }
      if (background) next.append(element('p', 'ai-status', tr('正在预取下一层…', 'Prefetching the next level…')));
    } else if (job) {
      next.append(element('p', 'ai-status', tr('正在整理改动…', 'Reading changes…')));
    } else {
      const restart = element('button', 'bordered', tr('重新请求', 'Try again'));
      restart.onclick = () => this.tree.resume();
      next.append(element('p', 'ai-status', current.error || tr('已停止生成', 'Stopped')), restart);
    }
    const focused = content.contains(document.activeElement) && [...content.querySelectorAll('button')].indexOf(document.activeElement);
    this.related();
    content.replaceChildren(next);
    if (current !== this.last || !current.groups) $('ai-scroll').scrollTop = 0;
    else if (focused !== false) content.querySelectorAll('button')[focused]?.focus({ preventScroll: true });
    this.last = current;
  }

  async source(node, file = 0, page = 0, localFile = null) {
    const { active, snapshot, mode } = this.state();
    if (!snapshot || !node && !active) return;
    this.cancel();
    if (panel.hidden) this.open();
    if (!node) {
      localFile ??= active;
      this.local = { path: localFile.path, revision: localFile.revision, mode };
    }
    if (this.page !== 'source') this.display('source');
    const request = this.reading = new AbortController();
    const { signal } = request;
    const go = (f, p) => this.source(node, f, p, localFile);
    content.replaceChildren(element('p', 'ai-status', t('Loading changes…')));
    try {
      const data = node ? await post('ai/source', { session: this.session, node: node.id, file, page }, signal) :
        await fileRequest('lines', localFile, mode, { page }, signal);
      if (signal.aborted) return;
      const wide = await this.select(data.path, data.lines[0]);
      if (signal.aborted) return;
      panel.classList.toggle('wide', !!wide);
      content.replaceChildren(sourcePage(data, file, page, go));
      $('ai-scroll').scrollTop = 0;
    } catch (e) {
      if (signal.aborted) return;
      if (!node && e.status === 409) return this.localChanged();
      if (e.status === 409 || e.status === 410) return this.invalidate(e);
      content.replaceChildren(element('p', 'ai-status', e.message));
    } finally {
      if (this.reading === request) this.reading = null;
    }
  }
}
