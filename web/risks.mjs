import { $, element, icon, t } from './ui.mjs';
import { post } from './api.mjs';
import { tr } from './summary-view.mjs';

const panel = $('review-risks');
const labels = {
  permission: tr('权限限制可能放宽', 'Permission check changed'),
  authentication: tr('身份检查有变', 'Authentication check changed'),
  validation: tr('输入校验有变', 'Input check changed'),
  destructive: tr('可能删除数据', 'Possible data loss'),
  verification: tr('安全校验可能关闭', 'Security check may be disabled'),
};

export class ReviewRisks {
  constructor(open, invalidate) {
    this.open = open;
    this.invalidate = invalidate;
  }

  pause() {
    this.request?.abort();
    this.request = null;
    panel.hidden = true;
  }

  sync(session) {
    if (session !== this.session) {
      this.pause();
      this.session = session;
      this.expanded = false;
      this.result = null;
      panel.replaceChildren();
    }
    if (!session) return;
    if (this.result) panel.hidden = !this.result.total;
    else if (!this.request) this.load(0);
  }

  async load(page) {
    this.request?.abort();
    const { signal } = this.request = new AbortController();
    const session = this.session;
    try {
      for (;;) {
        const data = await post('ai/risks', { session, page }, signal);
        if (signal.aborted) return;
        if (data.done) {
          this.result = data;
          this.draw();
          return;
        }
        panel.hidden = false;
        panel.replaceChildren(element('span', 'risk-note', tr('本机核对中', 'Checking locally') + ' · ' + data.scanned + ' / ' + data.files));
      }
    } catch (e) {
      if (signal.aborted) return;
      if (e.status === 410) return this.invalidate(e);
      this.result = null;
      panel.hidden = false;
      if (e.status === 409) {
        panel.replaceChildren(element('span', 'risk-note', t('The file changed. Refresh and try again.')));
        return;
      }
      const retry = element('button', 'risk-note', tr('本机核对中断，点击重试', 'Local checks interrupted. Retry'));
      retry.title = e.message;
      retry.onclick = () => this.load(page);
      panel.replaceChildren(retry);
    } finally {
      if (!signal.aborted) this.request = null;
    }
  }

  draw() {
    const { page, pages, total, items, retained, skipped } = this.result;
    panel.hidden = !total;
    if (!total) return;
    const toggle = element('button', 'risk-toggle');
    const list = element('div', 'risk-list');
    const hint = element('span', 'risk-hint', [...new Set(items.map(i => labels[i.kind]))].join(' · '));
    toggle.append(icon('alert'), element('strong', '', tr('需核对', 'Check') + ' · ' + total), hint, icon('down'));
    const expand = open => {
      this.expanded = open;
      list.hidden = !open;
      toggle.setAttribute('aria-expanded', open);
    };
    toggle.onclick = () => expand(!this.expanded);
    expand(this.expanded);
    const note = [tr('本机规则提示，请结合原文判断。', 'Local rule matches. Check the source to confirm.')];
    if (skipped) note.push(tr('跳过 ' + skipped + ' 个文件', skipped + ' files skipped'));
    if (total > retained) note.push(tr('仅列前 ' + retained + ' 条', 'First ' + retained + ' shown'));
    list.append(element('div', 'risk-note', note.join(' · ')));
    for (const item of items) {
      const btn = element('button', 'risk-item');
      const path = item.path + ':' + (item.new || item.old);
      btn.append(element('span', '', labels[item.kind]), element('code', '', path), icon('right'));
      btn.title = t(item.new ? 'After' : 'Before') + ' · ' + path;
      btn.onclick = () => this.open(item, item);
      list.append(btn);
    }
    if (pages > 1) {
      const pager = element('div', 'risk-pages');
      const link = delta => {
        const button = element('button', 'square');
        button.title = t(delta < 0 ? 'Previous page' : 'Next page');
        button.setAttribute('aria-label', button.title);
        button.disabled = page + delta < 0 || page + delta >= pages;
        button.append(icon(delta < 0 ? 'left' : 'right'));
        button.onclick = () => this.load(page + delta);
        return button;
      };
      pager.append(link(-1), element('span', '', (page + 1) + ' / ' + pages), link(1));
      list.append(pager);
    }
    panel.replaceChildren(toggle, list);
  }
}
