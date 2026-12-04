// "How recovery works": five looping scenes with one made-up example file
// (cat.jpg, blocks 9–13). DOM and CSS keyframes only. The bar under the current
// step is the clock: when its animation ends, the next step starts.
import { esc } from '../util.js';
import { HOW, STEPS, SCENE as S } from './strings.js';

const FOLDER = (n) => `<svg width="${n}" height="${n}" viewBox="0 0 48 48" aria-hidden="true"><path d="M4 11a3 3 0 0 1 3-3h11l4 4h19a3 3 0 0 1 3 3v4H4z" fill="#D9531E"/><rect x="4" y="15" width="40" height="26" rx="3" fill="#F57F43"/></svg>`;
const TRASH = '<svg class="x-wiggle" width="64" height="64" viewBox="0 0 24 24" fill="none" stroke="#ffffffd9" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v6M14 11v6"/></svg>';
const at = (css, cls, html) => `<div class="x-at ${cls}" style="${css}">${html}</div>`;

/** The 24-block disk strip: cat.jpg is 9–13, two other files are around it. */
const strip = (cls) => `<div class="x-strip ${cls}">${Array.from({ length: 24 }, (_, i) => {
  const cat = i >= 9 && i <= 13, other = (i >= 2 && i <= 4) || (i >= 17 && i <= 19);
  return `<i class="${cat ? 'cat' : other ? 'other' : ''}" style="--d:${(0.3 + (i / 24) * 3.4).toFixed(2)}s"></i>`;
}).join('')}</div>`;

const PIECES = [['-180px', '30px', '-20deg'], ['150px', '60px', '15deg'], ['-120px', '120px', '30deg'], ['200px', '-10px', '-12deg'], ['-60px', '-20px', '40deg']];

const SCENES = [
  () => at('left:48px;top:56px', 'x-col', `${FOLDER(72)}<span>${S.folder}</span>`)
    + at('left:150px;top:150px', 'x-col x-to-trash', `<i class="x-photo"></i><span>${S.file}</span>`)
    + at('left:440px;top:100px', 'x-col', `${TRASH}<span>${S.trash}</span><small class="x-red x-pop-late">${S.empty}</small>`),
  () => at('left:24px;top:22px', 'x-names', `<b class="x-cap">${S.names}</b><span>${S.before}</span><span class="x-struck">${S.cat}<i></i></span><span>${S.after}</span>`)
    + at('left:24px;right:24px;top:170px', '', strip('x-freeing'))
    + at('left:170px;top:214px', 'x-hint x-pop-late', esc(S.stillHere)),
  () => at('left:24px;top:20px', 'x-cap', esc(S.cards))
    + at('left:24px;top:40px', 'x-cards', [5121, 5122, 5123, 5124, 5125, 5126, 5127, 5128].map((n) => `<i${n === 5127 ? ' class="on"' : ''}>#${n}</i>`).join(''))
    + at('left:24px;top:82px', 'x-hint x-pop', S.card)
    + at('left:24px;top:130px', 'x-cap', S.blocks)
    + at('left:24px;right:24px;top:152px', 'x-read', `${strip('x-lighting')}<b class="x-head"></b>`)
    + at('left:24px;top:212px', 'x-soft', S.head),
  () => at('left:calc(50% - 60px);top:40px', 'x-stack', PIECES.map(([x, y, r], i) => `<i style="--x:${x};--y:${y};--r:${r};--d:${(0.15 * i).toFixed(2)}s">${S.block(9 + i)}</i>`).join(''))
    + at('left:0;right:0;top:214px', 'x-built x-pop-mid', `<i class="x-photo small"></i><strong>${S.rebuilt}</strong>`)
    + at('left:24px;top:24px', 'x-soft x-side', S.order) + at('right:24px;top:24px;text-align:right', 'x-soft x-side', S.joined),
  () => at('left:24px;top:26px', 'x-prints', `<span>${S.saved} <code>${S.print}</code></span><span>${S.recovered} <code>${S.print}</code></span><b class="x-pill x-pop">${S.same}</b>`)
    + at('left:150px;top:128px', 'x-col x-tiny', `${FOLDER(56)}${S.folder}`)
    + at('left:400px;top:50px', 'x-col x-to-folder', `<i class="x-photo"></i><span>${S.file}</span>`)
    + at('left:24px;right:24px;bottom:18px', 'x-early', `<i></i><span>${S.early}</span>`),
];

