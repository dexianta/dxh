// check.mjs — plays the same script as internal/pixel's TestReplay through pixel.wasm, so the
// two outputs can be compared byte for byte (make pixel-web-check):
//
//	node web/pixel/check.mjs pixel.wasm web.bin
import { readFileSync, writeFileSync } from 'node:fs';
import { createEngine } from './pixel-core.js';

const [wasmPath, outPath] = process.argv.slice(2);
const engine = await createEngine(readFileSync(wasmPath));
const out = [];
const enc = new TextEncoder();
let worst = 0;
// The classic scenes (seed 0) at two sizes, then the varied ones at a fixed seed (as TestReplay).
for (const [cols, rows, seed] of [[184, 44, 0], [72, 30, 0], [120, 40, 0x2545f491]]) {
  for (const { name } of engine.scenes) {
    engine.start(name, cols, rows);
    if (seed) engine.seed(seed);
    for (let s = 0; s < 70; s++) {
      if (s < 30 && s % 2 === 0) {
        engine.key(false);
        engine.key(s % 6 === 0);
      }
      if (s === 34) engine.send();
      engine.step();
      if (s % 3 !== 0) continue;
      const t = performance.now();
      out.push(engine.frame());
      worst = Math.max(worst, performance.now() - t);
      const { caption, figure } = engine.status();
      let text = `${caption}\t${figure}\n`;
      for (const l of engine.labels()) text += `${l.col}\t${l.row}\t${l.ink}\t${l.mat}\t${l.text}\n`;
      out.push(enc.encode(text + '--\n'));
    }
  }
}
writeFileSync(outPath, Buffer.concat(out));
console.log(`${engine.scenes.length} scenes replayed · worst frame ${worst.toFixed(1)} ms`);
