// Optional browser integration test. Set DXH_DEVICE_BROWSER=1 and install
// Playwright with Chromium, then run go test ./internal/remote -run TestPhoneSendBrowser.
const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const sleep = ms => new Promise(r => setTimeout(r, ms));

(async () => {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
    page.setDefaultTimeout(7500);
    const errors = [];
    page.on('pageerror', err => errors.push(err.message));
    // Everything goes to the real relay and host; cut() loses what the host answers from now on.
    let cut = null;
    let conns = 0;
    await page.routeWebSocket(/\/ws\/client/, ws => {
      conns++;
      const server = ws.connectToServer();
      let lost = false;
      server.onMessage(m => { if (!lost) ws.send(m); });
      cut = () => { lost = true; setTimeout(() => ws.close(), 400); };
    });
    await page.goto(process.env.DXH_TEST_LINK);
    await page.locator('#sessTitle', { hasText: 'phone-send' }).waitFor()
      .catch(async err => { console.log(page.url(), (await page.content()).slice(0, 400), errors); throw err; });

    const outbox = () => page.evaluate(() => [...document.querySelectorAll('#outbox .turn')].map(x => x.innerText.replace(/\s+/g, ' ')));
    const shown = text => page.evaluate(t => [...document.querySelectorAll('#timelineInner .user-bubble')].filter(x => x.textContent.includes(t)).length, text);
    const until = async (what, f, ms = 6000) => { // shorter than the 8s after which a confirmed message is let go anyway
      const at = Date.now();
      while (!await f()) {
        assert.ok(Date.now() - at < ms, `${what}: outbox ${JSON.stringify((await outbox()).map(x => x.slice(0, 200)))}`);
        await sleep(30);
      }
      console.log(`${what}: ${Date.now() - at} ms`);
    };
    const send = async text => {
      await page.fill('#promptInput', text);
      await page.evaluate(() => document.getElementById('btnSend').click());
    };
    const joined = text => async () => !(await outbox()).length && await shown(text) === 1;

    await send('plain words');
    await until('plain message joins the conversation', joined('plain words'));

    const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64');
    await page.setInputFiles('input[type=file]', { name: 'a.png', mimeType: 'image/png', buffer: png });
    await sleep(400);
    await send('about the picture');
    assert.equal((await outbox()).length, 1, 'image message shows at once');
    await until('image message joins the conversation', joined('about the picture'));

    await send('long one ' + 'word '.repeat(60000)); // over what the host sends back of one message
    await until('very long message joins the conversation', joined('long one'));

    const before = conns;
    await page.fill('#promptInput', 'answer lost');
    cut();
    await page.evaluate(() => document.getElementById('btnSend').click());
    await until('message whose answer was lost', joined('answer lost'), 9000);
    assert.ok(conns > before, 'reconnected');

    await send('/side look around');
    await until('/side leaves the outbox', async () => !(await outbox()).length);

    await send('please run need-approval');
    await page.getByRole('button', { name: 'Allow once' }).click();
    await until('answered card goes away', async () => !await page.locator('.input-card-inner').isVisible());
    for (let i = 0; i < 40; i++) {
      assert.ok(!await page.locator('.input-card-inner').isVisible(), 'answered card came back');
      await sleep(25);
    }

    // An app opened again hours later doesn't send what was left waiting.
    await page.evaluate(({ tid, task }) => localStorage.setItem('dxh_outbox', JSON.stringify([
      { id: 'old1', tid, taskId: task, text: 'stale yes', imageCount: 0, at: Date.now() - 3 * 3600e3, baseline: 0, status: 'waiting', error: '', everSent: false, boot: '' }])),
    { tid: new URL(process.env.DXH_TEST_LINK).pathname.split('/').pop(), task: process.env.DXH_TEST_TASK });
    await page.reload();
    await until('old message is held back', async () => /Not sent.*Retry/.test((await outbox())[0] || ''));

    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err.message); process.exit(1); });
