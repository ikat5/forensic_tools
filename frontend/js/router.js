// Hash routes (#/Documents, #trash, #recover, #recover/how, #recover/image, #recover/scan/<id>, #network, #recent, #starred, #search?path=&q=)
// with Back/Forward that know whether a forward step exists.
import { state, emit } from './state.js';
import { dirname } from './util.js';

const OTHER = ['trash', 'recent', 'starred', 'network'];
let cur = 0, max = 0;

function readMax() { try { return +sessionStorage.getItem('files.histmax') || 0; } catch { return 0; } }
function writeMax() { try { sessionStorage.setItem('files.histmax', String(max)); } catch { /* memory only */ } }

/** Parses a location hash into a route. */
export function routeFromHash(h = location.hash) {
  h = h.replace(/^#/, '');
  if (h.startsWith('/')) {
    const segs = h.slice(1).split('/').filter(Boolean).map((s) => { try { return decodeURIComponent(s); } catch { return s; } });
    return { kind: 'files', path: '/' + segs.join('/') };
  }
  if (h.startsWith('search')) {
    const q = new URLSearchParams(h.slice(h.indexOf('?') + 1));
    return { kind: 'search', path: q.get('path') || '/', q: q.get('q') || '' };
  }
  const [k, arg, id] = h.split('/');
  if (OTHER.includes(k)) return { kind: k };
  if (k === 'recover' && arg === 'scan' && id) return { kind: 'recover', type: '', scan: id };
  if (k === 'recover') return { kind: 'recover', type: arg || '' }; // no type: the Recover home
  return { kind: 'files', path: '/' };
}

/** The hash of a route. */
export function hashOf(r) {
  if (r.kind === 'files') return '#/' + r.path.split('/').filter(Boolean).map(encodeURIComponent).join('/');
  if (r.kind === 'recover') return r.scan ? '#recover/scan/' + r.scan : r.type ? '#recover/' + r.type : '#recover';
  if (r.kind === 'search') return '#search?' + new URLSearchParams({ path: r.path || '/', q: r.q || '' });
  return '#' + r.kind;
}

/** Goes to a folder path or a route. */
export function navigate(target, { replace = false } = {}) {
  const r = typeof target === 'string' ? { kind: 'files', path: target } : target;
  const h = hashOf(r);
  if (h === location.hash && !replace) { emit('route', r); return; }
  if (replace) {
    history.replaceState({ idx: cur }, '', h);
  } else {
    cur += 1;
    max = cur;
    writeMax();
    history.pushState({ idx: cur }, '', h);
  }
  emit('route', r);
}

export const canBack = () => cur > 1;
export const canForward = () => cur < max;
export function back() { if (canBack()) history.back(); }
export function forward() { if (canForward()) history.forward(); }

/** Alt+Up: the parent folder. */
export function parent() {
  if (state.route.kind === 'files' && state.route.path !== '/') navigate(dirname(state.route.path));
}

/** Reads the current entry (also after a reload) and listens for Back/Forward. */
export function setupRouter() {
  max = readMax();
  cur = history.state?.idx || 0;
  if (!cur) {
    cur = max + 1;
    max = cur;
    writeMax();
    history.replaceState({ idx: cur }, '', hashOf(routeFromHash()));
  }
  window.addEventListener('popstate', (e) => {
    if (e.state?.idx) {
      cur = e.state.idx;
    } else { // the user typed a hash
      cur += 1;
      max = cur;
      writeMax();
      history.replaceState({ idx: cur }, '', location.hash);
    }
    emit('route', routeFromHash());
  });
  emit('route', routeFromHash());
}
