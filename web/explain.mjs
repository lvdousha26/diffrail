import { post } from './api.mjs';
import { $, language, toast } from './ui.mjs';
import { tr } from './summary-view.mjs';

// Keep the complete line for local redaction. In particular, a selected
// value by itself may have lost the "password =" that makes it sensitive.
const areas = '#patch .ink, :is(#patch,#ai-lines) .source-text, ' +
  ':is(.topic-copy,.topic-parent) > b, .topic > .impact, .paper-note, .topic-subitem > .sub-title';

function selection() {
  const sel = document.getSelection();
  if (!sel?.rangeCount || sel.isCollapsed || document.querySelector('dialog[open]') ||
      $('options').matches(':popover-open') || document.activeElement.matches('input, textarea, select')) return;
  const range = sel.getRangeAt(0);
  const start = range.startContainer;
  const line = (start.nodeType === Node.ELEMENT_NODE ? start : start.parentElement)?.closest(areas);
  if (!line || !line.contains(range.endContainer) || line.closest('[hidden], [inert]')) return;
  const raw = range.toString();
  const text = raw.trim();
  if (!text || text.length > 512 || [...text].length > 256) return;
  const box = range.getBoundingClientRect();
  if (!box.width || !box.height) return;
  return { line, text, box, range, leading: raw.length - raw.trimStart().length };
}

function place(el, box) {
  el.hidden = false;
  const x = box.right - el.offsetWidth * (el === $('explain-button') ? 0.5 : 1);
  const y = box.top - el.offsetHeight - 6;
  el.style.left = Math.max(8, Math.min(x, innerWidth - el.offsetWidth - 8)) + 'px';
  el.style.top = Math.max(8, y >= 8 ? y : Math.min(box.bottom + 6, innerHeight - el.offsetHeight - 8)) + 'px';
}

async function settings(summary, signal) {
  if (summary?.session) return { session: summary.session };
  if (summary) {
    await summary.profile.load();
    if ($('ai-model').value.trim()) return summary.profile.credentials();
  } else {
    // A narrow window may never have loaded the topic panel.
    const { savedId, baseUrl, model } = await post('ai/profile', { action: 'read' }, signal);
    if (savedId) return { savedId, baseUrl, model };
  }
}

