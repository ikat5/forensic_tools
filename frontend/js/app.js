// Boot, route rendering, headerbar buttons and the global keyboard (MASTER_PROMPT 10.4).
import { state, on, emit, store, undo, currentDir, selectedEntries } from './state.js';
import { setupRouter, navigate, back, forward, parent, canBack, canForward } from './router.js';
import { setClipboard, cancelCut, setupPasteEvent, keyPasteFallback } from './clipboard.js';
import * as act from './actions.js';
import { setupDnd } from './dnd.js';
import { selectAll, clearSelection, selectKeys, typeAhead, setupRubberBand } from './selection.js';
import { loadFolder, renderEntries, paintSelection, bindView } from './views/files.js';
import { setupSidebar, markSidebar } from './ui/sidebar.js';
import { setupPathbar, renderPathbar, editPath, startSearch } from './ui/pathbar.js';
import { updateStatus } from './ui/statusbar.js';
import { showMenuAt, menuOpen, closeMenu } from './ui/contextmenu.js';
import { pickAndUpload } from './ui/upload.js';
import { dialogOpen, showAbout, showShortcuts } from './ui/dialogs.js';
import { showOps } from './ui/progress.js';
import { toastError } from './ui/toast.js';
import { $, isTyping } from './util.js';
import { isDesktop } from './desktop.js';
import { setupWindow, diskReady, resetDisk, quit } from './ui/window.js';
import { setupThumbFallback } from './ui/icons.js';
import { dropdownOpen, closeDropdown } from './ui/dropdown.js';
import * as trashView from './views/trash.js';
import * as recoverView from './views/recover.js';
import * as placesView from './views/places.js';
import * as networkView from './views/network.js';

const view = $('#view');

// ---------------------------------------------------------------- routes

const filesHandlers = {
  open: act.open,
  itemMenu: act.itemMenu,
  backgroundMenu: (x, y) => act.backgroundMenu(x, y, currentDir()),
  rename: act.renameEntry,
  star: act.toggleStar,
  properties: act.properties,
  del: (es, shift) => (shift ? act.deleteEntries(es) : act.trashEntries(es)),
};

/** Recent, Starred and Search hold live files, so they act like a folder without Paste. */
const places = { load: placesView.load, handlers: { ...filesHandlers, backgroundMenu: placesView.backgroundMenu } };

/** Views other than a folder: load(view, isCurrent, route), handlers, onSelection(). */
const VIEWS = { trash: trashView, recover: recoverView, recent: places, starred: places, search: places, network: networkView };
const TITLES = { trash: 'Trash', recover: 'Recover', recent: 'Recent', starred: 'Starred', search: 'Search', network: 'Other Locations' };

/** Handlers for the mouse and keys in the current view. */
const handlers = () => VIEWS[state.route.kind]?.handlers || filesHandlers;

async function show(route) {
  closeMenu();
  closeDropdown();
  state.route = route;
  state.selected = new Set();
  state.anchor = null;
  state.entries = [];
  markSidebar(route);
  renderPathbar(route);
  $('#back').disabled = !canBack();
  $('#forward').disabled = !canForward();
  $('#infobar').hidden = true;
  $('#note').hidden = true;
  $('#legend').hidden = true;
  $('#recover-actions').hidden = true;
  $('#evidence').hidden = true;
  $('.split').hidden = false;
  $('#search-btn').hidden = false;
  view.scrollTop = 0;
  if (route.kind !== 'search') view.focus({ preventScroll: true }); // typing stays in the search entry
  if (route.kind === 'files') {
    view.dataset.drop = route.path;
    view.dataset.fileDropTarget = ''; // for files from other programs, in the desktop app
    document.title = route.path === '/' ? 'Home – Files' : `${route.path.slice(route.path.lastIndexOf('/') + 1)} – Files`;
    view.innerHTML = '';
    await reload();
  } else {
    delete view.dataset.fileDropTarget;
    delete view.dataset.drop; // only a folder view takes drops on empty space
    document.title = `${TITLES[route.kind]} – Files`;
    view.innerHTML = '';
    await reload();
  }
}

let seq = 0;
/** Reloads the current folder; select = keys to select afterwards (else the selection is kept). */
async function reload({ select } = {}) {
  const route = state.route;
  const V = VIEWS[route.kind];
  if (route.kind !== 'files' && !V) return;
  const n = ++seq;
  const keep = select?.length ? select : [...state.selected];
  const top = view.scrollTop;
  try {
    if (V) {
      if (!(await V.load(view, () => n === seq && state.route === route, route))) return;
    } else {
      await loadFolder(route.path);
      if (n !== seq) return;
      renderEntries(view);
    }
  } catch (e) {
    if (n !== seq) return;
    toastError(e);
    if (!V && (e.code === 'not_found' || e.code === 'not_a_folder' || e.code === 'invalid_path')) navigate('/', { replace: true });
    return;
  }
  view.scrollTop = top;
  selectKeys(keep);
  updateStatus();
}

on('route', show);
on('refresh', (opts) => reload(opts || {}));
on('selection', () => { paintSelection(view); updateStatus(); VIEWS[state.route.kind]?.onSelection?.(); });

// ---------------------------------------------------------------- headerbar

function setView(v, refresh = true) {
  state.view = v;
  store.set('view', v);
  const b = $('#view-btn');
  b.innerHTML = `<i class="ic ic-${v === 'grid' ? 'list' : 'grid'}"></i>`;
  b.setAttribute('aria-label', v === 'grid' ? 'List view' : 'Grid view');
  b.title = v === 'grid' ? 'List view (Ctrl+1)' : 'Grid view (Ctrl+2)';
  if (refresh) emit('refresh');
}

