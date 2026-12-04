// The Trash (MASTER_PROMPT 9.2): trashed items with Restore, Delete Permanently and Empty.
import { get, post, enc, attempt } from '../api.js';
import { state, emit, pushUndo } from '../state.js';
import { navigate } from '../router.js';
import { setClipboard } from '../clipboard.js';
import { selectAll } from '../selection.js';
import { renderEntries, sortEntries } from './files.js';
import { THUMB_EXT, extOf } from '../ui/icons.js';
import { showMenu, showMenuAt } from '../ui/contextmenu.js';
import { confirmDialog, showInfo, showMultiProperties, typeLabel, locationOf } from '../ui/dialogs.js';
import { toast, toastError } from '../ui/toast.js';
import { openViewer } from '../ui/viewer.js';
import { $, basename, dirname, join, isUnder, quoted, plural, fmtSize, fmtDate, fmtFull } from '../util.js';

const place = (dir) => basename(dir); // "Home" for "/"
const what = (es) => (es.length === 1 ? quoted(es[0].name) : plural(es.length, 'item', 'items'));
const ofTrash = (es) => es.filter((e) => e.src?.kind === 'trash');

/** A trash record from the API, ready for the view. */
function trashEntry(t) {
  const raw = `/api/trash/raw?id=${enc(t.id)}`;
  return {
    ...t,
    key: 'trash:' + t.id,
    name: t.origName,
    src: { kind: 'trash', id: t.id },
    loc: locationOf(t.dir),
    mtime: t.trashedAt, // "Date Deleted" sorts like Modified
    statusExtra: `from ${place(t.dir)}`,
    thumb: !t.isDir && THUMB_EXT.has(extOf(t.origName)) ? raw : '',
    raw,
    downloadURL: raw + '&download=1',
  };
}

const COLS = [
  { key: 'name', label: 'Name' },
  { key: 'loc', label: 'Original Location', cell: (e) => e.loc },
  { key: 'size', label: 'Size', cell: (e) => (e.isDir ? '' : fmtSize(e.size)) },
  { key: 'mtime', label: 'Date Deleted', cell: (e) => fmtDate(e.mtime) },
];

function bar() {
  const el = $('#infobar');
  el.innerHTML = '<span class="msg">Items in the Trash can be restored. Emptying the Trash deletes them from the disk.</span>'
    + '<button type="button" class="btn small" id="t-restore">Restore</button>'
    + '<button type="button" class="btn small danger-text" id="t-empty">Empty…</button>';
  el.hidden = false;
  $('#t-restore').addEventListener('click', () => restore(state.entries.filter((e) => state.selected.has(e.key))));
  $('#t-empty').addEventListener('click', emptyTrash);
}

/** Restore is enabled while items are selected; Empty while the Trash has items. */
export function onSelection() {
  const r = $('#t-restore'), m = $('#t-empty');
  if (r) r.disabled = !state.selected.size;
  if (m) m.disabled = !state.entries.length;
}

/** Loads and draws the Trash. Returns false if the user went elsewhere meanwhile. */
export async function load(view, isCurrent) {
  const [list, disk] = await Promise.all([get('/api/trash'), get('/api/disk').catch(() => null)]);
  if (!isCurrent()) return false;
  if (disk) state.disk = disk;
  state.entries = sortEntries(list.map(trashEntry));
  bar();
  renderEntries(view, { cols: COLS, star: false, listClass: 'trash-list', emptyTitle: 'Trash is Empty', emptyIcon: 'trash' });
  onSelection();
  return true;
}

/** The trashed folder that holds e, if it is in the Trash too. */
const trashedParent = (e) => state.entries.find((a) => a.isDir && a !== e && isUnder(e.physDir, join(a.physDir, a.physicalName)));

