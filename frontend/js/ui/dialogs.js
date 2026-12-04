// libadwaita-style dialogs on <dialog>: never alert/confirm/prompt.
import { get, enc } from '../api.js';
import { esc, fmtSize, fmtFull, dirname, splitExt, basename } from '../util.js';
import { isDesktop, startup } from '../desktop.js';
import { iconHTML, THUMB_EXT, extOf } from './icons.js';
import { toast } from './toast.js';

/** True while a dialog is open (the file view then ignores keys). */
export const dialogOpen = () => !!document.querySelector('dialog[open]');

/** Opens a modal dialog around html; resolves with whatever `done` is called with (null on Esc). */
function modal(html, setup) {
  return new Promise((resolve) => {
    const d = document.createElement('dialog');
    d.innerHTML = html;
    document.body.append(d);
    let result = null;
    const done = (v) => { result = v; d.close(); };
    d.addEventListener('close', () => {
      d.remove();
      // focus goes back to the file view, not to whatever opened the dialog
      if (!document.querySelector('dialog[open]')) document.getElementById('view')?.focus({ preventScroll: true });
      resolve(result);
    });
    d.addEventListener('keydown', (e) => e.stopPropagation()); // keys stay in the dialog
    d.addEventListener('contextmenu', (e) => e.preventDefault());
    d.showModal();
    setup?.(d, done);
  });
}

/**
 * A question with buttons. buttons: [{ label, value, kind: 'suggested'|'destructive' }].
 * checkbox: label of an "Apply to all" box. Resolves { value, checked } or null.
 */
export function choose({ title, body = '', buttons, checkbox }) {
  const html = `<div class="dlg center" role="alertdialog" aria-labelledby="dlg-t">
    <h3 id="dlg-t">${esc(title)}</h3>${body ? `<p>${esc(body)}</p>` : ''}
    ${checkbox ? `<label class="check"><input type="checkbox" id="dlg-all"> ${esc(checkbox)}</label>` : ''}
    <div class="buttons">${buttons.map((b, i) => `<button type="button" class="btn ${b.kind || ''}" data-i="${i}">${esc(b.label)}</button>`).join('')}</div>
  </div>`;
  return modal(html, (d, done) => {
    d.querySelectorAll('.buttons button').forEach((b) => b.addEventListener('click', () => {
      const v = buttons[+b.dataset.i].value;
      done(v == null ? null : { value: v, checked: !!d.querySelector('#dlg-all')?.checked });
    }));
    // the safe default gets focus, as in GNOME
    d.querySelector('.buttons button')?.focus();
  });
}

/** A yes/no question; resolves true or false. */
export async function confirmDialog({ title, body, ok, danger = false }) {
  const r = await choose({ title, body, buttons: [{ label: 'Cancel', value: null }, { label: ok, value: true, kind: danger ? 'destructive' : 'suggested' }] });
  return !!r;
}

/**
 * New Folder / Rename popover. The name without its extension is preselected.
 * submit(name) may throw; the error is shown and the dialog stays open.
 * Resolves the submitted name, or null.
 */
export function promptName({ title, value = '', action, isDir = false, submit }) {
  const html = `<form class="dlg name-dlg" method="dialog">
    <label for="dlg-name">${esc(title)}</label>
    <input id="dlg-name" autocomplete="off" spellcheck="false" maxlength="200" value="${esc(value)}">
    <div class="err" role="alert" hidden></div>
    <div class="buttons"><button type="button" class="btn" data-cancel>Cancel</button><button type="submit" class="btn suggested">${esc(action)}</button></div>
  </form>`;
  return modal(html, (d, done) => {
    const input = d.querySelector('input');
    const err = d.querySelector('.err');
    const ok = d.querySelector('[type=submit]');
    const check = () => {
      const n = input.value;
      let msg = '';
      if (n.includes('/')) msg = 'Names cannot contain “/”.';
      else if (n.startsWith('.')) msg = 'Names cannot start with a dot.';
      else if (n === '.' || n === '..') msg = `“${n}” is not a valid name.`;
      err.textContent = msg;
      err.hidden = !msg;
      ok.disabled = !!msg || !n.trim();
    };
    input.addEventListener('input', check);
    check();
    input.focus();
    input.setSelectionRange(0, splitExt(value, isDir)[0].length);
    d.querySelector('[data-cancel]').addEventListener('click', () => done(null));
    d.querySelector('form').addEventListener('submit', async (e) => {
      e.preventDefault();
      const name = input.value.trim();
      if (ok.disabled) return;
      ok.disabled = true;
      try {
        await submit(name);
        done(name);
      } catch (ex) {
        err.textContent = ex.message;
        err.hidden = false;
        ok.disabled = false;
        input.focus();
      }
    });
  });
}

const TYPE_LABEL = { image: 'Image', pdf: 'PDF document', document: 'Document', sheet: 'Spreadsheet', slides: 'Presentation',
  archive: 'Archive', audio: 'Audio', video: 'Video', other: 'File' };

const row = (k, v, cls = '') => (v === '' || v == null ? '' : `<dt>${esc(k)}</dt><dd class="${cls}">${v}</dd>`);

/** The type of an entry as Properties writes it. */
export const typeLabel = (type, mime) => `${TYPE_LABEL[type] || 'File'}${mime ? ` (${mime})` : ''}`;

/**
 * A Properties dialog for entry: its icon, name, rows [[label, text]] (empty
 * text skips a row) and an optional SHA-256 with a copy button.
 */
