import { element, icon, language, t } from './ui.mjs';
import { fileRequest, post } from './api.mjs';
import { tr } from './summary-view.mjs';

let active, meter;

const errors = {
  'PDF preview requires pdftocairo or pdftoppm (Poppler) on PATH': tr('请将 Poppler 的 pdftocairo 或 pdftoppm 加入 PATH，再重新启动。', 'Add pdftocairo or pdftoppm (Poppler) to PATH and restart.'),
  'Cannot render this PDF page.': tr('无法渲染这一页。', 'Cannot render this PDF page.'),
  'Invalid PDF page or line.': tr('页码或原文行号无效。', 'Invalid PDF page or line.'),
  'invalid figure request': tr('请检查选区和上下文。', 'Check the crop and context.'),
  'figure reading requires a PDF paper': tr('读图仅适用于识别为论文的 PDF。', 'Figure reading is available for PDFs recognized as research papers.'),
  'figure reading in progress': tr('上一次读图尚未结束。', 'A figure request is already in progress.'),
};

function control(tag, id, text) {
  const el = element(tag, '', text);
  el.id = id;
  return el;
}

function button(id, label, glyph) {
  const el = control('button', id);
  el.title = label;
  if (glyph) {
    el.className = 'square';
    el.setAttribute('aria-label', label);
    el.append(icon(glyph));
  } else el.textContent = label;
  return el;
}

function place(el, { x, y, w, h }) {
  el.style.left = x * 100 + '%';
  el.style.top = y * 100 + '%';
  el.style.width = w * 100 + '%';
  el.style.height = h * 100 + '%';
}

const clamp = (n, lo, hi) => Math.max(lo, Math.min(hi, n));

// A caption is only a starting point. The user always sees the exact crop
// before sending it, including on pages without reliable text coordinates.
function suggested(box, caption) {
  if (!box) return { x: .09, y: .15, w: .82, h: .4 };
  const below = /^(?:table\b|表\s*\d)/i.test(caption.trim()) || box.y < .18;
  const column = box.w > .24 && (box.x > .49 || box.x + box.w < .51);
  const w = column ? .46 : .88;
  return {
    x: column ? (box.x > .49 ? .5 : .04) : .06,
    y: clamp(below ? box.y - .01 : box.y - .35, 0, .6),
    w, h: .4,
  };
}

function cropTool(sheet, crop, change) {
  let rect, drag;
  const set = next => {
    rect = next;
    place(crop, rect);
    change(rect);
  };
  for (const corner of ['nw', 'ne', 'sw', 'se']) {
    const handle = element('span');
    handle.dataset.corner = corner;
    crop.append(handle);
  }
  crop.onkeydown = e => {
    const dx = Number(e.key === 'ArrowRight') - Number(e.key === 'ArrowLeft');
    const dy = Number(e.key === 'ArrowDown') - Number(e.key === 'ArrowUp');
    if ((!dx && !dy) || drag) return;
    e.preventDefault();
    const { x, y, w, h } = rect;
    if (e.shiftKey) set({ x, y, w: clamp(w + dx * .01, .03, 1 - x), h: clamp(h + dy * .01, .03, 1 - y) });
    else set({ x: clamp(x + dx * .01, 0, 1 - w), y: clamp(y + dy * .01, 0, 1 - h), w, h });
  };
  const point = e => {
    const bounds = sheet.getBoundingClientRect();
    return [clamp((e.clientX - bounds.left) / bounds.width, 0, 1), clamp((e.clientY - bounds.top) / bounds.height, 0, 1)];
  };
  sheet.onpointerdown = e => {
    if (crop.hidden || crop.inert || e.button !== 0 || !e.isPrimary) return;
    e.preventDefault();
    const [a, b] = point(e);
    const corner = e.target.dataset.corner;
    const { x, y, w, h } = rect;
    drag = {
      id: e.pointerId, start: rect, move: e.target === crop,
      a: corner ? x + (corner.endsWith('w') ? w : 0) : a,
      b: corner ? y + (corner.startsWith('n') ? h : 0) : b,
    };
    sheet.setPointerCapture(e.pointerId);
    crop.focus({ preventScroll: true });
  };
  sheet.onpointermove = e => {
    if (e.pointerId !== drag?.id) return;
    const [u, v] = point(e);
    const { start, move, a, b } = drag;
    if (move) {
      const { x, y, w, h } = start;
      set({ x: clamp(x + u - a, 0, 1 - w), y: clamp(y + v - b, 0, 1 - h), w, h });
    } else if (Math.abs(u - a) >= .03 && Math.abs(v - b) >= .03) {
      set({ x: Math.min(a, u), y: Math.min(b, v), w: Math.abs(u - a), h: Math.abs(v - b) });
    }
  };
  sheet.onlostpointercapture = () => { drag = null; };
  return set;
}

