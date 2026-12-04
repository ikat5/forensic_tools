// GTK-style popover menus: right-click menus, the ⋮ and ≡ menus, the Alt-drop menu.
// Items: { label, key, action, disabled, danger, checked, submenu: [...] } or { sep: true }.

let open = []; // the open menu and its submenus

/** True while a menu is open (keyboard shortcuts then belong to the menu). */
export const menuOpen = () => open.length > 0;

/** Closes every open menu. */
export function closeMenu() {
  const was = open;
  open = [];
  was.forEach((m) => { m.el.remove(); m.onClose?.(); });
  document.removeEventListener('pointerdown', outside, true);
  window.removeEventListener('blur', closeMenu);
  window.removeEventListener('resize', closeMenu);
}

function outside(e) {
  if (!open.some((m) => m.el.contains(e.target))) closeMenu();
}

function build(items, level) {
  const el = document.createElement('div');
  el.className = 'menu';
  el.setAttribute('role', 'menu');
  for (const it of items) {
    if (!it || it.hidden) continue;
    if (it.sep) {
      if (el.lastElementChild && !el.lastElementChild.classList.contains('sep')) {
        el.append(Object.assign(document.createElement('div'), { className: 'sep' }));
      }
      continue;
    }
    const b = document.createElement('button');
    b.type = 'button';
    b.setAttribute('role', it.checked === undefined ? 'menuitem' : 'menuitemcheckbox');
    if (it.checked !== undefined) b.setAttribute('aria-checked', String(!!it.checked));
    b.disabled = !!it.disabled;
    if (it.danger) b.className = 'danger';
    const label = document.createElement('span');
    label.textContent = (it.checked ? '✓ ' : '') + it.label;
    const key = document.createElement('span');
    key.className = 'key';
    key.textContent = it.submenu ? '›' : it.key || '';
    b.append(label, key);
    if (it.submenu) {
      const show = () => {
        while (open.length > level + 1) open.pop().el.remove();
        const r = b.getBoundingClientRect();
        place(build(it.submenu, level + 1), r.right - 4, r.top - 7, level + 1, null, r.left);
      };
      b.addEventListener('click', show);
      b.addEventListener('mouseenter', show);
    } else {
      b.addEventListener('mouseenter', () => { while (open.length > level + 1) open.pop().el.remove(); });
      b.addEventListener('click', () => { closeMenu(); it.action?.(); });
    }
    el.append(b);
  }
  if (el.lastElementChild?.classList.contains('sep')) el.lastElementChild.remove();
  el.addEventListener('keydown', (e) => keys(e, el, level));
  el.addEventListener('contextmenu', (e) => e.preventDefault());
  return el;
}

function place(el, x, y, level, onClose, flipX) {
  document.body.append(el);
  const w = el.offsetWidth, h = el.offsetHeight;
  const vw = window.innerWidth, vh = window.innerHeight;
  let left = x, top = y;
  if (left + w > vw - 8) left = flipX !== undefined ? flipX - w + 4 : vw - w - 8;
  if (top + h > vh - 8) top = Math.max(8, vh - h - 8);
  el.style.left = Math.max(8, left) + 'px';
  el.style.top = Math.max(8, top) + 'px';
  open[level] = { el, onClose };
  el.querySelector('button:not(:disabled)')?.focus({ preventScroll: true });
}

function keys(e, el, level) {
  const buttons = [...el.querySelectorAll('button:not(:disabled)')];
  const i = buttons.indexOf(document.activeElement);
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    const n = buttons.length;
    buttons[(i + (e.key === 'ArrowDown' ? 1 : n - 1)) % n]?.focus();
  } else if (e.key === 'ArrowRight' && document.activeElement?.lastElementChild?.textContent === '›') {
    e.preventDefault();
    document.activeElement.click();
  } else if (e.key === 'ArrowLeft' && level > 0) {
    e.preventDefault();
    open.pop().el.remove();
    open[level - 1]?.el.querySelector('button')?.focus();
  } else if (e.key === 'Escape') {
    e.preventDefault();
    e.stopPropagation();
    closeMenu();
  }
  e.stopPropagation(); // keys in a menu never reach the file view
}

/** Opens a menu at viewport point (x, y). */
export function showMenu(x, y, items, { onClose } = {}) {
  closeMenu();
  place(build(items, 0), x, y, 0, onClose);
  document.addEventListener('pointerdown', outside, true);
  window.addEventListener('blur', closeMenu);
  window.addEventListener('resize', closeMenu);
}

/** Opens a menu below a button. */
export function showMenuAt(button, items, opts) {
  const r = button.getBoundingClientRect();
  showMenu(r.left, r.bottom + 4, items, opts);
}
