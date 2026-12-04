// The results (#recover/<type>): the recovered files as a read-only folder,
// and the panel that shows how the selected one was recovered.
import { get, post, enc } from '../api.js';
import { state, emit, store, pushUndo, selectedEntries } from '../state.js';
import { navigate } from '../router.js';
import { setClipboard } from '../clipboard.js';
import { selectAll, selectOnly } from '../selection.js';
import { download, openWith } from '../actions.js';
import { isDesktop, SAVE_LABEL } from '../desktop.js';
import { renderEntries } from '../views/files.js';
import { THUMB_EXT, extOf, STATUS, iconHTML } from '../ui/icons.js';
import { showMenu } from '../ui/contextmenu.js';
import { showDropdown } from '../ui/dropdown.js';
import { showInfo, showMultiProperties, typeLabel, locationOf } from '../ui/dialogs.js';
import { chooseFolder } from '../ui/folderchooser.js';
import { toast, toastError } from '../ui/toast.js';
import { openViewer } from '../ui/viewer.js';
import { $, esc, basename, dirname, quoted, plural, fmtSize, fmtDate, fmtFull } from '../util.js';
import { TYPES, RESULTS as R, typeInfo, summaryOf, whereOf, timeline } from './strings.js';
import { session, setSession, startScan } from './session.js';
import { createDiskMap } from './diskmap.js';

const svg = (d) => `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${d}"/></svg>`;
const METHOD = { inode: 'Deleted inode (metadata left on disk)', journal: 'Old copy in the ext4 journal', carve: 'Signature carving (no name or date)' };
const NAME_FROM = { log: 'The app’s deleted-files log', dirent: 'Remains of the folder entry', generated: 'Made up: no name was found' };

let showExisting = store.get('showExisting') === true;
let last = null;        // the results of the scan, all types: { scanId, generation, tookMs, deep, fs, items }
let shownKey = null;    // the key of the file in the panel
let autoSelect = false; // select the first file once the view is drawn

/** "today 01:15", "yesterday 21:40", "28 Nov", or '' */
function when(iso) {
  const f = iso ? fmtDate(iso) : '';
  return /^\d\d:\d\d$/.test(f) ? 'today ' + f : f.replace(/^Yesterday/, 'yesterday');
}

/** A recovered item from the API, ready for the view. Its key (the SHA-256) stays the same across scans. */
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
    sub: it.deletedAt ? 'deleted ' + when(it.deletedAt) : 'deleted: unknown',
    statusExtra: STATUS[it.status]?.label || '',
  };
}

const COLS = [
  { key: 'name', label: 'Name' },
  { key: 'size', label: 'Size', cell: (e) => fmtSize(e.size) },
  { key: 'deletedAt', label: 'Deleted', cell: (e) => (e.deletedAt ? fmtDate(e.deletedAt) : 'unknown') },
  { key: 'status', label: 'Status', cell: (e) => STATUS[e.status]?.label || '' },
];

const ofKey = (key) => last.items.filter((it) => key === 'all' || it.type === key);

// ---------------------------------------------------------------- the bar

