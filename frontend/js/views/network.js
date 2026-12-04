// Network: an "Other Locations"-style page that lists the Virtual Disk (MASTER_PROMPT 9.1).
import { get } from '../api.js';
import { state } from '../state.js';
import { navigate } from '../router.js';
import { esc, fmtSize } from '../util.js';

/** Draws the page. Returns false if the user went elsewhere meanwhile. */
export async function load(view, isCurrent) {
  const d = await get('/api/disk');
  if (!isCurrent()) return false;
  state.disk = d;
  state.entries = [];
  const pct = d.total ? Math.min(100, Math.round((d.used / d.total) * 100)) : 0;
  const file = String(d.image || '').split('/').pop();
  view.innerHTML = `<div class="locations">
    <h4>On This Computer</h4>
    <button type="button" class="location" id="disk-row" title="Open the Home folder of the virtual disk">
      <i class="ic ic-disk"></i>
      <span class="loc-main"><strong>Virtual Disk</strong><span class="loc-sub">${esc(file)} · ext4${d.uuid ? ` · ${esc(d.uuid)}` : ''}</span></span>
      <span class="loc-usage"><span class="usage-bar" role="meter" aria-label="Disk usage" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${pct}"><span style="width:${pct}%"></span></span>
        <span class="loc-sub">${esc(fmtSize(d.free))} free of ${esc(fmtSize(d.total))}</span></span>
      <span class="loc-path">/</span>
    </button>
  </div>`;
  view.querySelector('#disk-row').addEventListener('click', () => navigate('/'));
  return true;
}

export const handlers = {
  open: () => navigate('/'),
  itemMenu: () => {},
  backgroundMenu: () => {},
};
