import { post } from './api.mjs';
import { element, icon, language, t } from './ui.mjs';
import { tr } from './summary-view.mjs';

const limit = 500;

function citation(ref, open) {
  const line = ref.new || ref.old;
  const label = ref.path + (line ? ':' + line : '');
  const btn = element('button', 'ask-ref');
  btn.append(element('span', '', ref.path));
  if (line) btn.append(':' + line);
  btn.title = (ref.new ? '' : t('Before') + ' · ') + label;
  btn.setAttribute('aria-label', tr('定位到 ', 'Go to ') + btn.title);
  btn.onclick = () => open(ref);
  return btn;
}

// Only one composer is mounted. Keep the last turn and draft for each
// visited topic in this session, including when paging through blocks.
export class TopicQuestions {
  constructor({ session, openSource, refresh, invalidate }) {
    Object.assign(this, { session, openSource, refresh, invalidate });
    this.reset();
  }

  reset(keepUsage = false) {
    this.close();
    this.history = new Map();
    this.focused = null;
    if (!keepUsage) this.usage = { calls: 0, cached: 0, total: 0, prompt: 0, completion: 0, unknown: 0, interrupted: 0 };
  }

  captureFocus() {
    const el = document.activeElement;
    this.focused = el.closest('.topic-ask, .ask-toggle') ? el : null;
  }

  mount(list, groups) {
    const focused = this.focused;
    this.focused = null;
    const current = this.current?.node;
    if (current && (!groups?.includes(current) || current.outdated)) this.close();
    if (!list || !groups) return;
    groups.forEach((node, i) => {
      if (node.outdated) return;
      const row = list.children[i];
      const source = row.querySelector('.topic-meta .source');
      const actions = element('span', 'ask-actions');
      const toggle = element('button', 'ask-toggle');
      toggle.append(icon('explain'));
      toggle.title = tr('追问', 'Ask about this topic');
      toggle.setAttribute('aria-label', toggle.title);
      toggle.dataset.node = node.id;
      toggle.setAttribute('aria-expanded', false);
      source.before(actions);
      actions.append(toggle, source);
      toggle.onclick = () => {
        const wasOpen = this.current?.node === node;
        this.close();
        if (wasOpen) return;
        this.current = this.create(node);
        this.attach(row, toggle);
        this.current.input.focus({ preventScroll: true });
        this.current.panel.scrollIntoView({ block: 'nearest' });
      };
      if (this.current?.node === node) this.attach(row, toggle);
      if (focused?.dataset.node === node.id) toggle.focus({ preventScroll: true });
    });
    // Prefetch can replace the whole list while a question is being typed.
    if (focused?.isConnected) focused.focus({ preventScroll: true });
  }

  attach(row, toggle) {
    this.current.toggle = toggle;
    toggle.setAttribute('aria-expanded', true);
    row.append(this.current.panel);
  }

  close() {
    if (!this.current) return;
    this.pause();
    const { panel, toggle, state, node } = this.current;
    if (!state.draft && !state.reply) this.history.delete(node.id);
    panel.remove();
    toggle.setAttribute('aria-expanded', false);
    this.current = null;
  }

  pause() {
    if (!this.request) return;
    this.request.abort();
    this.request = null;
    this.usage.interrupted++;
    this.current.update();
  }

