import { $, language, t } from './ui.mjs';
import { post } from './api.mjs';
import { fileCount, tr } from './summary-view.mjs';

const budget = $('full-budget');
const button = $('full-run');
const fmt = n => n.toLocaleString(language);

export function coverage(p) {
  const reused = p.reused && tr(`复用 ${p.reused} 块`, `${p.reused} reused`);
  const skipped = tr(`跳过 ${fileCount(p.skipped)}`, `${fileCount(p.skipped)} skipped`);
  if (p.strategy === 'direct') {
    const details = p.groups?.some(g => g.expandable);
    return [
      tr(`纳入 ${p.total} 块`, `${p.total} block${p.total === 1 ? '' : 's'} included`),
      reused, skipped,
      details && tr('展开新主题可能另计用量', 'Expanding new topics may cost extra'),
    ].filter(Boolean).join(' · ');
  }
  return [
    tr(`已覆盖 ${p.covered} / ${p.total} 块`, `${p.covered} / ${p.total} blocks covered`),
    reused, skipped, tr(`失败 ${p.failed} 块`, `${p.failed} failed`),
  ].filter(Boolean).join(' · ');
}

// Plan never calls a provider. Every paid request follows an explicit run,
// and every resume asks the server which batch actually completed.
export class FullReview {
  stage = 'scan';
  constructor(info, usage, render, invalidate) {
    Object.assign(this, { info, usage, render, invalidate });
    budget.placeholder = tr('留空不限制', 'No limit if blank');
    // Retrying a failed or interrupted local scan still stops at the estimate.
    button.onclick = () => this.run(!!this.planned);
  }

  record(p) {
    for (const k of ['calls', 'unknown']) this.usage[k] += p[k] - (this.progress?.[k] || 0);
    for (const k of ['prompt', 'completion', 'total']) this.usage[k] += p.usage[k] - (this.progress?.usage[k] || 0);
    this.progress = p;
  }

  stop() {
    if (!this.request) return;
    if (this.paying) this.usage.interrupted++;
    this.request.abort();
    this.request = null;
    this.stage = 'paused';
    this.render();
  }

  async run(send = false, previousStrategy) {
    if (this.request || this.stage === 'done') return;
    if (send && !budget.reportValidity()) return;
    const limit = Number(budget.value);
    // Another edit can interrupt even the first local scan. Carry consent
    // and the unspent budget independently of this job's transient progress.
    if (send) {
      this.approvedStrategy = previousStrategy;
      this.limit = limit;
    }
    const request = this.request = new AbortController();
    const { signal } = request;
    const { session } = this.info;
    this.paying = false;
    this.error = '';
    this.stage = this.progress?.total && this.progress.phase !== 'scan' ? 'run' : 'scan';
    this.render();
    try {
      let p;
      do {
        p = await post('ai/plan', { session }, signal);
        if (signal.aborted) return;
        this.record(p);
        if (p.phase === 'scan') this.render();
      } while (p.phase === 'scan');
      this.planned = true;
      // A larger update can turn a single request into a batch job.
      // Pause at the estimate before changing what the user approved.
      if (previousStrategy === 'direct' && p.strategy !== 'direct' && p.estimate) {
        this.error = tr('内容已超出单次概览范围。请确认分批总结的用量。',
          'The update no longer fits a single overview. Check the batch estimate before starting.');
        send = false;
      }
      if (!p.total || !send) {
        this.stage = p.total ? 'ready' : 'empty';
        return;
      }
      // A free cache hit does not authorize a different paid strategy later.
      if (p.strategy !== 'cached') this.approvedStrategy = p.strategy;
      do {
        this.stage = p.strategy !== 'direct' && p.covered === p.total ? 'merge' : 'run';
        this.render();
        this.paying = p.nextCost > 0;
        p = await post('ai/step', { session, cursor: p.cursor, budget: limit }, signal);
        if (signal.aborted) return;
        this.paying = false;
        this.record(p);
      } while (p.phase === 'blocks' || p.phase === 'merge');
      this.stage = p.phase;
      this.error = t(p.error || '');
    } catch (e) {
      if (signal.aborted) return;
      if (e.status === 409 || e.status === 410) {
        this.request = null;
        return this.invalidate(e);
      }
      this.stage = 'error';
      this.error = e.message;
    } finally {
      if (this.request === request) {
        this.request = null;
        this.render();
      }
    }
  }

