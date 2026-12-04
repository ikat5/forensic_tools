// The disk map: the virtual disk as squares on a canvas. The live scan and the
// small map of a result use the same renderer. Every colour comes from
// GET /api/recover/diskmap, a scan event or the evidence of a file.
import { get } from '../api.js';
import { esc } from '../util.js';
import { cellTip, groupLabel } from './strings.js';

/** Colours by meaning, shared with the legend and (in recover.css) the stages. */
export const COLOR = {
  meta: '#e0a01c', inodes: '#5a2fa6', inodesLit: '#a56bff', journal: '#1c4f98', journalLit: '#3f9dff',
  used: '#13918b', free: '#20262f', mine: '#ff6a2b', other: '#9d5233', over: '#ea3560', reading: '#ffffff',
};
const BASE = { M: 'meta', I: 'inodes', J: 'journal', U: 'used', F: 'free' };
const DIM = { M: '#4f3b12', I: '#3a2369', J: '#17386a', U: '#12504d', F: '#22262d' }; // the small map, around the file's own squares
const CELLS = 576, PITCH = 16, MAX_COLS = 60, READ_MS = 350, GLOW_MS = 700, BLINK_MS = 1400;

/** Cells touched by [start, count] block ranges: the same rule as the server's. */
export function cellsOf(ranges, per) {
  const out = new Set();
  for (const [a, n] of ranges) if (n > 0) for (let c = Math.floor(a / per); c <= Math.floor((a + n - 1) / per); c++) out.add(c);
  return out;
}

/**
 * Draws a map into host. With focus (the evidence of one file) it is the small
 * map: 48 columns, everything dimmed but that file. Returns { ready, map, read, found, label }.
 */
