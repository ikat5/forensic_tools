// A GTK-style dropdown: a popover list under a button (the Recover file-type chooser).
import { esc } from '../util.js';

let current = null; // { el, close }

/** True while a dropdown list is open (the file view then ignores keys). */
export const dropdownOpen = () => !!current;

/**
 * Opens a list under button. options: [{ value, label, icon (HTML), count, selected }].
 * Resolves the chosen value, or null when closed without a choice.
 */
export function showDropdown(button, options) {
  current?.close(null);
  return new Promise((resolve) => {
    const el = document.createElement('div');
    el.className = 'dropdown';
    el.setAttribute('role', 'listbox');
    el.setAttribute('aria-label', button.getAttribute('aria-label') || 'Choose');
    el.innerHTML = options.map((o, i) => `<button type="button" role="option" data-i="${i}" aria-selected="${!!o.selected}">`
      + `${o.icon || ''}<span class="lbl">${esc(o.label)}</span><span class="n">${o.count ?? ''}</span><i class="ic ic-check"></i></button>`).join('');
    document.body.append(el);
    const r = button.getBoundingClientRect();
    el.style.left = Math.max(8, Math.min(r.left, window.innerWidth - el.offsetWidth - 8)) + 'px';
    el.style.top = Math.max(8, Math.min(r.bottom + 6, window.innerHeight - el.offsetHeight - 8)) + 'px';
    button.setAttribute('aria-expanded', 'true');

    const outside = (e) => { if (!el.contains(e.target) && !button.contains(e.target)) close(null); };
    const onResize = () => close(null);
    const close = (v) => {
      if (current?.el !== el) return;
      current = null;
      el.remove();
      button.setAttribute('aria-expanded', 'false');
      document.removeEventListener('pointerdown', outside, true);
      window.removeEventListener('resize', onResize);
      if (button.isConnected) button.focus({ preventScroll: true });
      resolve(v);
    };
    current = { el, close };

    el.addEventListener('click', (e) => {
      const b = e.target.closest('button');
      if (b) close(options[+b.dataset.i].value);
    });
    el.addEventListener('keydown', (e) => {
      const bs = [...el.querySelectorAll('button')];
      const i = bs.indexOf(document.activeElement);
      const go = (j) => { e.preventDefault(); bs[(j + bs.length) % bs.length].focus(); };
      if (e.key === 'ArrowDown') go(i + 1);
      else if (e.key === 'ArrowUp') go(i - 1);
      else if (e.key === 'Home') go(0);
      else if (e.key === 'End') go(bs.length - 1);
      else if (e.key === 'Escape' || e.key === 'Tab') { e.preventDefault(); close(null); }
      e.stopPropagation(); // keys in the list never reach the file view
    });
    document.addEventListener('pointerdown', outside, true);
    window.addEventListener('resize', onResize);
    (el.querySelector('[aria-selected="true"]') || el.querySelector('button'))?.focus({ preventScroll: true });
  });
}

/** Closes an open dropdown (on navigation). */
export const closeDropdown = () => current?.close(null);
