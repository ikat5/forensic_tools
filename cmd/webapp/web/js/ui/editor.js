// The text editor inside the viewer (MASTER_PROMPT 7: PUT /api/fs/content ≤ 2 MB, Ctrl+S saves).
import { putText } from '../api.js';
import { emit } from '../state.js';
import { esc, fmtSize } from '../util.js';

/** Text files the editor opens. */
export const TEXT_EXT = new Set(['txt', 'md', 'csv', 'log', 'json', 'xml', 'yml', 'yaml', 'toml', 'ini', 'conf', 'cfg',
  'sh', 'py', 'go', 'js', 'css', 'html', 'c', 'h', 'cpp', 'rs', 'java', 'sql']);
export const MAX_TEXT = 2 << 20;

/**
 * Fills body with an editor for e and returns { dirty(), save() }.
 * Only live files are editable; trashed and recovered files open read-only.
 * setStatus(text, error) writes into the viewer's header.
 */
export async function mountEditor(body, e, url, setStatus) {
  const editable = e.src?.kind === 'fs' && e.size <= MAX_TEXT;
  body.innerHTML = '<div class="viewer-msg">Loading…</div>';
  let text;
  try {
    const r = await fetch(url);
    if (!r.ok) throw new Error(`Could not open ${e.name} (${r.status})`);
    text = await r.text();
  } catch (ex) {
    body.innerHTML = `<div class="viewer-msg">${esc(ex.message)}</div>`;
    return { dirty: () => false, save: async () => true };
  }
  body.innerHTML = '<textarea class="editor" spellcheck="false" aria-label="Text"></textarea>';
  const ta = body.querySelector('textarea');
  ta.value = text;
  ta.readOnly = !editable;
  let saved = text;
  const why = e.src?.kind !== 'fs' ? 'Read-only: restore the file to edit it' : `Read-only: larger than ${fmtSize(MAX_TEXT)}`;
  const show = () => setStatus(!editable ? why : ta.value !== saved ? 'Modified · Ctrl+S to save' : '');
  ta.addEventListener('input', show);
  show();
  ta.focus();
  ta.setSelectionRange(0, 0);

  async function save() {
    if (!editable || ta.value === saved) return true;
    const v = ta.value;
    setStatus('Saving…');
    try {
      await putText(e.path, v);
      saved = v;
      setStatus('Saved');
      emit('refresh'); // the file has a new inode, size and time now
      return true;
    } catch (ex) {
      setStatus(ex.message, true);
      return false;
    }
  }
  ta.addEventListener('keydown', (ev) => {
    if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 's') { ev.preventDefault(); save(); }
  });
  return { dirty: () => editable && ta.value !== saved, save };
}
