// The operations pie button in the headerbar, shown during long uploads and pastes.
import { showMenuAt } from './contextmenu.js';

const ops = new Set();
const btn = () => document.getElementById('ops-btn');

function pie(frac, size = 20) {
  const c = 2 * Math.PI * 7;
  const on = Math.max(0, Math.min(1, frac)) * c;
  return `<svg class="pie" width="${size}" height="${size}" viewBox="0 0 18 18" aria-hidden="true">`
    + `<circle cx="9" cy="9" r="7" fill="none" stroke="#ffffff26" stroke-width="3"/>`
    + `<circle cx="9" cy="9" r="7" fill="none" stroke="#E95420" stroke-width="3" stroke-dasharray="${on} ${c}" transform="rotate(-90 9 9)"/></svg>`;
}

function render() {
  const b = btn();
  if (!ops.size) { b.hidden = true; return; }
  const total = [...ops].reduce((s, o) => s + o.frac, 0) / ops.size;
  b.hidden = false;
  b.innerHTML = pie(total);
  b.title = [...ops].map((o) => o.title).join('\n');
}

/** Shows the operations popover with per-operation progress. */
export function showOps() {
  if (!ops.size) return;
  const items = [...ops].map((o) => ({ label: `${o.title}${o.detail ? ' — ' + o.detail : ''}`, disabled: true }));
  showMenuAt(btn(), items);
}

/** Starts an operation; call update(frac 0..1, detail) and end(). */
export function startOp(title) {
  const op = { title, detail: '', frac: 0 };
  ops.add(op);
  render();
  return {
    update(frac, detail = '') { op.frac = frac; op.detail = detail; render(); },
    end() { ops.delete(op); render(); },
  };
}
