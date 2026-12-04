// Drag and drop (HTML5): drag sources, drop targets, modifier keys, the cursor
// badge, spring-loaded folders, auto-scroll, the Alt-drop menu and OS file drops.
// Every drop of items goes through the one paste() in clipboard.js.
import { state, selectedEntries } from './state.js';
import { navigate } from './router.js';
import { paste } from './clipboard.js';
import { trashEntries } from './actions.js';
import { selectOnly } from './selection.js';
import { entryOf } from './views/files.js';
import { iconHTML } from './ui/icons.js';
import { showMenu } from './ui/contextmenu.js';
import { uploadFiles, filesFrom } from './ui/upload.js';
import { dirname, isUnder } from './util.js';
import { isDesktop, startup } from './desktop.js';

export const DRAG_TYPE = 'application/x-recovery-lab-items';
const SPRING_MS = 800;
const EDGE = 40;

let drag = null;          // the internal drag: { entries, sources, kind, folders, alt, asked }
let target = null;        // highlighted drop target element
let entered = null;       // the element the pointer entered last
let spring = { el: null, timer: 0 };

const badge = () => document.getElementById('drag-badge');
const ghost = () => document.getElementById('drag-ghost');

/** The drop target under the pointer: { el, dest, kind: 'folder'|'trash'|'view' }, or null. */
function targetOf(node) {
  const el = node?.closest?.('[data-drop], .item, #places .place, #pathbar');
  if (!el || !el.dataset.drop) return null; // a file, or a place that takes no drops
  const kind = el.dataset.dropKind || (el.id === 'view' ? 'view' : 'folder');
  return { el, dest: kind === 'trash' ? null : el.dataset.drop, kind };
}

/**
 * The keys held during the internal drag: { alt, copy }. WebKitGTK does not report them.
 * Alt counts if it was held when the drag began. Ctrl shows as effectAllowed 'copy', but on
 * Wayland 'copy' can also be the system repeating an earlier answer of this page. So every
 * new target first answers "move" (copy: false), and 'copy' counts once another value came in between.
 */
function keysOf(e, t) {
  if (!isDesktop) return { alt: e.altKey, copy: e.ctrlKey && !e.shiftKey };
  const onlyCopy = e.dataTransfer.effectAllowed === 'copy';
  if (e.type === 'dragenter' && (t?.el ?? null) !== target) drag.asked = false;
  if (!onlyCopy) drag.asked = true;
  return { alt: drag.alt, copy: onlyCopy && (drag.asked || !startup.wayland) };
}

/** What a drop of the internal drag on t would do, or null if it is not allowed. */
function decide(e, t) {
  const keys = keysOf(e, t);
  if (!t) return null;
  if (t.kind === 'trash') return drag.kind === 'fs' ? 'trash' : null;
  const dest = t.dest;
  if (drag.kind === 'recovered') return 'copy';  // read-only source: always a copy
  if (drag.kind === 'trash') return 'restore';   // restore into the drop folder
  if (drag.folders.some((f) => isUnder(dest, f))) return null;               // into itself
  if (drag.entries.every((x) => dirname(x.path) === dest)) return null;      // same folder: no-op
  if (keys.alt) return 'ask';
  if (keys.copy) return 'copy';
  return 'move';
}

const BADGE = {
  move: 'Move here', copy: '<i class="ic ic-plus"></i>Copy here', ask: 'Move or copy here…',
  trash: 'Move to Trash', restore: 'Restore here', upload: '<i class="ic ic-plus"></i>Copy here',
};

function highlight(el) {
  if (target === el) return;
  target?.classList.remove('drop-target');
  target = el;
  if (el && el.id !== 'view') el.classList.add('drop-target');
}

function showBadge(op, e) {
  const b = badge();
  if (!op) { b.hidden = true; return; }
  b.innerHTML = BADGE[op];
  b.style.left = e.clientX + 16 + 'px';
  b.style.top = e.clientY + 18 + 'px';
  b.hidden = false;
}

function armSpring(t) {
  const springy = t && t.kind === 'folder' && (t.el.classList.contains('item') || t.el.classList.contains('place'));
  const el = springy ? t.el : null;
  if (spring.el === el) return;
  clearTimeout(spring.timer);
  spring = { el, timer: 0 };
  if (el && t.dest) spring.timer = setTimeout(() => { navigate(t.dest); spring.el = null; }, SPRING_MS);
}

