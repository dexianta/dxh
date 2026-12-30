// pixel-core.js — dxh's /pixel scenes without the DOM. Loads pixel.wasm (built from
// cmd/pixelweb as a WASI reactor) with a few lines of WASI shim and wraps its exports.
// Shared by pixel.js (browsers) and check.mjs (Node).

const ABI = 2;
const ENOSYS = 52;
const EBADF = 8;
const decoder = new TextDecoder();
const modules = new Map(); // url → Promise<WebAssembly.Module>, shared by every mount

/** Compiles pixel.wasm once per URL (or from bytes). */
export function compile(source) {
  if (source instanceof ArrayBuffer || ArrayBuffer.isView(source)) return WebAssembly.compile(source);
  const url = String(source);
  if (!modules.has(url)) {
    const p = (async () => {
      const res = await fetch(url);
      if (!res.ok) throw new Error(`pixel: ${url}: HTTP ${res.status}`);
      if (WebAssembly.compileStreaming && (res.headers.get('content-type') || '').startsWith('application/wasm')) {
        return WebAssembly.compileStreaming(res);
      }
      return WebAssembly.compile(await res.arrayBuffer());
    })();
    p.catch(() => modules.delete(url));
    modules.set(url, p);
  }
  return modules.get(url);
}

/** Instantiates a fresh scene engine (each has its own clock and memory). */
export async function createEngine(source) {
  const module = await compile(source);
  let ex = null;
  const view = () => new DataView(ex.memory.buffer);
  const wasi = {
    // Go only writes to stderr when it panics.
    fd_write(fd, iovs, n, written) {
      let total = 0, text = '';
      for (let i = 0; i < n; i++) {
        const p = view().getUint32(iovs + i * 8, true), len = view().getUint32(iovs + i * 8 + 4, true);
        text += decoder.decode(new Uint8Array(ex.memory.buffer, p, len));
        total += len;
      }
      if (text.trim()) console.warn('pixel.wasm:', text);
      view().setUint32(written, total, true);
      return 0;
    },
    clock_time_get(id, precision, out) {
      const ms = (performance.timeOrigin || 0) + performance.now();
      view().setBigUint64(out, BigInt(Math.round(ms * 1e6)), true);
      return 0;
    },
    random_get(p, len) {
      for (let off = 0; off < len; off += 65536) {
        crypto.getRandomValues(new Uint8Array(ex.memory.buffer, p + off, Math.min(65536, len - off)));
      }
      return 0;
    },
    args_sizes_get(argc, size) { view().setUint32(argc, 0, true); view().setUint32(size, 0, true); return 0; },
    args_get() { return 0; },
    environ_sizes_get(n, size) { view().setUint32(n, 0, true); view().setUint32(size, 0, true); return 0; },
    environ_get() { return 0; },
    fd_prestat_get() { return EBADF; }, // no preopened directories
    fd_fdstat_get(fd, out) {
      new Uint8Array(ex.memory.buffer, out, 24).fill(0);
      view().setUint8(out, 2); // character device
      return 0;
    },
    fd_fdstat_set_flags() { return 0; },
    fd_close() { return 0; },
    poll_oneoff(inp, out, n, nevents) { view().setUint32(nevents, 0, true); return 0; },
    sched_yield() { return 0; },
    proc_exit(code) { throw new Error(`pixel.wasm exited (${code})`); },
  };
  const imports = { wasi_snapshot_preview1: new Proxy(wasi, { get: (t, k) => t[k] ?? (() => ENOSYS) }) };
  const instance = await WebAssembly.instantiate(module, imports);
  ex = instance.exports;
  ex._initialize();
  return new Engine(ex);
}

const BRAILLE = [ // [bit, dx, dy] for the 8 dots of a cell
  [0x01, 0, 0], [0x02, 0, 1], [0x04, 0, 2], [0x40, 0, 3],
  [0x08, 1, 0], [0x10, 1, 1], [0x20, 1, 2], [0x80, 1, 3],
];
export { BRAILLE };

