import { $, t, toast } from './ui.mjs';
import { post } from './api.mjs';
import { tr } from './summary-view.mjs';

const base = $('ai-base');
const model = $('ai-model');
const key = $('ai-key');
const save = $('ai-save-profile');
const remove = $('ai-delete-profile');
const autoOpen = $('ai-auto-open');
const persist = $('ai-persist');

export function setStartup(savedId, enabled) {
  return post('ai/profile', { action: 'startup', expectedId: savedId, autoOpen: enabled });
}

// The chooser must allow disabling automatic requests before a private
// source is opened, without showing model fields or starting a review.
export async function welcomeSettings() {
  const label = $('welcome-startup');
  const input = label.querySelector('input');
  if (input.disabled) return;
  input.disabled = true;
  try {
    const data = await post('ai/profile', { action: 'read' });
    label.hidden = !data.savedId;
    input.checked = !!data.autoOpen;
    input.onchange = async () => {
      if (input.checked && !confirm(t($('ai-startup-note').dataset.t))) {
        input.checked = false;
        return;
      }
      input.disabled = true;
      try {
        const next = await setStartup(data.savedId, input.checked);
        input.checked = !!next.autoOpen;
      } catch (e) {
        input.checked = !input.checked;
        toast(e.message);
      } finally {
        input.disabled = false;
      }
    };
  } finally {
    input.disabled = false;
  }
}

// Only metadata comes back to this tab. A saved ID is a reference to one
// version of one endpoint, never a replacement value for the password field.
export class ModelProfile {
  constructor(endSession, notice) {
    this.endSession = endSession;
    this.notice = notice;
    model.placeholder = tr('填写服务商提供的模型名称', 'Model name from your provider');
    for (const field of [base, model, key]) field.oninput = () => {
      this.edited = true;
      if (field === base) key.value = '';
      if (this.data?.savedId) this.syncStartup();
      this.draw();
    };
    autoOpen.onchange = () => {
      if (this.matchesSaved) this.change('startup');
      else this.draw();
    };
    save.onclick = () => this.change('save');
    remove.onclick = () => this.change('delete');
  }

  load() {
    return this.loaded ??= this.read();
  }

  async read() {
    try {
      this.data = await post('ai/profile', { action: 'read' });
      // A slow local read must not overwrite a draft or attach an unseen key.
      if (this.data.savedId && !this.edited && !this.locked && !key.value) return this.restore();
      // A new profile offers automatic startup on save. Using the form
      // once must neither grant permission nor enable the disk cache.
      const { supported, savedId, changed, unreadable } = this.data;
      autoOpen.checked = !!supported && !savedId && !changed && !unreadable;
    } catch (e) {
      if (e.status === 503) this.data = { supported: true, unreadable: true };
      else this.notice(e.message);
    }
    this.draw();
  }

  // Disk caching can be inherited from automatic startup or from a
  // restored review. Neither should carry over into a temporary review.
  cacheByDefault(enabled) {
    this.cachedByDefault = enabled;
    persist.checked = enabled;
  }

  syncStartup() {
    const enabled = this.matchesSaved && !!this.data.autoOpen;
    // A running review owns its cache setting. Apply any change to the
    // default only on unlock, leaving manual choices alone between edits.
    if (!this.locked && enabled !== !!this.cachedByDefault) this.cacheByDefault(enabled);
    autoOpen.checked = enabled;
  }

  restore() {
    this.useSaved = !!this.data.savedId;
    base.value = this.data.baseUrl || base.defaultValue;
    model.value = this.data.model || '';
    key.value = '';
    this.syncStartup();
    this.draw();
  }

  // A 410 may also mean another viewer replaced or deleted the profile.
  // Reload metadata on the settings screen, without starting a new review.
  expired() {
    if (!this.data?.savedId) return;
    this.edited = !this.usingSaved;
    this.loaded = null;
    this.useSaved = false;
    this.data = null;
    $('ai-profile-actions').hidden = true;
    $('ai-startup-option').hidden = true;
  }

  get savedKey() {
    return this.useSaved && this.data.hasKey && base.value.trim() === this.data.baseUrl && !key.value;
  }

  get matchesSaved() {
    return !!this.data?.savedId && this.useSaved && (!this.locked || this.usingSaved) && !key.value &&
      base.value.trim() === this.data.baseUrl && model.value.trim() === this.data.model;
  }

