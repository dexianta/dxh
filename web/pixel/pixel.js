// pixel.js — dxh's /pixel scenes on a <canvas>, as braille-style dots (2×4 per cell).
//
//   import { mount } from './pixel.js';
//   const px = mount(canvas, { scene: 'train' });
//   px.key();          // a keystroke: speeds the scene up
//   px.send();         // Enter: the scene's event (a burst of speed, a drink bought, …)
//   px.setScene('vending');
//   px.destroy();
//
// mount returns at once; calls made before pixel.wasm has loaded are applied when it has
// (await px.ready to know). The scene ticks every 120 ms, as in the terminal, and pauses
// while the canvas is off-screen or the tab hidden. With prefers-reduced-motion it holds a
// still frame and only moves for a few seconds after key() / send().

import { createEngine, BRAILLE } from './pixel-core.js';

const TICK_MS = 120;
const WAKE_MS = 4000; // reduced motion: how long a key/send keeps the scene moving
const DEFAULT_WASM = new URL('./pixel.wasm', import.meta.url);

/** Today as days since 1 January 1970 in the visitor's own calendar (some weather changes daily). */
const localDay = () => {
  const d = new Date();
  return Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / 86400000;
};

/**
 * @param {HTMLCanvasElement} canvas  sized by CSS; the grid fills it
 * @param {object} [opts]
 * @param {string} [opts.scene='blackhole']      initial scene name
 * @param {string|URL} [opts.wasmUrl]            pixel.wasm (default: next to pixel.js)
 * @param {string} [opts.accent='#79C0FF']       colour of the "hero" dots
 * @param {number|function} [opts.cell=8]        cell width in CSS px (height is 2×), or
 *                                               (cssWidth, cssHeight) => width
 * @param {string|null} [opts.background=null]   fill colour; null leaves the canvas transparent
 * @param {boolean} [opts.listen=false]          wire keys (typing, Backspace, Enter) and clicks
 * @param {boolean} [opts.prewarm=false]         precompute the collision scene when idle
 * @param {function} [opts.onFrame]              called after each frame with
 *                                               { scene, title, caption, figure }
 */
