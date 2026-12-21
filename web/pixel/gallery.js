// The /pixel gallery: every scene full-screen, with a picker, the scene's HUD and deep links
// (#train or ?scene=train). Typing feeds the throttle, Enter or a click/tap fires the
// scene's event, ← → switch scenes; on touch screens a drag is the throttle.
import { mount } from './pixel.js';

const $ = (id) => document.getElementById(id);
const canvas = $('sky');
const coarse = matchMedia('(pointer: coarse)').matches;

const wanted = () =>
  (new URLSearchParams(location.search).get('scene') || decodeURIComponent(location.hash.slice(1)) || '').toLowerCase();

const px = mount(canvas, {
  scene: wanted() || 'blackhole',
  cell: (w) => Math.min(9, Math.max(5, Math.round(w / 170))),
  prewarm: true,
  onFrame({ caption, figure }) {
    $('cap').textContent = `✦ ${caption}`;
    $('fig').textContent = figure ? ` · ${figure}` : '';
  },
});

$('how').textContent = coarse
  ? 'drag to type · tap for the event'
  : 'type anywhere · Enter or click for the event · ← → scenes';

fetch('VERSION').then((r) => (r.ok ? r.text() : '')).then((v) => {
  const [name, version] = v.trim().split(/\s+/);
  if (name && version) $('version').textContent = `${name} ${version}`;
}).catch(() => {});

let buttons = [];

/** The scene `by` places along the cycle. */
function along(by) {
  const list = px.scenes(), i = list.findIndex((s) => s.name === px.scene);
  return list[(i + by + list.length) % list.length].name;
}

function show(name) {
  if (!px.setScene(name)) return;
  const meta = px.scenes().find((s) => s.name === px.scene);
  for (const b of buttons) b.setAttribute('aria-current', String(b.dataset.scene === px.scene));
  $('hint').textContent = meta?.hint ?? '';
  document.title = `${meta?.title ?? px.scene} · pixel`;
  const url = new URL(location.href);
  url.searchParams.delete('scene');
  url.hash = px.scene;
  if (url.href !== location.href) history.replaceState(null, '', url);
}

try {
  await px.ready;
} catch (err) {
  $('hint').textContent = 'could not load the scenes (WebAssembly)';
  throw err;
}

const nav = $('scenes');
buttons = px.scenes().map(({ name, title }) => {
  const b = document.createElement('button');
  b.type = 'button';
  b.textContent = name;
  b.title = title;
  b.dataset.scene = name;
  b.addEventListener('click', () => show(name));
  nav.append(b);
  return b;
});
show(px.scene);
addEventListener('hashchange', () => wanted() !== px.scene && show(wanted()));

addEventListener('keydown', (e) => {
  if (e.metaKey || e.ctrlKey || e.altKey || e.isComposing) return;
  const onButton = e.target instanceof HTMLButtonElement;
  switch (e.key) {
    case 'ArrowRight': case 'ArrowDown':
      e.preventDefault();
      show(along(1));
      return;
    case 'ArrowLeft': case 'ArrowUp':
      e.preventDefault();
      show(along(-1));
      return;
    case 'Enter':
      if (!onButton) px.send();
      return;
    case 'Backspace': case 'Delete':
      px.key(true);
      return;
  }
  if (e.key.length === 1 && !(onButton && e.key === ' ')) px.key(false);
});

// Pointer: a tap/click is Enter; a drag feeds the throttle like typing.
let drag = null;
canvas.addEventListener('pointerdown', (e) => {
  drag = { x: e.clientX, y: e.clientY, moved: 0, acc: 0 };
  canvas.setPointerCapture(e.pointerId);
});
canvas.addEventListener('pointermove', (e) => {
  if (!drag) return;
  const d = Math.hypot(e.clientX - drag.x, e.clientY - drag.y);
  drag.x = e.clientX;
  drag.y = e.clientY;
  drag.moved += d;
  drag.acc += d;
  for (; drag.acc >= 24; drag.acc -= 24) px.key();
});
canvas.addEventListener('pointerup', () => {
  if (drag && drag.moved < 8) px.send();
  drag = null;
});
canvas.addEventListener('pointercancel', () => { drag = null; });