/** Restore From Trash: back to the original folder; asks "Restore the folder too?" when needed. */
export async function restore(entries) {
  entries = ofTrash(entries);
  if (!entries.length) return;
  const ids = entries.map((e) => e.id);
  let r;
  try {
    r = await post('/api/trash/restore', { ids });
  } catch (e) {
    if (e.code !== 'parent_trashed') { toastError(e); emit('refresh'); return; }
    const child = entries.find(trashedParent) || entries[0];
    const parent = trashedParent(child);
    const ok = await confirmDialog({
      title: 'Restore the folder too?',
      body: parent
        ? `${quoted(child.name)} was inside ${quoted(parent.name)}, which is also in the Trash. To restore it, the folder must be restored too.`
        : `${quoted(child.name)} was inside a folder that is also in the Trash. To restore it, the folder must be restored too.`,
      ok: 'Restore Folder',
    });
    if (!ok) return;
    r = await attempt(() => post('/api/trash/restore', { ids, parents: true }));
    if (!r) { emit('refresh'); return; }
  }
  emit('refresh');
  const paths = r.paths || [];
  if (!paths.length) return;
  pushUndo(`restore of ${what(entries)}`, () => post('/api/fs/trash', { paths }));
  const dir = dirname(paths[0]);
  const msg = paths.length === 1 ? `Restored ${quoted(basename(paths[0]))} to ${place(dir)}` : `Restored ${plural(paths.length, 'item', 'items')}`;
  toast(msg, { action: 'Open Folder', onAction: () => navigate(dir) });
}

/** Delete Permanently… (Delete / Shift+Delete in the Trash). */
export async function deleteForever(entries) {
  entries = ofTrash(entries);
  if (!entries.length) return;
  const ok = await confirmDialog({
    title: `Permanently delete ${what(entries)}?`,
    body: 'If you delete an item, it will be permanently lost. Only Recover may bring it back.',
    ok: 'Delete', danger: true,
  });
  if (!ok) return;
  const r = await attempt(() => post('/api/trash/delete', { ids: entries.map((e) => e.id) }));
  emit('refresh');
  if (r) toast(`Deleted ${what(entries)}`);
}

/** Empty… : deletes everything in the Trash, after asking. */
export async function emptyTrash() {
  if (!state.entries.length) return;
  const ok = await confirmDialog({
    title: 'Empty all items from Trash?',
    body: 'All items in the Trash will be permanently deleted. Only Recover may bring them back.',
    ok: 'Empty Trash', danger: true,
  });
  if (!ok) return;
  const r = await attempt(() => post('/api/trash/empty'));
  emit('refresh');
  if (r) toast('Trash emptied');
}

function properties(entries) {
  if (entries.length > 1) return showMultiProperties(entries);
  const e = entries[0];
  if (!e) return;
  showInfo(e, [
    ['Type', e.isDir ? 'Folder' : typeLabel(e.type, e.mime)],
    ['Size', e.isDir ? '' : `${fmtSize(e.size)} (${e.size.toLocaleString()} bytes)`],
    ['Original location', e.loc],
    ['Trashed on', fmtFull(e.trashedAt)],
    ['Inode', String(e.inode)],
  ]);
}

const backgroundItems = () => [
  { label: 'Select All', key: 'Ctrl+A', action: selectAll },
  { sep: true },
  { label: 'Empty Trash…', danger: true, disabled: !state.entries.length, action: emptyTrash },
];

/** The mouse and keyboard handlers of the Trash view (see files.js bindView). */
export const handlers = {
  // a trashed file opens read-only in the viewer; folders cannot be opened in the Trash, so they show Properties
  open: (e) => { if (e) e.isDir ? properties([e]) : openViewer(e); },
  itemMenu: (x, y, es) => showMenu(x, y, [
    { label: 'Restore From Trash', action: () => restore(es) },
    { label: 'Copy', key: 'Ctrl+C', action: () => setClipboard('copy', es) },
    { sep: true },
    { label: 'Delete Permanently…', key: 'Shift+Delete', danger: true, action: () => deleteForever(es) },
    { sep: true },
    { label: 'Properties', key: 'Alt+Enter', action: () => properties(es) },
  ]),
  backgroundMenu: (x, y) => showMenu(x, y, backgroundItems()),
  moreMenu: (button) => showMenuAt(button, backgroundItems()),
  properties,
  del: deleteForever,
};
