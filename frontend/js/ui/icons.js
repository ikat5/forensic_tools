// File and folder icons, drawn by us in a Yaru-like style (no Yaru files).
import { esc, splitExt } from '../util.js';

/** Home folders that get a glyph on the folder, as in Yaru. */
const SPECIAL = {
  '/Desktop': 'desktop', '/Documents': 'documents', '/Downloads': 'downloads', '/Music': 'music',
  '/Pictures': 'pictures', '/Public': 'public', '/Templates': 'templates', '/Videos': 'videos',
};

/** Badge colours by type (MASTER_PROMPT 9.1). */
const COLOR = {
  pdf: '#d0272e', document: '#2f6fd6', sheet: '#23894a', slides: '#c4501f', archive: '#7a6337',
  audio: '#8e5bd1', video: '#1c71d8', image: '#3d6c86', other: '#5b5b66',
};
const PLAIN_TEXT = new Set(['txt', 'md', 'log']);

/** Image types the browser can show as a thumbnail (the server serves them inline). */
export const THUMB_EXT = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp']);

/** Recover status emblems (MASTER_PROMPT 9.3). Only identical is a proven recovery. */
export const STATUS = {
  identical: { mark: '✓', label: 'Identical', tip: 'Identical: its SHA-256 matches the file that was deleted.' },
  damaged: { mark: '!', label: 'Damaged', tip: 'Damaged: some of its blocks were reused by newer files, so the content differs from the deleted file.' },
  unknown: { mark: '?', label: 'Unknown', tip: 'Unknown: there is no record of this file being deleted, so its content cannot be checked.' },
};

export const extOf = (name) => splitExt(name)[1].slice(1).toLowerCase();

/** The sidebar glyph name of a special home folder, or ''. */
export const specialGlyph = (path) => SPECIAL[path] || '';

function page(ext, type) {
  const tag = esc((ext || 'file').toUpperCase().slice(0, 4));
  const color = PLAIN_TEXT.has(ext) ? COLOR.other : COLOR[type] || COLOR.other;
  const size = tag.length > 3 ? 5.2 : 6.2;
  return `<svg width="52" height="52" viewBox="0 0 48 48" aria-hidden="true">`
    + `<path d="M11 4h18l9 9v31H11z" fill="#f4f4f4"/><path d="M29 4v9h9z" fill="#cfcfcf"/>`
    + `<path d="M16 19h17M16 23h12" stroke="#b9b9b9" stroke-width="1.6"/>`
    + `<rect x="15" y="27" width="19" height="9" rx="2" fill="${color}"/>`
    + `<text x="24.5" y="33.6" text-anchor="middle" font-family="Ubuntu, sans-serif" font-size="${size}" font-weight="700" fill="#fff">${tag}</text></svg>`;
}

/**
 * The icon of an entry: an orange folder (with a glyph for home folders), a
 * real thumbnail for images (entry.thumb is its URL), or a page with a
 * coloured type badge.
 */
export function iconHTML(e) {
  const st = STATUS[e.status];
  const star = (e.starred ? '<i class="ic ic-star-filled star" aria-hidden="true"></i>' : '')
    + (st ? `<i class="status s-${e.status}" title="${esc(st.tip)}" role="img" aria-label="${st.label}">${st.mark}</i>` : '');
  if (e.isDir) {
    const g = e.src?.kind === 'fs' ? specialGlyph(e.path) : '';
    const emblem = g ? `<i class="emblem" style="--i:url(/icons/${g}.svg)"></i>` : '';
    return `<div class="icon"><img class="folder" src="/icons/folder.svg" alt="" draggable="false">${emblem}${star}</div>`;
  }
  if (e.thumb) {
    return `<div class="icon"><img class="thumb" src="${esc(e.thumb)}" alt="" loading="lazy" draggable="false" data-ext="${esc(extOf(e.name))}" data-type="${esc(e.type || 'image')}">${star}</div>`;
  }
  return `<div class="icon">${page(extOf(e.name), e.type)}${star}</div>`;
}

/** A thumbnail that cannot be decoded falls back to the type icon, as in Nautilus. */
export function setupThumbFallback() {
  document.addEventListener('error', (ev) => {
    const img = ev.target;
    if (img?.tagName === 'IMG' && img.classList.contains('thumb')) {
      img.outerHTML = page(img.dataset.ext, img.dataset.type);
    }
  }, true); // error events do not bubble
}
