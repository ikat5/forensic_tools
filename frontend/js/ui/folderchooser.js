// Move to… / Copy to…: a folder chooser (places + folder list + New Folder + Cancel / Select).
import { get, post, enc } from '../api.js';
import { esc, join } from '../util.js';
import { modal, promptName } from './dialogs.js';
import { toastError } from './toast.js';

const PLACES = [['Home', '/', 'home'], ['Desktop', '/Desktop', 'desktop'], ['Documents', '/Documents', 'documents'],
  ['Downloads', '/Downloads', 'downloads'], ['Music', '/Music', 'music'], ['Pictures', '/Pictures', 'pictures'], ['Videos', '/Videos', 'videos']];

/** Resolves the chosen folder path, or null. */
export function chooseFolder({ title, start = '/' }) {
  const html = `<div class="dlg chooser" aria-labelledby="dlg-t">
    <div class="top"><button type="button" class="btn small" data-cancel>Cancel</button><strong id="dlg-t">${esc(title)}</strong><button type="button" class="btn small suggested" data-select>Select</button></div>
    <div class="body"><div class="side">${PLACES.map(([n, p, g]) => `<button type="button" data-place="${esc(p)}"><i class="ic ic-${g}"></i>${esc(n)}</button>`).join('')}</div>
    <div class="folders" role="listbox" aria-label="Folders"></div></div>
    <div class="foot"><span class="where"></span><button type="button" class="btn small" data-new>New Folder</button></div></div>`;
  return modal(html, (d, done) => {
    let dir = start, sel = null;
    const list = d.querySelector('.folders');
    const where = d.querySelector('.where');
    const show = async (to, select = null) => {
      let es;
      try { es = await get(`/api/fs/list?path=${enc(to)}`); } catch (e) { toastError(e); return; }
      dir = to;
      sel = select;
      const folders = es.filter((e) => e.isDir);
      list.innerHTML = folders.length
        ? folders.map((f) => `<button type="button" role="option" data-path="${esc(f.path)}" class="${f.path === sel ? 'sel' : ''}"><img src="/icons/folder.svg" alt="">${esc(f.name)}</button>`).join('')
        : '<div class="none">No folders here</div>';
      const segs = dir === '/' ? [] : dir.slice(1).split('/');
      where.innerHTML = [`<button type="button" data-go="/">Home</button>`]
        .concat(segs.map((s, i) => `<span>/</span><button type="button" data-go="${esc('/' + segs.slice(0, i + 1).join('/'))}">${esc(s)}</button>`)).join('');
      d.querySelectorAll('.side button').forEach((b) => b.classList.toggle('active', b.dataset.place === dir));
    };
    list.addEventListener('click', (e) => {
      const b = e.target.closest('[data-path]');
      if (!b) return;
      sel = b.dataset.path;
      list.querySelectorAll('button').forEach((x) => x.classList.toggle('sel', x === b));
    });
    list.addEventListener('dblclick', (e) => { const b = e.target.closest('[data-path]'); if (b) show(b.dataset.path); });
    list.addEventListener('keydown', (e) => { const b = e.target.closest('[data-path]'); if (b && e.key === 'Enter') { e.preventDefault(); show(b.dataset.path); } });
    d.querySelector('.side').addEventListener('click', (e) => { const b = e.target.closest('[data-place]'); if (b) show(b.dataset.place); });
    where.addEventListener('click', (e) => { const b = e.target.closest('[data-go]'); if (b) show(b.dataset.go); });
    d.querySelector('[data-cancel]').addEventListener('click', () => done(null));
    d.querySelector('[data-select]').addEventListener('click', () => done(sel || dir));
    d.querySelector('[data-new]').addEventListener('click', async () => {
      const name = await promptName({ title: 'New Folder', value: 'Untitled Folder', action: 'Create', isDir: true,
        submit: (n) => post('/api/fs/mkdir', { path: dir, name: n }) });
      if (name) show(dir, join(dir, name));
    });
    show(start);
    d.querySelector('[data-select]').focus();
  });
}

