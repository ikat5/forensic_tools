// The Recover page: a landing page with the file types (#recover), a scan screen
// that logs the engine's passes, then the recovered files as a read-only folder
// with status emblems, restore, Deep Scan, and an automatic rescan when the disk
// changed since the scan (409 stale_scan).
import { get, post, enc } from '../api.js';
import { state, emit, store, pushUndo } from '../state.js';
import { navigate } from '../router.js';
import { setClipboard } from '../clipboard.js';
import { selectAll } from '../selection.js';
import { download } from '../actions.js';
import { renderEntries } from './files.js';
import { THUMB_EXT, extOf, STATUS } from '../ui/icons.js';
import { showMenu } from '../ui/contextmenu.js';
import { renderLanding, runScan } from './recoverscan.js';
import { showInfo, showMultiProperties, typeLabel, locationOf } from '../ui/dialogs.js';
import { chooseFolder } from '../ui/folderchooser.js';
import { toast, toastError } from '../ui/toast.js';
import { openViewer } from '../ui/viewer.js';
import { $, esc, basename, dirname, quoted, plural, fmtSize, fmtDate, fmtFull } from '../util.js';

/** The file types (MASTER_PROMPT 8.1): key, label, icon path, the words for "No deleted … found". */
const TYPES = [
  ['all', 'All Files', 'M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z', 'files'],
  ['image', 'Images', 'M3 5h18v14H3zM3 16l5-5 4 4 3-3 6 6', 'images'],
  ['pdf', 'PDFs', 'M6 3h8l4 4v14H6zM14 3v4h4M9 13h6M9 17h4', 'PDFs'],
  ['document', 'Documents', 'M6 3h8l4 4v14H6zM9 9h6M9 13h6M9 17h6', 'documents'],
  ['sheet', 'Spreadsheets', 'M4 4h16v16H4zM4 10h16M4 15h16M10 4v16', 'spreadsheets'],
  ['slides', 'Presentations', 'M3 4h18v12H3zM12 16v4M8 20h8', 'presentations'],
  ['archive', 'Archives', 'M4 7h16v13H4zM3 4h18v3H3zM10 11h4', 'archives'],
  ['audio', 'Audio', 'M9 18V5l11-2v13M9 18a3 3 0 1 1-6 0 3 3 0 0 1 6 0zM20 16a3 3 0 1 1-6 0 3 3 0 0 1 6 0z', 'audio files'],
  ['video', 'Video', 'M3 6h13v12H3zM16 10l5-3v10l-5-3', 'videos'],
  ['other', 'Other', 'M6 3h8l4 4v14H6zM14 3v4h4', 'other files'],
].map(([key, label, d, words]) => ({ key, label, d, words }));

/** The entry of a type key, or undefined. */
export const typeInfo = (key) => TYPES.find((t) => t.key === key);

const svg = (d) => `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${d}"/></svg>`;
const METHOD = { inode: 'Deleted inode (metadata left on disk)', journal: 'Old copy in the ext4 journal', carve: 'Signature carving (no name or date)' };
const NAME_FROM = { log: 'The app’s deleted-files log', dirent: 'Remains of the folder entry', generated: 'Made up: no name was found' };

let deep = false;                                   // Deep Scan (carving) is on
let showExisting = store.get('showExisting') === true;
let last = null;                                    // the last scan: { scanId, generation, items }
let shown = '';                                     // type|deep|showExisting on screen; another one plays the scan screen
let replay = false;                                 // Rescan: play the scan screen again

function deletedText(iso) {
  if (!iso) return 'deleted: unknown';
  const f = fmtDate(iso);
  return 'deleted ' + (/^\d\d:\d\d$/.test(f) ? 'today ' + f : f.replace(/^Yesterday/, 'yesterday'));
}

/** A recovered item from the API, ready for the view. Its key (the SHA-256) stays the same across rescans. */
function recEntry(it, scanId) {
  const base = `/api/recover/${enc(scanId)}/${enc(it.id)}`;
  return {
    ...it,
    key: 'rec:' + it.sha256,
    isDir: false,
    src: { kind: 'recovered', scanId, id: it.id },
    thumb: THUMB_EXT.has(extOf(it.name)) ? base + '/raw' : '',
    raw: base + '/raw',
    downloadURL: base + '/raw?download=1',
    sub: deletedText(it.deletedAt),
    statusExtra: STATUS[it.status]?.label || '',
  };
}

