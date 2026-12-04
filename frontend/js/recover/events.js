// Where the live scan gets its events from: Server-Sent Events in a browser, a Wails stream in the desktop app.
// Both send the same events from the start of the scan.
import { enc, post } from '../api.js';
import { isDesktop, wails } from '../desktop.js';
import { SCAN, ofType } from './strings.js';

const EVENTS = ['stage', 'progress', 'found', 'verify', 'done', 'error'];
const last = (name) => name === 'done' || name === 'error';

/**
 * Calls onEvent({ name, …data }) for each event of scan id, and onLost if the connection ends before the scan.
 * Returns { close }.
 */
export function scanEvents(id, onEvent, onLost) {
  if (wails) {
    const s = wails.JSONStream('scan');
    let open = true;
    const close = () => { open = false; s.close(); };
    s.onopen = () => s.send({ id });
    s.onmessage = (e) => {
      if (!open) return;
      if (last(e.data.name)) close();
      onEvent({ ...e.data.data, name: e.data.name });
    };
    s.onclose = () => { if (open) { open = false; onLost(); } };
    return { close };
  }
  const es = new EventSource(`/api/recover/scan/${enc(id)}/events`);
  for (const name of EVENTS) {
    es.addEventListener(name, (e) => {
      if (e.data === undefined) { // the connection, not the scan; the browser retries unless the server refused
        if (es.readyState === EventSource.CLOSED) onLost();
        return;
      }
      if (last(name)) es.close();
      onEvent({ ...JSON.parse(e.data), name });
    });
  }
  return es;
}

/** Desktop: tells a user who looks at another window how the scan ended. events are all its events, t the type it looked for, isMine(found) whether the page counts a file. */
export function notifyDone(events, t, isMine) {
  if (!isDesktop) return;
  const lost = events.filter((e) => e.name === 'found' && isMine(e.found)).map((e) => e.found.sha256);
  const by = {};
  for (const e of events) {
    if (e.name === 'verify' && lost.includes(e.verify.sha256)) by[e.verify.status] = (by[e.verify.status] || 0) + 1;
  }
  const title = `Scan finished: ${lost.length ? ofType(lost.length, t) : `no ${t.words}`} found`;
  post('/api/desktop/notify', { title, body: SCAN.split(by) }).catch(() => { /* a notification is never needed */ });
}