function figurePanel(sheet, options) {
  const { session } = options;
  if (meter?.session !== session) meter = { session, calls: 0, tokens: 0, prompt: 0, completion: 0, unknown: 0, cached: 0, stopped: 0 };
  const panel = control('section', 'figure-panel');
  const crop = control('div', 'figure-crop');
  crop.tabIndex = 0;
  const hint = tr('拖动选框或四角，或重新框选。方向键移动，Shift + 方向键调整大小。', 'Drag the crop or its corners, or draw a new box. Arrow keys move it. Shift + arrows resize it.');
  crop.setAttribute('role', 'group');
  crop.setAttribute('aria-label', hint);
  const preview = control('canvas', 'figure-preview');
  const title = element('b', '', tr('发送预览', 'Crop preview'));
  const reset = button('figure-reset', tr('重置选区', 'Reset crop'));
  const header = element('div', 'figure-row');
  header.append(title, reset);
  const context = control('textarea', 'figure-context');
  context.rows = 3;
  context.maxLength = 1202;
  const count = element('span');
  const note = element('label', '', tr('附带文字', 'Context'));
  note.append(count, context);
  const model = control('input', 'figure-model');
  model.placeholder = options.model || tr('留空沿用文本模型', 'Use text model by default');
  model.maxLength = 256;
  model.value = meter.model || '';
  const vision = element('label', '', tr('视觉模型', 'Vision model'));
  vision.append(model);
  const send = button('figure-send', tr('确认发送裁图', 'Send this crop'));
  send.className = 'solid';
  const stop = button('figure-stop', t('Stop'));
  const usage = control('div', 'figure-usage');
  const answer = control('div', 'figure-answer');
  answer.setAttribute('role', 'status');
  const cost = element('p', '', tr('仅向当前接口发送预览裁图和上方文字。读图单独计费，停止后仍可能收费。', 'Only this crop and context go to the configured provider. Billed separately, even if interrupted.'));
  panel.append(header, preview, element('p', '', hint), note, vision, cost, send, stop, usage, answer);

  let request, image, initial;
  function update() {
    const length = [...context.value].length;
    count.textContent = length + '/600';
    context.setAttribute('aria-invalid', length > 600);
    send.disabled = preview.hidden || length > 600;
    send.hidden = crop.inert = model.readOnly = context.readOnly = reset.disabled = !!request;
    stop.hidden = !request;
    const { calls, tokens, cached, stopped, unknown } = meter;
    const items = [tr(`读图 ${calls} 次`, `Figures · ${calls} request${calls === 1 ? '' : 's'}`)];
    if (!unknown || tokens) items.push(tokens.toLocaleString(language) + ' tokens');
    if (cached) items.push(tr(`缓存 ${cached} 次`, `${cached} cached`));
    if (unknown) items.push(tr(`${unknown} 次用量未知`, `${unknown} unreported`));
    if (stopped) items.push(tr(`${stopped} 次中断`, `${stopped} stopped`));
    usage.textContent = items.join(' · ');
    usage.title = tr(`本会话读图用量，输入 ${meter.prompt}，输出 ${meter.completion}。`,
      `Figure usage in this session, ${meter.prompt} input and ${meter.completion} output tokens.`);
  }
  function clearAnswer() {
    answer.textContent = '';
    answer.classList.remove('failed');
  }
  const set = cropTool(sheet, crop, ({ x, y, w, h }) => {
    clearAnswer();
    const iw = image.naturalWidth, ih = image.naturalHeight;
    const sx = Math.min(iw - 1, Math.round(iw * x)), sy = Math.min(ih - 1, Math.round(ih * y));
    const width = clamp(Math.round(iw * w), 1, iw - sx);
    const height = clamp(Math.round(ih * h), 1, ih - sy);
    const scale = Math.min(1, 1280 / Math.max(width, height));
    const dw = Math.round(width * scale), dh = Math.round(height * scale);
    if (preview.width !== dw) preview.width = dw;
    if (preview.height !== dh) preview.height = dh;
    try {
      preview.getContext('2d').drawImage(image, sx, sy, width, height, 0, 0, dw, dh);
      preview.hidden = false;
    } catch {
      preview.hidden = true;
      answer.textContent = tr('无法创建裁图，请重新框选。', 'Could not preview the crop. Select it again.');
    }
    update();
  });
  reset.onclick = () => set(initial);
  for (const field of [model, context]) {
    field.spellcheck = false;
    field.autocomplete = 'off';
    field.oninput = () => { clearAnswer(); update(); };
  }
  const cancel = () => {
    if (request) {
      request.abort();
      request = null;
      meter.stopped++;
      answer.textContent = tr('已停止', 'Stopped');
      update();
    }
  };
  stop.onclick = cancel;
  function record(tokens) {
    meter.calls++;
    if (!tokens) return meter.unknown++;
    meter.tokens += tokens.total;
    meter.prompt += tokens.prompt;
    meter.completion += tokens.completion;
  }
  send.onclick = async () => {
    if (request || panel.hidden || send.disabled) return;
    request = new AbortController();
    const { signal } = request;
    meter.model = model.value.trim();
    clearAnswer();
    answer.textContent = tr('正在读图…', 'Reading figure…');
    update();
    stop.focus();
    try {
      // The preview is the sole image source. No page image or DOM overlay
      // enters the request, even if the crop is later moved or cancelled.
      const result = await post('ai/figure', {
        session, model: meter.model, context: context.value.trim(), image: preview.toDataURL('image/png'),
      }, signal);
      if (signal.aborted) return;
      if (result.cached) meter.cached++;
      else record(result.usage);
      answer.textContent = (result.cached ? tr('已复用缓存\n', 'Cached result\n') : '') + result.answer;
    } catch (e) {
      if (signal.aborted) return;
      if (e.requested) record(e.usage);
      answer.classList.add('failed');
      answer.textContent = e.message === t('AI provider rejected the request') ?
        tr('读图失败，请确认模型支持图片输入。', 'Could not read the figure. Check that your model accepts images.') : errors[e.message] || e.message;
    } finally {
      if (!signal.aborted) {
        request = null;
        update();
        panel.scrollTop = Math.max(0, answer.offsetTop - panel.offsetTop - 70);
        send.focus({ preventScroll: true });
      }
    }
  };
  function hide() {
    cancel();
    image = null;
    preview.width = 0;
    panel.hidden = crop.hidden = true;
    sheet.classList.remove('cropping');
  }
  function show(source, box, caption) {
    image = source;
    context.value = [...caption].slice(0, 600).join('');
    initial = suggested(box, caption);
    sheet.classList.add('cropping');
    panel.hidden = crop.hidden = false;
    panel.scrollTop = 0;
    set(initial);
    crop.focus({ preventScroll: true });
    crop.scrollIntoView({ block: 'center', inline: 'center' });
  }
  hide();
  return { panel, crop, hide, show };
}

