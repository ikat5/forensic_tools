// What the user can do with files, and the right-click menus that offer it.
import { post, rawURL, attempt } from './api.js';
import { state, emit, store, pushUndo, undo, currentDir } from './state.js';
import { navigate } from './router.js';
import { setClipboard, pasteClipboard, hasClipboard, paste } from './clipboard.js';
import { selectAll } from './selection.js';
import { showMenu, showMenuAt } from './ui/contextmenu.js';
import { confirmDialog, promptName, showProperties, showMultiProperties } from './ui/dialogs.js';
import { chooseFolder } from './ui/folderchooser.js';
import { openViewer } from './ui/viewer.js';
import { pickAndUpload } from './ui/upload.js';
import { toast } from './ui/toast.js';
import { basename, dirname, quoted, plural } from './util.js';
import { isDesktop, SAVE_LABEL } from './desktop.js';

const fsOnly = (entries) => entries.filter((e) => e.src?.kind === 'fs');
const what = (entries) => (entries.length === 1 ? quoted(entries[0].name) : plural(entries.length, 'item', 'items'));

/** Enter / double-click. Folders open in place; files open in the viewer, player or editor. */
export function open(e) {
  if (!e) return;
  if (e.isDir) navigate(e.path);
  else openViewer(e);
}

/** Delete: moves items to the Trash, with Undo. */
export async function trashEntries(entries) {
  entries = fsOnly(entries);
  if (!entries.length) return;
  const r = await attempt(() => post('/api/fs/trash', { paths: entries.map((e) => e.path) }));
  emit('refresh');
  if (!r) return;
  const u = pushUndo(`trash of ${what(entries)}`, () => post('/api/trash/restore', { ids: r.ids, parents: true }));
  toast(`${what(entries)} moved to Trash`, { action: 'Undo', onAction: () => undo(u) });
}

/** Shift+Delete: deletes items for good, after asking. */
export async function deleteEntries(entries) {
  entries = fsOnly(entries);
  if (!entries.length) return;
  const ok = await confirmDialog({
    title: `Permanently delete ${what(entries)}?`,
    body: 'If you delete an item, it will be permanently lost. Only Recover may bring it back.',
    ok: 'Delete', danger: true,
  });
  if (!ok) return;
  const r = await attempt(() => post('/api/fs/delete', { paths: entries.map((e) => e.path) }));
  emit('refresh');
  if (r) toast(`Deleted ${what(entries)}`);
}

/** Ctrl+Shift+N: the New Folder popover. */
export async function newFolder(dir = currentDir()) {
  if (!dir) return;
  let made = '';
  const name = await promptName({ title: 'New Folder', value: 'Untitled Folder', action: 'Create', isDir: true,
    submit: async (n) => { made = (await post('/api/fs/mkdir', { path: dir, name: n })).path; } });
  if (!name) return;
  const u = pushUndo(`new folder ${quoted(name)}`, () => post('/api/fs/delete', { paths: [made] }));
  emit('refresh', { select: [made] });
  toast(`Created folder ${quoted(name)}`, { action: 'Undo', onAction: () => undo(u) });
}

/** New Document ▸ Empty File: "Untitled Document.txt" (or "… (2).txt"). */
export async function newDocument(dir = currentDir()) {
  const r = await attempt(() => post('/api/fs/newfile', { path: dir, name: 'Untitled Document.txt' }));
  if (!r) return;
  pushUndo(`new document ${quoted(basename(r.path))}`, () => post('/api/fs/delete', { paths: [r.path] }));
  emit('refresh', { select: [r.path] });
}

/** F2 / Rename…: the rename popover, name without extension preselected. */
export async function renameEntry(e) {
  if (!e || e.src?.kind !== 'fs') return;
  let to = e.path;
  const name = await promptName({ title: e.isDir ? 'Rename Folder' : 'Rename File', value: e.name, action: 'Rename', isDir: e.isDir,
    submit: async (n) => { if (n !== e.name) to = (await post('/api/fs/rename', { path: e.path, newName: n })).path; } });
  if (!name || to === e.path) return;
  const u = pushUndo(`rename to ${quoted(name)}`, () => post('/api/fs/rename', { path: to, newName: e.name }));
  emit('refresh', { select: [to] });
  toast(`Renamed to ${quoted(name)}`, { action: 'Undo', onAction: () => undo(u) });
}

/** Alt+Enter / Properties. */
export function properties(entries) {
  if (entries.length > 1) return showMultiProperties(entries);
  const path = entries[0]?.path ?? currentDir();
  if (path != null) attempt(() => showProperties(path));
}

