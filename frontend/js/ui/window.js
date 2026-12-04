// The frame of the desktop window: the round buttons, the headerbar as title bar, and the first start.
import { get, post } from '../api.js';
import { wails, startup } from '../desktop.js';
import { esc } from '../util.js';
import { modal, confirmDialog } from './dialogs.js';
import { startOp } from './progress.js';
import { toastError } from './toast.js';
import { uploadOffer } from './upload.js';
import { leaveViewer } from './viewer.js';

/** Wires the window buttons and double-click on a title bar. Moving the window is CSS (--wails-draggable). */
export function setupWindow() {
  const { Window } = wails;
  document.getElementById('wm-min').addEventListener('click', () => Window.Minimise());
  document.getElementById('wm-max').addEventListener('click', () => Window.ToggleMaximise());
  document.getElementById('wm-close').addEventListener('click', () => Window.Close());
  document.addEventListener('keydown', (e) => { // also in dialogs and text fields
    if (e.ctrlKey && e.key.toLowerCase() === 'q') { e.preventDefault(); quit(); }
    if (e.key === 'F11') { e.preventDefault(); Window.ToggleFullscreen(); }
  }, true);
  wails.Events.On('ask-to-quit', quit); // closed by the system while the text editor has changes
  wails.Events.On('files-dropped', (e) => { uploadOffer(e.data.dir, e.data.offer); });
  document.addEventListener('dblclick', (e) => {
    if (getComputedStyle(e.target).getPropertyValue('--wails-draggable').trim() === 'drag') Window.ToggleMaximise();
  });
}

let asking = false;
/** Quits. Unsaved text is offered for saving first. */
export async function quit() {
  if (asking) return;
  asking = true;
  if (await leaveViewer()) wails.Application.Quit();
  asking = false;
}

/** Reset Virtual Disk…: everything on it is deleted, also what Recover could still find. */
export async function resetDisk() {
  if (!(await confirmDialog({
    title: 'Reset the virtual disk?', ok: 'Reset', danger: true,
    body: 'All files on the virtual disk, its Trash and everything that Recover could still find are deleted forever. The files on your computer are not touched.',
  }))) return;
  const op = startOp('Creating a new virtual disk');
  try {
    await post('/api/desktop/reset');
  } catch (e) {
    op.end();
    toastError(e);
    return;
  }
  sessionStorage.clear(); // the clipboard and the last scan belong to the old disk
  location.hash = '#/';
  location.reload();
}

/** Resolves when the virtual disk is open. On a first start a dialog says that it is being created, and where. */
export async function diskReady() {
  const ready = get('/api/desktop/ready');
  if (!startup.creating) {
    try { await ready; return; } catch (e) { return failed(e); }
  }
  const html = `<div class="dlg center" aria-labelledby="dlg-t">
    <img src="/icons/folder.svg" alt="" width="72" height="72" style="margin:0 auto">
    <h3 id="dlg-t">Welcome to Files Recovery</h3>
    <p role="status">Creating your ${startup.sizeMB} MB virtual disk…</p>
    <progress aria-label="Creating the virtual disk"></progress>
    <p>Everything you do here happens inside this disk, never on your own files. It is kept in ${esc(startup.dir)}.</p>
    <div class="buttons"><button type="button" class="btn suggested" disabled>Get Started</button></div></div>`;
  let error = null;
  await modal(html, (d, done) => {
    const ok = d.querySelector('button');
    d.addEventListener('cancel', (e) => { if (ok.disabled) e.preventDefault(); }); // Esc must not skip the wait
    ok.addEventListener('click', () => done(null));
    ready.then(() => {
      d.querySelector('[role=status]').textContent = `Your ${startup.sizeMB} MB virtual disk is ready.`;
      const p = d.querySelector('progress');
      p.max = p.value = 1;
      ok.disabled = false;
      ok.focus();
    }, (e) => { error = e; done(null); });
  });
  if (error) await failed(error);
}

/** The disk cannot be opened: nothing else works, so the only way on is out. */
async function failed(e) {
  await modal(`<div class="dlg center" role="alertdialog" aria-labelledby="dlg-t">
    <h3 id="dlg-t">The virtual disk cannot be opened</h3><p>${esc(e.message)}</p>
    <div class="buttons"><button type="button" class="btn" data-quit>Quit</button></div></div>`,
  (d, done) => d.querySelector('[data-quit]').addEventListener('click', () => done(null)));
  wails.Application.Quit();
  await new Promise(() => {}); // the program is ending
}