const SCENE_WIDTH = 600, SCENE_HEIGHT = 280;

/** Builds the explainer card into el. */
export function mountExplainer(el) {
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches; // then each scene shows its last frame and nothing advances by itself
  let cur = 0, paused = reduce;
  el.innerHTML = `<div class="rx-title"><h2 id="hiw">${HOW.title}</h2><span>${HOW.sub}</span>`
    + `<span class="rx-right" id="x-num"></span></div>`
    + `<div class="x-body"><div class="x-left"><div class="x-stage" role="img"><div class="x-scene"></div></div>`
    + `<p class="x-caption"></p><details class="rx-tech"><summary>${HOW.tech}</summary><p></p></details></div>`
    + `<ol class="x-steps">${STEPS.map((s, i) => `<li><button type="button" class="x-step" data-i="${i}"><span class="dot">${i + 1}</span>`
      + `<span class="txt"><strong>${esc(s.title)}</strong><span>${esc(s.sub)}</span><span class="x-bar"><i></i></span></span></button></li>`).join('')}`
    + `<li class="x-ctl"><button type="button" class="btn" id="x-prev" aria-label="${HOW.prev}">‹</button>`
    + `<button type="button" class="btn" id="x-play"></button>`
    + `<button type="button" class="btn" id="x-next" aria-label="${HOW.next}">›</button></li></ol></div>`;
  const $ = (s) => el.querySelector(s);
  const stage = $('.x-stage'), scene = $('.x-scene');

  const paintPaused = () => {
    el.classList.toggle('paused', paused);
    $('#x-play').textContent = paused ? HOW.play : HOW.pause;
  };
  const go = (i) => {
    cur = (i + STEPS.length) % STEPS.length;
    const s = STEPS[cur];
    scene.innerHTML = SCENES[cur]();
    stage.setAttribute('aria-label', s.caption);
    $('.x-caption').textContent = s.caption;
    $('.rx-tech p').textContent = s.tech;
    $('#x-num').textContent = HOW.step(cur + 1);
    el.querySelectorAll('.x-step').forEach((b, j) => {
      b.classList.toggle('done', j < cur);
      b.classList.toggle('on', j === cur);
      if (j === cur) b.setAttribute('aria-current', 'step'); else b.removeAttribute('aria-current');
      const bar = b.querySelector('.x-bar');
      bar.innerHTML = '<i></i>'; // a new element restarts the clock
    });
    paintPaused();
  };
  const toggle = () => { paused = !paused; paintPaused(); };

  el.addEventListener('animationend', (e) => { if (e.animationName === 'x-fill') go(cur + 1); });
  el.addEventListener('click', (e) => {
    const b = e.target.closest('button');
    if (!b) return;
    if (b.dataset.i) go(+b.dataset.i);
    else if (b.id === 'x-prev') go(cur - 1);
    else if (b.id === 'x-next') go(cur + 1);
    else if (b.id === 'x-play') toggle();
  });
  el.addEventListener('keydown', (e) => {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    if (e.key === 'ArrowLeft') go(cur - 1);
    else if (e.key === 'ArrowRight') go(cur + 1);
    else if (e.key === ' ' && e.target === el) toggle(); // on a button, Space presses it
    else return;
    e.preventDefault();
    e.stopPropagation();
  });
  // the pictures are drawn for 600 px and more; a narrower stage shrinks them
  new ResizeObserver(() => {
    const w = stage.clientWidth, k = Math.min(1, w / SCENE_WIDTH);
    stage.style.height = `${SCENE_HEIGHT * k}px`;
    Object.assign(scene.style, { width: `${w / k}px`, height: `${SCENE_HEIGHT}px`, transform: `scale(${k})` });
  }).observe(stage);
  go(0);
}
