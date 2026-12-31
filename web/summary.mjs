import { $, element, language, readPref, remember, t, toast } from './ui.mjs';
import { fileRequest, post } from './api.mjs';
import { ModelProfile } from './profile.mjs';
import { SummaryTree } from './summary-tree.mjs';
import { FullReview } from './full.mjs';
import { TopicQuestions } from './ask.mjs';
import { ReviewRisks } from './risks.mjs';
import { renderOutline } from './startup-outline.mjs';
import { blockPages, fileCount, pointSource, sourcePage, topicProgress, topics, tr } from './summary-view.mjs';

const panel = $('summary');
const content = $('ai-content');
const scope = $('ai-scope');
const persist = $('ai-persist');
const methods = ['quick', 'smart', 'full'];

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

function revisions(snapshot, path) {
  return new Map(snapshot.files.filter(f => !path || f.path === path).map(f => [f.path, f.revision]));
}

function affected(selection, snapshot) {
  const now = revisions(snapshot, selection.path);
  const before = selection.revisions;
  return new Set([...before.keys(), ...now.keys()].filter(path => before.get(path) !== now.get(path)));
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
  prefetch = readPref('prefetch', 'yes') === 'yes';

  constructor(state, select, fit, related, refresh) {
    this.state = state;
    this.select = select;
    this.fit = fit;
    this.related = related;
    const openSource = (node, ref) => this.openReference(node, ref);
    this.questions = new TopicQuestions({ session: () => this.session, openSource, refresh, invalidate: e => this.invalidate(e) });
    this.risks = new ReviewRisks(openSource, e => this.invalidate(e));
    this.profile = new ModelProfile(() => this.forget(), notice);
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
    for (const [id, enabled] of [['ai-demand', false], ['ai-prefetch', true]]) {
      $(id).onclick = () => {
        remember('prefetch', enabled ? 'yes' : 'no');
        this.mode(enabled);
      };
    }
    // A slow cache read cannot replace a form the user has started editing.
    for (const event of ['input', 'click']) $('ai-setup').addEventListener(event, () => this.cancelRestore(), true);
    for (const name of methods) $('ai-' + name).onclick = () => this.method(name);
    $('ai-generate').onclick = () => this.start();
    $('ai-stop').onclick = () => {
      this.auto(false);
      if (this.page === 'full') this.full.stop();
      else this.tree?.stop();
    };
    $('ai-update').onclick = () => this.start(true);
    $('ai-auto-update').onchange = e => {
      const warn = tr('自动更新会把后续改动发送给当前模型服务，可能产生费用。仅在此面板打开时运行。是否开启？',
        'Send subsequent changes to this provider while this panel is open? Additional charges may apply.');
      this.auto(e.target.checked && confirm(warn));
    };
    $('ai-forget').onclick = () => this.forget(true);
    $('ai-clear-cache').onclick = () => this.clearCache();
    $('ai-prefetch').title = tr('一次生成前两层。继续下钻时按层预取。', 'Generate two levels together. Prefetch one level as you drill down.');
    window.addEventListener('pagehide', () => {
      this.profile.clearKey();
      this.cancel();
      if (this.session) this.forget();
    });
    document.addEventListener('visibilitychange', () => {
      if (document.hidden && this.autoRunning) {
        this.full?.stop();
        this.tree?.stop();
      }
      if (this.automatic) this.auto(true);
    });
    this.method('quick');
    this.lock(false);
  }

  showPanel() {
    panel.hidden = false;
    $('ai-toggle').setAttribute('aria-expanded', 'true');
    this.fit();
  }

  open(settings = false, restore = false) {
    this.showPanel();
    if (settings || !this.tree && this.page !== 'source') this.setup('', restore);
    else this.display(this.page);
    if (this.automatic) this.auto(true);
  }

  close(editing = false) {
    if (panel.hidden) return;
    this.cancel();
    if (!editing) this.auto(false);
    this.related();
    this.profile.clearKey();
    panel.hidden = true;
    this.risks.pause();
    this.onRendered?.();
    panel.classList.remove('wide');
    $('ai-toggle').setAttribute('aria-expanded', 'false');
    if (this.page === 'source') {
      this.page = this.overview();
      content.replaceChildren();
    }
    this.fit();
    $('ai-toggle').focus();
  }

  cancel() {
    this.cancelRestore();
    this.endOutline();
    this.closePDF?.();
    clearTimeout(this.autoTimer);
    this.questions.pause();
    this.risks.pause();
    // Only the current job can account for an interrupted batch. Never
    // transfer a budget with unknown charges to an automatic replacement.
    if (this.full?.request && this.full.paying && this.full.limit) this.auto(false);
    this.full?.stop();
    if (this.starting) {
      // A replacement may already have revoked the previous credential.
      // Discard both handles rather than display an expired configuration.
      if (this.session) post('ai/forget', { session: this.session }).catch(() => {});
      this.session = this.tree = this.full = this.selection = this.last = null;
      this.questions.reset();
      this.changed = null;
      this.freeze(null);
      this.lock(false);
      this.auto(false);
      this.display('setup');
      this.method();
    }
    this.reading?.abort();
    this.reading = null;
    this.local = null;
    if (this.tree?.job) this.tree.stop();
  }

  freeze(ticket) {
    this.starting = ticket;
    $('ai-setup').inert = $('ai-loading').inert = $('ai-controls').inert = $('ai-back').disabled = !!ticket;
    $('ai-content').inert = $('ai-trail').inert = $('ai-config').disabled = !!ticket;
    $('review-risks').inert = !!ticket;
    this.choose(this.currentFile);
  }

  lock(locked, savedId) {
    this.profile.lock(locked, savedId);
    persist.disabled = locked;
    $('ai-forget').hidden = !locked;
    if (this.profile.data?.savedId) {
      $('ai-forget').textContent = persist.checked ?
        tr('结束会话并清除当前缓存', 'End session & clear source cache') : tr('结束会话', 'End session');
    } else {
      $('ai-forget').textContent = persist.checked ?
        tr('清除密钥与当前缓存', 'Clear key & source cache') : t('Clear key');
    }
  }

  async clearCache() {
    if (!confirm(tr('清除本机所有 Diffrail 主题缓存并结束当前模型会话？', 'Clear all Diffrail topics on this device and end the current model session?'))) return;
    const setup = $('ai-setup');
    setup.inert = true;
    try {
      if (this.session) await this.forget();
      await post('ai/cache/clear', { all: true });
      persist.checked = false;
      notice(tr('磁盘缓存已清除。', 'Disk cache cleared.'));
    } catch {
      notice(tr('无法确认磁盘缓存已清除，请检查缓存目录权限。', 'Could not clear the disk cache. Check directory permissions.'));
    } finally {
      setup.inert = false;
    }
  }

  async forget(explicit = false) {
    const session = this.session;
    const purge = explicit && persist.checked;
    this.cancel();
    this.questions.reset();
    this.session = this.tree = this.full = this.selection = this.last = null;
    this.auto(false);
    this.lock(false);
    this.setup();
    if (!session) return;
    try {
      await post('ai/forget', { session, purge });
    } catch (e) {
      if (purge) notice(tr('无法确认当前缓存已清除。可使用「清除磁盘缓存」。', 'Could not confirm removal. Use Clear disk cache to retry.'));
      else if (e.status !== 410) notice(tr('无法确认已清除。关闭 Diffrail 进程可结束会话。', 'Could not confirm removal. Quit Diffrail to end the session.'));
    }
  }

  choose(current) {
    const single = this.kind === 'document';
    if (single) current = true;
    this.currentFile = current;
    $('ai-all').parentElement.hidden = single;
    $('ai-all').textContent = this.reader ? tr('整个项目', 'Entire project') : t('All changes');
    pressed('ai-all', !current);
    pressed('ai-current', current);
    const { active, snapshot, mode } = this.state();
    const comparison = this.kind ? snapshot?.name : { all: 'HEAD', staged: t('Staged'), unstaged: t('Unstaged') }[mode];
    $('ai-selected').textContent = current ? active?.path || '—' :
      [comparison, fileCount(snapshot?.files.length || 0)].filter(Boolean).join(' · ');
    $('ai-current').disabled = !active;
    $('ai-generate').disabled = !!this.starting || !snapshot?.files.length || current && !active;
  }

  method(name = this.reviewMethod) {
    this.reviewMethod = name;
    const estimate = name !== 'quick';
    for (const key of methods) pressed('ai-' + key, name === key);
    $('ai-context').closest('label').hidden = name !== 'smart';
    $('ai-controls').hidden = estimate;
    $('ai-generate').textContent = t(estimate ? 'Estimate usage' : 'Generate summary');
    if (this.reader) {
      $('ai-disclosure').textContent = estimate ?
        tr('先在本机估算。确认后将发送文件名和全部可读内容，请先检查敏感信息。',
          'The estimate is local. Starting sends filenames and all readable content. Check for secrets first.') :
        tr('生成时将把文件名和抽样内容发到上方接口，请先检查敏感信息。',
          'Generating sends filenames and selected excerpts to this provider. Check for secrets first.');
      if (this.paper) {
        if (!estimate) $('ai-disclosure').textContent += tr('抽样可能遗漏关键证据。', ' Sampling may miss key evidence.');
        if (!$('pdf-open').hidden) $('ai-disclosure').textContent += tr('仅在原页确认读图后发送裁图。', ' A crop is sent only after confirmation in the PDF viewer.');
      }
    } else {
      $('ai-disclosure').textContent = estimate ?
        tr('估算在本机完成。确认后将发送所选文件名和全部可读改动，请先检查敏感信息。',
          'The estimate is local. Starting sends filenames and all eligible changes. Check for secrets first.') :
        t('Generating sends filenames and change excerpts to this provider. Check for secrets first.');
    }
    this.mode(this.prefetch);
  }

  mode(enabled) {
    this.prefetch = enabled;
    pressed('ai-demand', !enabled);
    pressed('ai-prefetch', enabled);
    $('ai-cost').textContent = this.reviewMethod === 'smart' ?
      tr('能一次读完就先生成概览，展开时再补充细节。内容过多时分批总结。',
        'Get an overview in one request, then expand topics on demand. Larger inputs run in batches.') :
      this.reviewMethod === 'full' ?
      tr('内容较少时一次建树，较多时最多 3 批并发，再合并摘要。', 'One request for small reviews. Larger reviews run up to 3 batches at once, then merge summaries.') : enabled ?
      tr('一次生成主题和子主题。继续展开时每层最多额外请求 4 次。', 'One request for topics and subtopics. Drilling down adds up to four requests per level.') :
      tr('先请求一次，展开新主题时再计费。', 'One initial request. Opening a new topic may incur another charge.');
    if (this.page === 'tree' && !this.full && !this.changed?.size) this.tree?.mode(enabled);
  }

  setup(message = '', restore = false) {
    this.cancel();
    this.auto(false);
    this.display('setup');
    this.method();
    this.choose(this.currentFile);
    notice(message);
    const loaded = this.profile.load();
    if (restore) {
      if (this.state().snapshot?.startup) this.showOutline();
      this.restoreTopics(loaded);
    }
  }

  showOutline() {
    const { snapshot, active } = this.state();
    if (!active || !snapshot) return;
    this.clearOutline?.();
    const box = $('startup-outline');
    box.hidden = false;
    if (this.page === 'setup') {
      $('ai-setup').hidden = true;
      $('ai-config').hidden = false;
      $('ai-title').textContent = tr('正在准备主题…', 'Preparing topics…');
    }
    this.clearOutline = renderOutline(box, snapshot, active, this.select);
    this.outlineFile = active;
  }

  endOutline() {
    if (!this.clearOutline) return;
    this.clearOutline();
    this.clearOutline = this.outlineFile = null;
    $('startup-outline').hidden = true;
    if (this.page === 'setup') {
      $('ai-setup').hidden = false;
      $('ai-config').hidden = true;
      $('ai-title').textContent = t('AI settings');
    }
  }

  cancelRestore() {
    if (!this.restoring) return;
    this.restoring.abort();
    this.restoring = null;
    $('ai-setup').removeAttribute('aria-busy');
  }

  async loadPaper() {
    if (this.paperView) return;
    try {
      this.paperView = await import('./paper.mjs' + (this.paperRetry ? '?retry=1' : ''));
    } catch {
      this.paperRetry = true;
      throw new Error(tr('论文视图加载失败，请重试。', 'Could not load the paper view. Try again.'));
    }
  }

  async restoreTopics(loaded) {
    const { active, snapshot, mode } = this.state();
    const controller = this.restoring = new AbortController();
    const { signal } = controller;
    // Exploring another file in the outline doesn't change a project review.
    const current = () => !signal.aborted && this.state().snapshot === snapshot &&
      (this.state().active === active || this.profile.data?.autoOpen && this.kind !== 'document') &&
      !panel.hidden && !this.starting && !this.session;
    let info;
    try {
      await loaded;
      const { savedId, baseUrl, model, autoOpen } = this.profile.data || {};
      if (!current() || !savedId || !this.profile.useSaved || this.profile.edited) return;
      $('ai-setup').setAttribute('aria-busy', 'true');
      // A saved key alone never authorizes a request. Restore is strictly
      // local. Only a confirmed miss may start the opted-in quick review.
      const readingMode = this.paper;
      info = await post('ai/restore', {
        mode, path: autoOpen && this.kind !== 'document' ? '' : active.path,
        tag: snapshot.tag, lang: language, savedId, baseUrl, model, paper: readingMode, twoLevels: !!autoOpen,
      }, signal);
      if (!current() || document.querySelector('dialog[open]')) return;
      if (!info.cached) {
        if (info.cached === false && autoOpen && this.profile.matchesSaved && !document.hidden) {
          this.choose(false);
          this.method('quick');
          this.profile.cacheByDefault(true);
          await this.start(false, false, true);
        }
        return;
      }
      if (readingMode !== undefined && info.paper !== readingMode) return;
      const { path = '', full, smart, paper, contextTokens } = info;
      if (paper) await this.loadPaper();
      if (!current()) return;
      const review = { full, smart, paper, contextTokens };
      if (smart) $('ai-context').value = String(contextTokens);
      this.method(smart ? 'smart' : full ? 'full' : 'quick');
      this.choose(!!path);
      this.profile.cacheByDefault(true);
      this.selection = { mode, tag: snapshot.tag, path, review, revision: path && active.revision, revisions: revisions(snapshot, path) };
      this.session = info.session;
      this.lock(true, savedId);
      this.counts = info;
      this.attachTree(info, full);
      this.tree.current.groups = info.groups;
      this.tree.local = !!full && info.progress.strategy !== 'direct';
      this.tree.restored = !this.tree.local;
      if (full) {
        this.full.stage = 'done';
        this.full.planned = true;
        // A free restore doesn't grant approval for a paid batch upgrade.
        if (smart) this.full.approvedStrategy = 'direct';
        this.full.progress = { ...info.progress, groups: info.groups };
      }
      this.endOutline();
      this.display('tree');
    } catch (e) {
      if (current() && e.status !== 409) this.profile.report(e);
    } finally {
      if (info?.session && info.session !== this.session) post('ai/forget', { session: info.session }).catch(() => {});
      if (this.restoring === controller) {
        this.cancelRestore();
        this.endOutline();
      }
    }
  }

  attachTree(info, full) {
    this.tree = new SummaryTree(
      (node, signal, page, cacheOnly) => post('ai/summarize', { session: info.session, node, page, cacheOnly }, signal),
      () => this.render(), usage, e => this.invalidate(e));
    this.tree.prefetch = !full && this.prefetch;
    this.tree.local = full;
    if (full) this.full = new FullReview(info, usage, () => this.fullProgress(), e => this.invalidate(e));
  }

  update() {
    const { snapshot, mode } = this.state();
    if (this.clearOutline && this.state().active !== this.outlineFile) this.showOutline();
    // Explicit false keeps ordinary documents out of the paper cache.
    const paper = snapshot?.kind === 'document' ? !!snapshot.paper : undefined;
    if (this.kind !== snapshot?.kind || this.paper !== paper) {
      this.kind = snapshot?.kind;
      this.paper = paper;
      this.reader = this.kind === 'project' || this.kind === 'document';
      if (this.kind) this.auto(false);
      $('ai-trail').setAttribute('aria-label', this.reader ? tr('阅读路径', 'Reading path') : t('Review history'));
      if (this.page === 'setup') this.method();
    }
    if (this.starting && !matches(this.starting, snapshot, mode)) this.cancel();
    if (this.selection && (!snapshot || this.selection.observed !== snapshot.tag) &&
      (this.changed?.size || !matches(this.selection, snapshot, mode))) {
      if (this.local) this.tree = this.full = this.selection = this.last = null;
      else if (!snapshot || this.selection.mode !== mode || this.kind) this.invalidate({ status: 409 });
      else this.markChanges(snapshot);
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
    this.questions.reset(true);
    this.tree = this.full = this.selection = this.last = null;
    if (e.status === 410) {
      this.session = null;
      this.profile.expired();
      this.lock(false);
    }
    this.setup(e.status === 410 ? t('AI session expired') :
      tr('内容已更新，请重新生成摘要。', 'Content updated. Generate a new summary to continue.'));
  }

  async start(update = false, automatic = false, startup = false) {
    this.cancelRestore();
    const { active, snapshot, mode } = this.state();
    if (this.starting || !snapshot || update && (!this.selection || this.kind) || !update && this.currentFile && !active) return;
    const path = update ? this.selection.path : this.currentFile ? active.path : '';
    // Updates belong to the original selection, even after a trip to settings.
    const review = update ? this.selection.review : this.reviewMethod === 'smart' ?
      { full: true, smart: true, contextTokens: Number($('ai-context').value) } :
      { full: this.reviewMethod === 'full' };
    if (this.kind === 'document') review.paper = this.paper;
    const { full } = review;
    // A manual estimate starts a new approval cycle. A subsequent write
    // cannot silently run that plan or restart the previous token budget.
    if (full && !automatic) this.auto(false);
    const revision = path && snapshot.files.find(f => f.path === path)?.revision;
    if (path && !revision || !snapshot.files.length) return;
    clearTimeout(this.autoTimer);
    const credentials = this.session ? { session: this.session } : this.profile.credentials();
    if (!credentials) return;
    const twoLevels = !full && (startup || this.prefetch);
    const ticket = { mode, path, tag: snapshot.tag, revision, review, revisions: revisions(snapshot, path) };
    const previous = automatic ? this.full : null;
    this.closePDF?.();
    this.questions.pause();
    this.freeze(ticket);
    $('ai-update').disabled = true;
    notice();
    try {
      if (review.paper) {
        await this.loadPaper();
        if (this.starting !== ticket) return;
      }
      // Creating the local session is separate from spending the first request.
      const info = await post('ai/start', { ...credentials, mode, path, lang: language, tag: ticket.tag, ...review,
        persist: persist.checked, startup, twoLevels });
      if (this.starting !== ticket) {
        post('ai/forget', { session: info.session }).catch(() => {});
        return;
      }
      this.questions.reset(true);
      this.session = info.session;
      this.selection = ticket;
      this.changed = this.full = this.last = null;
      this.freeze(null);
      this.lock(true, credentials.savedId);
      if (automatic && !this.automatic || (automatic || startup) && (panel.hidden || document.hidden || document.querySelector('dialog[open]'))) {
        this.tree = this.selection = null;
        this.setup(tr('已取消自动更新。', 'Automatic update canceled.'));
        return;
      }
      this.counts = info;
      this.attachTree(info, full);
      this.tree.twoLevels = twoLevels;
      if (full) {
        if (previous?.limit) {
          const remaining = previous.limit - (previous.progress?.spent ?? 0);
          $('full-budget').value = Math.max(1, remaining);
          if (remaining <= 0) this.auto(false);
        }
        this.display('full');
        this.autoRunning = automatic && this.automatic;
        this.full.run(this.autoRunning, previous?.approvedStrategy);
        return;
      }
      this.display('tree');
      this.autoRunning = automatic || startup;
      this.tree.resume();
    } catch (e) {
      if (this.starting !== ticket) return;
      if (e.status === 409 || e.status === 410) this.invalidate(e);
      else if (update) {
        this.auto(false);
        $('ai-update').disabled = false;
        $('ai-delta').textContent = e.message;
      } else this.profile.report(e);
    } finally {
      if (this.starting === ticket) {
        this.freeze(null);
        this.endOutline();
      }
    }
  }

  back() {
    if (this.page === 'tree') this.tree.back();
    else if (this.tree) {
      this.cancel();
      this.tree.prefetch = !this.full && !this.changed?.size && this.prefetch;
      this.display(this.overview());
    } else this.close();
  }

  overview() {
    if (!this.tree) return 'setup';
    return this.full && this.full.stage !== 'done' ? 'full' : 'tree';
  }

  fullProgress() {
    if (this.page !== 'full' || !this.full) return;
    const { stage, progress, request } = this.full;
    if (this.full.planned) this.showRisks();
    if (!request) this.autoRunning = false;
    if (stage === 'paused' && this.full.paying && this.full.limit) this.auto(false);
    if (stage === 'done') {
      this.tree.local = progress.strategy !== 'direct';
      this.tree.current.groups = progress.groups;
      this.counts = progress;
      this.display('tree');
      return;
    }
    if (stage === 'budget' || stage === 'error' || stage === 'ready') this.auto(false);
    this.full.draw(false);
    $('ai-stop').hidden = !request;
    showUsage();
  }

  auto(enabled) {
    clearTimeout(this.autoTimer);
    enabled = enabled && !this.kind;
    this.automatic = $('ai-auto-update').checked = enabled;
    if (!enabled && this.autoRunning) {
      this.autoRunning = false;
      this.tree?.stop();
      this.full?.stop();
    }
    if (enabled && this.changed?.size && !panel.hidden && !document.hidden && !$('ai-update').disabled) {
      this.autoTimer = setTimeout(() => {
        if (this.automatic && !panel.hidden && !document.hidden) this.start(true, true);
      }, 3000);
    }
  }

  markChanges(snapshot) {
    const ticket = this.selection;
    ticket.observed = snapshot.tag;
    const changes = affected(ticket, snapshot);
    if (!changes.size && !this.changed?.size && this.tree?.trail[0].groups) return;
    this.cancel();
    this.changed = changes;
    this.tree.prefetch = !changes.size && !this.full && this.prefetch;
    if (this.page === 'setup') return;
    this.display(this.overview());
    this.auto(this.automatic);
  }

  showChanges() {
    const dirty = !this.kind && this.changed?.size && (this.page === 'tree' || this.page === 'full');
    $('ai-changes').hidden = !dirty;
    if (!dirty) return;
    const { snapshot } = this.state();
    const path = this.selection.path;
    const available = path ? snapshot.files.some(f => f.path === path) : snapshot.files.length > 0;
    $('ai-delta').textContent = available ?
      tr(`${this.changed.size} 个文件已变化`, `${fileCount(this.changed.size)} changed`) :
      tr('此范围已没有待审改动', 'No remaining changes in this scope');
    $('ai-delta').title = [...this.changed].join('\n');
    $('ai-update').disabled = !available || !!this.starting;
    if (!available) this.auto(false);
  }

  history() {
    const { trail } = this.tree;
    const bar = $('ai-trail');
    bar.hidden = trail.length <= 1;
    bar.replaceChildren();
    for (let i = 0; i < trail.length - 1; i++) {
      const link = element('button', '', trail[i].title || tr('全部主题', 'All topics'));
      link.title = link.textContent;
      link.onclick = () => this.tree.back(i);
      bar.append(link);
    }
  }

  showRisks() {
    if (panel.hidden || this.page === 'source' || this.page === 'setup') {
      this.risks.pause();
      return;
    }
    const ready = !this.reader && !this.changed?.size && (!this.full || this.full.planned);
    this.risks.sync(ready ? this.session : null);
  }

  display(page) {
    this.related();
    this.page = page;
    this.showRisks();
    $('ai-setup').hidden = page !== 'setup';
    $('ai-controls').hidden = page === 'source' || page === 'full';
    $('ai-loading').hidden = page === 'tree' && !!this.full;
    $('ai-trail').hidden = true;
    $('ai-auto').hidden = !!this.kind || page !== 'tree';
    $('full-panel').hidden = !this.full || page !== 'full' && page !== 'tree';
    this.showChanges();
    $('ai-config').hidden = page === 'setup';
    $('ai-back').hidden = page === 'full' || (page === 'tree' ? this.tree.trail.length <= 1 : !this.tree);
    $('ai-title').hidden = page === 'tree';
    const sourceTitle = this.reader ? 'Source' : 'Changed lines';
    const reviewTitle = this.selection?.review.smart ? 'Smart overview' : 'Every block';
    $('ai-title').textContent = t(page === 'source' ? sourceTitle : page === 'full' ? reviewTitle : 'AI settings');
    panel.setAttribute('aria-labelledby', page === 'tree' ? 'ai-scope' : 'ai-title');
    if (page === 'tree') {
      $('ai-title').after($('ai-controls'));
      $('ai-auto').before($('ai-loading'));
    } else {
      $('ai-controls').append($('ai-loading'));
      $('ai-cost').before($('ai-controls'));
    }
    $('ai-footer').hidden = page === 'source' && !this.tree;
    panel.classList.remove('wide');
    content.hidden = page === 'setup' || page === 'full';
    scope.textContent = tr('生成方式', 'Loading');
    $('ai-prefetch').textContent = page === 'setup' ? tr('两层速览', 'Two levels') : t('Prefetch one level');
    scope.title = '';
    $('ai-scroll').scrollTop = 0;
    if (page === 'tree') this.render();
    else {
      content.replaceChildren();
      this.onRendered?.();
      $('ai-stop').hidden = true;
      if (page === 'full') {
        $('full-panel').hidden = !!this.changed?.size;
        if (!this.changed?.size) this.fullProgress();
      }
      showUsage();
    }
  }

  render() {
    if (this.page !== 'tree' || !this.tree) return;
    const { current, trail, job, background } = this.tree;
    if (current.groups || this.tree.paused) this.endOutline();
    if (!job) this.autoRunning = false;
    this.history();
    this.showChanges();
    if (this.full) {
      this.full.draw(true);
      $('full-panel').hidden = !!this.changed?.size;
    }
    $('ai-back').hidden = trail.length <= 1;
    $('ai-stop').hidden = !job;
    // In a single-file scope every group refers to a different span of the same path.
    const files = !this.full && this.counts.files > 1 && trail[0].groups ?
      trail[0].groups.reduce((sum, g) => sum + g.files, 0) : this.counts.files;
    const label = this.selection.path || fileCount(files);
    const skipped = this.full ? 0 : this.counts.skipped + this.counts.files - files;
    scope.textContent = trail.length === 1 ? label : tr(`第 ${trail.length} 层`, `Level ${trail.length}`);
    scope.title = [label, ...trail.slice(1).map(n => n.title)].join(' / ');
    if (current.groups && skipped && trail.length === 1) {
      scope.textContent += tr(` · 跳过 ${skipped}`, ` · ${skipped} skipped`);
      scope.title += tr(`\n跳过 ${skipped} 个敏感或非文本文件`, `\nSkipped ${skipped} sensitive or non-text files`);
    }
    showUsage();
    if (this.tree.cacheOnly) $('ai-usage').title += tr('\n本机缓存，缺少的主题需手动生成。', '\nLocal cache. Generate missing topics manually.');
    if (this.prefetchGroups && current.groups === this.prefetchGroups && !this.changed?.size && content.querySelector('.prefetch-status')) {
      topicProgress(content.querySelector('.topics'), this.tree, this.openReference);
      if (!background) {
        content.querySelector('.prefetch-status').remove();
        this.prefetchGroups = null;
      }
      return;
    }
    this.prefetchGroups = background ? current.groups : null;
    const next = document.createDocumentFragment();
    if (current.title) {
      const parent = element('div', 'topic-parent');
      const outdated = this.changed?.size && (current.paths || [current.path]).some(path => this.changed.has(path));
      if (!outdated) parent.dataset.node = current.id;
      parent.append(element('b', '', current.title));
      if (outdated) parent.append(element('span', '', tr('待更新', 'Out of date')));
      next.append(parent);
    }
    if (current.groups) {
      if (current.pages > 1) next.append(blockPages(this.tree));
      for (const g of current.groups) {
        g.outdated = !!this.changed?.size && (g.paths || [g.path]).some(path => this.changed.has(path));
      }
      const read = (node, file = Math.max(0, node.paths?.indexOf(node.path) ?? 0)) => this.source(node, file);
      const list = topics(this.tree, read, this.related, this.kind === 'document', this.openReference);
      if (this.selection.review.paper) this.paperView.mountPaper(list, current.groups, this.openReference, this.openPDF);
      next.append(list);
      if (background) next.append(element('p', 'ai-status prefetch-status', tr('预取中…', 'Prefetching…')));
    } else if (this.changed?.size) {
      next.append(element('p', 'ai-status', tr('更新后继续审阅。', 'Update to continue reviewing.')));
    } else if (current.missing) {
      const generate = element('button', 'solid', tr('生成本组摘要', 'Generate this topic'));
      generate.id = 'ai-generate-branch';
      generate.onclick = () => this.tree.generate();
      next.append(element('p', 'ai-status', tr('本机没有这一组的缓存。生成时会将该组内容发给当前模型。',
        'No cached result for this topic. Generating sends its content to the configured model.')),
        element('p', 'ai-status', $('ai-cost').textContent), generate);
    } else if (job) {
      next.append(element('p', 'ai-status', this.reader ? tr('正在梳理内容…', 'Reading content…') : tr('正在整理改动…', 'Reading changes…')));
    } else {
      const restart = element('button', 'bordered', tr('重新请求', 'Try again'));
      restart.onclick = () => this.tree.resume();
      next.append(element('p', 'ai-status', current.error || tr('已停止生成', 'Stopped')), restart);
    }
    const focused = document.activeElement;
    const row = !focused.closest('.topic-ask, .ask-toggle') && focused.closest('.topic');
    const index = row ? [...content.querySelectorAll('.topics > li')].indexOf(row) : -1;
    this.related();
    this.questions.captureFocus();
    content.replaceChildren(next);
    this.questions.mount(content.querySelector('.topics'), current.groups);
    if (current !== this.last || !current.groups) $('ai-scroll').scrollTop = 0;
    else if (index >= 0) {
      // An outdated sibling may have lost all its buttons. Keep focus on
      // the same topic and file instead of using a global button index.
      const buttons = content.querySelectorAll('.topics > li')[index]?.querySelectorAll('button') || [];
      [...buttons].find(b => b.className === focused.className && b.dataset.path === focused.dataset.path &&
        b.dataset.citation === focused.dataset.citation)?.focus({ preventScroll: true });
    } else if (focused.id && focused.closest('.block-pages')) $(focused.id)?.focus({ preventScroll: true });
    this.last = current;
    this.onRendered?.();
  }

  async source(node, file = 0, page = 0, localFile = null, ref = null) {
    const { active, snapshot, mode } = this.state();
    if (!snapshot || !node && !active) return;
    this.cancel();
    // Local paging shares the panel, but never needs the model profile.
    if (panel.hidden) this.showPanel();
    if (!node) {
      localFile ??= active;
      this.local = { path: localFile.path, revision: localFile.revision, mode };
    }
    if (this.page !== 'source') this.display('source');
    const request = this.reading = new AbortController();
    const { signal } = request;
    const go = (f, p) => this.source(node, f, p, localFile);
    content.replaceChildren(element('p', 'ai-status', this.reader ? tr('正在读取原文…', 'Loading source…') : t('Loading changes…')));
    try {
      const data = node ? await post('ai/source', { session: this.session, node: node.id, file, page }, signal) :
        await fileRequest('lines', localFile, mode, { page }, signal);
      if (signal.aborted) return;
      const wide = await this.select(data.path, ref || data.lines[0], signal);
      if (signal.aborted) return;
      panel.classList.toggle('wide', !!wide);
      content.replaceChildren(sourcePage(data, file, page, go));
      $('ai-scroll').scrollTop = 0;
      pointSource(content, ref);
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
