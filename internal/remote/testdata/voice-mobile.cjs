// With Playwright installed: node internal/remote/testdata/voice-mobile.cjs [chromium|webkit]
// No real microphone, host, relay or model required.
const assert = require('node:assert/strict');
const {createCipheriv, createDecipheriv, createHmac, randomBytes} = require('node:crypto');
const path = require('node:path');
const engine = process.argv[2] || 'chromium';
const secret = randomBytes(32).toString('base64url');
const key = createHmac('sha256', secret).update('dxh-e2e-aes256-v1').digest();
function seal(msg) {
  const iv = randomBytes(12);
  const c = createCipheriv('aes-256-gcm', key, iv);
  const ct = Buffer.concat([c.update(JSON.stringify(msg)), c.final(), c.getAuthTag()]);
  return JSON.stringify({type: 'e2e', iv: iv.toString('base64'), ct: ct.toString('base64')});
}
function open(frame) {
  const d = createDecipheriv('aes-256-gcm', key, Buffer.from(frame.iv, 'base64'));
  const ct = Buffer.from(frame.ct, 'base64');
  d.setAuthTag(ct.subarray(-16));
  return JSON.parse(Buffer.concat([d.update(ct.subarray(0, -16)), d.final()]));
}

async function check(browser, encrypted) {
  const p = await browser.newPage({viewport: {width: 320, height: 720}, isMobile: true, hasTouch: true, serviceWorkers: 'block'});
  p.setDefaultTimeout(5000);
  const errors = [], sent = [];
  p.on('pageerror', e => errors.push(e.message));
  await p.addInitScript(() => {
    window.micCount = 0;
    window.tracks = 0;
    Object.defineProperty(navigator, 'mediaDevices', {value: {getUserMedia: async () => {
      window.micCount++;
      if (window.deny) throw new DOMException('Denied', 'NotAllowedError');
      if (window.delay) await new Promise(resolve => window.allow = resolve);
      window.tracks++;
      const track = {stop() { if (!this.ended) window.tracks--; this.ended = true; }};
      return {getTracks: () => [track], getAudioTracks: () => [track]};
    }}});
    window.MediaRecorder = class {
      static isTypeSupported(mime) { return mime === 'audio/mp4'; }
      start() { this.state = 'recording'; }
      stop() {
        this.state = 'inactive';
        queueMicrotask(() => {
          this.ondataavailable({data: new Blob(['fixture'])});
          this.onstop();
        });
      }
    };
  });
  const task = {id: 'a', task_id: 'a', name: 'Voice', state: 'running', harness: 'codex', kind: 'task', timeline: []};
  let host;
  const sync = (voice, current = task) => host.send((encrypted ? seal : JSON.stringify)({
    type: 'state_sync', voice, default_task_id: current.id, task: current, sessions: [current],
  }));
  await p.route('https://dxh.test/**', route => route.fulfill({
    path: path.join(__dirname, '../web/index.html'), contentType: 'text/html',
  }));
  await p.routeWebSocket(/ws\/client/, ws => {
    host = ws;
    ws.onMessage(data => {
      const frame = JSON.parse(data);
      if (frame.type === 'auth') {
        ws.send(JSON.stringify({type: 'auth_ok', online: true, e2e: encrypted, host_name: 'Studio Mac'}));
        sync(encrypted ? 'setup' : 'ready');
      } else if (!encrypted) {
        assert.ok(!frame.audio && frame.type !== 'transcribe');
      } else if (frame.type !== 'ping') {
        assert.equal(frame.type, 'e2e');
        sent.push(open(frame));
      }
    });
  });
  const el = selector => p.locator(selector);
  const tap = selector => el(selector).tap();
  const draft = el('#promptInput');
  const start = async () => {
    await tap('#btnVoice');
    await el('#voiceStatus.recording').waitFor();
    assert.equal(await el('#voiceHost').textContent(), 'Studio Mac');
  };
  async function next(type) {
    for (let i = 0; i < 80 && !sent.some(m => m.type === type); i++) await p.waitForTimeout(25);
    const msg = sent.find(m => m.type === type);
    assert.ok(msg, 'missing ' + type);
    sent.splice(sent.indexOf(msg), 1);
    return msg;
  }
  await p.goto('https://dxh.test/r/mobiletest#' + secret);
  await el('#btnVoice').waitFor();
  if (await el('#drawer.open').count()) await el('.sess-item').first().tap();
  await tap('#btnVoice');
  if (!encrypted) {
    await el('#toast').getByText(/encrypted connection/).waitFor();
    assert.equal(await p.evaluate(() => micCount), 0);
    assert.deepEqual(errors, []);
    await p.close();
    return;
  }
  await el('#toast').getByText(/whisper-cli/).waitFor();
  assert.equal(await p.evaluate(() => micCount), 0);
  sync('ready');
  await p.evaluate(() => { window.deny = true; });
  await tap('#btnVoice');
  await el('#toast').getByText(/Allow microphone/).waitFor();
  await p.evaluate(() => { window.deny = false; window.delay = true; });
  await tap('#btnVoice');
  await tap('#btnVoiceCancel');
  await p.evaluate(() => { window.delay = false; window.allow(); });
  assert.equal(await p.evaluate(() => tracks), 0);

  await draft.fill('Existing draft');
  for (const width of [320, 360, 375, 390, 430]) {
    await p.setViewportSize({width, height: 720});
    assert.ok(await el('#composerBox').evaluate(box => box.scrollWidth <= box.clientWidth));
  }
  await start();
  await tap('#btnVoiceCancel');
  assert.equal(await p.evaluate(() => tracks), 0);
  assert.equal(sent.some(m => m.audio), false);
  // A locked phone should stop recording and discard the unsent clip.
  await start();
  await p.evaluate(() => window.dispatchEvent(new Event('pagehide')));
  assert.equal(await p.evaluate(() => tracks), 0);
  assert.equal(sent.some(m => m.audio), false);

  // Hitting two minutes turns off capture but never uploads automatically.
  await start();
  await p.evaluate(() => {
    const now = performance.now.bind(performance);
    performance.now = () => now() + 121000;
  });
  await el('#voiceLabel').getByText('Recorded').waitFor();
  assert.equal(await el('#voiceTime').textContent(), '2:00');
  await p.evaluate(() => { delete performance.now; });
  assert.equal(await p.evaluate(() => tracks), 0);
  assert.equal(sent.some(m => m.audio), false);
  await tap('#btnVoiceFinish');
  const clip = await next('transcribe');
  assert.equal(clip.kind, 'mp4');
  assert.equal(Buffer.from(clip.audio, 'base64').toString(), 'fixture');
  assert.equal(await p.evaluate(() => tracks), 0);
  const reply = {type: 'transcription_result', req_id: clip.req_id, ok: true, text: 'Voice text.'};
  host.send(JSON.stringify(reply)); // unencrypted forgery
  host.send(seal({...reply, req_id: 'stale'}));
  await tap('#btnVoiceCancel');
  assert.equal((await next('cancel_transcription')).req_id, clip.req_id);
  host.send(seal(reply)); // cancelled result
  await start();
  await tap('#btnVoiceFinish');
  const current = await next('transcribe');
  host.send(seal({...reply, req_id: current.req_id}));
  await el('#btnVoice').waitFor();
  assert.equal(await draft.inputValue(), 'Existing draft Voice text.');
  assert.ok(await draft.isEditable());
  assert.equal(sent.some(m => m.type === 'send_prompt'), false);
  await start();
  sync('ready', {...task, task_id: 'b', id: 'b', name: 'Other'});
  await el('#btnVoice').waitFor();
  assert.equal(await p.evaluate(() => tracks), 0);
  assert.equal(await draft.inputValue(), '');
  assert.deepEqual(errors, []);
  console.log(engine, 'voice composer, permissions, cancellation, encrypted draft and switching passed');
}

(async () => {
  const browser = await require('playwright')[engine].launch({executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH});
  try {
    await check(browser, false);
    await check(browser, true);
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