const COLS = [
  { key: 'name', label: 'Name' },
  { key: 'size', label: 'Size', cell: (e) => fmtSize(e.size) },
  { key: 'deletedAt', label: 'Deleted', cell: (e) => (e.deletedAt ? fmtDate(e.deletedAt) : 'unknown') },
  { key: 'status', label: 'Status', cell: (e) => STATUS[e.status]?.label || '' },
];

// ---------------------------------------------------------------- the bar

function bar(type) {
  const t = typeInfo(type);
  const n = state.entries.length;
  const el = $('#infobar');
  el.innerHTML = `<button type="button" class="btn small" id="r-types"><i class="ic ic-back"></i> File Types</button>`
    + `<span class="rec-label">${svg(t.d)}${esc(t.label)}</span>`
    + `<span class="summary">${n} recovered · most recently deleted first${deep ? ' · deep scan' : ''}</span>`
    + `<button type="button" class="btn small suggested push" id="r-all"${n ? '' : ' disabled'}>Restore All</button>`;
  el.hidden = false;
  $('#r-types').addEventListener('click', () => navigate({ kind: 'recover', type: '' }));
  $('#r-all').addEventListener('click', () => restore(state.entries));
}

function note() {
  const el = $('#note');
  if (store.get('recoverNoteSeen')) { el.hidden = true; return; }
  el.innerHTML = '<span>Every file you add can overwrite deleted data. Recover what you need before uploading more.</span>'
    + '<button type="button" aria-label="Dismiss" title="Dismiss"><i class="ic ic-close"></i></button>';
  el.hidden = false;
  el.querySelector('button').addEventListener('click', () => { store.set('recoverNoteSeen', true); el.hidden = true; });
}

function emptyHTML(type) {
  const t = typeInfo(type);
  return `<div class="empty"><i class="ic ic-recover"></i><strong>No deleted ${esc(t.words)} found</strong>`
    + (deep ? '<span>Deep Scan found nothing either.</span>'
      : '<span>A Deep Scan also searches free space by file signature. It is slower, and carved files have no names.</span>'
        + '<button type="button" class="btn suggested" id="r-deep">Deep Scan</button>')
    + '</div>';
}

// ---------------------------------------------------------------- load

/**
 * #recover: the landing page. #recover/<type>: the scan screen (for a new
 * choice, Rescan or Deep Scan), then the results; a refresh after a restore
 * redraws them without the scan screen. Returns false if the user went elsewhere meanwhile.
 */
export async function load(view, isCurrent, route) {
  const type = route.type;
  $('#search-btn').hidden = true;
  if (!type) return landing(view, isCurrent);
  const t = typeInfo(type);
  if (!t) { navigate({ kind: 'recover', type: '' }, { replace: true }); return false; }
  const key = `${type}|${deep}|${showExisting}`;
  const animate = replay || key !== shown;
  replay = false;
  const scan = post('/api/recover/scan', { type, deep, showExisting });
  scan.catch(() => {}); // handled where it is awaited; no "unhandled rejection" while the disk info loads
  const disk = await get('/api/disk').catch(() => null);
  if (!isCurrent()) return false;
  if (disk) state.disk = disk; // free space in the status bar
  let res;
  if (animate) {
    shown = '';
    state.entries = [];
    for (const id of ['#infobar', '#note', '#legend', '#rescan-btn', '#status']) $(id).hidden = true;
    res = await runScan(view, { type: t, scan, disk, isCurrent });
    if (!res) return false;
  } else {
    res = await scan;
    if (!isCurrent()) return false;
  }
  shown = key;
  last = res;
  $('#rescan-btn').hidden = false;
  $('#legend').hidden = false;
  note();
  state.entries = res.items.map((it) => recEntry(it, res.scanId));
  bar(type);
  renderEntries(view, { cols: COLS, star: false, sortable: false, listClass: 'recover-list', emptyHTML: emptyHTML(type) });
  view.querySelector('#r-deep')?.addEventListener('click', () => setDeep(true));
  return true;
}

async function landing(view, isCurrent) {
  shown = '';
  const disk = await get('/api/disk').catch(() => null);
  if (!isCurrent()) return false;
  if (disk) state.disk = disk;
  state.entries = [];
  renderLanding(view, {
    types: TYPES, deep, disk,
    onPick: (k) => navigate({ kind: 'recover', type: k }),
    onDeep: (on) => { deep = on; },
  });
  return true;
}

/** Rescans when another tab or window changed the disk while this one was away. */
window.addEventListener('focus', async () => {
  if (state.route.kind !== 'recover' || !last) return;
  const d = await get('/api/disk').catch(() => null);
  if (d && d.generation !== last.generation) emit('refresh');
});

/**
 * Handles an error of a call that used the last scan. A stale scan (the disk
 * changed) rescans by itself; anything else is shown.
 */