function autoScroll(e) {
  const view = document.getElementById('view');
  const r = view.getBoundingClientRect();
  if (e.clientX < r.left || e.clientX > r.right) return;
  if (e.clientY > r.bottom - EDGE && e.clientY < r.bottom) view.scrollTop += 14;
  else if (e.clientY < r.top + EDGE && e.clientY > r.top) view.scrollTop -= 14;
}

function endDrag() {
  drag = null;
  document.body.classList.remove('dragging');
  highlight(null);
  badge().hidden = true;
  clearTimeout(spring.timer);
  spring = { el: null, timer: 0 };
}

function onDragStart(e) {
  const item = e.target.closest?.('#view .item');
  if (!item) return;
  const en = entryOf(item);
  if (!state.selected.has(en.key)) selectOnly(en.key); // dragging an unselected item selects it
  const entries = selectedEntries();
  drag = {
    entries,
    sources: entries.map((x) => x.src),
    kind: en.src.kind,
    folders: entries.filter((x) => x.isDir && x.src.kind === 'fs').map((x) => x.path),
    alt: e.altKey, asked: false,
  };
  document.body.classList.add('dragging'); // Wails also marks file-drop targets now: the CSS ignores that
  const dt = e.dataTransfer;
  dt.effectAllowed = 'copyMove';
  dt.setData(DRAG_TYPE, JSON.stringify({ op: 'move', sources: drag.sources }));
  dt.setData('text/plain', entries.map((x) => x.name).join('\n'));
  // Chrome: dragging one file out of the browser to the desktop downloads it
  if (entries.length === 1 && !en.isDir && en.src.kind === 'fs') {
    const url = new URL(en.downloadURL || `/api/fs/raw?path=${encodeURIComponent(en.path)}&download=1`, location.href);
    dt.setData('DownloadURL', `${en.mime || 'application/octet-stream'}:${en.name.replace(/:/g, '_')}:${url}`);
  }
  const g = ghost();
  g.innerHTML = iconHTML(en) + (entries.length > 1 ? `<span class="count">${entries.length}</span>` : '');
  dt.setDragImage(g, 32, 32);
  // dragend goes to the source element, even if a spring-loaded folder replaced the view
  item.addEventListener('dragend', endDrag, { once: true });
}

function onDragOver(e) {
  if (e.type === 'dragenter') entered = e.target;
  autoScroll(e);
  const t = targetOf(e.target);
  const external = !drag && [...e.dataTransfer.types].includes('Files');
  let op = null;
  if (drag) op = decide(e, t);
  else if (external && t && t.kind !== 'trash') op = 'upload';
  if (!drag && !external) return; // some other drag (text, links): leave it to the browser
  e.preventDefault(); // always: a file dropped elsewhere must not open in the tab
  e.dataTransfer.dropEffect = !op ? 'none' : op === 'copy' || op === 'upload' ? 'copy' : 'move';
  highlight(op ? t.el : null);
  showBadge(op, e);
  armSpring(op ? t : null);
}

function onDragLeave(e) {
  // left the window: no other element was entered. (WebKit never fills in relatedTarget here.)
  if (e.target === entered) { highlight(null); badge().hidden = true; armSpring(null); }
}

async function onDrop(e) {
  const d = drag;
  const t = targetOf(e.target);
  const op = d ? decide(e, t) : null;
  const hasFiles = [...(e.dataTransfer?.types || [])].includes('Files');
  const files = !d && hasFiles ? filesFrom(e.dataTransfer) : [];
  if (d || hasFiles) e.preventDefault();
  highlight(null);
  badge().hidden = true;
  armSpring(null);
  if (d) {
    if (!op) return;
    const names = d.entries.map((x) => x.name);
    if (op === 'trash') return trashEntries(d.entries);
    if (op === 'ask') {
      showMenu(e.clientX, e.clientY, [
        { label: 'Move Here', action: () => paste(t.dest, 'cut', d.sources, names) },
        { label: 'Copy Here', action: () => paste(t.dest, 'copy', d.sources, names) },
        { sep: true },
        { label: 'Cancel' },
      ]);
      return;
    }
    return paste(t.dest, op === 'move' ? 'cut' : 'copy', d.sources, names);
  }
  if (files.length && t && t.kind !== 'trash') uploadFiles(t.dest, files);
}

/** Installs the document-level drag and drop handlers. */
export function setupDnd() {
  document.addEventListener('dragstart', onDragStart);
  // WebKitGTK sends dragover only when the mouse moves again, so entering a target must already accept the drop
  document.addEventListener('dragenter', onDragOver);
  document.addEventListener('dragover', onDragOver);
  document.addEventListener('dragleave', onDragLeave);
  document.addEventListener('drop', onDrop);
}