  credentials() {
    if (!model.value.trim()) {
      this.notice(t('invalid AI model'));
      model.focus();
      return;
    }
    return { baseUrl: base.value.trim(), model: model.value.trim(), key: key.value.trim(),
      savedId: this.savedKey || this.matchesSaved ? this.data.savedId : undefined };
  }

  clearKey() {
    key.value = '';
    if (this.data?.savedId || this.cachedByDefault) this.syncStartup();
    this.draw();
  }

  lock(locked, savedId) {
    if (locked && !this.locked) this.usingSaved = !!savedId;
    this.locked = base.readOnly = model.readOnly = key.disabled = locked;
    if (locked) {
      base.value = base.value.trim();
      model.value = model.value.trim();
    }
    this.clearKey();
  }

  draw() {
    key.placeholder = this.locked ? tr('已在本机会话中配置', 'Configured for this session') :
      this.savedKey ? t('Saved') : tr('本机接口可留空', 'Optional for local servers');
    if (!this.data?.supported) return;
    const { savedId, unreadable, changed } = this.data;
    save.hidden = this.locked || !!unreadable || !!changed;
    // Saving again would invalidate other tabs using this revision.
    save.disabled = this.matchesSaved;
    save.textContent = !save.disabled && autoOpen.checked ?
      tr('保存到本机并开启自动总结', 'Save locally & enable auto summaries') : t('Save locally');
    $('ai-startup-option').hidden = !!unreadable || !!changed || this.locked && !this.matchesSaved;
    remove.hidden = !savedId && !unreadable;
    $('ai-profile-actions').hidden = save.hidden && remove.hidden;
    let hint = tr('保存后由当前 Windows 账户加密，下次打开生效。临时使用可直接生成。',
      'Windows encrypts saved settings for next time. Generate without saving to use them once.');
    if (changed) hint = tr('本机配置已更改。请刷新页面或手动填写。',
      'Saved settings changed. Reload the page or enter settings manually.');
    else if (unreadable) hint = tr('无法读取本机配置。可手动填写，或删除后重新保存。',
      'Cannot read saved settings. Enter them manually or delete and save again.');
    else if (this.locked && !this.usingSaved) hint = tr('本次使用临时设置，会话闲置 30 分钟后失效。',
      'Using temporary settings. The session expires after 30 minutes of inactivity.');
    else if (this.locked) hint = tr('结束会话后仍保留本机配置。', 'Ending this session keeps your saved settings.');
    else if (this.savedKey) hint = tr('密钥已用当前 Windows 账户加密。更换接口需重新填写。',
      'Windows encrypted your key for this account. A different endpoint needs its own key.');
    else if (save.disabled) hint = tr('接口地址和模型已保存。', 'Endpoint and model saved.');
    $('ai-key-note').textContent = hint;
  }

  report(error) {
    if (error.message === 'saved AI settings changed') {
      this.useSaved = false;
      this.data = { supported: true, changed: true };
      this.syncStartup();
      this.draw();
      this.notice($('ai-key-note').textContent);
    } else if (error.message === 'saved AI settings unavailable') {
      this.notice(tr('无法访问本机配置。请刷新重试，或手动填写后直接生成。',
        'Saved settings unavailable. Reload or enter settings and generate without saving.'));
    } else this.notice(error.message);
  }

  async change(action) {
    const setup = $('ai-setup');
    if (setup.inert) return;
    const { savedId, baseUrl, model: name } = this.data;
    const request = { action, expectedId: savedId || '' };
    if (action === 'save') {
      const fields = this.credentials();
      if (!fields) return;
      Object.assign(request, fields, { autoOpen: autoOpen.checked });
    } else if (action === 'delete') {
      const message = tr('删除本机模型配置并结束当前会话？主题缓存会保留。',
        'Delete saved settings and end this session? Cached topics will be kept.');
      if (!confirm(savedId ? message + '\n\n' + name + '\n' + baseUrl : message)) return;
    }
    setup.inert = true;
    this.notice();
    try {
      if (action === 'startup') {
        this.data = await setStartup(savedId, autoOpen.checked);
        this.syncStartup();
        return;
      }
      if (action === 'delete' && this.locked) await this.endSession();
      this.data = await post('ai/profile', request);
      this.restore();
      toast(action === 'save' ? tr('模型配置已保存到本机', 'Model settings saved locally') :
        tr('已删除本机配置', 'Saved settings deleted'));
    } catch (e) {
      if (action === 'startup') autoOpen.checked = !!this.data.autoOpen;
      this.report(e);
    } finally {
      setup.inert = false;
    }
  }
}