export class Engine {
  constructor(ex) {
    this.ex = ex;
    if (ex.abi_version() !== ABI) throw new Error(`pixel.wasm ABI ${ex.abi_version()}, want ${ABI}`);
    /** Every scene: { name, title, hint } in cycle order. */
    this.scenes = this.#str(ex.scene_list()).split('\n').map((line) => {
      const [name, title, hint] = line.split('\t');
      return { name, title, hint };
    });
    const mats = ex.mat_count();
    const palette = ex.palette(); // (first: a call can grow the memory, which replaces its buffer)
    this.palette = new Uint8Array(ex.memory.buffer, palette, (6 + mats) * 4).slice();
    this.colors = new Map(); // accent → css colour per (ink, mat)
    // A frame cell: dot bits, ink, then the material as two bytes, low first.
    this.cellBytes = ex.cell_bytes();
    this.cols = 0;
    this.rows = 0;
    this.scene = this.scenes[0].name;
  }

  #str(ptr) {
    const mem = new Uint8Array(this.ex.memory.buffer);
    let end = ptr;
    while (mem[end]) end++;
    return decoder.decode(mem.subarray(ptr, end));
  }

  /** The scene's index, or -1. */
  indexOf(name) {
    return this.scenes.findIndex((s) => s.name === name);
  }

  /** Starts a scene (the first if unknown) on a cols×rows grid with a fresh clock. */
  start(name, cols, rows) {
    const i = Math.max(0, this.indexOf(name));
    this.ex.start(i, cols, rows);
    this.scene = this.scenes[i].name;
    this.cols = cols;
    this.rows = rows;
  }

  /** Switches scene, keeping the clock. Returns false for an unknown name. */
  setScene(name) {
    const i = this.indexOf(name);
    if (i < 0) return false;
    this.ex.set_scene(i);
    this.scene = name;
    return true;
  }

  resize(cols, rows) {
    this.ex.resize(cols, rows);
    this.cols = cols;
    this.rows = rows;
  }

  /** Picks the small details that vary between showings (0, the default, is the classic
   * scene); call after start. A no-op on an older pixel.wasm without the export. */
  seed(n) { this.ex.seed?.(n >>> 0); }
  /** The visitor's calendar day (days since 1 January 1970, local), for scenes whose weather
   * changes daily; call after start. A no-op on an older pixel.wasm without the export. */
  day(n) { this.ex.day?.(n | 0); }
  key(edit = false) { this.ex.key(edit ? 1 : 0); }
  send() { this.ex.send(); }
  step() { this.ex.step(); }
  /** Runs the collision scene's simulation now (~0.25 s) so switching to it is instant. */
  warm() { this.ex.warm(); }
  /** Whether typing or the Enter event is still playing out (idle scenes only drift). */
  moving() { return this.ex.moving() !== 0; }

  /** The current frame: cols×rows cells, 3 bytes each — [dot bits, ink, material]. */
  frame() {
    const ptr = this.ex.frame();
    return new Uint8Array(this.ex.memory.buffer, ptr, this.cols * this.rows * this.cellBytes).slice();
  }

  /** Text the last frame wrote into the sky (no current scene writes any). */
  labels() {
    const raw = this.#str(this.ex.labels());
    if (!raw) return [];
    return raw.split('\n').map((line) => {
      const [col, row, ink, mat, ...text] = line.split('\t');
      return { col: +col, row: +row, ink: +ink, mat: +mat, text: text.join('\t') };
    });
  }

  /** The corner HUD: { caption, figure } (figure may be empty). */
  status() {
    const [caption, figure = ''] = this.#str(this.ex.status()).split('\t');
    return { caption, figure };
  }

  /** CSS colour of a dot: its material's colour, else its ink's grey, else the accent. */
  color(ink, mat, accent) {
    let table = this.colors.get(accent);
    if (!table) this.colors.set(accent, (table = new Map()));
    const k = ink * 65536 + mat;
    let c = table.get(k);
    if (c === undefined) {
      const p = this.palette;
      const at = (i) => (p[i * 4] ? `rgb(${p[i * 4 + 1]},${p[i * 4 + 2]},${p[i * 4 + 3]})` : null);
      c = at(6 + mat) ?? at(ink) ?? accent;
      table.set(k, c);
    }
    return c;
  }
}
