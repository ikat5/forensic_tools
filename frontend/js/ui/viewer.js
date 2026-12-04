// The preview window: image viewer (←/→), PDF, audio/video player and the text editor.
// Opened by Enter / double-click on a file in a folder, Recent, Starred, Search, Trash or Recover.
import { rawURL } from '../api.js';
import { state } from '../state.js';
import { isDesktop, SAVE_LABEL, unsaved } from '../desktop.js';
import { download, openWith } from '../actions.js';
import { modal, choose } from './dialogs.js';
import { THUMB_EXT, STATUS, iconHTML, extOf } from './icons.js';
import { mountEditor, TEXT_EXT } from './editor.js';
import { esc, fmtSize, quoted } from '../util.js';

const AUDIO = new Set(['mp3', 'wav', 'ogg', 'flac', 'm4a']);
const VIDEO = new Set(['mp4', 'webm', 'mkv', 'mov']);

/** image | pdf | audio | video | text | none ('' for folders). */
export function kindOf(e) {
  if (!e || e.isDir) return '';
  const x = extOf(e.name);
  if (THUMB_EXT.has(x)) return 'image';
  if (x === 'pdf') return 'pdf';
  if (AUDIO.has(x)) return 'audio';
  if (VIDEO.has(x)) return 'video';
  if (TEXT_EXT.has(x)) return 'text';
  return 'none';
}

const urlOf = (e) => e.raw || rawURL(e.path, { v: e.inode });
const downloadOf = (e) => e.downloadURL || rawURL(e.path, { download: true });

const BLOB_TYPE = {
  pdf: 'application/pdf', mp3: 'audio/mpeg', wav: 'audio/wav', ogg: 'audio/ogg', flac: 'audio/flac', m4a: 'audio/mp4',
  mp4: 'video/mp4', webm: 'video/webm', mkv: 'video/x-matroska', mov: 'video/quicktime',
};

/**
 * Loads url into el. WebKitGTK plays no media from wails:// and its PDF viewer does not run
 * under the sandbox of the file's response, so the desktop gives both a Blob. The type is fixed
 * here: what is in the file can never make it a web page.
 * shortcut: the whole file is in memory while it is shown, stream it when disks get larger than 512 MB.
 */
async function setSource(el, url, e, signal) {
  if (!isDesktop) { el.src = url; return; }
  try {
    const r = await fetch(url, { signal });
    if (!r.ok) throw new Error(r.statusText);
    const blob = URL.createObjectURL(new Blob([await r.arrayBuffer()], { type: BLOB_TYPE[extOf(e.name)] }));
    if (signal.aborted) { URL.revokeObjectURL(blob); return; }
    signal.addEventListener('abort', () => URL.revokeObjectURL(blob));
    el.src = blob;
  } catch {
    if (!signal.aborted) el.dispatchEvent(new Event('error'));
  }
}

let close = null; // closes the open viewer, after asking about unsaved text

/** Closes the viewer, if one is open. Resolves to false if the user wants to stay. */
export const leaveViewer = async () => !close || close();