function failed(e) {
  if (e?.code === 'stale_scan') toast('The disk changed since the scan, so it was scanned again. Try once more.');
  else toastError(e);
  emit('refresh');
}

function rescan() { replay = true; emit('refresh'); }

function setDeep(on) {
  deep = on;
  emit('refresh');
}

function toggleExisting() {
  showExisting = !showExisting;
  store.set('showExisting', showExisting);
  emit('refresh');
}

// ---------------------------------------------------------------- actions

/**
 * Restore to Original Location (to = 'original') or Restore to… a folder. The
 * toast never calls a damaged or unknown file a perfect recovery.
 */
export async function restore(entries, to = 'original') {
  entries = entries.filter((e) => e.src?.kind === 'recovered');
  if (!entries.length || !last) return;
  let r;
  try {
    r = await post('/api/recover/restore', { scanId: entries[0].src.scanId, ids: entries.map((e) => e.id), to });
  } catch (e) {
    failed(e);
    return;
  }
  emit('refresh');
  const paths = r.paths || [];
  if (!paths.length) return;
  pushUndo(`restore of ${plural(paths.length, 'recovered file', 'recovered files')}`, () => post('/api/fs/delete', { paths }));
  const dir = dirname(paths[0]);
  const sameDir = paths.every((p) => dirname(p) === dir);
  const bad = entries.filter((e) => e.status !== 'identical');
  let msg = paths.length === 1 ? `Restored ${quoted(basename(paths[0]))} to ${basename(dir)}`
    : `Restored ${plural(paths.length, 'file', 'files')}${sameDir ? ` to ${basename(dir)}` : ''}`;
  if (bad.length) {
    msg += bad.length === entries.length && entries.length === 1
      ? ` — it is ${bad[0].status}, not proven identical to the deleted file`
      : ` — ${plural(bad.length, 'file is', 'files are')} damaged or unknown, not proven identical`;
  }
  toast(msg, { action: 'Open Folder', onAction: () => navigate(dir), timeout: bad.length ? 8000 : 5000 });
}

async function restoreTo(entries) {
  const dest = await chooseFolder({ title: 'Select Restore Destination', start: '/' });
  if (dest) restore(entries, dest);
}

async function properties(entries) {
  if (entries.length > 1) return showMultiProperties(entries);
  const e = entries[0];
  if (!e) return;
  let i;
  try {
    i = await get(`/api/recover/${enc(e.src.scanId)}/${enc(e.id)}/info`);
  } catch (err) {
    failed(err);
    return;
  }
  showInfo(e, [
    ['Type', typeLabel(i.type, i.mime)],
    ['Size', `${fmtSize(i.size)} (${i.size.toLocaleString()} bytes)`],
    ['Original location', i.originalPath ? locationOf(dirname(i.originalPath)) : 'Unknown'],
    ['Deleted', i.deletedAt ? fmtFull(i.deletedAt) : 'Unknown'],
    ['Status', `${STATUS[i.status]?.label || i.status}. ${i.reason}`],
    ['Recovered by', METHOD[i.method] || i.method],
    ['Name from', NAME_FROM[i.nameSource] || ''],
    ['Inode', i.inode ? String(i.inode) : ''],
    ['Still exists at', i.liveCopyAt ? 'Home' + i.liveCopyAt : ''],
    ['Note', i.note],
  ], i.sha256);
}

/** The mouse and keyboard handlers of Recover (a read-only folder: no rename, cut or delete). */
export const handlers = {
  open: (e) => { if (e) openViewer(e); }, // read-only preview with the status in the title
  itemMenu: (x, y, es) => showMenu(x, y, [
    { label: 'Open', key: 'Enter', disabled: es.length !== 1, action: () => handlers.open(es[0]) },
    { label: 'Restore to Original Location', action: () => restore(es) },
    { label: 'Restore to…', action: () => restoreTo(es) },
    { sep: true },
    { label: 'Copy', key: 'Ctrl+C', action: () => setClipboard('copy', es) },
    { label: 'Download', action: () => download(es) },
    { sep: true },
    { label: 'Properties', key: 'Alt+Enter', action: () => properties(es) },
  ]),
  backgroundMenu: (x, y) => showMenu(x, y, [
    { label: 'Select All', key: 'Ctrl+A', action: selectAll },
    { label: 'Show Files That Still Exist', checked: showExisting, action: toggleExisting },
    { sep: true },
    { label: 'Rescan', action: rescan },
    { label: 'Deep Scan', checked: deep, action: () => setDeep(!deep) },
  ]),
  properties,
  rescan,
};
