// Recent, Starred and Search results: live files from anywhere on the disk,
// shown like a folder with a Location column (MASTER_PROMPT 7: /api/fs/recent, /starred, /search).
import { get, enc } from '../api.js';
import { state } from '../state.js';
import { renderEntries, sortEntries, fsEntry, FILE_COLS } from './files.js';
import { locationOf } from '../ui/dialogs.js';
import { showMenu } from '../ui/contextmenu.js';
import { selectAll } from '../selection.js';
import { esc, dirname } from '../util.js';

const COLS = [FILE_COLS[0], { key: 'loc', label: 'Location', cell: (e) => e.loc }, ...FILE_COLS.slice(1)];

const placeEntry = (e) => ({ ...fsEntry(e), loc: locationOf(dirname(e.path)) });

/** Where a search looks. */
export const searchRoot = (route) => route.path || '/';
const rootName = (p) => (p === '/' ? 'Home' : p.slice(p.lastIndexOf('/') + 1));

const KINDS = {
  recent: { url: () => '/api/fs/recent', keepOrder: true, empty: ['recent', 'No Recent Files', 'Files you upload, paste or save appear here.'] },
  starred: { url: () => '/api/fs/starred', empty: ['starred', 'No Starred Files', 'Right-click a file or folder and choose Star.'] },
  search: {
    url: (r) => `/api/fs/search?q=${enc(r.q || '')}&path=${enc(searchRoot(r))}`,
    empty: (r) => (r.q ? ['search', 'No Results Found', `Nothing in ${rootName(searchRoot(r))} matches “${r.q}”.`]
      : ['search', 'Search', `Type to search in ${rootName(searchRoot(r))} and every folder inside it.`]),
  },
};

/** Loads and draws Recent, Starred or Search results. Returns false if the user went elsewhere meanwhile. */
export async function load(view, isCurrent, route) {
  const k = KINDS[route.kind];
  const skip = route.kind === 'search' && !route.q?.trim();
  const [list, disk] = await Promise.all([skip ? [] : get(k.url(route)), get('/api/disk').catch(() => null)]);
  if (!isCurrent()) return false;
  if (disk) state.disk = disk;
  const es = list.map(placeEntry);
  state.entries = k.keepOrder ? es : sortEntries(es); // Recent: newest first, as the server sends it
  const [icon, title, text] = typeof k.empty === 'function' ? k.empty(route) : k.empty;
  renderEntries(view, {
    cols: COLS, sortable: !k.keepOrder, listClass: 'places-list',
    emptyHTML: `<div class="empty"><i class="ic ic-${icon}"></i><strong>${esc(title)}</strong><span>${esc(text)}</span></div>`,
  });
  return true;
}

/** Right-click on empty space: there is no folder here to paste into. */
export const backgroundMenu = (x, y) => showMenu(x, y, [{ label: 'Select All', key: 'Ctrl+A', action: selectAll }]);
