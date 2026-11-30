// The preview window: image viewer (←/→), PDF, audio/video player and the text editor.
// Opened by Enter / double-click on a file in a folder, Recent, Starred, Search, Trash or Recover.
import { rawURL } from '../api.js';
import { state } from '../state.js';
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

/** Opens entry in the viewer. ←/→ step through the images of the current view. */
export function openViewer(entry) {
  const images = state.entries.filter((x) => kindOf(x) === 'image');
  let cur = entry, editor = null;
  const html = `<div class="viewer" aria-labelledby="vw-t">
    <header class="viewer-bar">
      <button type="button" class="icon-btn" data-step="-1" aria-label="Previous image" title="Previous (Left)"><i class="ic ic-back"></i></button>
      <button type="button" class="icon-btn" data-step="1" aria-label="Next image" title="Next (Right)"><i class="ic ic-forward"></i></button>
      <div class="viewer-title"><h3 id="vw-t"></h3><span class="viewer-sub"></span></div>
      <span class="viewer-status" role="status"></span>
      <button type="button" class="btn small suggested" data-save hidden>Save</button>
      <a class="icon-btn" data-download aria-label="Download" title="Download"><i class="ic ic-downloads"></i></a>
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
        body.innerHTML = `<iframe class="viewer-pdf" title="${esc(e.name)}" src="${esc(url)}"></iframe>`;
      } else if (kind === 'video') {
        body.innerHTML = `<video class="viewer-media" controls autoplay src="${esc(url)}"></video>`;
      } else if (kind === 'audio') {
        body.innerHTML = `<div class="viewer-audio">${iconHTML(e)}<audio controls autoplay src="${esc(url)}"></audio></div>`;
      } else if (kind === 'text') {
        mountEditor(body, e, url, (t, err) => {
          setStatus(t, err);
          saveBtn.hidden = !editor?.dirty();
        }).then((ed) => { if (cur === e) { editor = ed; saveBtn.hidden = !ed.dirty(); } });
      } else {
        body.innerHTML = noPreview(e, 'There is no preview for this type of file.');
      }
      body.querySelector('audio, video')?.addEventListener('error', () => setStatus('This file cannot be played. It may be damaged or use an unsupported format.', true));
    }

    const step = (n) => {
      const i = images.indexOf(cur);
      if (i >= 0 && images.length > 1) show(images[(i + n + images.length) % images.length]);
    };

    async function close() {
      if (editor?.dirty()) {
        const r = await choose({
          title: 'Save changes?', body: `${quoted(cur.name)} has unsaved changes. If you do not save, they are lost.`,
          buttons: [{ label: 'Cancel', value: null }, { label: 'Discard', value: 'discard', kind: 'destructive' }, { label: 'Save', value: 'save', kind: 'suggested' }],
        });
        if (!r) return;
        if (r.value === 'save' && !(await editor.save())) return;
      }
      done(null);
    }

    d.addEventListener('cancel', (ev) => { ev.preventDefault(); close(); }); // Esc
    d.addEventListener('keydown', (ev) => {
      if (ev.target.closest('textarea, audio, video')) return;
      if (ev.key === 'ArrowLeft') { ev.preventDefault(); step(-1); }
      if (ev.key === 'ArrowRight') { ev.preventDefault(); step(1); }
    });
    d.querySelectorAll('[data-step]').forEach((b) => b.addEventListener('click', () => step(+b.dataset.step)));
    $('[data-close]').addEventListener('click', close);
    saveBtn.addEventListener('click', () => editor?.save().then(() => { saveBtn.hidden = !editor?.dirty(); }));
    $('[data-close]').focus();
    show(entry);
  });
}

function noPreview(e, msg) {
  return `<div class="viewer-msg">${iconHTML(e)}<strong>${esc(e.name)}</strong><span>${esc(msg)}</span>`
    + `<a class="btn" href="${esc(downloadOf(e))}" download="${esc(e.name)}">Download</a></div>`;
}
