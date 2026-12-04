// The live scan (#recover/scan/<id>): the stages, the disk map, the files found
// so far and the technical log, driven only by the recorded events of the scan.
import { get, post, enc } from '../api.js';
import { navigate } from '../router.js';
import { store } from '../state.js';
import { THUMB_EXT, extOf, STATUS } from '../ui/icons.js';
import { $, esc } from '../util.js';
import { SCAN, STAGES, LEGEND, RESULTS, typeInfo, num } from './strings.js';
import { session, setSession, startScan } from './session.js';
import { createDiskMap, COLOR } from './diskmap.js';
import { createPlayer } from './player.js';

const EVENTS = ['stage', 'progress', 'found', 'verify', 'done', 'error'];
const MAX_TILES = 200; // the strip is for watching; the results page shows every file

/** Draws the screen and plays the scan id. setHeader(buttons) fills the headerbar. */
export function renderScan(view, isCurrent, id, setHeader) {
  if (session.scanId !== id) setSession({ scanId: id }); // opened from a link or with Forward
  const t = typeInfo(session.type) || typeInfo('all');
  const stages = STAGES.filter((s) => s.key !== 'carve' || session.deep);
  const weight = (s) => (session.deep ? s.deepWeight : s.weight);
  for (const s of ['#infobar', '#note', '#legend', '.split']) $(s).hidden = true;
  view.innerHTML = `<div class="rx-page rx-scan">
    <header class="s-top"><div class="s-say"><h1 id="s-head">${esc(SCAN.headline(t))}</h1><p id="s-now" aria-live="polite"></p></div>
      <strong id="s-pct">0%</strong><div class="s-actions" id="s-done" hidden></div></header>
    <div class="s-stages" role="progressbar" aria-label="Scan progress" aria-valuemin="0" aria-valuemax="100" aria-valuenow="0">
      ${stages.map((s) => `<div class="st-${s.key}"><i><b></b></i><span>${s.title}</span></div>`).join('')}</div>
    <section aria-label="${SCAN.map}"><div class="s-line"><span id="s-facts">&nbsp;</span><span id="s-square"></span></div>
      <div id="s-map"></div>
      <div class="s-legend">${LEGEND(t).map(([k, w]) => `<span data-k="${k}"${k === 'other' || k === 'over' ? ' hidden' : ''}><i style="background:${COLOR[k]}"></i>${esc(w)}</span>`).join('')}</div></section>
    <section aria-label="${SCAN.list}"><div class="s-line"><h2 id="s-what"><span id="s-files">0</span> ${esc(SCAN.found(t))}</h2>
      <span><b id="s-cards">0</b> ${SCAN.cards}, <b id="s-blocks">0</b> ${SCAN.blocks}</span></div>
      <ul class="s-list"><li class="none">${SCAN.none}</li></ul><p class="s-more" hidden></p></section>
    <details class="rx-tech"><summary>${SCAN.log}</summary><ol class="s-log"></ol></details></div>`;

  const showExisting = store.get('showExisting') === true;
  const list = $('.s-list'), log = $('.s-log'), tiles = new Map(), by = { identical: 0, damaged: 0, unknown: 0 };
  const steps = [...$('.s-stages').children];
  let cur = 0, blocks = 0, files = 0, hidden = 0, results = null, es = null, map = null, took = 0, failed = false, seen = null;

  function paintStages(i) {
    cur = i;
    steps.forEach((el, j) => {
      el.classList.toggle('done', j < i);
      el.classList.toggle('on', j === i);
      el.querySelector('b').style.width = j < i ? '100%' : '0';
    });
    if (i < stages.length) $('#s-now').textContent = stages[i].now({ image: map?.map()?.image || 'the disk', words: t.words });
  }
  function percent(part) { // part: how far the current stage is, 0…1
    const v = Math.round(stages.reduce((s, x, j) => s + (j < cur ? weight(x) : j === cur ? weight(x) * part : 0), 0));
    $('#s-pct').textContent = `${v}%`;
    $('.s-stages').setAttribute('aria-valuenow', String(v));
    if (steps[cur]) steps[cur].querySelector('b').style.width = `${part * 100}%`;
  }
  const mapLabel = () => map.label(SCAN.mapLabel(map.map().image, files, t));
  const legend = (k) => { view.querySelector(`.s-legend [data-k="${k}"]`)?.removeAttribute('hidden'); };

  const picture = (f, it) => (it && THUMB_EXT.has(extOf(it.name))
    ? `<img class="print" src="/api/recover/${enc(id)}/${enc(it.id)}/raw" alt="" draggable="false" data-type="${esc(f.type)}">`
    : `<img src="/icons/type-${esc(f.type)}.svg" alt="" draggable="false">`);

  list.addEventListener('error', (e) => { // a damaged image that cannot be drawn shows its type
    if (!e.target.classList.contains('print')) return;
    e.target.className = '';
    e.target.src = `/icons/type-${e.target.dataset.type}.svg`;
  }, true);

  function addTile(f) {
    if (!files) list.innerHTML = '';
    const li = document.createElement('li');
    li.title = `${f.name}: ${SCAN.meta(f)}`;
    li.innerHTML = `<span class="pic">${picture(f, results?.get(f.sha256))}</span><span class="name">${esc(f.name)}</span>`
      + `<span class="meta">${esc(SCAN.pieces(f))}</span><b class="state">${SCAN.checking}</b>`;
    list.prepend(li);
    if (list.children.length > MAX_TILES) list.lastElementChild.remove();
    tiles.set(f.sha256, { li, f });
  }

  /** The scan itself is over: its files can be shown, also in tiles that are already there. */
  async function loadThumbs() {
    const r = await get(`/api/recover/scan/${enc(id)}/results?type=all&showExisting=1`).catch(() => null);
    if (!r) return;
    results = new Map(r.items.map((it) => [it.sha256, it]));
    for (const [sha, { li, f }] of tiles) li.querySelector('.pic').innerHTML = picture(f, results.get(sha));
  }

  function apply(ev) {
    if (ev.message) {
      const li = document.createElement('li');
      li.textContent = ev.message;
      log.append(li);
    }
    if (ev.name === 'stage') {
      const i = stages.findIndex((s) => s.key === ev.stage);
      if (i >= 0) { paintStages(i); percent(0); }
    } else if (ev.name === 'progress') {
      map.read(ev.blocks);
      for (const [a, n] of ev.blocks || []) for (let b = a; b < a + n; b++) if (!seen[b]) { seen[b] = 1; blocks++; } // passes overlap: count each block once
      $('#s-blocks').textContent = num(blocks);
      if (ev.stage === 'inodes') $('#s-cards').textContent = num(ev.done);
      if (ev.total) percent(Math.min(1, ev.done / ev.total));
    } else if (ev.name === 'found') {
      const f = ev.found, wanted = t.key === 'all' || f.type === t.key;
      const mine = wanted && (showExisting || !f.hidden);
      // carving also finds files that still exist; those are not deleted files on the map
      if (!(f.hidden && f.foundIn === 'carving')) {
        map.found({ name: f.name, extents: f.extents, overwritten: f.overwritten, mine });
        if (!mine) legend('other');
        if (f.overwritten.length) legend('over');
      }
      if (wanted && !mine) hidden++;
      if (!mine) return;
      addTile(f);
      files++;
      $('#s-files').textContent = num(files);
      mapLabel();
    } else if (ev.name === 'verify') {
      const tile = tiles.get(ev.verify.sha256), st = STATUS[ev.verify.status];
      percent(ev.done / ev.total);
      if (!tile) return;
      by[ev.verify.status]++;
      const b = tile.li.querySelector('.state');
      b.className = `state is-${ev.verify.status}`;
      b.textContent = `${st.mark} ${st.label}`;
      b.title = st.tip;
    } else if (ev.name === 'done') {
      paintStages(stages.length);
      percent(0);
      took = ev.elapsedMs || 0;
    } else {
      fail(ev.error);
    }
  }

  /** The end of the scan: the sentence says the outcome and the buttons take the place of the percentage. */
  function finish(head, text, buttons) {
    $('#s-head').textContent = head;
    $('#s-now').textContent = text;
    $('#s-pct').hidden = true;
    const el = $('#s-done');
    el.innerHTML = buttons.map(([label], i) => `<button type="button" class="btn${i ? '' : ' suggested'}">${label}</button>`).join('');
    el.hidden = false;
    [...el.children].forEach((b, i) => b.addEventListener('click', buttons[i][1]));
    el.firstElementChild.focus({ preventScroll: true });
    setHeader([]);
  }
  function success(slowed) {
    const toResults = [SCAN.view, () => navigate({ kind: 'recover', type: t.key }, { replace: true })]; // Back then leads to the home, not into a replay
    const deep = [RESULTS.deepScan, () => startScan({ deep: true }).catch((e) => fail(e.message))];
    const other = [RESULTS.other, () => navigate({ kind: 'recover', type: '' })];
    $('#s-what').textContent = SCAN.what; // the headline has the number now
    if (!files) list.innerHTML = `<li class="none">${esc(SCAN.nothing)}</li>`;
    $('.s-more').textContent = hidden ? SCAN.hidden(hidden) : '';
    $('.s-more').hidden = !hidden;
    finish(SCAN.done(files, t), `${SCAN.split(by)} ${SCAN.took(took, slowed)}`.trim(),
      files ? [toResults] : session.deep ? [other] : [deep, other]);
  }
  function fail(message) {
    failed = true;
    es?.close();
    $('.rx-scan').classList.add('failed');
    finish(SCAN.failed, message, [[SCAN.again, () => startScan().catch((e) => fail(e.message))]]);
  }

  const player = createPlayer({ apply, onEnd: (slowed) => { if (!failed) success(slowed); } });

  setHeader([
    { id: 's-skip', label: SCAN.skip, action: () => player.skip() },
    { id: 's-cancel', label: SCAN.cancel, action: () => {
      es?.close();
      post(`/api/recover/scan/${enc(id)}/cancel`).catch(() => { /* it is gone already */ });
      setSession({ scanId: '' });
      navigate({ kind: 'recover', type: '' }, { replace: true });
    } },
  ]);
  paintStages(0);

  async function play() {
    map = createDiskMap($('#s-map'), { isCurrent });
    const m = await map.ready;
    if (!isCurrent() || !m) return;
    seen = new Uint8Array(m.totalBlocks);
    $('#s-facts').textContent = SCAN.facts(m);
    $('#s-square').textContent = SCAN.square(m);
    paintStages(0);
    mapLabel();
    es = new EventSource(`/api/recover/scan/${enc(id)}/events`);
    for (const name of EVENTS) {
      es.addEventListener(name, (e) => {
        if (!isCurrent()) { es.close(); return; }
        if (e.data === undefined) { // the connection, not the scan; the browser retries unless the server refused
          if (es.readyState === EventSource.CLOSED) fail(RESULTS.stale);
          return;
        }
        const ev = { ...JSON.parse(e.data), name };
        if (name === 'done' || name === 'error') es.close();
        if (name === 'done') loadThumbs();
        player.push(ev, performance.now());
      });
    }
    const loop = (now) => {
      if (!isCurrent()) { es.close(); return; }
      player.tick(now);
      if (!player.over()) requestAnimationFrame(loop);
    };
    requestAnimationFrame(loop);
  }
  play().catch((e) => { if (isCurrent()) fail(e.message); });
}