export function mount(canvas, opts = {}) {
  const o = {
    scene: 'blackhole', wasmUrl: DEFAULT_WASM, accent: '#79C0FF', cell: 8,
    background: null, listen: false, prewarm: false, onFrame: null, ...opts,
  };
  const ctx = canvas.getContext('2d');
  const reduced = globalThis.matchMedia?.('(prefers-reduced-motion: reduce)');
  let engine = null;
  let scene = o.scene;
  let destroyed = false;
  let raf = 0;
  let last = 0;
  let dirty = true;
  let onScreen = true;
  let awakeUntil = 0;
  let queued = []; // actions before the engine is ready
  let cols = 0, rows = 0, cellW = 8, cellH = 16, ox = 0, oy = 0, cssW = 0, cssH = 0, dpr = 1;

  function layout() {
    const r = canvas.getBoundingClientRect();
    cssW = r.width;
    cssH = r.height;
    dpr = globalThis.devicePixelRatio || 1;
    canvas.width = Math.max(1, Math.round(cssW * dpr));
    canvas.height = Math.max(1, Math.round(cssH * dpr));
    cellW = Math.max(2, typeof o.cell === 'function' ? o.cell(cssW, cssH) : o.cell);
    cellH = cellW * 2;
    const c = Math.max(1, Math.floor(cssW / cellW));
    const rr = Math.max(1, Math.floor(cssH / cellH));
    ox = (cssW - c * cellW) / 2;
    oy = (cssH - rr * cellH) / 2;
    if (engine && (c !== cols || rr !== rows)) engine.resize(c, rr);
    cols = c;
    rows = rr;
    dirty = true;
  }

  function info() {
    const meta = engine?.scenes.find((s) => s.name === scene);
    const { caption, figure } = engine ? engine.status() : { caption: scene, figure: '' };
    return { scene, title: meta?.title ?? scene, caption, figure };
  }

  function draw() {
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    if (o.background) {
      ctx.fillStyle = o.background;
      ctx.fillRect(0, 0, cssW, cssH);
    } else {
      ctx.clearRect(0, 0, cssW, cssH);
    }
    const cells = engine.frame();
    const sx = cellW / 2, sy = cellH / 4;
    const rad = Math.min(sx, sy) * 0.38;
    const paths = new Map(); // one path per colour
    for (let i = 0, n = cols * rows; i < n; i++) {
      const c = i * engine.cellBytes;
      const bits = cells[c];
      if (!bits) continue;
      const mat = cells[c + 2] | (cells[c + 3] << 8);
      const color = engine.color(cells[c + 1], mat, o.accent);
      let p = paths.get(color);
      if (!p) paths.set(color, (p = new Path2D()));
      const x0 = ox + (i % cols) * cellW, y0 = oy + Math.floor(i / cols) * cellH;
      for (const [bit, dx, dy] of BRAILLE) {
        if (!(bits & bit)) continue;
        const x = x0 + (dx + 0.5) * sx, y = y0 + (dy + 0.5) * sy;
        p.moveTo(x + rad, y);
        p.arc(x, y, rad, 0, 2 * Math.PI);
      }
    }
    for (const [color, p] of paths) {
      ctx.fillStyle = color;
      ctx.fill(p);
    }
    const labels = engine.labels();
    if (labels.length) {
      ctx.font = `${Math.round(cellH * 0.72)}px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`;
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      for (const l of labels) {
        ctx.fillStyle = engine.color(l.ink, l.mat, o.accent);
        [...l.text].forEach((ch, k) => ctx.fillText(ch, ox + (l.col + k + 0.5) * cellW, oy + (l.row + 0.5) * cellH));
      }
    }
    o.onFrame?.(info());
  }

  function loop(now) {
    raf = requestAnimationFrame(loop);
    if (!engine || !onScreen) return;
    const animate = !reduced?.matches || now < awakeUntil;
    if (animate) {
      if (!last || now - last > TICK_MS * 8) last = now - TICK_MS; // first tick, or back from a pause
      const n = Math.floor((now - last) / TICK_MS);
      if (n > 0) {
        for (let k = 0; k < n; k++) engine.step();
        last += n * TICK_MS;
        dirty = true;
      }
    } else {
      last = 0;
    }
    if (dirty) {
      dirty = false;
      draw();
    }
  }

  function wake() {
    awakeUntil = performance.now() + WAKE_MS;
  }

  function run(fn) {
    if (destroyed) return;
    if (engine) fn();
    else queued.push(fn);
  }

  const resizeObs = new ResizeObserver(() => layout());
  const visObs = new IntersectionObserver(([e]) => { onScreen = e.isIntersecting; });

  const ready = createEngine(o.wasmUrl).then((e) => {
    if (destroyed) return;
    layout();
    e.start(scene, cols, rows);
    e.seed((Math.random() * 0x100000000) >>> 0 || 1); // each visit differs in small details
    e.day(localDay());
    scene = e.scene;
    engine = e;
    for (const fn of queued) fn();
    queued = [];
    dirty = true;
    if (o.prewarm) (globalThis.requestIdleCallback ?? setTimeout)(() => engine?.warm());
  });

  const isTyping = (t) => t instanceof Element && (t.closest('input, textarea, select, [contenteditable=""], [contenteditable="true"]'));
  function onKey(e) {
    if (e.metaKey || e.ctrlKey || e.altKey || e.isComposing || isTyping(e.target)) return;
    if (e.key === 'Enter') api.send();
    else if (e.key === 'Backspace' || e.key === 'Delete') api.key(true);
    else if (e.key.length === 1) api.key(false);
  }
  function onClick() { api.send(); }

  const api = {
    /** Resolves once pixel.wasm has loaded and the first scene has started. */
    ready,
    /** A keystroke: feeds the throttle (edit: a deletion, which nudges it less). */
    key(edit = false) { wake(); run(() => engine.key(edit)); },
    /** Enter: the scene's micro-event. */
    send() { wake(); run(() => { engine.send(); dirty = true; }); },
    /** Switches scene by name (keeping the clock); false if there's no such scene. */
    setScene(name) {
      if (name === scene) return true;
      if (engine) {
        if (!engine.setScene(name)) return false;
        engine.seed((Math.random() * 0x100000000) >>> 0 || 1);
        engine.day(localDay());
        scene = name;
        dirty = true;
        return true;
      }
      scene = name;
      return true;
    },
    /** Moves `by` scenes along the cycle; returns the new scene's name. */
    next(by = 1) {
      if (!engine) return scene;
      const list = engine.scenes, i = Math.max(0, engine.indexOf(scene));
      api.setScene(list[(i + by + list.length) % list.length].name);
      return scene;
    },
    /** The current scene's name. */
    get scene() { return scene; },
    /** Every scene: [{ name, title, hint }] (empty until ready). */
    scenes() { return engine ? engine.scenes.slice() : []; },
    /** { scene, title, caption, figure } for a HUD. */
    status: info,
    /** Stops the animation and releases the canvas. */
    destroy() {
      destroyed = true;
      cancelAnimationFrame(raf);
      resizeObs.disconnect();
      visObs.disconnect();
      if (o.listen) {
        removeEventListener('keydown', onKey);
        canvas.removeEventListener('click', onClick);
      }
      engine = null;
      queued = [];
      ctx.setTransform(1, 0, 0, 1, 0, 0);
      ctx.clearRect(0, 0, canvas.width, canvas.height);
    },
  };

  layout();
  resizeObs.observe(canvas);
  visObs.observe(canvas);
  if (o.listen) {
    addEventListener('keydown', onKey);
    canvas.addEventListener('click', onClick);
  }
  raf = requestAnimationFrame(loop);
  return api;
}
