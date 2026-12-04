// The app-wide clipboard (memory + sessionStorage), OS clipboard paste, and the
// ONE paste() used by Ctrl+V, menus, Move to… / Copy to… and every drop.
import { post } from './api.js';
import { state, emit, pushUndo, undo, currentDir, selectedEntries } from './state.js';
import { basename, dirname, quoted, plural, isTyping } from './util.js';
import { choose, dialogOpen } from './ui/dialogs.js';
import { startOp } from './ui/progress.js';
import { toast, toastError } from './ui/toast.js';
import { uploadFiles, pastedImageName, filesFrom, pasteFiles } from './ui/upload.js';
import { isDesktop } from './desktop.js';

const KEY = 'files.clipboard';
let clip = load(); // { op: 'copy'|'cut', sources, names, keys }

function load() {
  try { return JSON.parse(sessionStorage.getItem(KEY)); } catch { return null; }
}
function save() {
  try { clip ? sessionStorage.setItem(KEY, JSON.stringify(clip)) : sessionStorage.removeItem(KEY); } catch { /* memory only */ }
}

export const hasClipboard = () => !!clip?.sources?.length;
/** Keys that are cut and wait for a paste (shown at 50%). */
export const cutKeys = () => new Set(clip?.op === 'cut' ? clip.keys : []);

/** Ctrl+C / Ctrl+X: puts entries on the app clipboard and their names on the OS clipboard. */
export function setClipboard(op, entries) {
  if (!entries.length) return;
  clip = { op, sources: entries.map((e) => e.src), names: entries.map((e) => e.name), keys: entries.map((e) => e.key) };
  save();
  emit('selection');
  try { navigator.clipboard?.writeText(clip.names.join('\n')).catch(() => {}); } catch { /* not allowed */ }
}

/** Empties the clipboard (after a cut is pasted, or Esc cancels a cut). */
export function clearClipboard() {
  clip = null;
  save();
  emit('selection');
}

export function cancelCut() {
  if (clip?.op !== 'cut') return false;
  clearClipboard();
  return true;
}

/** Pastes the clipboard into dest. A cut clipboard is cleared after the paste. */
export async function pasteClipboard(dest) {
  if (!hasClipboard()) return;
  const { op, sources, names } = clip;
  const done = await paste(dest, op, sources, names);
  // a pasted trash item is restored, so it cannot be pasted twice
  if ((op === 'cut' || sources.every((x) => x.kind === 'trash')) && done.length) clearClipboard();
}

/** Ctrl+V target: the selected folder if exactly one is selected (and it is not being pasted), else the current folder. */
export function pasteTarget() {
  const sel = selectedEntries();
  if (sel.length === 1 && sel[0].isDir && sel[0].src.kind === 'fs' && !clip?.keys?.includes(sel[0].key)) return sel[0].path;
  return currentDir();
}

const label = (dir) => basename(dir);

async function askConflict(c, dest, more) {
  const what = c.isDir ? 'folder' : 'file';
  const r = await choose({
    title: `Replace ${quoted(c.name)}?`,
    body: `A ${what} with the same name already exists in ${label(dest)}. Replacing it deletes the existing ${what}.`,
    checkbox: more ? 'Apply to all' : '',
    buttons: [
      { label: 'Skip', value: 'skip' },
      { label: 'Keep Both', value: 'keep' },
      { label: 'Replace', value: 'replace', kind: 'suggested' },
    ],
  });
  return r && { value: r.value, all: r.checked };
}

/**
 * Pastes sources into dest, one item at a time (per-item progress), with the
 * Skip / Keep Both / Replace dialog on conflicts, a progress pie for several
 * items, a toast with Undo, and a refresh. op is 'copy' or 'cut'. Returns the
 * done list [{ source, path }].
 */
