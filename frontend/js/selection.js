// Selection: click, Ctrl+click, Shift+click, rubber band, Ctrl+A, type-ahead.
import { state, emit } from './state.js';

const keys = () => state.entries.map((e) => e.key);

export function selectOnly(key) {
  state.selected = new Set(key == null ? [] : [key]);
  state.anchor = key;
  emit('selection');
}

export function toggle(key) {
  if (state.selected.has(key)) state.selected.delete(key);
  else state.selected.add(key);
  state.anchor = key;
  emit('selection');
}

/** Shift+click: everything between the anchor and key. With add (Ctrl+Shift), keeps the rest. */
export function selectRange(key, add = false) {
  const ks = keys();
  const a = ks.indexOf(state.anchor), b = ks.indexOf(key);
  if (a < 0) { selectOnly(key); return; }
  const [lo, hi] = a < b ? [a, b] : [b, a];
  if (!add) state.selected = new Set();
  ks.slice(lo, hi + 1).forEach((k) => state.selected.add(k));
  emit('selection');
}

export function selectAll() {
  state.selected = new Set(keys());
  emit('selection');
}

export function clearSelection() {
  if (!state.selected.size) return;
  state.selected = new Set();
  emit('selection');
}

/** Selects these keys (after a paste or upload), scrolling the first into view. */
export function selectKeys(list) {
  const present = new Set(keys());
  state.selected = new Set(list.filter((k) => present.has(k)));
  state.anchor = list[0] ?? null;
  emit('selection');
  document.querySelector('#view .item.selected')?.scrollIntoView({ block: 'nearest' });
}

// ---------------------------------------------------------------- rubber band

/** Drag on empty space draws a rubber band that selects the items it touches. */
export function setupRubberBand(view) {
  view.addEventListener('mousedown', (e) => {
    if (e.button !== 0 || e.target.closest('.item, .list-head, button, input, .rx-page')) return;
    if (e.offsetX > view.clientWidth || e.offsetY > view.clientHeight) return; // on a scrollbar
    e.preventDefault();
    view.focus({ preventScroll: true });
    const add = e.ctrlKey || e.shiftKey;
    const base = add ? new Set(state.selected) : new Set();
    const vr = view.getBoundingClientRect();
    const x0 = e.clientX - vr.left + view.scrollLeft, y0 = e.clientY - vr.top + view.scrollTop;
    let band = null;
    const items = [...view.querySelectorAll('.item')];
    const move = (m) => {
      const x1 = m.clientX - vr.left + view.scrollLeft, y1 = m.clientY - vr.top + view.scrollTop;
      if (!band && Math.abs(x1 - x0) + Math.abs(y1 - y0) < 4) return;
      if (!band) { band = document.createElement('div'); band.className = 'rubber'; view.append(band); }
      const l = Math.min(x0, x1), t = Math.min(y0, y1), w = Math.abs(x1 - x0), h = Math.abs(y1 - y0);
      Object.assign(band.style, { left: l + 'px', top: t + 'px', width: w + 'px', height: h + 'px' });
      const sel = new Set(base);
      for (const el of items) {
        const r = el.getBoundingClientRect();
        const il = r.left - vr.left + view.scrollLeft, it = r.top - vr.top + view.scrollTop;
        if (il < l + w && il + r.width > l && it < t + h && it + r.height > t) sel.add(state.entries[+el.dataset.i].key);
      }
      state.selected = sel;
      emit('selection');
      // scroll while dragging near the edges
      if (m.clientY > vr.bottom - 30) view.scrollTop += 12;
      else if (m.clientY < vr.top + 30) view.scrollTop -= 12;
    };
    const up = () => {
      window.removeEventListener('mousemove', move);
      window.removeEventListener('mouseup', up);
      if (band) band.remove();
      else if (!add) clearSelection(); // a plain click on empty space
    };
    window.addEventListener('mousemove', move);
    window.addEventListener('mouseup', up);
  });
}

// ---------------------------------------------------------------- type-ahead

let typed = '', typedTimer;

/** Typing letters selects the first item whose name starts with them. */
export function typeAhead(ch) {
  clearTimeout(typedTimer);
  typed += ch.toLowerCase();
  typedTimer = setTimeout(() => { typed = ''; }, 1000);
  const hit = state.entries.find((e) => e.name.toLowerCase().startsWith(typed));
  if (hit) {
    selectOnly(hit.key);
    document.querySelector('#view .item.selected')?.scrollIntoView({ block: 'nearest' });
  }
}
