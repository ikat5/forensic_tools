// Toasts: bottom centre, one at a time (like libadwaita), 5 s.

const host = () => document.getElementById('toasts');

/**
 * Shows a toast. `action` adds a button (e.g. "Undo") that runs `onAction`.
 * Returns { close }.
 */
export function toast(msg, { action, onAction, error = false, timeout = 5000 } = {}) {
  const el = document.createElement('div');
  el.className = 'toast' + (error ? ' error' : '');
  el.setAttribute('role', error ? 'alert' : 'status');
  const text = document.createElement('span');
  text.className = 't-msg';
  text.textContent = msg;
  el.append(text);
  let timer;
  const close = () => { clearTimeout(timer); el.remove(); };
  if (action) {
    const b = document.createElement('button');
    b.type = 'button';
    b.textContent = action;
    b.addEventListener('click', () => { close(); onAction?.(); });
    el.append(b);
  }
  const x = document.createElement('button');
  x.type = 'button';
  x.className = 'x';
  x.setAttribute('aria-label', 'Close');
  x.innerHTML = '<i class="ic ic-close"></i>';
  x.addEventListener('click', close);
  el.append(x);
  host().replaceChildren(el);
  timer = setTimeout(close, timeout);
  el.addEventListener('mouseenter', () => clearTimeout(timer));
  el.addEventListener('mouseleave', () => { timer = setTimeout(close, 2500); });
  return { close };
}

/** Shows an error (an ApiError or anything else) in red. */
export const toastError = (e) => toast(e?.message || String(e), { error: true, timeout: 8000 });
