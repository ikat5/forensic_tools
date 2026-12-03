// Plays the recorded events of a scan at a pace people can follow. Nothing is
// added: a progress event is spread over time by handing out its own block
// ranges piece by piece, in order.

const STAGE_MS = 1500, FOUND_MS = 350, VERIFY_MS = 250, PROGRESS_MS = 40, CAP_MS = 12000, TAIL_MS = 1500;

/** The blocks number from…to of a list of [start, count] ranges, as ranges. */
export function sliceRanges(ranges, from, to) {
  const out = [];
  let pos = 0;
  for (const [a, n] of ranges) {
    const lo = Math.max(from, pos), hi = Math.min(to, pos + n);
    if (lo < hi) out.push([a + lo - pos, hi - lo]);
    pos += n;
  }
  return out;
}

const blocksIn = (ev) => (ev.blocks || []).reduce((s, r) => s + r[1], 0);
const ends = (ev) => ev.name === 'stage' || ev.name === 'done' || ev.name === 'error';
const fixed = (ev) => (ev.name === 'found' ? FOUND_MS : ev.name === 'verify' ? VERIFY_MS : 0);

/**
 * apply(ev) draws one event; progress events come in parts, message only with
 * the last one. onEnd(slowed) runs after "done" or "error". The clock is only
 * advanced by tick(now), so it can be driven by requestAnimationFrame or a test.
 */
export function createPlayer({ apply, onEnd }) {
  const queue = [];
  let cur = null;       // { ev, dur, el, sent } being played
  let inStage = 0;      // time spent in the current stage
  let doneBefore = 0;   // the stage's progress before the current event
  let rate = 1, played = 0, last = null, fast = false, over = false, receivedEnd = 0, startedAt = null;

  /** Time the queue still needs at normal speed. */
  function remaining() {
    let sum = 0, stage = inStage, total = 0;
    for (const ev of queue) {
      if (ends(ev)) { total += Math.max(sum, STAGE_MS - stage, 0); sum = 0; stage = 0; } else sum += fixed(ev) || PROGRESS_MS;
    }
    return total + sum;
  }

  /** How long ev is shown. A stage that is still running live gets no added time for progress. */
  function duration(ev) {
    if (ends(ev)) return started() ? Math.max(0, STAGE_MS - inStage) : 0; // what the last stage lacks
    if (ev.name !== 'progress') return fixed(ev);
    const end = queue.findIndex(ends);
    if (end < 0) return 0;
    const rest = queue.slice(0, end);
    const left = STAGE_MS - inStage - rest.reduce((s, e) => s + fixed(e), 0);
    return Math.max(PROGRESS_MS, left / (1 + rest.filter((e) => e.name === 'progress').length));
  }
  let seen = false;
  const started = () => seen;

  function step(budget) {
    while (!over) {
      if (!cur) {
        if (!queue.length) { inStage += budget; return; }
        const ev = queue.shift();
        cur = { ev, dur: fast ? 0 : duration(ev), el: 0, sent: 0 };
        if (!ends(ev) && ev.name !== 'progress') apply(ev); // found and verify show first, then the pause
      }
      const { ev } = cur, use = Math.min(budget, cur.dur - cur.el);
      cur.el += use;
      inStage += use;
      budget -= use;
      const full = cur.el >= cur.dur - 1e-6;
      if (ev.name === 'progress') {
        const n = blocksIn(ev), f = full ? 1 : cur.el / cur.dur, to = full ? n : Math.floor(n * f);
        if (full || to > cur.sent) {
          apply({ ...ev, blocks: sliceRanges(ev.blocks || [], cur.sent, to), message: full ? ev.message : '',
            done: full ? ev.done : Math.round(doneBefore + (ev.done - doneBefore) * f) });
          cur.sent = to;
        }
      }
      if (!full) return;
      if (ev.name === 'progress') doneBefore = ev.done;
      cur = null;
      if (!ends(ev)) continue;
      apply(ev);
      seen = true;
      inStage = 0;
      doneBefore = 0;
      if (ev.name !== 'stage') {
        over = true;
        onEnd(!fast && played > receivedEnd - startedAt + 500);
      }
    }
  }

  return {
    push(ev, now) {
      startedAt ??= now;
      queue.push(ev);
      if (ev.name === 'error') { fast = true; cur = null; } // nothing left to follow
      if (ev.name === 'done' && !receivedEnd) {
        receivedEnd = now;
        rate = Math.max(1, remaining() / Math.max(TAIL_MS, CAP_MS - played));
      }
      if (fast) step(0);
    },
    /** Plays up to the time now (ms). A hidden tab pauses the show instead of jumping. */
    tick(now) {
      const dt = last == null ? 0 : Math.min(100, now - last);
      last = now;
      played += dt;
      step(dt * rate);
    },
    skip() {
      fast = true;
      if (cur) cur.dur = cur.el;
      step(0);
    },
    over: () => over,
  };
}