export function createDiskMap(host, { focus = null, isCurrent = () => true } = {}) {
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
  host.classList.add('dmap');
  host.innerHTML = '<div class="dmap-groups" aria-hidden="true"></div><div class="dmap-box"><canvas role="img"></canvas><div class="dmap-tip" hidden></div></div>';
  const box = host.querySelector('.dmap-box'), cv = host.querySelector('canvas'), tip = host.querySelector('.dmap-tip');
  const groupsEl = host.querySelector('.dmap-groups');
  const g = cv.getContext('2d');
  const own = new Set(focus?.cells), over = new Set(focus?.overwrittenCells); // the file of the small map
  let map = null, cols = 0, want = 0, frame = 0;
  const ranges = [];          // everything read, to light the squares again after a resize
  const files = [];           // deleted files: { name, extents, overwritten, mine, at }
  let lit = new Set(), marks = new Map(); // marks: cell → { files, mine, over, at }
  const reading = new Map();  // cell → time its white light ends

  const mark = (f) => {
    const taken = cellsOf(f.overwritten || [], map.blocksPerCell);
    for (const c of cellsOf(f.extents, map.blocksPerCell)) {
      const m = marks.get(c) || { files: [], mine: false, over: false, at: 0 };
      m.files.push({ name: f.name, over: taken.has(c) });
      m.mine ||= f.mine;
      m.over ||= taken.has(c);
      m.at = Math.max(m.at, f.at);
      marks.set(c, m);
    }
  };

  function color(c) {
    const cls = map.cells[c];
    if (focus) {
      if (over.has(c)) return COLOR.over;
      if (own.has(c)) return COLOR.mine;
      if (c === focus.cardCell) return focus.foundIn === 'journal' ? COLOR.journalLit : COLOR.inodesLit;
      return DIM[cls];
    }
    const m = marks.get(c);
    if (m) return m.over ? COLOR.over : m.mine ? COLOR.mine : COLOR.other;
    if (lit.has(c) && cls === 'I') return COLOR.inodesLit;
    if (lit.has(c) && cls === 'J') return COLOR.journalLit;
    return COLOR[BASE[cls]];
  }

  function draw(now) {
    frame = 0;
    if (!map || !cv.isConnected || !isCurrent()) return;
    const pitch = box.clientWidth / cols, gap = focus ? 1 : 3, s = Math.max(1, pitch - gap);
    const dpr = window.devicePixelRatio || 1, rows = Math.ceil(map.cells.length / cols);
    const w = Math.round(box.clientWidth * dpr), h = Math.round(rows * pitch * dpr);
    if (cv.width !== w || cv.height !== h) { cv.width = w; cv.height = h; cv.style.height = `${h / dpr}px`; }
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, h);
    let busy = false;
    const rect = (c) => { g.beginPath(); g.roundRect((c % cols) * pitch, Math.floor(c / cols) * pitch, s, s, focus ? 1 : 3); };
    const blink = focus && !reduce ? 0.675 + 0.325 * Math.cos((now % BLINK_MS) / BLINK_MS * 2 * Math.PI) : 1; // 1 … 0.35
    for (let c = 0; c < map.cells.length; c++) {
      const m = marks.get(c);
      g.globalAlpha = own.has(c) ? blink : 1;
      g.fillStyle = color(c);
      if (m && !reduce && now - m.at < GLOW_MS) {
        g.shadowColor = m.mine ? COLOR.mine : COLOR.other;
        g.shadowBlur = 22 * (1 - (now - m.at) / GLOW_MS);
        busy = true;
      }
      rect(c);
      g.fill();
      g.shadowBlur = 0;
      if (reading.has(c)) { // lights up like an activity LED, then fades to its colour
        const left = (reading.get(c) - now) / READ_MS;
        if (left <= 0) reading.delete(c);
        else { g.globalAlpha = Math.min(1, left); g.fillStyle = COLOR.reading; g.fill(); }
        busy = true;
      }
    }
    g.globalAlpha = 1;
    if (focus && focus.cardCell >= 0) {
      g.lineWidth = 1.5;
      g.strokeStyle = own.has(focus.cardCell) ? '#c4b5fd' : '#fff';
      rect(focus.cardCell);
      g.stroke();
    }
    if (busy || (focus && !reduce)) redraw();
  }
  const redraw = () => { frame ||= requestAnimationFrame(draw); };

  function drawGroups() {
    if (focus) return;
    const pitch = box.clientWidth / cols;
    let last = -20;
    groupsEl.innerHTML = map.groups.map((s, i) => {
      const y = Math.floor(s.firstCell / cols) * pitch;
      if (y - last < 14) return ''; // many small groups: label those with room
      last = y;
      return `<span style="top:${y}px">${groupLabel(i)}</span>`;
    }).join('');
  }

  /** Picks the grid for the current width and asks for a map with that many squares. */
  async function fit() {
    const width = box.clientWidth;
    if (!width || !isCurrent()) return;
    const nc = focus ? 48 : Math.min(MAX_COLS, Math.max(8, Math.floor(width / PITCH)));
    const n = focus ? CELLS : nc * Math.max(1, Math.round(CELLS / nc));
    if (n !== want || !map) {
      want = n;
      const m = await get(`/api/recover/diskmap?cells=${n}`);
      if (want !== n || !isCurrent()) return;
      map = m;
      lit = cellsOf(ranges, map.blocksPerCell);
      marks = new Map();
      reading.clear();
      files.forEach(mark);
    }
    cols = nc;
    drawGroups();
    redraw();
  }

  let timer = 0;
  const ro = new ResizeObserver(() => {
    if (!cv.isConnected || !isCurrent()) { ro.disconnect(); return; }
    clearTimeout(timer);
    timer = setTimeout(() => fit().catch(() => { /* the first load reported it; keep the old map */ }), map ? 120 : 0);
  });
  const ready = fit().then(() => { ro.observe(box); return map; });

  cv.addEventListener('mousemove', (e) => {
    if (!map || !cols) return;
    const pitch = box.clientWidth / cols, x = Math.floor(e.offsetX / pitch), c = Math.floor(e.offsetY / pitch) * cols + x;
    if (x >= cols || !map.cells[c]) { tip.hidden = true; return; }
    const per = map.blocksPerCell;
    const parts = own.has(c) ? [{ name: focus.name, over: over.has(c) }] : marks.get(c)?.files || [];
    tip.innerHTML = esc(cellTip(c * per, Math.min((c + 1) * per, map.totalBlocks) - 1, map.cells[c], parts));
    tip.hidden = false;
    tip.style.left = `${Math.max(0, Math.min(e.offsetX + 12, box.clientWidth - tip.offsetWidth))}px`;
    tip.style.top = `${e.offsetY + 16}px`;
  });
  cv.addEventListener('mouseleave', () => { tip.hidden = true; });

  return {
    ready,
    map: () => map,
    label: (text) => cv.setAttribute('aria-label', text),
    /** Blocks the scanner is reading: white for a moment; index cards and the journal stay lit. */
    read(list) {
      if (!list?.length) return;
      ranges.push(...list);
      if (!map) return;
      const end = performance.now() + READ_MS;
      for (const c of cellsOf(list, map.blocksPerCell)) {
        lit.add(c);
        if (!reduce) reading.set(c, end);
      }
      redraw();
    },
    /** A deleted file: { name, extents, overwritten, mine }. */
    found(f) {
      const file = { ...f, at: performance.now() };
      files.push(file);
      if (map) { mark(file); redraw(); }
    },
  };
}