export function showInfo(entry, rows, sha256 = '') {
  const sha = sha256
    ? `<span class="hash">${esc(sha256)}</span><button type="button" class="copy-btn" aria-label="Copy SHA-256" title="Copy SHA-256"><i class="ic ic-copy"></i></button>`
    : '';
  const html = `<div class="dlg props" aria-labelledby="dlg-t">
    <div class="head">${iconHTML(entry)}<h3 id="dlg-t">${esc(entry.name)}</h3></div>
    <dl>${rows.map(([k, v]) => row(k, v === '' || v == null ? v : esc(v))).join('')}${row('SHA-256', sha)}</dl>
    <div class="buttons"><button type="button" class="btn" data-close>Close</button></div>
  </div>`;
  return modal(html, (d, done) => {
    d.querySelector('[data-close]').addEventListener('click', () => done(null));
    d.querySelector('[data-close]').focus();
    d.querySelector('.copy-btn')?.addEventListener('click', async () => {
      try { await navigator.clipboard.writeText(sha256); toast('SHA-256 copied'); } catch { toast('Could not copy: select the hash and copy it', { error: true }); }
    });
  });
}

/** "Home/Pictures" for "/Pictures/x.jpg"'s folder. */
export const locationOf = (dir) => (dir === '/' ? 'Home' : 'Home' + dir);

/** Properties of one file or folder: icon, type, size, location, dates, inode, SHA-256. */
export async function showProperties(path) {
  const i = await get('/api/fs/info?path=' + enc(path));
  const ext = extOf(i.name);
  const e = { ...i, src: { kind: 'fs', path: i.path },
    thumb: !i.isDir && THUMB_EXT.has(ext) ? `/api/fs/raw?path=${enc(i.path)}&v=${i.inode}` : '' };
  await showInfo(e, [
    ['Type', i.isDir ? 'Folder' : typeLabel(i.type, i.mime)],
    ['Size', i.isDir ? '' : `${fmtSize(i.size)} (${i.size.toLocaleString()} bytes)`],
    ['Location', i.path === '/' ? '' : locationOf(dirname(i.path))],
    ['Created', fmtFull(i.created && !i.created.startsWith('0001') ? i.created : '')],
    ['Modified', fmtFull(i.mtime)],
    ['Inode', String(i.inode)],
  ], i.sha256);
}

/** Properties of several items: how many and their size. */
export function showMultiProperties(entries) {
  const files = entries.filter((e) => !e.isDir);
  const size = files.reduce((s, e) => s + (e.size || 0), 0);
  const html = `<div class="dlg props center" aria-labelledby="dlg-t">
    <h3 id="dlg-t">${entries.length} items</h3>
    <dl>${row('Contents', esc(`${files.length} files, ${entries.length - files.length} folders`))}${row('Size', esc(fmtSize(size)))}</dl>
    <div class="buttons"><button type="button" class="btn" data-close>Close</button></div></div>`;
  return modal(html, (d, done) => {
    d.querySelector('[data-close]').addEventListener('click', () => done(null));
    d.querySelector('[data-close]').focus();
  });
}

/** A dialog with text and a Close button. */
function showText(html) {
  return modal(`${html}<div class="buttons"><button type="button" class="btn" data-close>Close</button></div></div>`, (d, done) => {
    d.querySelector('[data-close]').addEventListener('click', () => done(null));
    d.querySelector('[data-close]').focus();
  });
}

/** About, with the honest note on how deletion works on this disk. */
export const showAbout = () => showText(`<div class="dlg center" aria-labelledby="dlg-t">
    <img src="/icons/folder.svg" alt="" width="72" height="72" style="margin:0 auto">
    <h3 id="dlg-t">${isDesktop ? 'Files Recovery' : 'Files'}</h3>
    ${isDesktop ? `<p>Version ${esc(startup.version)}</p>` : ''}
    <p>A copy of Ubuntu's Files app running on a real ext4 virtual disk (${esc(isDesktop ? startup.dir : 'disk/web.img')}), with a Trash and a Recover page.</p>
    <p>Honest note: this app deletes with debugfs, which keeps the deleted inode's extent tree, so inode recovery works well here.
    A real kernel delete on ext4 clears it; on a real disk only journal copies and signature carving could help.
    Every file you add can reuse a deleted file's inode or blocks and destroy it.</p>
    ${isDesktop ? '<p>Licence: none has been chosen for this app yet. It is built with Wails (MIT licence) and uses GTK and WebKitGTK (LGPL).</p>' : ''}`);

const SHORTCUTS = [
  ['Open', 'Enter'], ['Back, forward, up', 'Alt+Left, Right, Up'], ['Home', 'Alt+Home'], ['Type a path', 'Ctrl+L'], ['Search', 'Ctrl+F'],
  ['Select all', 'Ctrl+A'], ['Copy, cut, paste', 'Ctrl+C, X, V'], ['Undo', 'Ctrl+Z'], ['New folder', 'Shift+Ctrl+N'], ['Rename', 'F2'],
  ['Move to Trash', 'Delete'], ['Delete permanently', 'Shift+Delete'], ['Properties', 'Alt+Enter'], ['Show hidden files', 'Ctrl+H'],
  ['List view, grid view', 'Ctrl+1, 2'], ['Copy or ask while dragging', 'Ctrl, Alt'],
  ...(isDesktop ? [['Full screen', 'F11'], ['Quit', 'Ctrl+Q']] : []),
];

export const showShortcuts = () => showText(`<div class="dlg props" aria-labelledby="dlg-t"><h3 id="dlg-t">Keyboard Shortcuts</h3>
  <dl>${SHORTCUTS.map(([what, keys]) => row(what, esc(keys))).join('')}</dl>`);

/** Lets a module build its own dialog with the same shell (folder chooser). */
export { modal };
