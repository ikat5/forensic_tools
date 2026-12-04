// The desktop app, as opposed to a browser tab on the developer web server:
// its page comes from inside the program (wails://), not from a port.
export const isDesktop = location.protocol === 'wails:';

/** The Wails runtime (Window, Events, Application), or null in a browser. */
export const wails = isDesktop ? await import('/wails/runtime.js') : null;

/** { creating, sizeMB, dir, wayland, ui }: what the program knows before the first view; null in a browser. */
export const startup = isDesktop ? await (await fetch('/api/desktop/startup')).json() : null;

/** Stores a preference in settings.json. */
export function saveSetting(key, value) {
  startup.ui[key] = value;
  fetch('/api/desktop/settings/' + encodeURIComponent(key), { method: 'PUT', body: JSON.stringify(value) }).catch(() => {}); // not saved
}
