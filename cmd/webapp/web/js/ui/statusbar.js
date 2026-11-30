// The floating status bar at the bottom right.
import { state, selectedEntries } from '../state.js';
import { esc, fmtSize, quoted, plural } from '../util.js';

const HINT = { recover: 'Right-click › Restore, or Ctrl+C and paste into any folder' };

/** Updates the status bar: selection summary, or item count and free space. */
export function updateStatus() {
  const el = document.getElementById('status');
  if (state.route.kind !== 'files' && !state.entries.length) { el.hidden = true; return; }
  const sel = selectedEntries();
  let text;
  if (sel.length === 1) {
    const e = sel[0];
    text = e.isDir ? `${quoted(e.name)} selected` : `${quoted(e.name)} selected (${fmtSize(e.size)})`;
    if (e.statusExtra) text += ` · ${e.statusExtra}`;
  } else if (sel.length > 1) {
    const size = sel.filter((e) => !e.isDir).reduce((s, e) => s + (e.size || 0), 0);
    text = `${sel.length} items selected` + (size ? ` (${fmtSize(size)})` : '');
  } else {
    text = plural(state.entries.length, 'item', 'items');
    if (state.disk) text += `, free space ${fmtSize(state.disk.free)}`;
  }
  const hint = HINT[state.route.kind];
  el.innerHTML = `<span>${esc(text)}</span>` + (hint ? `<span class="hint">${esc(hint)}</span>` : '');
  el.hidden = false;
}
