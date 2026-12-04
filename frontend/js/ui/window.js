// The frame of the desktop window: the round buttons, the headerbar as title bar, and the first start.
import { get } from '../api.js';
import { wails, startup } from '../desktop.js';
import { esc } from '../util.js';
import { modal } from './dialogs.js';

/** Wires the window buttons and double-click on a title bar. Moving the window is CSS (--wails-draggable). */
export function setupWindow() {
  const { Window } = wails;
  document.getElementById('wm-min').addEventListener('click', () => Window.Minimise());
  document.getElementById('wm-max').addEventListener('click', () => Window.ToggleMaximise());
  document.getElementById('wm-close').addEventListener('click', () => Window.Close());
  document.addEventListener('dblclick', (e) => {
    if (getComputedStyle(e.target).getPropertyValue('--wails-draggable').trim() === 'drag') Window.ToggleMaximise();
  });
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