export function setupExplain(state, openSettings) {
  const button = $('explain-button'), bubble = $('explain-popover');
  const answer = $('explain-answer'), usage = $('explain-usage');
  const cache = new Map();
  let anchor, request, dragging = false;
  button.title += tr(' · 发送选词和附近文字，可能计费', ' · Sends selection and nearby text. Charges may apply.');

  function dismiss(fileOnly = false) {
    if (fileOnly && !anchor?.closest('#patch, #ai-lines')) return;
    request?.abort();
    request = anchor = null;
    button.hidden = bubble.hidden = true;
    answer.textContent = usage.textContent = '';
  }

  function showButton() {
    if (dragging || !bubble.hidden) return;
    const selected = selection();
    if (!selected) return dismiss();
    anchor = selected.line;
    place(button, selected.box);
  }

  async function explain({ line, text, box, range, leading }) {
    const { active, mode, snapshot, summary, editing, loadingPatch } = state();
    const topic = line.closest('.topic-subitem, .topic, .topic-parent');
    if (request || !snapshot || editing || $('ai-setup').inert || !line.isConnected ||
        (topic ? !summary?.session || !topic.dataset.node : !active || loadingPatch)) return;
    const source = topic ? { node: topic.dataset.node } : { path: active.path, revision: active.revision };
    const context = line.textContent;
    if (context.length > 16384 || [...context].length > 8192) {
      return toast(tr('这一行过长，无法安全截取上下文。', 'This line is too long to extract context safely.'));
    }
    // A token can occur more than once in a long line. Measure the prefix
    // across syntax spans and count code points, as the server does.
    const prefix = range.cloneRange();
    prefix.selectNodeContents(line);
    prefix.setEnd(range.startContainer, range.startOffset);
    const offset = [...context.slice(0, prefix.toString().length + leading)].length;
    const body = { ...source, mode, tag: snapshot.tag, lang: language, text, context, offset };
    const { signal } = request = new AbortController();
    const session = summary?.session;
    const stale = () => {
      if (signal.aborted) return true;
      if (session === summary?.session) return false;
      dismiss();
      return true;
    };
    anchor = line;
    button.hidden = true;
    answer.textContent = tr('正在解释…', 'Explaining…');
    usage.textContent = '';
    place(bubble, box);
    try {
      const config = await settings(summary, signal);
      if (stale()) return;
      if (!config) {
        dismiss();
        openSettings();
        return toast(tr('请先填写模型设置，再划词解释。', 'Configure a model first, then select the text again.'));
      }
      // Do not retain credentials or a second copy of the raw line.
      const { savedId, model, baseUrl } = config;
      const bytes = new TextEncoder().encode(JSON.stringify([body, session, savedId, model, baseUrl]));
      const key = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes)).join('.');
      if (stale()) return;
      if (cache.has(key)) {
        answer.textContent = cache.get(key);
        usage.textContent = tr('已缓存', 'Cached');
        return;
      }
      const result = await post('ai/explain', { ...body, ...config }, signal);
      if (stale()) return;
      answer.textContent = result.answer;
      usage.textContent = tokenCount(result);
      cache.set(key, result.answer);
      if (cache.size > 32) cache.delete(cache.keys().next().value);
    } catch (e) {
      if (stale()) return;
      if (e.status === 410 && session) summary.invalidate(e);
      answer.textContent = e.message;
      if (e.requested) usage.textContent = tokenCount(e);
    } finally {
      if (!signal.aborted) {
        request = null;
        place(bubble, box);
      }
    }
  }

  function tokenCount(result) {
    return result.usage ? result.usage.total.toLocaleString(language) + ' tokens' : tr('用量未知', 'Usage unavailable');
  }

  button.onmousedown = e => e.preventDefault();
  button.onclick = () => {
    const selected = selection();
    if (selected) explain(selected);
    else dismiss();
  };
  $('explain-close').onclick = () => dismiss();

  document.addEventListener('pointerdown', e => {
    if (bubble.contains(e.target) || button.contains(e.target)) return;
    dismiss();
    dragging = true;
  }, true);
  document.addEventListener('pointerup', () => {
    if (!dragging) return;
    dragging = false;
    showButton();
  }, true);
  document.addEventListener('pointercancel', () => { dragging = false; });
  document.addEventListener('selectionchange', showButton);
  // A drag inside a clickable card must not follow the link or start a drill.
  $('ai-content').addEventListener('click', e => {
    const link = e.target.closest('.drill, .paper-source, .topic-subitem');
    const sel = document.getSelection();
    if (e.detail && link && !sel.isCollapsed && link.contains(sel.anchorNode)) {
      e.preventDefault();
      e.stopPropagation();
    }
  }, true);
  document.addEventListener('keydown', e => {
    if (e.defaultPrevented || e.isComposing) return;
    if (e.key === 'Escape' && anchor) {
      e.preventDefault();
      dismiss();
    } else if (e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && e.code === 'KeyE') {
      const selected = selection();
      if (!selected) return;
      e.preventDefault();
      if (!e.repeat) explain(selected);
    }
  }, true);
  document.addEventListener('scroll', e => {
    if (anchor && e.target.contains(anchor)) dismiss();
  }, true);
  window.addEventListener('resize', () => dismiss());
  function reset() { dismiss(); cache.clear(); }
  for (const id of ['ai-base', 'ai-model', 'ai-key']) $(id).addEventListener('input', reset);
  for (const id of ['ai-forget', 'ai-clear-cache', 'ai-save-profile', 'ai-delete-profile']) $(id).addEventListener('click', reset);
  window.addEventListener('pagehide', reset);
  return dismiss;
}