/** Opens entry in the viewer. ←/→ step through the images of the current view. */
export function openViewer(entry) {
  const images = state.entries.filter((x) => kindOf(x) === 'image');
  let cur = entry, editor = null, loading = new AbortController();
  const html = `<div class="viewer" aria-labelledby="vw-t">
    <header class="viewer-bar">
      <button type="button" class="icon-btn" data-step="-1" aria-label="Previous image" title="Previous (Left)"><i class="ic ic-back"></i></button>
      <button type="button" class="icon-btn" data-step="1" aria-label="Next image" title="Next (Right)"><i class="ic ic-forward"></i></button>
      <div class="viewer-title"><h3 id="vw-t"></h3><span class="viewer-sub"></span></div>
      <span class="viewer-status" role="status"></span>
      <button type="button" class="btn small suggested" data-save hidden>Save</button>
      <button type="button" class="icon-btn" data-open aria-label="Open With Default App" title="Open With Default App"${isDesktop ? '' : ' hidden'}><i class="ic ic-desktop"></i></button>
      <a class="icon-btn" data-download aria-label="${SAVE_LABEL}" title="${SAVE_LABEL}"><i class="ic ic-downloads"></i></a>
      <button type="button" class="icon-btn" data-close aria-label="Close" title="Close (Esc)"><i class="ic ic-close"></i></button>
    </header>
    <div class="viewer-body"></div>
  </div>`;
  return modal(html, (d, done) => {
    d.classList.add('viewer-dlg');
    const $ = (s) => d.querySelector(s);
    const body = $('.viewer-body'), status = $('.viewer-status'), saveBtn = $('[data-save]');
    const setStatus = (t, error = false) => { status.textContent = t; status.classList.toggle('error', error); };

    function show(e) {
      cur = e;
      editor = null;
      loading.abort();
      loading = new AbortController();
      const kind = kindOf(e);
      const i = images.indexOf(e);
      const many = kind === 'image' && images.length > 1;
      d.querySelectorAll('[data-step]').forEach((b) => { b.hidden = !many; });
      $('#vw-t').textContent = e.name;
      const st = STATUS[e.status];
      $('.viewer-sub').textContent = [many ? `${i + 1} of ${images.length}` : '', fmtSize(e.size), st ? st.label : ''].filter(Boolean).join(' · ');
      $('.viewer-sub').title = st ? st.tip : '';
      $('[data-download]').href = downloadOf(e);
      $('[data-download]').setAttribute('download', e.name);
      saveBtn.hidden = true;
      setStatus('');
      const url = urlOf(e);
      if (kind === 'image') {
        body.innerHTML = `<img class="viewer-img" alt="${esc(e.name)}" src="${esc(url)}">`;
        body.querySelector('img').addEventListener('error', () => { body.innerHTML = noPreview(e, 'This image cannot be shown. It may be damaged.'); });
      } else if (kind === 'pdf') {
        body.innerHTML = `<iframe class="viewer-pdf" title="${esc(e.name)}"></iframe>`;
        setSource(body.querySelector('iframe'), url, e, loading.signal);
      } else if (kind === 'video') {
        body.innerHTML = `<video class="viewer-media" controls autoplay></video>`;
      } else if (kind === 'audio') {
        body.innerHTML = `<div class="viewer-audio">${iconHTML(e)}<audio controls autoplay></audio></div>`;
      } else if (kind === 'text') {
        mountEditor(body, e, url, (t, err) => {
          setStatus(t, err);
          saveBtn.hidden = !editor?.dirty();
          unsaved(!!editor?.dirty());
        }).then((ed) => { if (cur === e) { editor = ed; saveBtn.hidden = !ed.dirty(); } });
      } else {
        body.innerHTML = noPreview(e, 'There is no preview for this type of file.');
      }
      const media = body.querySelector('audio, video');
      if (media) {
        media.addEventListener('error', () => setStatus('This file cannot be played. It may be damaged or use an unsupported format.', true));
        setSource(media, url, e, loading.signal);
      }
    }

    const step = (n) => {
      const i = images.indexOf(cur);
      if (i >= 0 && images.length > 1) show(images[(i + n + images.length) % images.length]);
    };

    close = async () => {
      if (editor?.dirty()) {
        const r = await choose({
          title: 'Save changes?', body: `${quoted(cur.name)} has unsaved changes. If you do not save, they are lost.`,
          buttons: [{ label: 'Cancel', value: null }, { label: 'Discard', value: 'discard', kind: 'destructive' }, { label: 'Save', value: 'save', kind: 'suggested' }],
        });
        if (!r) return false;
        if (r.value === 'save' && !(await editor.save())) return false;
      }
      loading.abort();
      close = null;
      unsaved(false);
      done(null);
      return true;
    };

    d.addEventListener('cancel', (ev) => { ev.preventDefault(); close(); }); // Esc
    d.addEventListener('keydown', (ev) => {
      if (ev.target.closest('textarea, audio, video')) return;
      if (ev.key === 'ArrowLeft') { ev.preventDefault(); step(-1); }
      if (ev.key === 'ArrowRight') { ev.preventDefault(); step(1); }
    });
    d.querySelectorAll('[data-step]').forEach((b) => b.addEventListener('click', () => step(+b.dataset.step)));
    d.addEventListener('click', (ev) => {
      if (ev.target.closest('[data-open]')) openWith(cur);
      if (isDesktop && ev.target.closest('a[download]')) { ev.preventDefault(); download([cur]); }
    });
    $('[data-close]').addEventListener('click', close);
    saveBtn.addEventListener('click', () => editor?.save().then(() => { saveBtn.hidden = !editor?.dirty(); }));
    $('[data-close]').focus();
    show(entry);
  });
}

function noPreview(e, msg) {
  return `<div class="viewer-msg">${iconHTML(e)}<strong>${esc(e.name)}</strong><span>${esc(msg)}</span>`
    + `<a class="btn" href="${esc(downloadOf(e))}" download="${esc(e.name)}">${SAVE_LABEL}</a></div>`;
}
