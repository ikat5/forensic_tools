// The sidebar: Home, Recent, Starred, Network, Trash, Recover, then the home folders.
import { navigate } from '../router.js';
import { esc } from '../util.js';

const PLACES = [
  { label: 'Home', icon: 'home', route: { kind: 'files', path: '/' }, drop: '/' },
  { label: 'Recent', icon: 'recent', route: { kind: 'recent' } },
  { label: 'Starred', icon: 'starred', route: { kind: 'starred' } },
  { label: 'Network', icon: 'network', route: { kind: 'network' } },
  { label: 'Trash', icon: 'trash', route: { kind: 'trash' }, drop: 'trash' },
  { label: 'Recover', icon: 'recover', route: { kind: 'recover', type: '' } },
  { sep: true },
  { label: 'Documents', icon: 'documents', route: { kind: 'files', path: '/Documents' }, drop: '/Documents' },
  { label: 'Music', icon: 'music', route: { kind: 'files', path: '/Music' }, drop: '/Music' },
  { label: 'Pictures', icon: 'pictures', route: { kind: 'files', path: '/Pictures' }, drop: '/Pictures' },
  { label: 'Downloads', icon: 'downloads', route: { kind: 'files', path: '/Downloads' }, drop: '/Downloads' },
  { label: 'Videos', icon: 'videos', route: { kind: 'files', path: '/Videos' }, drop: '/Videos' },
];

const same = (a, b) => a.kind === b.kind && (a.kind !== 'files' || a.path === b.path);

/** Draws the places once; onPlaceMenu(x, y, path) handles right-clicks on folders. */
export function setupSidebar(onPlaceMenu) {
  const el = document.getElementById('places');
  el.innerHTML = PLACES.map((p, i) => (p.sep
    ? '<div class="place-sep" role="separator"></div>'
    : `<button type="button" class="place" data-i="${i}"${p.drop === 'trash' ? ' data-drop="trash" data-drop-kind="trash"' : p.drop ? ` data-drop="${esc(p.drop)}" data-file-drop-target` : ''}>`
      + `<i class="ic ic-${p.icon}"></i><span class="label">${esc(p.label)}</span></button>`)).join('');
  el.addEventListener('click', (e) => {
    const b = e.target.closest('.place');
    if (b) navigate(PLACES[+b.dataset.i].route);
  });
  el.addEventListener('contextmenu', (e) => {
    e.preventDefault();
    const p = PLACES[+e.target.closest('.place')?.dataset.i];
    if (p?.route.kind === 'files') onPlaceMenu(e.clientX, e.clientY, p.route.path);
  });
}

/** Highlights the row of the current location (only an exact match, as in Nautilus). */
export function markSidebar(route) {
  document.querySelectorAll('#places .place').forEach((b) => {
    const p = PLACES[+b.dataset.i];
    const on = same(p.route, route);
    b.classList.toggle('active', on);
    if (on) b.setAttribute('aria-current', 'page'); else b.removeAttribute('aria-current');
  });
}
