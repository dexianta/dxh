// node internal/remote/testdata/drawer-pages.cjs [chromium|webkit]
const assert = require('node:assert/strict');
const path = require('node:path');
const engine = process.argv[2] || 'chromium';

async function check(browser, width) {
  const page = await browser.newPage({
    viewport: {width, height: width < 500 ? 640 : 840}, serviceWorkers: 'block',
    hasTouch: width < 500, colorScheme: width < 500 ? 'light' : 'dark',
  });
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on('pageerror', err => errors.push(err.message));
  await page.addInitScript(() => {
    let first = true;
    Object.defineProperty(navigator, 'mediaDevices', {
      value: {getUserMedia: async () => {
        if (!first) throw new Error('test camera unavailable');
        first = false;
        return new Promise(resolve => {
          window.allowCamera = () => resolve({getTracks: () => [{stop: () => { window.cameraStopped = true; }}]});
        });
      }},
    });
  });
  await page.route('https://dxh.test/**', r => r.fulfill({
    path: path.join(__dirname, '../web/index.html'), contentType: 'text/html',
  }));
  await page.route('**/jsqr.min.js*', r => r.fulfill({path: path.join(__dirname, '../web/jsqr.min.js')}));
  await page.route('**/icons/*', r => r.fulfill({
    path: path.join(__dirname, '../web/icons', path.basename(new URL(r.request().url()).pathname)),
  }));
  const sessions = Array.from({length: 42}, (_, i) => ({
    id: 's'+i, task_id: 's'+i, name: 'Report '+i, kind: 'task', cwd: '/reports',
    state: 'idle', harness: 'codex',
  }));
  const task = {...sessions[0], folder: 'Reports', timeline: [
    {kind: 'user', text: 'What’s left to review in the quarterly report?'},
    {kind: 'assistant', text: 'The sales figures are ready. The remaining step is to check the budget totals against the finance sheet.'},
  ]};
  const parked = [{kind: 'note', id: 'n', title: 'Review budget', note: 'Check the totals'}];
  let sync;
  await page.routeWebSocket(/ws\/client/, ws => {
    const send = msg => ws.send(JSON.stringify(msg));
    sync = () => send({type: 'state_sync', task, parked, sessions, default_task_id: task.id});
    ws.onMessage(data => {
      const {type} = JSON.parse(data);
      if (type === 'get_usage') {
        const now = new Date();
        const mkDaily = scale => Array.from({length: 14}, (_, i) => {
          const d = new Date(now);
          d.setDate(now.getDate() - (13 - i));
          const date = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
          const m = ((i % 5) + 1) * scale;
          return {date, input_tokens: m * 120000, output_tokens: m * 18000, cache_tokens: m * 4200000, messages: i + 1, sessions: (i % 3) + 1};
        });
        send({type: 'usage_data', usage: [
          {harness: 'codex', plan: 'prolite', windows: [{label: '5h', has_percent: true, used_percent: 36}], daily: mkDaily(2)},
          {harness: 'claude', plan: 'max', windows: [{label: '5h', has_percent: true, used_percent: 25}], daily: mkDaily(3)},
          {harness: 'agy', windows: [{label: '5h', has_percent: true, used_percent: 8}], daily: mkDaily(4)},
        ]});
      }
      if (type !== 'auth') return;
      send({type: 'auth_ok', online: true, host_name: 'Studio'});
      sync();
    });
  });
  const el = selector => page.locator(selector);
  const tap = selector => width < 500 ? el(selector).tap() : el(selector).click();
  const panel = async id => {
    await el('#drawer.open #drawerPage #' + id).waitFor();
    assert.equal(await el('#drawerCatalog').isVisible(), false);
    assert.equal(await el(':modal').count(), 0);
    assert.equal(await el('#btnDrawerBack').isVisible(), true);
    const metrics = await el('#' + id).evaluate(tool => {
      const t = tool.getBoundingClientRect();
      const d = tool.closest('#drawer').getBoundingClientRect();
      return [Math.abs(t.left - d.left), Math.abs(t.width - d.width), tool.scrollWidth - tool.clientWidth];
    });
    assert.ok(metrics.every(n => n <= 1), id + ' placement or overflow: ' + metrics);
    if (process.env.DRAWER_SHOTS) {
      await el('#drawer').screenshot({path: path.join(process.env.DRAWER_SHOTS, width + '-' + id + '.png')});
      if (id === 'notesSheet') await page.screenshot({path: path.join(process.env.DRAWER_SHOTS, width + '-notes-page.png')});
    }
  };
  await page.goto('https://dxh.test/r/mobiletest#' + 'x'.repeat(43));
  await el('.user-bubble').first().waitFor({state: 'attached'});
  // Wide screens keep the list beside the chat; ☰ hides and shows it.
  const docked = width >= 1100;
  const hide = () => tap(docked ? '#btnDrawer' : '#btnCloseDrawer');
  if (await el('#drawer.open').count()) await hide();
  await el('#promptInput').fill('Keep this draft');
  await tap('#btnDrawer');
  await el('#sessFilter').fill('Report');
  await el('#sessFilter').blur();
  const list = el('#sessList');
  const scroll = await list.evaluate(node => node.scrollTop = 90);
  assert.equal(await list.evaluate(node => node.scrollTop), scroll);
  const catalog = async () => {
    await el('#drawer.open #sessFilter').waitFor();
    assert.equal(await el('#sessFilter').inputValue(), 'Report');
    assert.equal(await list.evaluate(node => node.scrollTop), scroll);
    assert.equal(await el('#promptInput').inputValue(), 'Keep this draft');
  };
  await tap('#btnDrawerNotes');
  await panel('notesSheet');
  await el('#noteQuickInput').fill('Keep this note');
  sync();
  await tap('.note-card summary');
  await tap('[data-note-edit]');
  assert.equal(await el('#noteEditInput').inputValue(), 'Check the totals');
  await tap('#btnCancelNoteEdit');
  await tap('#btnDrawerBack');
  await catalog();
  await tap('#btnDrawerNotes');
  assert.equal(await el('#noteQuickInput').inputValue(), 'Keep this note');
  await page.keyboard.press('Escape');
  await catalog();
  await tap('#btnDrawerUsage');
  await el('.usage-card').nth(2).waitFor();
  await el('.usage-personal-card .usage-bar-col').nth(13).waitFor();
  await panel('usageSheet');
  await tap('.usage-personal-card [data-usage-filter="claude"]');
  await tap('.usage-personal-card [data-usage-direct="1"]');
  await tap('.usage-personal-card .usage-bar-col >> nth=6');
  await tap('.usage-personal-card [data-usage-filter=""]');
  await tap('.usage-personal-card [data-usage-direct="0"]');
  await panel('usageSheet');
  await tap('#btnRefreshUsage');
  await tap('#btnDrawerBack');
  await catalog();
  await tap('#btnSwitchHost');
  await panel('connectSheet');
  await tap('#btnConnectScan');
  await panel('qrSheet');
  await page.waitForFunction(() => window.allowCamera != null);
  await tap('#btnDrawerBack');
  await panel('connectSheet');
  await tap('#btnDrawerBack');
  await catalog();
  await tap('#btnDrawerScan');
  await panel('qrSheet');
  // The earlier permission request completes while a different scan is open.
  await page.evaluate(() => window.allowCamera());
  await page.waitForFunction(() => window.cameraStopped);
  await tap('#btnQRManual');
  await panel('connectSheet');
  await tap('#btnDrawerBack');
  await catalog();
  await tap('#btnDrawerTheme');
  await panel('themeSheet');
  await tap('#themeSheet button');
  await catalog();
  await page.evaluate(() => window.dispatchEvent(new Event('beforeinstallprompt', {cancelable: true})));
  await tap('#btnInstallApp');
  await panel('installSheet');
  await tap('#closeInstall');
  await catalog();
  await tap('#btnNewDrawer');
  await panel('newSheet');
  await page.setViewportSize({width, height: 320});
  await el('#newPrompt').fill('Review the budget');
  await el('#btnCancelNew').scrollIntoViewIfNeeded();
  await el('#btnDrawerBack').click({trial: true});
  await page.setViewportSize({width, height: width < 500 ? 640 : 840});
  await tap('#btnCancelNew');
  await catalog();
  await tap('#drawerHostCard');
  await panel('connectSheet');
  // Closing a tool must not flash the catalog during the drawer's exit.
  await el('#btnCancelConnect').evaluate(button => {
    button.addEventListener('click', () => {
      window.drawnAfterClose = new Promise(resolve => requestAnimationFrame(() => {
        const catalog = document.getElementById('drawerCatalog');
        resolve(catalog.getBoundingClientRect().right > 1 && getComputedStyle(catalog).visibility === 'visible');
      }));
    }, {once: true});
  });
  await tap('#btnCancelConnect');
  assert.equal(await page.evaluate(() => window.drawnAfterClose), docked);
  if (!docked) {
    await el('#drawer.open').waitFor({state: 'detached'});
    await tap('#btnDrawer');
  }
  await catalog();
  await hide();
  await el('#drawer.open').waitFor({state: 'detached'});
  // Opening the same tools from the chat must still work outside the drawer.
  await tap('#btnHeaderActions');
  await tap('#btnNotesTop');
  await el('body > #notesSheet.open').waitFor();
  await tap('#btnCloseNotes');
  assert.equal(await el('#promptInput').inputValue(), 'Keep this draft');
  assert.deepEqual(errors, []);
  await page.close();
}

(async () => {
  const browser = await require('playwright')[engine].launch(engine === 'webkit' && process.env.WEBKIT_PATH
    ? {executablePath: process.env.WEBKIT_PATH} : {});
  try {
    for (const width of [1366, 320]) await check(browser, width);
    console.log(engine, 'drawer pages passed');
  } finally { await browser.close(); }
})().catch(err => {console.error(err); process.exitCode = 1;});
