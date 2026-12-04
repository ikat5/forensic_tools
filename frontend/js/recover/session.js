// The scan this tab works with: its id, the highlighted file type and the Deep
// Scan choice. Kept in sessionStorage so a reload finds the same scan.
import { post } from '../api.js';
import { navigate } from '../router.js';

const KEY = 'files.recover';
export const session = { scanId: '', type: 'image', deep: false };
try { Object.assign(session, JSON.parse(sessionStorage.getItem(KEY) || '{}')); } catch { /* memory only */ }

export function setSession(patch) {
  Object.assign(session, patch);
  try { sessionStorage.setItem(KEY, JSON.stringify(session)); } catch { /* memory only */ }
}

/** Starts a scan (or gets the finished one of this disk state) and opens the live scan screen. Throws ApiError. */
export async function startScan(patch = {}) {
  const { type, deep } = { ...session, ...patch };
  const r = await post('/api/recover/scan', { type, deep });
  setSession({ type, deep, scanId: r.scanId });
  navigate({ kind: 'recover', type: '', scan: r.scanId });
}
