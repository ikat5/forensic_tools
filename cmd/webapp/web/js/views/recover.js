// The Recover view: #recover is the home with the file types, #recover/how the
// explainer, #recover/scan/<id> the live scan, #recover/<type> the results. The screens are in js/recover/.
import { state } from '../state.js';
import { navigate } from '../router.js';
import { $ } from '../util.js';
import { HOME, typeInfo } from '../recover/strings.js';
import { renderHome, renderHow } from '../recover/home.js';
import { renderScan } from '../recover/scan.js';
import { renderResults, resultHandlers, showEvidence } from '../recover/results.js';

/** Buttons in the headerbar: [{ id, label, action }]; "How it works" is always the last one. */
function headerButtons(list) {
  const el = $('#recover-actions');
  const all = [...list, { id: 'how-btn', label: HOME.how, action: () => navigate({ kind: 'recover', type: 'how' }) }];
  el.innerHTML = all.map((b) => `<button type="button" class="btn small" id="${b.id}">${b.label}</button>`).join('');
  all.forEach((b) => $('#' + b.id).addEventListener('click', b.action));
  el.hidden = false;
}

/** Loads the screen of the route. Returns false if the user went elsewhere meanwhile. */
export async function load(view, isCurrent, route) {
  $('#search-btn').hidden = true;
  if (typeInfo(route.type)) {
    headerButtons([]);
    return renderResults(view, isCurrent, route.type);
  }
  if (route.type && route.type !== 'how') { navigate({ kind: 'recover', type: '' }, { replace: true }); return false; }
  state.entries = [];
  if (route.scan) renderScan(view, isCurrent, route.scan, headerButtons);
  else if (route.type) renderHow(view);
  else return renderHome(view, isCurrent);
  return true;
}

/** Mouse and keyboard act on the results only. */
const onResults = (fn) => (...a) => (typeInfo(state.route.type) ? fn(...a) : undefined);
export const handlers = Object.fromEntries(Object.entries(resultHandlers).map(([k, fn]) => [k, onResults(fn)]));
export const onSelection = onResults(showEvidence);