function sortBy(key, dir) {
  state.sort = { key, dir };
  store.set('sort', state.sort);
  emit('refresh');
}

function viewOptions(button) {
  const s = state.sort;
  const opt = (label, key, dir) => ({ label, checked: s.key === key && s.dir === dir, action: () => sortBy(key, dir) });
  showMenuAt(button, [
    opt('A–Z', 'name', 1), opt('Z–A', 'name', -1), opt('Last Modified', 'mtime', -1), opt('First Modified', 'mtime', 1),
    opt('Size', 'size', -1), opt('Type', 'type', 1),
    { sep: true },
    { label: 'Show Hidden Files', key: 'Ctrl+H', checked: state.showHidden, action: act.toggleHidden },
  ]);
}

$('#back').addEventListener('click', back);
$('#forward').addEventListener('click', forward);
$('#view-btn').addEventListener('click', () => setView(state.view === 'grid' ? 'list' : 'grid'));
$('#view-opts').addEventListener('click', (e) => viewOptions(e.currentTarget));
$('#search-btn').addEventListener('click', () => startSearch(currentDir() || '/'));
$('#side-search').addEventListener('click', () => startSearch('/'));
$('#ops-btn').addEventListener('click', showOps);
if (isDesktop) setupWindow();
else $('#wm-max').addEventListener('click', () => { // in a browser the buttons are decoration, except this one
  if (document.fullscreenElement) document.exitFullscreen();
  else document.documentElement.requestFullscreen?.().catch(() => {});
});
$('#main-menu').addEventListener('click', (e) => showMenuAt(e.currentTarget, [
  { label: 'New Folder…', key: 'Shift+Ctrl+N', disabled: !currentDir(), action: () => act.newFolder() },
  { label: 'Upload Files…', disabled: !currentDir(), action: () => pickAndUpload(currentDir()) },
  { sep: true },
  { label: 'Show Hidden Files', key: 'Ctrl+H', checked: state.showHidden, action: act.toggleHidden },
  { sep: true },
  { label: 'Keyboard Shortcuts', action: showShortcuts },
  ...(isDesktop ? [{ label: 'Reset Virtual Disk…', action: resetDisk }] : []),
  { label: isDesktop ? 'About Files Recovery' : 'About Files', action: showAbout },
  ...(isDesktop ? [{ sep: true }, { label: 'Quit', key: 'Ctrl+Q', action: quit }] : []),
]));

// ---------------------------------------------------------------- keyboard

function onKey(e) {
  if (dialogOpen() || menuOpen() || dropdownOpen()) return;
  if (isTyping(e.target)) return;
  const ctrl = e.ctrlKey || e.metaKey;
  const k = e.key;
  const sel = selectedEntries();
  const inFolder = !!currentDir();
  const run = (fn) => { e.preventDefault(); fn(); };

  if (e.altKey && !ctrl) {
    if (k === 'ArrowLeft') return run(back);
    if (k === 'ArrowRight') return run(forward);
    if (k === 'ArrowUp') return run(parent);
    if (k === 'Home') return run(() => navigate('/'));
    if (k === 'Enter') return run(() => handlers().properties?.(sel));
    return;
  }
  if (ctrl) {
    switch (k.toLowerCase()) {
      case 'a': return run(selectAll);
      case 'c': if (sel.length) run(() => setClipboard('copy', sel)); return;
      case 'x': if (sel.length && inFolder) run(() => act.cutEntries(sel)); return;
      case 'v': keyPasteFallback(); return; // the paste event (which also sees OS files) normally handles it
      case 'l': return run(editPath);
      case 'f': return run(() => startSearch(currentDir() || state.route.path || '/'));
      case 'h': return run(act.toggleHidden);
      case 'z': return run(() => undo());
      case '1': return run(() => setView('list'));
      case '2': return run(() => setView('grid'));
      case 'n': if (e.shiftKey && inFolder) run(() => act.newFolder()); return;
      default: return;
    }
  }
  switch (k) {
    case 'Enter': if (sel.length === 1) run(() => handlers().open(sel[0])); return;
    case 'Backspace': return run(back);
    case 'F2': if (sel.length === 1) run(() => act.renameEntry(sel[0])); return;
    case 'Delete': {
      const del = handlers().del; // none in Recover (a read-only folder)
      if (sel.length && del) run(() => del(sel, e.shiftKey));
      return;
    }
    case 'Escape': return run(() => {
      if (cancelCut()) return;
      if (state.route.kind === 'search' && !state.selected.size) navigate(state.route.path, { replace: true }); // close the search
      else clearSelection();
    });
    default:
      if (k.length === 1 && k !== ' ') typeAhead(k);
  }
}

document.addEventListener('keydown', onKey);
// mouse back/forward buttons
window.addEventListener('mouseup', (e) => {
  if (e.button === 3) { e.preventDefault(); back(); }
  if (e.button === 4) { e.preventDefault(); forward(); }
});
document.addEventListener('contextmenu', (e) => {
  if (!e.target.closest('#view, #places, #pathbar, dialog, input, textarea')) e.preventDefault();
});

// ---------------------------------------------------------------- boot

setupSidebar(act.placeMenu);
setupPathbar({ placeMenu: act.placeMenu,
  moreMenu: (b, dir) => (VIEWS[state.route.kind]?.handlers.moreMenu || act.pathMenu)(b, dir) });
bindView(view, handlers);
setupRubberBand(view);
setupDnd();
setupPasteEvent();
setupThumbFallback();
setView(state.view, false);
if (isDesktop) await diskReady();
setupRouter();
view.focus({ preventScroll: true });