  create(node) {
    const state = this.history.get(node.id) || { draft: '' };
    this.history.set(node.id, state);
    const panel = element('div', 'topic-ask');
    const turn = element('div', 'ask-turn');
    turn.setAttribute('aria-live', 'polite');
    const refs = element('div', 'ask-refs');
    const composer = element('div', 'ask-composer');
    const input = element('textarea', 'ask-input');
    input.rows = 1;
    // HTML counts UTF-16 units. Leave room for one excess code point so
    // an oversized paste is visibly invalid even with all surrogate pairs.
    input.maxLength = 2 * (limit + 1);
    input.spellcheck = false;
    input.autocomplete = 'off';
    input.placeholder = tr('就这个主题提问…', 'Ask about this topic…');
    input.setAttribute('aria-label', input.placeholder);
    input.value = state.draft;
    const send = element('button', 'ask-send solid', tr('发送', 'Send'));
    send.title = tr('Enter 发送，Shift+Enter 换行', 'Enter to send, Shift+Enter for a new line');
    const stop = element('button', 'ask-stop', t('Stop'));
    const error = element('div', 'ask-error');
    error.setAttribute('role', 'alert');
    const footer = element('div', 'ask-footer');
    const usage = element('span', 'ask-usage');
    usage.setAttribute('role', 'status');
    const count = element('span', 'ask-count');
    footer.append(usage, count);
    composer.append(input, send, stop);
    panel.append(turn, refs, composer, error, footer);

    const validate = () => {
      state.draft = input.value;
      const n = [...input.value.trim()].length;
      count.textContent = n >= limit - 50 ? n + '/' + limit : '';
      input.setAttribute('aria-invalid', n > limit);
      send.disabled = !n || n > limit;
    };
    const update = () => {
      send.hidden = input.readOnly = !!this.request;
      stop.hidden = !this.request;
      this.showUsage(usage, state.reply?.partial);
      validate();
    };
    const showReply = () => {
      const { question, reply } = state;
      if (!reply) return;
      const open = ref => this.openSource(node, ref);
      refs.replaceChildren(...(reply.refs || []).map(ref => citation(ref, open)));
      turn.replaceChildren(element('div', 'ask-question', question), element('div', 'ask-answer', reply.answer));
      turn.tabIndex = 0;
      turn.scrollTop = 0;
    };
    input.oninput = validate;
    send.onclick = () => this.submit();
    stop.onclick = () => {
      this.pause();
      input.focus();
    };
    panel.onkeydown = e => {
      if (e.isComposing) return;
      if (e.key === 'Escape') {
        e.preventDefault();
        const { toggle } = this.current;
        this.close();
        toggle.focus();
      } else if (e.target === input && e.key === 'Enter' && !e.shiftKey) {
        e.preventDefault();
        if (!e.repeat) this.submit();
      }
    };
    showReply();
    update();
    return { node, panel, input, error, send, state, update, showReply };
  }

  async submit() {
    if (this.request || this.current.send.disabled) return;
    const { node, panel, input, error, state, update, showReply } = this.current;
    const question = input.value.trim();
    const body = { session: this.session(), node: node.id, question };
    const request = this.request = new AbortController();
    const { signal } = request;
    error.textContent = '';
    input.focus({ preventScroll: true });
    update();
    try {
      const reply = await post('ai/ask', body, signal);
      if (signal.aborted) return;
      if (reply.cached) this.usage.cached++;
      else this.record(reply.usage);
      Object.assign(state, { question, reply });
      input.value = '';
      showReply();
    } catch (e) {
      if (signal.aborted) return;
      if (e.requested) this.record(e.usage);
      if (e.status === 410) {
        this.request = null;
        return this.invalidate(e);
      }
      error.textContent = e.message;
      // The server can detect a write before the next poll, even when
      // live refresh is paused. Keep the other topics and the usage meter.
      if (e.status === 409) this.refresh();
    } finally {
      if (this.request === request) {
        this.request = null;
        const active = panel.contains(document.activeElement);
        update();
        if (active) {
          input.focus({ preventScroll: true });
          panel.scrollIntoView({ block: 'nearest' });
        }
      }
    }
  }

  record(tokens) {
    this.usage.calls++;
    if (!tokens) this.usage.unknown++;
    else for (const key of ['total', 'prompt', 'completion']) this.usage[key] += tokens[key] ?? 0;
  }

  showUsage(el, partial) {
    const { calls, cached, total, prompt, completion, unknown, interrupted } = this.usage;
    const pieces = [];
    if (this.request) pieces.push(tr('正在回答…', 'Answering…'));
    if (partial) pieces.push(tr('依据节选', 'Excerpts only'));
    if (calls || cached || interrupted) {
      pieces.push(tr(`追问 ${calls} 次请求`, `Q&A ${calls} request${calls === 1 ? '' : 's'}`));
      if (!unknown || total) pieces.push(total.toLocaleString(language) + ' tokens');
      if (cached) pieces.push(tr(`缓存 ${cached} 次`, `${cached} cached`));
      if (unknown) pieces.push(tr(`${unknown} 次用量未知`, `${unknown} unreported`));
      if (interrupted) pieces.push(tr(`${interrupted} 次中断`, `${interrupted} interrupted`));
    } else if (!this.request) pieces.push(tr('发送本主题片段 · 追问单独计费', 'Sends topic excerpts · Billed separately'));
    el.textContent = pieces.join(' · ');
    el.title = tr(`发送本主题摘要、节选和最近一轮问答。本页追问已用输入 ${prompt}，输出 ${completion}。中断仍可能计费。`,
      `Sends this topic's summary, excerpts and last exchange. Q&A in this tab used ${prompt} input and ${completion} output tokens. Interrupted requests may still be billed.`);
  }
}
