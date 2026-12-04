// Small helpers shared by every module.

const ESC = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
/** HTML-escapes text for innerHTML templates. */
export const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ESC[c]);

export const $ = (sel, root = document) => root.querySelector(sel);

/** Sizes as GNOME shows them (decimal units). */
export function fmtSize(n) {
  if (n == null) return '';
  if (n < 1000) return n === 1 ? '1 byte' : `${n} bytes`;
  const units = ['kB', 'MB', 'GB', 'TB'];
  let v = n / 1000, i = 0;
  while (v >= 1000 && i < units.length - 1) { v /= 1000; i++; }
  return `${v < 10 ? v.toFixed(1) : Math.round(v)} ${units[i]}`;
}

const pad = (n) => String(n).padStart(2, '0');

/** Dates as Nautilus lists them: "01:15", "Yesterday 21:40", "30 Nov", "30 Nov 2025". */
export function fmtDate(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  if (isNaN(d) || d.getFullYear() < 1980) return '';
  const now = new Date();
  const time = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const day = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const diff = Math.round((day(now) - day(d)) / 86400000);
  if (diff === 0) return time;
  if (diff === 1) return `Yesterday ${time}`;
  const md = d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
  return d.getFullYear() === now.getFullYear() ? md : `${md} ${d.getFullYear()}`;
}

/** A full local date and time, for Properties. */
export const fmtFull = (iso) => (iso ? new Date(iso).toLocaleString() : '');

export const basename = (p) => (p === '/' ? 'Home' : p.slice(p.lastIndexOf('/') + 1));
export const dirname = (p) => { const i = p.lastIndexOf('/'); return i <= 0 ? '/' : p.slice(0, i); };
export const join = (dir, name) => (dir === '/' ? '/' + name : dir + '/' + name);
/** True when p is dir or inside it. */
export const isUnder = (p, dir) => p === dir || dir === '/' || p.startsWith(dir + '/');

/** "photo.jpg" → ["photo", ".jpg"]; dot-files and folders have no extension. */
export function splitExt(name, isDir = false) {
  const i = name.lastIndexOf('.');
  return isDir || i <= 0 ? [name, ''] : [name.slice(0, i), name.slice(i)];
}

/** True when keyboard input belongs to a text field, not to the file view. */
export const isTyping = (el) => !!el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));

/** “name” with typographic quotes, as GNOME writes file names in messages. */
export const quoted = (name) => `“${name}”`;

export const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;