export function closePDF() {
  // Closing the sidebar also closes the viewer, but preserves its session.
  // figurePanel resets usage only when a different session opens a PDF.
  active?.();
}

export function openPDF(options) {
  closePDF();
  const { file, mode, session, line, end = line, page = 1, context = '' } = options;
  const dialog = control('dialog', 'pdf-dialog');
  dialog.setAttribute('aria-label', tr('PDF 原页', 'PDF original'));
  const bar = element('div', 'pdf-bar');
  const prev = button('pdf-prev', t('Previous page'), 'left');
  const next = button('pdf-next', t('Next page'), 'right');
  const number = control('input', 'pdf-page');
  number.setAttribute('aria-label', tr('页码', 'Page'));
  number.inputMode = 'numeric';
  number.maxLength = 7;
  const total = element('span');
  const minus = button('pdf-zout', tr('缩小', 'Zoom out'));
  const plus = button('pdf-zin', tr('放大', 'Zoom in'));
  for (const btn of [minus, plus]) btn.setAttribute('aria-label', btn.title);
  minus.textContent = '−';
  plus.textContent = '+';
  const zoom = button('pdf-zoom', tr('适合宽度', 'Fit width'));
  const read = button('pdf-read', tr('读图', 'Read figure'));
  read.className = 'bordered';
  read.hidden = !session;
  const close = button('pdf-close', t('Close'), 'close');
  const status = control('span', 'pdf-status');
  status.setAttribute('role', 'status');
  bar.append(prev, number, total, next, element('i', 'divider'), minus, zoom, plus, status, read, close);
  const view = control('div', 'pdf-view');
  view.tabIndex = 0;
  const sheet = control('div', 'pdf-sheet');
  const figure = session ? figurePanel(sheet, options) : null;
  view.append(sheet);
  dialog.append(bar, view);
  if (figure) dialog.append(figure.panel);

  let data, request, image, marks, anchor, scale = 100;
  function dispose() {
    if (active !== dispose) return;
    active = null;
    request?.abort();
    figure?.hide();
    dialog.close();
    dialog.remove();
  }
  active = dispose;
  close.onclick = dialog.onclose = dispose;
  dialog.oncancel = e => { e.preventDefault(); dispose(); };
  function controls() {
    number.disabled = read.disabled = !data || !!request;
    prev.disabled = number.disabled || data.page === 1;
    next.disabled = number.disabled || data.page === data.pages;
    minus.disabled = scale <= 50;
    plus.disabled = scale >= 300;
    zoom.textContent = scale + '%';
    if (data) {
      number.value = data.page;
      total.textContent = '/ ' + data.pages;
    }
  }
  function resize(factor) {
    const x = (view.scrollLeft + view.clientWidth / 2 - sheet.offsetLeft) / sheet.offsetWidth;
    const y = (view.scrollTop + view.clientHeight / 2 - sheet.offsetTop) / sheet.offsetHeight;
    scale = factor;
    sheet.style.width = scale + '%';
    if (data) {
      view.scrollLeft = sheet.offsetLeft + x * sheet.offsetWidth - view.clientWidth / 2;
      view.scrollTop = sheet.offsetTop + y * sheet.offsetHeight - view.clientHeight / 2;
    }
    controls();
  }
  minus.onclick = () => resize(scale - 25);
  plus.onclick = () => resize(scale + 25);
  zoom.onclick = () => resize(100);
  function hideFigure() {
    figure?.hide();
    read.setAttribute('aria-pressed', false);
  }
  read.onclick = () => {
    if (!figure.panel.hidden) return hideFigure();
    read.setAttribute('aria-pressed', true);
    figure.show(image, marks[0], data.page === anchor ? context : '');
  };
  async function load(location) {
    hideFigure();
    request = new AbortController();
    const { signal } = request;
    controls();
    status.textContent = tr('正在渲染…', 'Rendering…');
    try {
      const result = await fileRequest('pdf/page', file, mode, location, signal);
      if (signal.aborted) return;
      const img = element('img');
      img.draggable = false;
      img.alt = tr(`PDF 第 ${result.page} 页`, `PDF page ${result.page}`);
      img.src = result.image;
      await img.decode();
      if (signal.aborted) return;
      image = img;
      data = result;
      anchor ??= data.page;
      sheet.replaceChildren(img);
      marks = (data.boxes || []).filter(b => b.line >= line && b.line <= end);
      for (const box of marks) {
        const mark = element('span', 'pdf-mark');
        place(mark, box);
        sheet.append(mark);
      }
      if (figure) sheet.append(figure.crop);
      view.scrollTop = view.scrollLeft = 0;
      sheet.querySelector('.pdf-mark')?.scrollIntoView({ block: 'center', inline: 'center' });
      status.textContent = marks.length ? tr('已定位原文', 'Passage located') :
        data.page === anchor && line ? tr('仅定位到页', 'Page match only') : '';
    } catch (e) {
      if (!signal.aborted) status.textContent = errors[e.message] || e.message;
    } finally {
      request = null;
      controls();
    }
  }
  prev.onclick = () => load({ page: data.page - 1 });
  next.onclick = () => load({ page: data.page + 1 });
  number.onfocus = () => number.select();
  number.onblur = () => { if (data) number.value = data.page; };
  dialog.onkeydown = e => {
    e.stopPropagation();
    if (e.isComposing || e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.target === number && e.key === 'Enter') {
      const page = Number(number.value);
      if (Number.isInteger(page) && page > 0 && page <= data.pages && page !== data.page) load({ page });
      else number.value = data.page;
      view.focus();
    }
    if (e.target.matches('input,textarea,#figure-crop')) return;
    if (e.key === 'ArrowLeft') prev.click();
    if (e.key === 'ArrowRight') next.click();
  };
  document.body.append(dialog);
  dialog.showModal();
  view.focus();
  load(line ? { line } : { page });
}
