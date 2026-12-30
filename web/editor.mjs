import { $, t, copy, toast } from './ui.mjs';
import { fileRequest } from './api.mjs';

const input = $('text');

export class Editor {
  active = false;
  busy = false;

  constructor(onClose) {
    this.onClose = onClose;
    $('cancel').onclick = () => this.close();
    $('save').onclick = () => this.save();
    $('copy-draft').onclick = () => copy(input.value, 'Draft copied');
    $('reload').onclick = () => this.close(true);
    input.oninput = () => this.update();
    input.addEventListener('selectionchange', () => this.caret());
    addEventListener('beforeunload', event => {
      if (this.active && this.dirty()) {
        event.preventDefault();
        event.returnValue = true;
      }
    });
    input.onkeydown = event => {
      if (event.isComposing) return;
      if (event.key === 'Tab' && !event.shiftKey && !event.ctrlKey && !event.metaKey && input.selectionStart === input.selectionEnd) {
        event.preventDefault();
        input.setRangeText('\t', input.selectionStart, input.selectionEnd, 'end');
        this.update();
      }
    };
  }

  dirty() {
    return this.doc && this.doc.text !== input.value;
  }

  update() {
    $('save').disabled = !this.dirty() || this.busy || !$('conflict').hidden;
    $('cancel').disabled = this.busy;
    input.readOnly = this.busy;
    this.caret();
  }

  caret() {
    if (!this.active) return;
    const pos = input.selectionDirection === 'backward' ? input.selectionStart : input.selectionEnd;
    const before = input.value.slice(0, pos);
    let line = 1;
    for (let i = before.indexOf('\n'); i !== -1; i = before.indexOf('\n', i + 1)) line++;
    $('caret').textContent = 'Ln ' + line + ', Col ' + (pos - before.lastIndexOf('\n'));
  }

  async open(file, mode, line) {
    if (this.active || this.busy) return;
    this.busy = true;
    this.lockNavigation(true);
    try {
      this.doc = await fileRequest('read', file, mode);
      this.file = file;
      this.mode = mode;
      this.active = true;
      this.show(true);
      input.value = this.doc.text;
      $('eol').textContent = 'UTF-8  ·  ' + this.doc.eol;
      input.focus();
      let pos = 0;
      for (let i = 1; i < line; i++) {
        const next = this.doc.text.indexOf('\n', pos);
        if (next < 0) break;
        pos = next + 1;
      }
      input.setSelectionRange(pos, pos);
      input.scrollTop = Math.max(0, (line - 6) * parseFloat(getComputedStyle(input).lineHeight));
    } catch (e) {
      this.lockNavigation(false);
      toast(e.message);
      if (e.status === 409) this.onClose(null);
    } finally {
      this.busy = false;
      this.update();
    }
  }

  check(files) {
    if (!files.some(f => f.path === this.file.path && f.revision === this.file.revision)) {
      $('conflict').hidden = false;
      this.update();
    }
  }

  async save() {
    if (this.busy || !this.active || $('save').disabled) return;
    this.busy = true;
    this.update();
    try {
      this.doc = await fileRequest('save', this.file, this.mode, {text: input.value, version: this.doc.version});
      toast('Saved');
      this.finish(false);
    } catch (e) {
      if (e.status === 409) $('conflict').hidden = false;
      else toast(e.message);
    } finally {
      this.busy = false;
      this.update();
    }
  }

  close(reopen = false) {
    if (this.busy || (this.dirty() && !confirm(t('Discard your unsaved edits?')))) return;
    this.finish(reopen);
  }

  finish(reopen) {
    this.active = false;
    this.doc = null;
    input.value = '';
    this.show(false);
    this.lockNavigation(false);
    this.onClose(reopen ? this.file.path : null);
  }

  // Lock the comparison before awaiting /read, not just after the textarea
  // appears. The editor must always belong to the path in the toolbar.
  lockNavigation(open) {
    if (open && !$('shade').hidden) $('close-rail').click();
    $('rail').inert = open;
    $('mode').disabled = open;
    $('layout').inert = open;
    $('tools').inert = open;
    $('settings').disabled = open;
    $('ai-toggle').disabled = open;
    $('toggle-rail').disabled = open;
  }

  show(open) {
    $('viewer').hidden = $('tools').hidden = $('hints').hidden = open;
    $('editor').hidden = $('editing').hidden = !open;
    $('conflict').hidden = true;
  }
}
