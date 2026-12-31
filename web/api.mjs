import { t, readPref, remember, toast } from './ui.mjs';

const [linkToken, linkView = ''] = location.hash.slice(1).split('.');
const token = linkToken || readPref('session', '');
export const sourceID = linkToken ? linkView : readPref('source', '');
if (location.hash) {
  remember('session', token);
  remember('source', sourceID);
  if (readPref('session') === token && readPref('source') === sourceID) history.replaceState(null, '', location.pathname);
}

export function switchSource(id = '') {
  // Transfer the session through the URL fragment even when storage is
  // unavailable. The next page removes it after capturing the new view.
  history.replaceState(null, '', location.pathname + '#' + token + (id ? '.' + id : ''));
  location.reload();
}

async function request(path, init) {
  init.headers.Authorization = 'Bearer ' + token;
  if (sourceID) init.headers['X-Diffrail-View'] = sourceID;
  let response;
  try {
    response = await fetch('/api/' + path, init);
  } catch (error) {
    if (error.name === 'AbortError') throw error;
    throw new Error(t('Cannot reach Diffrail. Check that the local process is running.'));
  }
  if (response.ok || response.status === 304) return response;
  const details = await response.json().catch(() => ({}));
  const message = {
    401: 'Open the complete link from the Diffrail terminal.',
    409: 'The file changed. Refresh and try again.',
    413: path === 'open' ? details.error : 'Preview exceeds 4 MiB or 100,000 lines.',
  }[response.status] ?? details.error ?? response.statusText;
  throw Object.assign(new Error(t(message)), { status: response.status, usage: details.usage, requested: details.requested });
}

export async function openSource(body, signal) {
  const res = await request('open', {
    signal, method: 'POST',
    headers: typeof body === 'string' ? { 'Content-Type': 'application/json' } : {},
    body: typeof body === 'string' ? JSON.stringify({ url: body }) : body,
  });
  return (await res.json()).id;
}

export async function list(mode, tag, force, signal, initial = false) {
  const headers = tag && !force ? { 'If-None-Match': tag } : {};
  const res = await request('files?mode=' + mode + (force ? '&force=1' : '') + (initial ? '&initial=1' : ''), { headers, signal });
  if (res.status === 304) return null;
  return { ...await res.json(), tag: res.headers.get('ETag'), startup: res.headers.get('X-Diffrail-Startup') === '1' };
}

export async function post(endpoint, body, signal) {
  const res = await request(endpoint, {
    signal, method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body), keepalive: endpoint === 'ai/forget',
  });
  if (res.status === 204) return;
  if (endpoint === 'patch') return res.text();
  const result = await res.json();
  if (result?.cacheWarning) toast('topic cache unavailable');
  return result;
}

export function fileRequest(endpoint, file, mode, extra = {}, signal) {
  return post(endpoint, { path: file.path, revision: file.revision, mode, ...extra }, signal);
}
