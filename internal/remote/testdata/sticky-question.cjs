// node internal/remote/testdata/sticky-question.cjs [chromium|webkit]
// The sticky question must follow the turn being read on desktop and phone.
const assert = require('node:assert/strict');
const path = require('node:path');
const engine = process.argv[2] || 'chromium';

const questions = [
  'How did subscriptions change this quarter?',
  'Compare it with this budget.\nAttached file: /Users/me/.dxh/remote-uploads/file-123-budget.pdf',
  'Can you prepare a short report?',
];
const shown = questions.map(q => q.replace(/\/.*file-123-/, ''));
const turn = text => [
  {kind: 'user', text},
  {kind: 'assistant', text: 'Here is the next section of the quarterly review.\n\n'.repeat(40)},
];

async function check(browser, name, options) {
  const page = await browser.newPage({...options, serviceWorkers: 'block'});
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on('pageerror', err => errors.push(err.message));
  const task = {id: 'a', task_id: 'a', name: 'Report', cwd: '/reports', state: 'idle', harness: 'codex', kind: 'task',
    timeline: questions.flatMap(turn)};
  let sync;
  await page.route('https://dxh.test/**', r => r.fulfill({
    path: path.join(__dirname, '../web/index.html'), contentType: 'text/html',
  }));
  await page.routeWebSocket(/ws\/client/, ws => {
    const send = msg => ws.send(JSON.stringify(msg));
    sync = () => send({type: 'state_sync', task, sessions: [task], default_task_id: 'a'});
    ws.onMessage(data => {
      if (JSON.parse(data).type !== 'auth') return;
      send({type: 'auth_ok', online: true, host_name: 'Studio'});
      sync();
    });
  });
  await page.goto('https://dxh.test/r/mobiletest#' + 'x'.repeat(43));
  const el = selector => page.locator(selector);
  await el('.user-bubble').nth(2).waitFor({state: 'attached'});
  if (await el('#drawer.open').count()) await el('.sess-item').first().click();

  // Put the bottom of a question this far below the top of the chat.
  const place = (i, y) => el('.user-bubble').nth(i).evaluate((bubble, y) => {
    const chat = document.getElementById('timeline');
    chat.scrollTop += bubble.getBoundingClientRect().bottom - chat.getBoundingClientRect().top - y;
  }, y);
  const follows = i => page.waitForFunction(([text, tag]) =>
    document.getElementById('stickyQ').offsetHeight > 0 &&
    document.getElementById('stickyQText').textContent === text &&
    document.getElementById('stickyQTag').textContent === tag, [shown[i], '#' + (i + 1)]);
  const hidden = () => el('#stickyQ').waitFor({state: 'hidden'});

  for (const i of [0, 1, 2, 1, 0]) {
    await place(i, -200);
    await follows(i);
    // The original question is on screen again, so a copy would be redundant.
    await place(i, 60);
    await hidden();
  }

  await place(1, -200);
  await follows(1);
  await el('#stickyQMain').click();
  await el('#stickyQ.expanded').waitFor();
  await place(2, -200);
  await follows(2);
  assert.equal(await el('#stickyQ.expanded').count(), 0);
  await el('#btnStickyJump').click();
  await hidden();
  assert.ok(await el('.user-bubble').nth(2).evaluate(bubble =>
    bubble.getBoundingClientRect().top >= document.getElementById('timeline').getBoundingClientRect().top));

  // A new turn must not move the reader or change the question.
  await place(0, -200);
  await follows(0);
  const top = await el('#timeline').evaluate(chat => chat.scrollTop);
  task.timeline = [...task.timeline, ...turn('One more thing')];
  sync();
  await el('.user-bubble').nth(3).waitFor({state: 'attached'});
  await follows(0);
  assert.equal(await el('#timeline').evaluate(chat => chat.scrollTop), top);

  // Moving content without a scroll still updates it.
  await page.evaluate(() => {
    const chat = document.getElementById('timeline');
    chat.style.overflowAnchor = 'none';
    const spacer = document.createElement('div');
    spacer.id = 'spacer';
    spacer.style.height = '500px';
    document.querySelector('.turn-body').prepend(spacer);
  });
  await hidden();
  await page.evaluate(() => document.getElementById('spacer').remove());
  await follows(0);

  const bar = await el('#stickyQ').boundingBox();
  const width = page.viewportSize().width;
  assert.ok(bar.x >= 0 && bar.x + bar.width <= width);
  if (width > 600) {
    const tag = await el('#stickyQTag').boundingBox();
    const hide = await el('#btnStickyHide').boundingBox();
    const chat = await el('#timelineInner').boundingBox();
    assert.ok(Math.abs(tag.x - chat.x) <= 1);
    assert.ok(Math.abs(hide.x + hide.width - chat.x - chat.width) <= 1);
  }

  // Find sits above the question instead of covering it.
  await el('#btnHeaderActions').click();
  await el('#btnFindTop').click();
  await place(0, -200);
  await follows(0);
  const find = await el('#chatFindBar').boundingBox();
  assert.ok(Math.abs((await el('#stickyQ').boundingBox()).y - find.y - find.height) <= 1);
  await el('#btnFindClose').click();

  // Turn list uses the same readable name for an uploaded file.
  await el('#btnStickyTurns').click();
  assert.equal(await el('#turnJumpPop').getByText('remote-uploads').count(), 0);
  await el('[data-jump-turn="1"]').click();
  await hidden();

  await place(1, -200);
  await follows(1);
  await el('#btnStickyHide').click();
  await hidden();
  await place(2, -200);
  await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
  assert.equal(await el('#stickyQ').isVisible(), false);

  // Approval cards line up with the composer on desktop.
  task.state = 'needs_input';
  task.pending_input = {id: 'q', title: 'Allow command?', options: [{id: 'y', label: 'Yes'}]};
  sync();
  await el('#inputCard').waitFor();
  if (width > 600) {
    const card = await el('#inputCard').boundingBox();
    const composer = await el('#composerBox').boundingBox();
    assert.ok(Math.abs(card.x - composer.x) <= 1 && Math.abs(card.width - composer.width) <= 1);
  }
  if (process.env.SCREENSHOTS) await page.screenshot({path: path.join(process.env.SCREENSHOTS, engine + '-sticky-' + name + '.png')});
  assert.deepEqual(errors, []);
  await page.close();
}

(async () => {
  const browser = await require('playwright')[engine].launch(engine === 'webkit' && process.env.WEBKIT_PATH
    ? {executablePath: process.env.WEBKIT_PATH} : {});
  try {
    await Promise.all([
      check(browser, 'desktop', {viewport: {width: 1164, height: 800}}),
      check(browser, 'phone', {viewport: {width: 390, height: 780}, isMobile: true, hasTouch: true}),
    ]);
    console.log(engine, 'sticky question checks passed');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
