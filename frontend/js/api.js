// fetch wrapper for the JSON API. Errors become ApiError {message, code, status, body}.
import { toastError } from './ui/toast.js';
import { isDesktop } from './desktop.js';

export class ApiError extends Error {
  constructor(message, code, status, body) {
    super(message);
    this.code = code;
    this.status = status;
    this.body = body;
  }
}

export const enc = encodeURIComponent;

/** Calls the API and returns the decoded JSON, or throws ApiError. */
export async function api(method, url, body) {
  const opt = { method, headers: {} };
  if (body !== undefined) {
    opt.headers['Content-Type'] = 'application/json';
    opt.body = JSON.stringify(body);
  }
  let r;
  try {
    r = await fetch(url, opt);
  } catch {
    throw new ApiError('The Files server is not reachable.', 'offline', 0, null);
  }
  let data = null;
  try { data = await r.json(); } catch { /* empty or not JSON */ }
  if (!r.ok) throw new ApiError(data?.error || r.statusText, data?.code || 'http_' + r.status, r.status, data);
  return data;
}

export const get = (url) => api('GET', url);
export const post = (url, body = {}) => api('POST', url, body);

/** Runs fn and shows any error as a red toast. Returns fn's result, or undefined on error. */
export async function attempt(fn) {
  try { return await fn(); } catch (e) { toastError(e); return undefined; }
}

/** Saves text as the file path (the editor's Ctrl+S). */
export async function putText(path, text) {
  let r;
  try {
    r = await fetch('/api/fs/content?path=' + enc(path), { method: 'PUT', headers: { 'Content-Type': 'text/plain; charset=utf-8' }, body: text });
  } catch {
    throw new ApiError('The Files server is not reachable.', 'offline', 0, null);
  }
  let data = null;
  try { data = await r.json(); } catch { /* empty or not JSON */ }
  if (!r.ok) throw new ApiError(data?.error || r.statusText, data?.code || 'http_' + r.status, r.status, data);
  return data;
}

/** URL of a file's bytes. v (e.g. the inode) busts the image cache after a file is replaced. */
export const rawURL = (path, { download = false, v = '' } = {}) =>
  `/api/fs/raw?path=${enc(path)}${download ? '&download=1' : ''}${v ? '&v=' + v : ''}`;

/** Uploads one file into dir with upload progress; resolves to its new path. In the desktop file can be { id, name, size }: a file the user chose. */
export function uploadFile(dir, file, onProgress) {
  if (file.id !== undefined) return post('/api/desktop/upload', { id: file.id, dir, name: file.name }).then((r) => r.path);
  const fd = new FormData();
  fd.append('files', file, file.name);
  // WebKitGTK crashes on a form sent to wails:// with XMLHttpRequest. Wails repairs fetch only, which has no progress.
  if (isDesktop) return uploadForm(dir, file, fd);
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', '/api/fs/upload?path=' + enc(dir));
    xhr.upload.onprogress = (e) => onProgress?.(e.loaded);
    xhr.onload = () => {
      let data = null;
      try { data = JSON.parse(xhr.responseText); } catch { /* not JSON */ }
      if (xhr.status === 200 && data?.paths?.length) resolve(data.paths[0]);
      else reject(new ApiError(data?.error || `Upload of ${file.name} failed`, data?.code || 'http_' + xhr.status, xhr.status, data));
    };
    xhr.onerror = () => reject(new ApiError('The Files server is not reachable.', 'offline', 0, null));
    xhr.send(fd);
  });
}

async function uploadForm(dir, file, fd) {
  let r;
  try {
    r = await fetch('/api/fs/upload?path=' + enc(dir), { method: 'POST', body: fd });
  } catch {
    throw new ApiError('The Files server is not reachable.', 'offline', 0, null);
  }
  let data = null;
  try { data = await r.json(); } catch { /* not JSON */ }
  if (r.ok && data?.paths?.length) return data.paths[0];
  throw new ApiError(data?.error || `Upload of ${file.name} failed`, data?.code || 'http_' + r.status, r.status, data);
}
