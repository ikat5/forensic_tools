// The Files grid and list views, and the mouse on items.
import { get, enc, rawURL } from '../api.js';
import { state, emit, store } from '../state.js';
import { cutKeys } from '../clipboard.js';
import { selectOnly, toggle, selectRange, clearSelection } from '../selection.js';
import { iconHTML, THUMB_EXT, extOf } from '../ui/icons.js';
import { esc, fmtSize, fmtDate, plural } from '../util.js';

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** A folder entry from the API, ready for the view. */
export const fsEntry = (e) => ({
  ...e,
  key: e.path,
  src: { kind: 'fs', path: e.path },
  hiddenFile: e.name.startsWith('.'),
  thumb: !e.isDir && THUMB_EXT.has(extOf(e.name)) ? rawURL(e.path, { v: e.inode }) : '',
});

/** Folders first, then files, by the chosen key (name A-Z by default). */
export function sortEntries(es) {
  const { key, dir } = state.sort;
  const by = {
    name: () => 0,
    size: (a, b) => (a.isDir ? a.childCount : a.size) - (b.isDir ? b.childCount : b.size),
    mtime: (a, b) => Date.parse(a.mtime) - Date.parse(b.mtime),
    type: (a, b) => collator.compare(extOf(a.name), extOf(b.name)),
    loc: (a, b) => collator.compare(a.loc || '', b.loc || ''),
  }[key] || (() => 0);
  return es.sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
    const c = by(a, b) * dir;
    return c || collator.compare(a.name, b.name) * (key === 'name' ? dir : 1);
  });
}

/** Loads a folder into state.entries (and the free space for the status bar). */
export async function loadFolder(path) {
  const [list, disk] = await Promise.all([
    get(`/api/fs/list?path=${enc(path)}${state.showHidden ? '&hidden=1' : ''}`),
    get('/api/disk').catch(() => null),
  ]);
  if (disk) state.disk = disk;
  state.entries = sortEntries(list.map(fsEntry));
}

function tile(e, i) {
  const drop = e.isDir && e.src.kind === 'fs' ? ` data-drop="${esc(e.path)}" data-file-drop-target` : '';
  return `<div class="item${e.hiddenFile ? ' hidden-file' : ''}" role="option" data-i="${i}" draggable="true"${drop} title="${esc(e.name)}">`
    + `${iconHTML(e)}<div class="label">${esc(e.name)}</div>${e.sub ? `<div class="sub">${esc(e.sub)}</div>` : ''}</div>`;
}

/** List columns: the first is the name; cell(e) gives the text of the others. */
export const FILE_COLS = [
  { key: 'name', label: 'Name' },
  { key: 'size', label: 'Size', cell: (e) => (e.isDir ? plural(e.childCount ?? 0, 'item', 'items') : fmtSize(e.size)) },
  { key: 'mtime', label: 'Modified', cell: (e) => fmtDate(e.mtime) },
];

function row(e, i, cols, star) {
  const drop = e.isDir && e.src.kind === 'fs' ? ` data-drop="${esc(e.path)}" data-file-drop-target` : '';
  return `<div class="item row${e.hiddenFile ? ' hidden-file' : ''}" role="option" data-i="${i}" draggable="true"${drop}>`
    + `<div class="name">${iconHTML(e)}<span>${esc(e.name)}</span></div>`
    + cols.slice(1).map((c) => `<div class="cell">${esc(c.cell(e))}</div>`).join('')
    + (star ? `<button type="button" class="star-btn${e.starred ? ' on' : ''}" data-star aria-label="${e.starred ? 'Unstar' : 'Star'}" title="${e.starred ? 'Unstar' : 'Star'}">`
      + `<i class="ic ic-${e.starred ? 'star-filled' : 'starred'}"></i></button>` : '')
    + '</div>';
}

/**
 * Draws state.entries as a grid or a list. Trash and Recover pass their own
 * list columns, no star column, and (Recover) unsortable headers in server order.
 */
