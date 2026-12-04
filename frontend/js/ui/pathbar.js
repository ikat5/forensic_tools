// The path bar: Home / segments (each clickable and a drop target), ⋮ menu, Ctrl+L text entry.
import { state } from '../state.js';
import { navigate } from '../router.js';
import { esc } from '../util.js';
import { typeInfo, HOME } from '../recover/strings.js';
import { session } from '../recover/session.js';

const LABELS = { trash: ['trash', 'Trash'], recover: ['recover', 'Recover'], recent: ['recent', 'Recent'], starred: ['starred', 'Starred'], network: ['network', 'Other Locations'] };
const bar = () => document.getElementById('pathbar');
let handlers = {};

/** handlers: { placeMenu(x, y, path), moreMenu(button, dir) } */
export function setupPathbar(h) {
  handlers = h;
  const pb = bar();
  pb.addEventListener('click', (e) => {
    const c = e.target.closest('[data-path]');
    if (c) navigate(c.dataset.path);
    else if (e.target.closest('[data-recover]')) navigate({ kind: 'recover', type: '' }); // the Recover home
    else if (e.target.closest('.more-btn')) handlers.moreMenu(e.target.closest('.more-btn'), state.route.path);
  });
  pb.addEventListener('contextmenu', (e) => {
    e.preventDefault();
    const c = e.target.closest('[data-path]');
    if (c) handlers.placeMenu(e.clientX, e.clientY, c.dataset.path);
  });
  pb.addEventListener('dblclick', (e) => { if (e.target === pb) editPath(); });
}

/** Draws the path bar for a route. */
export function renderPathbar(route) {
  const pb = bar();
  if (route.kind === 'search') { renderSearch(pb, route); return; }
  pb.classList.remove('editing', 'searching');
  if (route.kind === 'recover') {
    const t = route.type === 'how' ? { label: HOME.how } : typeInfo(route.scan ? session.type : route.type);
    pb.innerHTML = t
      ? '<button type="button" class="crumb" data-recover><i class="ic ic-recover"></i>Recover</button><span class="crumb-sep">/</span>'
        + (route.scan ? `<span class="crumb">${esc(t.label)}</span><span class="crumb-sep">/</span><span class="crumb current">Scanning</span>`
          : `<span class="crumb current">${esc(t.label)}</span>`)
      : '<span class="crumb current"><i class="ic ic-recover"></i>Recover</span>';
    return;
  }
  if (route.kind === 'trash') {
    pb.innerHTML = '<span class="crumb current"><i class="ic ic-trash"></i>Trash</span>'
      + '<button type="button" class="icon-btn more-btn" aria-label="Trash menu" title="Trash menu"><i class="ic ic-more"></i></button>';
    return;
  }
  if (route.kind !== 'files') {
    const [icon, label] = LABELS[route.kind] || ['home', ''];
    pb.innerHTML = `<span class="crumb current"><i class="ic ic-${icon}"></i>${esc(label)}</span><span class="extra"></span>`;
    return;
  }
  const segs = route.path === '/' ? [] : route.path.slice(1).split('/');
  const crumbs = [{ path: '/', name: 'Home', home: true }]
    .concat(segs.map((s, i) => ({ path: '/' + segs.slice(0, i + 1).join('/'), name: s })));
  pb.innerHTML = crumbs.map((c, i) => {
    const last = i === crumbs.length - 1;
    return `${i ? '<span class="crumb-sep">/</span>' : ''}<button type="button" class="crumb${last ? ' current' : ''}" data-path="${esc(c.path)}" data-drop="${esc(c.path)}" data-file-drop-target${last ? ' aria-current="location"' : ''}>`
      + `${c.home ? '<i class="ic ic-home"></i>' : ''}${esc(c.name)}</button>`;
  }).join('') + '<button type="button" class="icon-btn more-btn" aria-label="Folder menu" title="Folder menu"><i class="ic ic-more"></i></button>';
  pb.querySelector('.crumb.current')?.scrollIntoView?.({ inline: 'end', block: 'nearest' });
}

/** Ctrl+L: edit the location as text. "~/x" and "x" mean Home/x. */
export function editPath() {
  if (state.route.kind !== 'files') return;
  const pb = bar();
  pb.classList.add('editing');
  pb.innerHTML = `<input class="path-input" aria-label="Location" spellcheck="false" autocomplete="off" value="${esc(state.route.path)}">`;
  const input = pb.querySelector('input');
  input.focus();
  input.select();
  let finished = false;
  const finish = (go) => {
    if (finished) return;
    finished = true;
    let p = input.value.trim().replace(/^~/, '');
    if (!p.startsWith('/')) p = '/' + p;
    p = p.replace(/\/+/g, '/').replace(/\/$/, '') || '/';
    renderPathbar(state.route);
    if (go && p !== state.route.path) navigate(p);
    document.getElementById('view').focus({ preventScroll: true });
  };
  input.addEventListener('keydown', (e) => {
    e.stopPropagation();
    if (e.key === 'Enter') finish(true);
    else if (e.key === 'Escape') finish(false);
  });
  input.addEventListener('blur', () => finish(false));
}

// ---------------------------------------------------------------- search

const folderName = (p) => (p === '/' ? 'Home' : p.slice(p.lastIndexOf('/') + 1));

/** Ctrl+F / the search button: search root and every folder inside it. The search button again closes it. */
export function startSearch(root) {
  if (state.route.kind === 'search') {
    const input = bar().querySelector('.search-input');
    if (document.activeElement === input) navigate(state.route.path, { replace: true });
    else input?.focus();
    return;
  }
  navigate({ kind: 'search', path: root, q: '' });
}

/** The path bar becomes a search entry; typing updates the results (the route is replaced, not pushed). */
function renderSearch(pb, route) {
  if (pb.classList.contains('searching')) return; // keep the entry (and the caret) while typing
  pb.classList.remove('editing');
  pb.classList.add('searching');
  pb.innerHTML = '<i class="ic ic-search"></i>'
    + `<input class="search-input" type="search" aria-label="Search in ${esc(folderName(route.path))}" placeholder="Search in ${esc(folderName(route.path))}" spellcheck="false" autocomplete="off">`;
  const input = pb.querySelector('input');
  input.value = route.q || '';
  input.focus();
  let t = 0;
  input.addEventListener('input', () => {
    clearTimeout(t);
    t = setTimeout(() => navigate({ kind: 'search', path: route.path, q: input.value }, { replace: true }), 250);
  });
  input.addEventListener('keydown', (e) => {
    e.stopPropagation();
    if (e.key === 'Escape') { e.preventDefault(); clearTimeout(t); navigate(route.path, { replace: true }); }
    if (e.key === 'Enter' || e.key === 'ArrowDown') { e.preventDefault(); document.getElementById('view').focus({ preventScroll: true }); }
  });
}