export async function paste(dest, op, sources, names = []) {
  const n = sources.length;
  const done = [];
  if (!n || !dest) return done;
  const pie = n > 1 ? startOp(`${op === 'cut' ? 'Moving' : 'Copying'} ${n} items to ${label(dest)}`) : null;
  let all = null; // a conflict answer with "Apply to all"
  try {
    for (let i = 0; i < n; i++) {
      pie?.update(i / n, names[i] || '');
      const body = { dest, op, sources: [sources[i]], onConflict: all || 'ask' };
      let r = await post('/api/fs/paste', body);
      if (r.conflicts.length) {
        const ans = await askConflict(r.conflicts[0], dest, n - i > 1);
        if (!ans) break; // Esc: stop the paste
        if (ans.all) all = ans.value;
        if (ans.value === 'skip') continue;
        r = await post('/api/fs/paste', { ...body, onConflict: ans.value });
      }
      done.push(...r.done.filter((d) => !(op === 'cut' && d.source.kind === 'fs' && d.source.path === d.path)));
    }
  } catch (e) {
    toastError(e.code === 'stale_scan'
      ? new Error('The disk changed since these files were recovered. Open Recover and copy them again.') : e);
  } finally {
    pie?.end();
  }
  emit('refresh', dest === currentDir() ? { select: done.map((d) => d.path) } : {});
  if (done.length) {
    const what = done.length === 1 ? quoted(basename(done[0].path)) : plural(done.length, 'item', 'items');
    const verb = done.every((d) => d.source.kind === 'trash') ? 'Restored'
      : op === 'cut' && done.every((d) => d.source.kind === 'fs') ? 'Moved' : 'Pasted';
    const u = pushUndo(`${verb.toLowerCase()} ${what}`, () => undoPaste(op, done));
    toast(`${verb} ${what} into ${label(dest)}`, { action: 'Undo', onAction: () => undo(u) });
  }
  return done;
}

/** Undo of a paste: copies are deleted, moved files go back, restored trash goes back to the Trash. */
async function undoPaste(op, done) {
  const copies = [], trashed = [];
  for (const d of done) {
    if (d.source.kind === 'fs' && op === 'cut') {
      const r = await post('/api/fs/paste', { dest: dirname(d.source.path), op: 'cut', sources: [{ kind: 'fs', path: d.path }], onConflict: 'keep' });
      const back = r.done[0]?.path;
      if (back && basename(back) !== basename(d.source.path)) {
        await post('/api/fs/rename', { path: back, newName: basename(d.source.path) }).catch(() => {});
      }
    } else if (d.source.kind === 'trash') {
      trashed.push(d.path);
    } else {
      copies.push(d.path);
    }
  }
  if (copies.length) await post('/api/fs/delete', { paths: copies });
  if (trashed.length) await post('/api/fs/trash', { paths: trashed });
}

// ---------------------------------------------------------------- OS clipboard

/** Ctrl+V arrives as a paste event: files on the OS clipboard are uploaded, otherwise the app clipboard is pasted. */
let pasteSeen = false;

/** Ctrl+V keydown: if no paste event follows (some browsers or automation send none), paste the app clipboard. */
export function keyPasteFallback() {
  pasteSeen = false;
  setTimeout(() => { if (!pasteSeen && hasClipboard() && currentDir()) pasteClipboard(pasteTarget()); }, 150);
}

export function setupPasteEvent() {
  document.addEventListener('paste', (e) => {
    pasteSeen = true;
    if (isTyping(e.target) || dialogOpen()) return;
    const dir = currentDir();
    if (!dir) return;
    if (isDesktop) {
      e.preventDefault();
      pasteFiles(dir).then((found) => { if (!found && hasClipboard()) pasteClipboard(pasteTarget()); });
      return;
    }
    const files = e.clipboardData ? filesFrom(e.clipboardData) : [];
    if (files.length) {
      e.preventDefault();
      const named = files.map((f) => (/^image\.(png|jpe?g|gif|webp|bmp)$/i.test(f.name) || !f.name
        ? new File([f], pastedImageName(f.type), { type: f.type }) : f));
      uploadFiles(dir, named);
      return;
    }
    if (hasClipboard()) {
      e.preventDefault();
      pasteClipboard(pasteTarget());
    }
  });
}
