import { t, readPref, remember } from './ui.mjs';

const token = location.hash.slice(1) || readPref('session', '');
if (location.hash) {
  remember('session', token);
  if (readPref('session') === token) history.replaceState(null, '', location.pathname);
}

async function request(path, init) {
  init.headers.Authorization = 'Bearer ' + token;
  let response;
  try {
    response = await fetch('/api/' + path, init);
  } catch (error) {
    if (error.name === 'AbortError') throw error;
    throw new Error(t('Cannot reach Diffrail. Check that the local process is running.'));
  }
  if (response.ok || response.status === 304) return response;
  const message = {
    401: 'Open the complete link from the Diffrail terminal.',
    409: 'The file changed. Refresh and try again.',
    413: 'Preview exceeds 4 MiB or 100,000 lines.',
  }[response.status] ?? (await response.json()).error;
  throw Object.assign(new Error(t(message)), { status: response.status });
}

export async function list(mode, tag, force, signal) {
  const headers = tag && !force ? { 'If-None-Match': tag } : {};
  const res = await request('files?mode=' + mode + (force ? '&force=1' : ''), { headers, signal });
  if (res.status === 304) return null;
  return { ...await res.json(), tag: res.headers.get('ETag') };
}

export async function fileRequest(endpoint, file, mode, extra = {}, signal) {
  const res = await request(endpoint, {
    signal, method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ path: file.path, revision: file.revision, mode, ...extra }),
  });
  return endpoint === 'patch' ? res.text() : res.json();
}
