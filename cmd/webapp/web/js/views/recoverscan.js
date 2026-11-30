// The Recover landing page (a disk and the file types to look for) and the scan
// screen, whose log lists the passes the engine runs with the numbers it found.
import { esc, fmtSize } from '../util.js';

/** A hard disk drawn in SVG; .busy spins the platter and moves the head. */
const HDD = `<svg class="hdd" viewBox="0 0 160 120" aria-hidden="true">
  <rect x="6" y="6" width="148" height="108" rx="12" class="case"/>
  <circle cx="14" cy="14" r="2.5" class="screw"/><circle cx="146" cy="14" r="2.5" class="screw"/>
  <circle cx="14" cy="106" r="2.5" class="screw"/><circle cx="146" cy="106" r="2.5" class="screw"/>
  <g class="platter"><circle cx="66" cy="58" r="44" class="disc"/><circle cx="66" cy="58" r="34" class="groove"/>
    <circle cx="66" cy="58" r="24" class="groove"/><path d="M66 14a44 44 0 0 1 38 22" class="sheen"/><circle cx="66" cy="58" r="8" class="hub"/></g>
  <g class="arm"><circle cx="128" cy="92" r="7" class="pivot"/><path d="M128 92L84 40" class="beam"/><rect x="80" y="35" width="8" height="5" rx="1.5" class="head"/></g>
  <circle cx="140" cy="106" r="3" class="led"/>
</svg>`;

const svg = (d, n = 28) => `<svg width="${n}" height="${n}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${d}"/></svg>`;

/** The landing page: pick a type to scan for. types: [{ key, label, d }]. */
export function renderLanding(view, { types, deep, disk, onPick, onDeep }) {
  const file = String(disk?.image || 'web.img').split('/').pop();
  view.innerHTML = `<div class="rec-home">${HDD}
    <h2>Recover Deleted Files</h2>
    <p>Choose what to look for. The scan reads <strong>${esc(file)}</strong>${disk ? ` (${esc(fmtSize(disk.total))}, ext4)` : ''} block by block and never writes to it.</p>
    <div class="rec-types" role="list">${types.map((t) => `<button type="button" class="rec-type" role="listitem" data-type="${t.key}">${svg(t.d)}<span>${esc(t.label)}</span></button>`).join('')}</div>
    <label class="check rec-deep"><input type="checkbox" id="rec-deep"${deep ? ' checked' : ''}> Deep Scan: also carve free space by file signature (slower; carved files have no names)</label>
  </div>`;
  view.querySelector('.rec-types').addEventListener('click', (e) => {
    const b = e.target.closest('[data-type]');
    if (b) onPick(b.dataset.type);
  });
  view.querySelector('#rec-deep').addEventListener('change', (e) => onDeep(e.target.checked));
  view.querySelector('.rec-type')?.focus({ preventScroll: true });
}

const pause = (ms) => new Promise((r) => setTimeout(r, ms));
const count = (items, f) => items.filter(f).length;

/** The log lines, filled in with what the scan returned. */
function steps(t, res, disk) {
  const fs = res.fs || {}, it = res.items, n = it.length;
  const by = (m) => count(it, (x) => x.method === m);
  const st = (s) => count(it, (x) => x.status === s);
  const file = String(disk?.image || 'web.img').split('/').pop();
  return [
    [`Opening ${file} read-only`, disk ? `${fmtSize(disk.total)} · ext4` : 'ext4'],
    ['Reading the superblock and group descriptors', `${fs.blocks?.toLocaleString()} blocks of ${(fs.blockSize || 0) / 1024} KiB · ${fs.groups} block groups`],
    ['Scanning the inode table for deleted inodes', `${fs.inodes?.toLocaleString()} inodes of ${fs.inodeSize} bytes · looking for dtime set and 0 links`],
    ['Following the extent trees of deleted inodes', `${by('inode')} ${t.words} rebuilt from intact extents`],
    [`Reading the jbd2 journal (inode ${fs.journalInode}) for older inode-table copies`, `${by('journal')} ${t.words} found in the journal`],
    ['Matching names: deletion log and directory-entry slack', `${count(it, (x) => x.nameSource !== 'generated')} of ${n} named`],
    res.deep ? ['Carving free blocks by file signature', `${by('carve')} carved (no names or dates)`]
      : ['Signature carving', 'skipped: Deep Scan is off'],
    ['Verifying each SHA-256 against the deletion log', `${st('identical')} identical · ${st('damaged')} damaged · ${st('unknown')} unknown`],
  ];
}

/**
 * The scan screen: the disk works while the log lines appear one by one. The
 * first line waits for the scan itself, so every number shown is real.
 * Resolves the scan result, or null when the user left (isCurrent() false).
 */
export async function runScan(view, { type, scan, disk, isCurrent }) {
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
  let fast = reduce;
  view.innerHTML = `<div class="rec-scan">${HDD.replace('class="hdd"', 'class="hdd busy"')}
    <h2>Searching for deleted ${esc(type.words)}…</h2>
    <div class="scan-bar" role="progressbar" aria-label="Scan progress" aria-valuemin="0" aria-valuemax="100" aria-valuenow="0"><span></span></div>
    <ol class="scan-log" aria-live="polite"></ol>
    <button type="button" class="btn small" id="scan-skip">Skip</button>
  </div>`;
  const log = view.querySelector('.scan-log'), bar = view.querySelector('.scan-bar');
  view.querySelector('#scan-skip').addEventListener('click', () => { fast = true; });
  const line = (text) => {
    const li = document.createElement('li');
    li.className = 'run';
    li.innerHTML = `<span class="mark"></span><span class="what">${esc(text)}</span><span class="detail"></span>`;
    log.append(li);
    return li;
  };
  const progress = (f) => {
    bar.firstElementChild.style.width = `${Math.round(f * 100)}%`;
    bar.setAttribute('aria-valuenow', String(Math.round(f * 100)));
  };

  const first = line('Opening the disk image read-only');
  let res;
  try {
    [res] = await Promise.all([scan, pause(fast ? 0 : 450)]);
  } catch (e) {
    first.className = 'fail';
    first.querySelector('.detail').textContent = e.message;
    throw e;
  }
  if (!isCurrent()) return null;
  const all = steps(type, res, disk);
  first.querySelector('.what').textContent = all[0][0];
  for (let i = 0; i < all.length; i++) {
    const li = i ? line(all[i][0]) : first;
    if (!fast) await pause(i ? 380 : 0);
    if (!isCurrent()) return null;
    li.className = all[i][1].startsWith('skipped') ? 'skip' : 'done';
    li.querySelector('.detail').textContent = all[i][1];
    progress((i + 1) / all.length);
  }
  const n = res.items.length;
  const sum = line(`Found ${n} ${n === 1 ? type.words.replace(/s$/, '') : type.words}`);
  sum.className = 'done total';
  sum.querySelector('.detail').textContent = `engine time ${res.tookMs} ms`
    + (res.cached ? ' · disk unchanged since the last scan, so its results were reused' : '');
  view.querySelector('#scan-skip').hidden = true;
  view.querySelector('.hdd').classList.remove('busy');
  if (!fast) await pause(900);
  return isCurrent() ? res : null;
}
