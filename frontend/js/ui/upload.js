// Uploads: file picker, drag from the desktop, OS clipboard paste. One request
// per file, so each file gets progress and the per-request size limit applies per file.
import { uploadFile, post } from '../api.js';
import { emit, pushUndo, undo } from '../state.js';
import { fmtSize, basename, quoted, plural } from '../util.js';
import { startOp } from './progress.js';
import { toast, toastError } from './toast.js';

const pad = (n) => String(n).padStart(2, '0');

/** "Pasted image 2026-11-30 01-13-00.png", as GNOME names a pasted screenshot. */
export function pastedImageName(type = 'image/png') {
  const d = new Date();
  const ext = (type.split('/')[1] || 'png').replace('jpeg', 'jpg');
  return `Pasted image ${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}-${pad(d.getMinutes())}-${pad(d.getSeconds())}.${ext}`;
}

/** Uploads files into dir, then refreshes and selects them, with an Undo toast. */
export async function uploadFiles(dir, files) {
  files = [...files];
  if (!files.length) return [];
  const total = files.reduce((s, f) => s + f.size, 0) || 1;
  const op = startOp(`Uploading ${plural(files.length, 'file', 'files')} to ${basename(dir)}`);
  const paths = [];
  let done = 0;
  try {
    for (const f of files) {
      paths.push(await uploadFile(dir, f, (loaded) =>
        op.update((done + loaded) / total, `${fmtSize(done + loaded)} of ${fmtSize(total)}`)));
      done += f.size;
    }
  } catch (e) {
    toastError(e);
  } finally {
    op.end();
    emit('refresh', { select: paths });
  }
  if (paths.length) {
    const what = paths.length === 1 ? quoted(basename(paths[0])) : plural(paths.length, 'item', 'items');
    const u = pushUndo(`upload of ${what}`, () => post('/api/fs/delete', { paths }));
    toast(`Uploaded ${what} to ${basename(dir)}`, { action: 'Undo', onAction: () => undo(u) });
  }
  return paths;
}

/** Opens the file picker and uploads the chosen files into dir. */
export function pickAndUpload(dir) {
  const input = document.getElementById('file-picker');
  input.onchange = () => {
    const files = [...input.files];
    input.value = '';
    uploadFiles(dir, files);
  };
  input.click();
}

/** Uploads an Offer of the desktop program: { files, skipped }. Resolves to whether there was anything in it. */
export async function uploadOffer(dir, offer) {
  if (offer.skipped) skippedToast(offer.skipped);
  await uploadFiles(dir, offer.files.map((f) => ({ ...f, name: f.name || pastedImageName() })));
  return offer.files.length + offer.skipped > 0;
}

/** Desktop: uploads the files or the image that another program copied. WebKitGTK does not give them to the page. */
export async function pasteFiles(dir) {
  try {
    return await uploadOffer(dir, await post('/api/desktop/paste'));
  } catch (e) {
    toastError(e);
    return true;
  }
}

const skippedToast = (n) => toast(`${plural(n, 'folder was', 'folders were')} skipped: only files can be uploaded`);

/** Files from a drop or paste, skipping folders (they cannot be uploaded). */
export function filesFrom(dt) {
  const items = [...(dt.items || [])];
  const files = [];
  let skipped = 0;
  if (items.length) {
    for (const it of items) {
      if (it.kind !== 'file') continue;
      if (it.webkitGetAsEntry?.()?.isDirectory) { skipped++; continue; }
      const f = it.getAsFile();
      if (f) files.push(f);
    }
  } else {
    files.push(...(dt.files || []));
  }
  if (skipped) skippedToast(skipped);
  return files;
}
