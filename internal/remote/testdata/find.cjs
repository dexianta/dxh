// node internal/remote/testdata/find.cjs [chromium|webkit]
// Search inside one chat: words in any order, close spellings, and it lands on the word.
const assert = require('node:assert/strict');
const path = require('node:path');
const engine = process.argv[2] || 'chromium';

const filler = 'Here is the next section of the quarterly review, with nothing special in it.\n\n'.repeat(12);
const timeline = [];
for (let i = 0; i < 60; i++) {
  timeline.push({kind: 'user', text: 'Question number ' + i});
  let text = filler;
  if (i === 2) text += 'The **pineapple** budget was approved by the board.\n\n' + filler;
  if (i === 30) text += '- Confirm the `migration` order\n- Rerun the deployment\n\n```sh\necho first\n./scripts/deploy-prod.sh --fast\n```\n\n' + filler;
  if (i === 40) timeline.push({kind: 'tool', tool: {id: 't', name: 'shell', info: 'grep walrus notes.txt', state: 'done'}});
  if (i === 50) text += 'Before release, check the order of every migration again.\n\n' + filler;
  timeline.push({kind: 'assistant', text});
}

async function check(browser, name, options) {
  const page = await browser.newPage({...options, serviceWorkers: 'block'});
  page.setDefaultTimeout(6000);
  const errors = [];
  page.on('pageerror', err => errors.push(err.message));
  const task = {id: 'a', task_id: 'a', name: 'Report', cwd: '/reports', state: 'idle', harness: 'codex', kind: 'task', timeline};
  let sync;
  await page.route('https://dxh.test/**', r => r.fulfill({path: path.join(__dirname, '../web/index.html'), contentType: 'text/html'}));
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
  await el('.user-bubble').last().waitFor({state: 'attached'});
  if (await el('#drawer.open').count()) await el('.sess-item').first().click();
  const input = el('#chatFindInput');
  const count = text => page.waitForFunction(text => document.getElementById('chatFindCount').textContent === text, text);
  // The words highlighted as the current match, once they are on screen and below the search bar.
  const landsOn = want => page.waitForFunction(want => {
    const ranges = [...(CSS.highlights?.get('find-now') || [])];
    if (ranges.map(r => r.toString()).join('|') !== want) return false;
    const box = ranges[0].getBoundingClientRect();
    const view = document.getElementById('timeline').getBoundingClientRect();
    const bar = document.getElementById('chatFindBar').getBoundingClientRect();
    return box.height > 0 && box.top >= Math.max(view.top, bar.bottom) && box.bottom <= view.bottom;
  }, want);

  await el('#btnHeaderActions').click();
  await el('#btnFindTop', {hasText: 'Search this chat'}).click();

  // An old turn that isn't on the page yet, and a word in bold.
  assert.equal(await el('.turn').count(), 24);
  await input.fill('PINEAPPLE budget');
  await count('1/1');
  await landsOn('pineapple|budget');
  assert.ok(!/New content/.test(await el('#jumpBottomBtn').innerText()), 'older turns are not new content');

  // Any order; the newest first, then older ones.
  await input.fill('order migration');
  await count('1/2');
  await landsOn('order|migration');
  await input.press('Enter');
  await count('2/2');
  await landsOn('migration|order');
  await el('#btnFindNext').click();
  await count('1/2');
  await el('#btnFindPrev').click();
  await count('2/2');
  await input.press('Shift+Enter');
  await count('1/2');

  // One line of a code block, and part of a word.
  await input.fill('deploy-prod');
  await count('1/1');
  await landsOn('deploy-prod');

  // Folded tool steps open when the match is inside.
  await input.fill('walrus');
  await count('1/1');
  await landsOn('walrus');

  // Typos.
  await input.fill('pinaeple');
  await count('≈ 1/1');
  await landsOn('pineapple');
  if (process.env.SCREENSHOTS) {
    await input.fill('order migration');
    await landsOn('order|migration');
    await page.screenshot({path: path.join(process.env.SCREENSHOTS, engine + '-find-' + name + '.png')});
  }
  await input.fill('zebra crossing');
  await count('none');

  // A reply that streams in while searching joins the matches without moving the page.
  await input.fill('order migration');
  await count('1/2');
  await landsOn('order|migration');
  await page.waitForTimeout(150);
  // What is being read, rather than the scroll position: turns above may still get their real height.
  const place = () => page.evaluate(() => [...CSS.highlights.get('find-now')][0].getBoundingClientRect().top);
  const top = await place();
  task.timeline = [...timeline, {kind: 'user', text: 'And now?'}, {kind: 'assistant', text: 'The migration order is final.'}];
  sync();
  await count('2/3');
  const moved = await place() - top;
  assert.ok(Math.abs(moved) <= 1, 'the match stays where it is, not ' + moved + 'px away');
  await el('#btnFindNext').click();
  await count('1/3');
  await landsOn('migration|order');

  await input.press('Escape');
  await el('#chatFindBar').waitFor({state: 'hidden'});
  assert.equal(await page.evaluate(() => CSS.highlights?.size || 0), 0, 'nothing stays highlighted');

  // Typed as a command, under either name.
  for (const command of ['/grep', '/find']) {
    await el('#promptInput').fill(command + ' pineapple');
    await el('#btnSend').click();
    await count('1/1');
    await landsOn('pineapple');
    assert.equal(await input.inputValue(), 'pineapple');
    await input.press('Escape');
  }

  // The keyboard way in, on a computer.
  if (!options.isMobile) {
    const mac = await page.evaluate(() => /Mac/.test(navigator.platform));
    await page.keyboard.press(mac ? 'Meta+f' : 'Control+f');
    await el('#chatFindBar').waitFor();
    assert.equal(await page.evaluate(() => document.activeElement.id), 'chatFindInput');
  }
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
    console.log(engine, 'search checks passed');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
