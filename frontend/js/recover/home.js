// The Recover home (#recover): a box for every file type, which starts the scan,
// and a box that opens the explainer (#recover/how).
import { get } from '../api.js';
import { state } from '../state.js';
import { navigate } from '../router.js';
import { showDropdown } from '../ui/dropdown.js';
import { toastError } from '../ui/toast.js';
import { $, esc } from '../util.js';
import { HOME, TYPES, binSize } from './strings.js';
import { session, setSession, startScan } from './session.js';
import { mountExplainer } from './explainer.js';

const icon = (key) => `<img src="/icons/type-${key}.svg" alt="" draggable="false">`;

/** Draws the boxes. Returns false if the user went elsewhere meanwhile. */
export async function renderHome(view, isCurrent) {
  const [disk, sources] = await Promise.all([get('/api/disk').catch(() => null), get('/api/recover/sources').catch(() => [])]);
  if (!isCurrent()) return false;
  if (disk) state.disk = disk;
  $('.split').hidden = true;
  const file = String(disk?.image || 'web.img').split('/').pop();
  view.innerHTML = `<div class="rx-page rec-home">
    <div class="rec-head"><h2>${HOME.title}</h2><p>${HOME.sub(esc(file), disk ? binSize(disk.total) : '')}</p>
      ${sources.length ? `<div class="rec-source"><span>${HOME.source}</span><button type="button" class="dropdown-btn" id="rec-source" aria-haspopup="listbox" aria-expanded="false" aria-label="${HOME.source}: ${esc(sources[0].name)}">${esc(sources[0].name)}<i class="ic ic-chevron"></i></button></div>` : ''}</div>
    <div class="rec-types">${TYPES.map((t) => `<button type="button" class="rec-type" data-type="${t.key}">${icon(t.key)}<span>${esc(t.label)}</span></button>`).join('')}
      <button type="button" class="rec-type rec-wide" id="rec-how">${icon('how')}<span class="txt"><strong>${HOME.how}</strong><span>${HOME.howSub}</span></span></button>
      <label class="rec-type rec-wide rec-deep"><input type="checkbox" id="rx-deep"${session.deep ? ' checked' : ''}><span class="txt"><strong>${HOME.deep}</strong><span>${HOME.deepSub}</span></span></label></div>
  </div>`;
  const boxes = view.querySelectorAll('[data-type]');
  const lock = (on) => boxes.forEach((b) => { b.disabled = on; });
  boxes.forEach((b) => b.addEventListener('click', async () => {
    lock(true); // a double click must not open two scan screens
    try { await startScan({ type: b.dataset.type }); } catch (e) { toastError(e); lock(false); }
  }));
  // shortcut: one source, so the choice changes nothing; send its id with the scan when there are more
  $('#rec-source')?.addEventListener('click', (e) => showDropdown(e.currentTarget, sources.map((s, i) => ({ value: s.id, label: s.name, selected: !i }))));
  $('#rec-how').addEventListener('click', () => navigate({ kind: 'recover', type: 'how' }));
  $('#rx-deep').addEventListener('change', (e) => setSession({ deep: e.target.checked }));
  return true;
}

/** The explainer page (#recover/how). */
export function renderHow(view) {
  $('.split').hidden = true;
  view.innerHTML = `<div class="rx-page rx-home"><section class="rx-card" id="explainer" tabindex="0" aria-labelledby="hiw"></section>
    <button type="button" class="btn suggested rx-go" id="rx-choose">${HOME.choose}</button></div>`;
  mountExplainer($('#explainer'));
  $('#rx-choose').addEventListener('click', () => navigate({ kind: 'recover', type: '' }));
}