/** Download: one file each, through the browser. The desktop app asks where to save them. */
export async function download(entries) {
  entries = entries.filter((x) => !x.isDir);
  if (isDesktop) {
    const r = await attempt(() => post('/api/desktop/save', { sources: entries.map((e) => e.src) }));
    if (!r?.paths.length) return; // cancelled, or the error is shown
    const bad = entries.filter((e) => e.status && e.status !== 'identical').length;
    toast(`Saved ${what(entries)} to ${basename(dirname(r.paths[0]))}${bad ? `. ${bad === 1 && entries.length === 1 ? 'It is' : `${bad} of them are`} not proven to be complete.` : ''}`);
    return;
  }
  for (const e of entries) {
    const a = document.createElement('a');
    a.href = e.downloadURL || rawURL(e.path, { download: true });
    a.download = e.name;
    document.body.append(a);
    a.click();
    a.remove();
  }
}

/** Desktop: opens a read-only copy with the default application of the computer. */
export const openWith = (e) => attempt(() => post('/api/desktop/open', { source: e.src }));

export async function toggleStar(entries) {
  entries = fsOnly(entries);
  const on = !entries.every((e) => e.starred);
  await attempt(() => Promise.all(entries.map((e) => post('/api/fs/star', { path: e.path, starred: on }))));
  emit('refresh');
}

export const copyEntries = (entries) => setClipboard('copy', entries);
export const cutEntries = (entries) => setClipboard('cut', fsOnly(entries));

/** Move to… / Copy to…: choose a folder, then the one paste(). */
export async function copyMoveTo(entries, op) {
  const dest = await chooseFolder({ title: op === 'cut' ? 'Select Move Destination' : 'Select Copy Destination', start: currentDir() || '/' });
  if (dest) paste(dest, op, entries.map((e) => e.src), entries.map((e) => e.name));
}

export function toggleHidden() {
  state.showHidden = !state.showHidden;
  store.set('hidden', state.showHidden);
  emit('refresh');
}

// ---------------------------------------------------------------- menus

const newDocItem = (dir) => ({ label: 'New Document', submenu: [{ label: 'Empty File', action: () => newDocument(dir) }] });

/** Right-click on items (the whole selection). */
export function itemMenu(x, y, entries) {
  const one = entries.length === 1 ? entries[0] : null;
  const files = entries.filter((e) => !e.isDir);
  showMenu(x, y, [
    { label: 'Open', key: 'Enter', disabled: !one, action: () => open(one) },
    one?.isDir ? null : isDesktop ? { label: 'Open With Default App', disabled: !one, action: () => openWith(one) } : { label: 'Open With…', disabled: true },
    one?.isDir ? { label: 'Paste Into Folder', key: 'Ctrl+V', disabled: !hasClipboard(), action: () => pasteClipboard(one.path) } : null,
    { sep: true },
    { label: 'Cut', key: 'Ctrl+X', action: () => cutEntries(entries) },
    { label: 'Copy', key: 'Ctrl+C', action: () => copyEntries(entries) },
    { label: 'Move to…', action: () => copyMoveTo(entries, 'cut') },
    { label: 'Copy to…', action: () => copyMoveTo(entries, 'copy') },
    { sep: true },
    { label: 'Rename…', key: 'F2', disabled: !one, action: () => renameEntry(one) },
    one?.isDir ? null : { label: 'Compress…', disabled: true },
    { sep: true },
    { label: entries.every((e) => e.starred) ? 'Unstar' : 'Star', action: () => toggleStar(entries) },
    { label: SAVE_LABEL, disabled: !files.length, hidden: one?.isDir, action: () => download(files) },
    { sep: true },
    { label: 'Move to Trash', key: 'Delete', danger: true, action: () => trashEntries(entries) },
    { label: 'Properties', key: 'Alt+Enter', action: () => properties(entries) },
  ]);
}

function folderItems(dir) {
  return [
    { label: 'New Folder…', key: 'Shift+Ctrl+N', action: () => newFolder(dir) },
    newDocItem(dir),
    { label: 'Upload Files…', action: () => pickAndUpload(dir) },
    { sep: true },
    { label: 'Paste', key: 'Ctrl+V', disabled: !hasClipboard(), action: () => pasteClipboard(dir) },
    { label: 'Select All', key: 'Ctrl+A', action: selectAll },
    { sep: true },
    { label: 'Show Hidden Files', key: 'Ctrl+H', checked: state.showHidden, action: toggleHidden },
    { sep: true },
    { label: 'Properties', key: 'Alt+Enter', action: () => properties([{ path: dir }]) },
  ];
}

/** Right-click on empty space in a folder. */
export function backgroundMenu(x, y, dir) { showMenu(x, y, folderItems(dir)); }

/** The path bar's ⋮ menu. */
export function pathMenu(button, dir) { showMenuAt(button, folderItems(dir)); }

/** Right-click on a sidebar folder or a path bar segment. */
export function placeMenu(x, y, path) {
  showMenu(x, y, [
    { label: 'Open', action: () => navigate(path) },
    { label: 'Paste Into Folder', disabled: !hasClipboard(), action: () => pasteClipboard(path) },
    { sep: true },
    { label: 'Properties', action: () => properties([{ path }]) },
  ]);
}