function bar(t) {
  const n = state.entries.length, el = $('#infobar');
  el.innerHTML = `<span class="msg-inline">${R.show}</span>`
    + `<button type="button" class="dropdown-btn" id="r-type" aria-haspopup="listbox" aria-expanded="false" aria-label="${R.show}: ${esc(t.label)}">${svg(t.d)}${esc(t.label)}<i class="ic ic-chevron"></i></button>`
    + `<span class="summary">${esc(R.summary(n, last.tookMs, last.deep))}</span><button type="button" class="rx-link" id="r-replay">${R.replay}</button>`
    + `<button type="button" class="btn small suggested push" id="r-all"${n ? '' : ' disabled'}>${R.restoreAll}</button>`;
  el.hidden = false;
  $('#r-type').addEventListener('click', async (e) => {
    const key = await showDropdown(e.currentTarget, TYPES.map((x) => ({ value: x.key, label: x.label, icon: svg(x.d), count: ofKey(x.key).length, selected: x.key === t.key })));
    if (key && key !== t.key) navigate({ kind: 'recover', type: key }, { replace: true });
  });
  $('#r-replay').addEventListener('click', replay);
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

const emptyHTML = (t) => `<div class="empty"><i class="ic ic-recover"></i><strong>${esc(R.none(t))}</strong>`
  + (last.deep ? `<span>${R.noneDeep}</span>` : `<span>${R.noneSub}</span><button type="button" class="btn suggested" id="r-deep">${R.deepScan}</button>`) + '</div>';

// ---------------------------------------------------------------- load

const again = (patch) => startScan(patch).catch(toastError);
const replay = () => navigate({ kind: 'recover', type: '', scan: last.scanId });

/** Draws the results of type key, or "the disk changed" when the scan is stale. Returns false if the user left. */
export async function renderResults(view, isCurrent, key) {
  const t = typeInfo(key);
  setSession({ type: key });
  if (!session.scanId) { navigate({ kind: 'recover', type: '' }, { replace: true }); return false; } // nothing scanned in this tab yet
  let res;
  try {
    const slow = setTimeout(() => { if (isCurrent()) view.innerHTML = '<div class="empty"><div class="spinner"></div></div>'; }, 300); // the scan is still running
    res = await get(`/api/recover/scan/${enc(session.scanId)}/results?type=all${showExisting ? '&showExisting=1' : ''}`).finally(() => clearTimeout(slow));
  } catch (e) {
    if (!isCurrent()) return false;
    if (e.code !== 'stale_scan' && e.code !== 'cancelled') throw e;
    stale(view);
    return true;
  }
  const disk = await get('/api/disk').catch(() => null);
  if (!isCurrent()) return false;
  if (disk) state.disk = disk; // free space in the status bar
  last = res;
  state.entries = ofKey(key).map((it) => recEntry(it, res.scanId));
  $('#legend').hidden = false;
  note();
  bar(t);
  renderEntries(view, { cols: COLS, star: false, sortable: false, listClass: 'recover-list', emptyHTML: emptyHTML(t) });
  $('#r-deep')?.addEventListener('click', () => again({ deep: true }));
  shownKey = null;
  autoSelect = true;
  $('#evidence').hidden = !state.entries.length;
  return true;
}

function stale(view) {
  last = null;
  state.entries = [];
  for (const s of ['#infobar', '#note', '#legend', '#evidence', '.split']) $(s).hidden = true;
  view.innerHTML = `<div class="empty"><i class="ic ic-recover"></i><strong>${R.stale}</strong><span>${R.staleSub}</span>`
    + `<button type="button" class="btn suggested" id="r-again">${R.again}</button><button type="button" class="rx-link" id="r-home">${R.other}</button></div>`;
  $('#r-again').addEventListener('click', () => again());
  $('#r-home').addEventListener('click', () => navigate({ kind: 'recover', type: '' }));
}

/** Another tab or window may have changed the disk while this one was away. */
window.addEventListener('focus', async () => {
  if (state.route.kind !== 'recover' || !typeInfo(state.route.type) || !last) return;
  const d = await get('/api/disk').catch(() => null);
  if (d && last && d.generation !== last.generation) emit('refresh');
});

/** Shows why a call that used the scan failed; a stale scan then shows "Scan again". */
function failed(e) {
  toastError(e?.code === 'stale_scan' ? new Error('The disk changed since the scan. Scan again, then try once more.') : e);
  emit('refresh');
}

// ---------------------------------------------------------------- the evidence panel

/** Fills the panel for the selection (the first file when the view was just opened). */
export function showEvidence() {
  const el = $('#evidence');
  if (!last || !state.entries.length) { el.hidden = true; return; }
  const sel = selectedEntries();
  if (autoSelect) {
    autoSelect = false;
    if (!sel.length) { selectOnly(state.entries[0].key); return; } // comes back here
  }
  el.hidden = false;
  const key = sel.map((e) => e.key).join();
  if (key === shownKey) return;
  shownKey = key;
  el.scrollTop = 0;
  if (sel.length !== 1) {
    el.innerHTML = `<h2>${R.panel}</h2><p>${sel.length ? esc(R.many(sel.length)) : R.hint}</p>${sel.length ? buttons(R.restoreMany) : ''}`;
    bindButtons(sel);
    return;
  }
  const e = sel[0], ev = e.evidence, st = STATUS[e.status];
  const steps = timeline(ev, e.name, e.size, when(ev.deletedAt), last.fs.blockSize);
  el.innerHTML = `<div class="e-head">${iconHTML({ name: e.name, type: e.type, thumb: e.thumb })}<div><strong>${esc(e.name)}</strong>`
    + `<span class="s-badge b-${e.status}" title="${esc(st.tip)}">${st.mark} ${st.label}</span></div></div><p>${esc(summaryOf(ev))}</p>`
    + `<div class="e-where"><h3>${R.where}</h3><div id="e-map"></div><span id="e-cap">&nbsp;</span></div>`
    + `<div><h3>${R.how}</h3><ol class="e-steps">${steps.map(([a, b, tone], i) => `<li class="${tone}"><span class="dot">${i + 1}</span><span class="txt"><strong>${esc(a)}</strong><span>${esc(b)}</span></span></li>`).join('')}</ol></div>`
    + buttons(R.restoreTo(e.originalPath ? basename(dirname(e.originalPath)) : 'Home'));
  bindButtons(sel);
  const map = createDiskMap($('#e-map'), { focus: { ...ev, name: e.name }, isCurrent: () => shownKey === key });
  map.ready.then((m) => {
    if (!m || shownKey !== key) return;
    const groups = [...new Set(ev.extents.flatMap(([a, n]) => [Math.floor(a / m.blocksPerGroup), Math.floor((a + n - 1) / m.blocksPerGroup)]))];
    const text = whereOf(ev, groups);
    $('#e-cap').textContent = text;
    map.label(`Map of ${m.image}. ${e.name}: ${text}`);
  }).catch(toastError);
}

const buttons = (label) => `<div class="e-btns"><button type="button" class="btn suggested" data-do="restore">${esc(label)}</button>`
  + `<button type="button" class="btn" data-do="copy">${R.copy}</button><button type="button" class="btn" data-do="download" title="${SAVE_LABEL}">${isDesktop ? 'Save…' : SAVE_LABEL}</button></div>`;

function bindButtons(sel) {
  const act = { restore: () => restore(sel), copy: () => setClipboard('copy', sel), download: () => download(sel) };
  $('#evidence').querySelectorAll('[data-do]').forEach((b) => b.addEventListener('click', act[b.dataset.do]));
}

// ---------------------------------------------------------------- actions

/**
 * Restore to Original Location (to = 'original') or Restore to… a folder. The
 * toast never calls a damaged or unknown file a perfect recovery.
 */
async function restore(entries, to = 'original') {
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

function toggleExisting() {
  showExisting = !showExisting;
  store.set('showExisting', showExisting);
  emit('refresh');
}

/** The mouse and keyboard handlers of the results (a read-only folder: no rename, cut or delete). */
export const resultHandlers = {
  open: (e) => { if (e) openViewer(e); }, // read-only preview with the status in the title
  itemMenu: (x, y, es) => showMenu(x, y, [
    { label: 'Open', key: 'Enter', disabled: es.length !== 1, action: () => openViewer(es[0]) },
    { label: 'Restore to Original Location', action: () => restore(es) },
    { label: 'Restore to…', action: () => restoreTo(es) },
    { sep: true },
    { label: 'Copy', key: 'Ctrl+C', action: () => setClipboard('copy', es) },
    ...(isDesktop ? [{ label: 'Open With Default App', disabled: es.length !== 1, action: () => openWith(es[0]) }] : []),
    { label: SAVE_LABEL, action: () => download(es) },
    { sep: true },
    { label: 'Properties', key: 'Alt+Enter', action: () => properties(es) },
  ]),
  backgroundMenu: (x, y) => last && showMenu(x, y, [
    { label: 'Select All', key: 'Ctrl+A', action: selectAll },
    { label: 'Show Files That Still Exist', checked: showExisting, action: toggleExisting },
    { sep: true },
    { label: 'Replay the Scan', action: replay },
    { label: 'Deep Scan', disabled: last.deep, action: () => again({ deep: true }) },
  ]),
  properties,
};
