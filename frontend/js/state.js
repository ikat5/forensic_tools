// App state, a tiny event bus, per-viewer preferences and the undo stack.
import { toast, toastError } from './ui/toast.js';
import { startup, saveSetting } from './desktop.js';

/** Per-viewer conveniences only. In a browser every access may throw (private mode, blocked storage). */
export const store = startup ? { get: (k) => startup.ui[k] ?? null, set: saveSetting } : {
  get(k) { try { return JSON.parse(localStorage.getItem('files.' + k)); } catch { return null; } },
  set(k, v) { try { localStorage.setItem('files.' + k, JSON.stringify(v)); } catch { /* not saved */ } },
};

export const state = {
  route: { kind: 'files', path: '/' },
  /** Items of the current view, in display order. Each has key, name, isDir, src (paste source) … */
  entries: [],
  selected: new Set(), // keys
  anchor: null,        // key where a Shift+click range starts
  cut: new Set(),      // keys shown faded after Ctrl+X
  view: store.get('view') === 'list' ? 'list' : 'grid',
  sort: store.get('sort') || { key: 'name', dir: 1 },
  showHidden: store.get('hidden') === true,
  disk: null,
};

const handlers = {};
/** Subscribes to an event: 'refresh' (reload the view), 'selection', 'route'. */
export const on = (ev, fn) => (handlers[ev] ||= []).push(fn);
export const emit = (ev, ...args) => (handlers[ev] || []).forEach((fn) => fn(...args));

/** The folder the user is in, or null outside a folder view. */
export const currentDir = () => (state.route.kind === 'files' ? state.route.path : null);

export const selectedEntries = () => state.entries.filter((e) => state.selected.has(e.key));

// ---------------------------------------------------------------- undo

const undos = [];

/** Records how to undo an action (trash, move, rename, paste…). Returns the record for a toast's Undo button. */
export function pushUndo(label, fn) {
  const u = { label, fn };
  undos.push(u);
  if (undos.length > 20) undos.shift();
  return u;
}

/** Undoes u, or the last action (Ctrl+Z). Each action is undone at most once. */
export async function undo(u) {
  const i = u ? undos.indexOf(u) : undos.length - 1;
  if (i < 0) { toast(u ? 'Already undone' : 'Nothing to undo'); return; }
  const [rec] = undos.splice(i, 1);
  try {
    await rec.fn();
    toast(`Undone: ${rec.label}`);
  } catch (e) {
    toastError(e);
  }
  emit('refresh');
}
