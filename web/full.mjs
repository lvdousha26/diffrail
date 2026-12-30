import { $, language, t } from './ui.mjs';
import { post } from './api.mjs';
import { tr } from './summary-view.mjs';

const budget = $('full-budget');
const button = $('full-run');
const fmt = n => n.toLocaleString(language);

export function coverage(p) {
  return tr(`已覆盖 ${p.covered} / ${p.total} 块`, `${p.covered} / ${p.total} blocks covered`) +
    (p.reused ? tr(` · 复用 ${p.reused}`, ` · ${p.reused} reused`) : '') +
    tr(` · 跳过 ${p.skipped} 个文件 · 失败 ${p.failed} 块`,
      ` · ${p.skipped} file${p.skipped === 1 ? '' : 's'} skipped · ${p.failed} failed`);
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

  async run(send = false) {
    if (this.request || this.stage === 'done') return;
    if (send && !budget.reportValidity()) return;
    const limit = Number(budget.value);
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
      if (!p.total || !send) {
        this.stage = p.total ? 'ready' : 'empty';
        return;
      }
      this.limit = limit;
      do {
        this.stage = p.covered === p.total ? 'merge' : 'run';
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
    const bar = $('full-bar');
    bar.max = Math.max(1, scanning ? this.info.files : p?.total || 0);
    bar.value = scanning ? p?.scanned || 0 : p?.covered || 0;
    const titles = {
      scan: tr(`本地扫描 · ${p?.scanned || 0} / ${this.info.files} 个文件`,
        `Scanning locally · ${p?.scanned || 0} / ${this.info.files} files`),
      ready: p?.strategy === 'tree' ? tr('一次生成主题树', 'Single-request tree') :
        p?.estimate ? tr('分批总结', 'Batched review') : tr('全部可复用', 'Ready from cache'),
      run: p?.strategy === 'tree' ? tr('正在生成主题树', 'Building the topic tree') : tr('正在逐块总结', 'Summarizing blocks'),
      merge: tr('正在合并主题', 'Combining topics'),
      budget: tr('下一批将超出预算，已暂停', 'Paused before exceeding your budget'),
      paused: tr('已停止，可从上次进度继续', 'Stopped · progress saved'),
      error: p?.total && p.covered === p.total ? tr('合并失败', 'Could not combine topics') :
        tr('本批未完成', 'Batch incomplete'),
      empty: tr('没有可总结的文本，已跳过敏感或无法读取的文件。', 'No text to summarize. Sensitive or unreadable files are skipped.'),
    };
    $('full-stage').textContent = titles[stage] || '';
    $('full-details').hidden = scanning || stage === 'empty';
    $('full-estimate').textContent = this.planned ? [
      tr(`预计约 ${fmt(p.estimate)} tokens`, `About ${fmt(p.estimate)} tokens`),
      p.spent && tr(`已用约 ${fmt(p.spent)}`, `~${fmt(p.spent)} used`),
      p.nextCost && p.strategy !== 'tree' && tr(`下一批约 ${fmt(p.nextCost)}`, `~${fmt(p.nextCost)} next`),
    ].filter(Boolean).join(' · ') : '';
    $('full-note').textContent = this.error || (p?.estimate === 0 ?
      tr('本次可直接打开，不再请求模型。', 'No model calls are needed.') :
      tr('每批发送前检查预算。实际计费可能不同，已发出的请求仍可能收费。', 'Checked before each batch. Actual usage can vary. In-flight requests may still be billed.'));
    budget.disabled = !!this.request;
    budget.closest('label').hidden = !this.planned || !p?.estimate;
    button.hidden = !!this.request;
    button.textContent = !this.planned ? tr('继续本地估算', 'Continue estimate') : stage === 'ready' ? (p.estimate ? tr('开始逐块总结', 'Summarize every block') :
      tr('查看主题', 'View topics')) : stage === 'error' ? tr('重试', 'Retry') :
      tr('继续', 'Resume');
  }
}