  draw(compact) {
    const { progress: p, stage } = this;
    const count = $('full-progress');
    $('full-panel').classList.toggle('compact', compact);
    for (const id of ['full-stage', 'full-bar', 'full-details']) $(id).hidden = compact;
    count.hidden = !p || stage === 'scan';
    if (p) count.textContent = coverage(p);
    if (compact) return;

    const scanning = stage === 'scan';
    const direct = p?.strategy === 'direct';
    const bar = $('full-bar');
    bar.max = Math.max(1, scanning ? this.info.files : p?.total || 0);
    bar.value = scanning ? p?.scanned || 0 : p?.covered || 0;
    const titles = {
      scan: tr(`本地扫描 · ${p?.scanned || 0} / ${this.info.files} 个文件`,
        `Scanning locally · ${p?.scanned || 0} / ${this.info.files} files`),
      ready: !p?.estimate ? tr(direct ? '概览可复用' : '全部可复用', 'Ready from cache') :
        direct ? tr('一次生成概览', 'Single-request overview') :
        p.strategy === 'tree' ? tr('一次生成主题树', 'Single-request tree') : tr('分批总结', 'Batched review'),
      run: direct ? tr('正在生成概览', 'Generating overview') :
        p?.strategy === 'tree' ? tr('正在生成主题树', 'Building the topic tree') : tr('正在逐块总结', 'Summarizing blocks'),
      merge: tr('正在合并主题', 'Combining topics'),
      budget: tr('预计用量超出预算，已暂停', 'Paused before exceeding your budget'),
      paused: tr('已停止，可从上次进度继续', 'Stopped · progress saved'),
      error: direct ? tr('概览未完成', 'Overview incomplete') :
        p?.total && p.covered === p.total ? tr('合并失败', 'Could not combine topics') :
        tr('本批未完成', 'Batch incomplete'),
      empty: tr('没有可总结的文本，已跳过敏感或无法读取的文件。', 'No text to summarize. Sensitive or unreadable files are skipped.'),
    };
    $('full-stage').textContent = titles[stage] || '';
    $('full-details').hidden = scanning || stage === 'empty';
    $('full-estimate').textContent = this.planned ? [
      tr(`预计约 ${fmt(p.estimate)} tokens`, `About ${fmt(p.estimate)} tokens`),
      p.spent && tr(`已用约 ${fmt(p.spent)}`, `~${fmt(p.spent)} used`),
      p.nextCost && p.strategy === 'batch' && tr(`下一批约 ${fmt(p.nextCost)}`, `~${fmt(p.nextCost)} next`),
    ].filter(Boolean).join(' · ') : '';
    const note = p?.estimate === 0 ?
      tr('打开本页无需请求模型。', 'No model call is needed to open this page.') :
      direct ? tr('预算仅限首屏概览。', 'The budget covers the overview only.') :
      tr('每批发送前检查预算。实际计费可能不同，已发出的请求仍可能收费。', 'Checked before each batch. Actual usage can vary. In-flight requests may still be billed.');
    $('full-note').textContent = this.error || note + (direct ?
      tr('手动展开主题时可能另计用量。', ' Expanding a topic may cost extra.') : '');
    budget.disabled = !!this.request;
    budget.closest('label').hidden = !this.planned || !p?.estimate;
    button.hidden = !!this.request;
    const start = direct ? tr('生成概览', 'Generate overview') : tr('开始逐块总结', 'Summarize every block');
    button.textContent = !this.planned ? tr('继续本地估算', 'Continue estimate') : stage === 'ready' ?
      (p.estimate ? start : tr('查看主题', 'View topics')) : stage === 'error' ? tr('重试', 'Retry') :
      tr('继续', 'Resume');
  }
}