export function renderEntries(view, { emptyTitle = 'Folder is Empty', emptyIcon = 'documents', emptyHTML = '',
  cols = FILE_COLS, star = true, sortable = true, listClass = '' } = {}) {
  const es = state.entries;
  let html;
  if (state.view === 'list') {
    const head = cols.map(({ key: k, label }) => (sortable
      ? `<button type="button" data-sort="${k}" class="${state.sort.key === k && state.sort.dir > 0 ? 'asc' : ''}">${label}${state.sort.key === k ? '<i class="ic ic-chevron"></i>' : ''}</button>`
      : `<span class="h">${label}</span>`)).join('');
    html = `<div class="list ${listClass}" role="listbox" aria-multiselectable="true" aria-label="Files"><div class="list-head">${head}${star ? '<span></span>' : ''}</div>`
      + `${es.map((e, i) => row(e, i, cols, star)).join('')}</div>`;
  } else {
    html = `<div class="grid" role="listbox" aria-multiselectable="true" aria-label="Files">${es.map(tile).join('')}</div>`;
  }
  if (!es.length) html += emptyHTML || `<div class="empty"><i class="ic ic-${emptyIcon}"></i><strong>${esc(emptyTitle)}</strong></div>`;
  view.innerHTML = html;
  paintSelection(view);
}

/** Updates selected / cut classes without re-rendering. */
export function paintSelection(view) {
  const cut = cutKeys();
  view.querySelectorAll('.item').forEach((el) => {
    const e = state.entries[+el.dataset.i];
    if (!e) return;
    const on = state.selected.has(e.key);
    el.classList.toggle('selected', on);
    el.setAttribute('aria-selected', String(on));
    el.classList.toggle('cut', cut.has(e.key));
  });
}

export const entryOf = (el) => state.entries[+el?.closest('.item')?.dataset.i];

/**
 * Mouse on the view. h() returns the current route's handlers:
 * { open(entry), itemMenu(x, y, entries), backgroundMenu(x, y), rename(entry), star(entries) }.
 */
export function bindView(view, h) {
  let pendingSingle = null, renameTimer = null, wasSole = false;
  view.addEventListener('mousedown', (e) => {
    const item = e.target.closest('.item');
    if (e.button === 1) e.preventDefault(); // no autoscroll on middle-click
    if (!item || e.target.closest('[data-star]')) return;
    const en = entryOf(item);
    view.focus({ preventScroll: true });
    if (e.button === 0) {
      clearTimeout(renameTimer);
      wasSole = state.selected.size === 1 && state.selected.has(en.key);
      pendingSingle = null;
      if (e.shiftKey) selectRange(en.key, e.ctrlKey || e.metaKey);
      else if (e.ctrlKey || e.metaKey) toggle(en.key);
      else if (!state.selected.has(en.key)) selectOnly(en.key);
      else pendingSingle = en.key; // keep the selection: this may start a drag
    } else if (e.button === 2 && !state.selected.has(en.key)) {
      selectOnly(en.key); // right-click on an unselected item selects only it
    }
  });
  view.addEventListener('click', (e) => {
    const sort = e.target.closest('[data-sort]');
    if (sort) {
      const k = sort.dataset.sort;
      state.sort = { key: k, dir: state.sort.key === k ? -state.sort.dir : 1 };
      store.set('sort', state.sort);
      emit('refresh');
      return;
    }
    const item = e.target.closest('.item');
    if (!item || e.button !== 0) return;
    const en = entryOf(item);
    if (e.target.closest('[data-star]')) { h().star?.([en]); return; }
    if (pendingSingle === en.key && !e.ctrlKey && !e.shiftKey) selectOnly(en.key);
    pendingSingle = null;
    // a slow second click on the name of the only selected item renames it
    if (wasSole && e.detail === 1 && e.target.closest('.label, .name span') && h().rename) {
      renameTimer = setTimeout(() => h().rename(en), 600);
    }
  });
  view.addEventListener('dblclick', (e) => {
    clearTimeout(renameTimer);
    const item = e.target.closest('.item');
    if (item && !e.target.closest('[data-star]')) h().open(entryOf(item));
  });
  view.addEventListener('auxclick', (e) => {
    if (e.button !== 1) return;
    const en = entryOf(e.target);
    if (en?.isDir) { e.preventDefault(); h().open(en); }
  });
  view.addEventListener('contextmenu', (e) => {
    e.preventDefault();
    clearTimeout(renameTimer);
    const item = e.target.closest('.item');
    if (item) {
      h().itemMenu(e.clientX, e.clientY, state.entries.filter((x) => state.selected.has(x.key)));
    } else {
      clearSelection();
      h().backgroundMenu(e.clientX, e.clientY);
    }
  });
}
