// Optional browser smoke test. With Playwright and its browsers installed, run
// node internal/remote/testdata/workspace-mobile.cjs [chromium|webkit] [--pages] (make pwa-pages first)
const assert = require('node:assert/strict');
const { createCipheriv, createHmac, randomBytes } = require('node:crypto');
const path = require('node:path');
const playwright = require('playwright');

const artifact = 'dxh-artifact://' + 'a'.repeat(64) + '/phone.png';
const artifactData = require('node:fs').readFileSync(path.join(__dirname, '../web/icons/icon-180.png')).toString('base64');
const sentArt1 = 'dxh-artifact://' + 'b'.repeat(64) + '/sent-one.png';
const sentArt2 = 'dxh-artifact://' + 'c'.repeat(64) + '/sent-two.png';
const sentData2 = require('node:fs').readFileSync(path.join(__dirname, '../web/icons/icon-192.png')).toString('base64');
const pages = process.argv.includes('--pages');
const app = 'https://pages.test/dxh/';
const pagesDir = path.resolve(__dirname, '../../../dist/pages');
const origin = 'https://dxh.test';
const key = randomBytes(32).toString('base64url');
const derive = purpose => createHmac('sha256', key).update(purpose).digest();
const bearer = 'Bearer ' + derive('dxh-relay-auth-v1').toString('base64url');
const hosts = ['MacBook', 'Office Mac mini', 'Studio'].map((name, i) => ({
  name, tunnel_id: 'machine' + i, secret: randomBytes(24).toString('base64url'),
  // Task IDs are local to a host. Never let them identify drafts by themselves.
  sessions: [{
    id: 'a', task_id: 'a', kind: 'task', harness: 'codex', state: 'idle',
    // Keep these fixtures older than the streamed rows checked in Recent.
    name: ['Build app', 'Review changes', 'Docs'][i], updated_at: new Date(Date.now() - 120000).toISOString(),
  }],
}));

function packet(host) {
  const iv = randomBytes(12);
  const c = createCipheriv('aes-256-gcm', derive('dxh-e2e-aes256-v1'), iv);
  const ct = Buffer.concat([c.update(JSON.stringify(host)), c.final(), c.getAuthTag()]);
  return {
    tunnel_id: host.tunnel_id, online: host.name !== 'Studio' && !host.offline,
    iv: iv.toString('base64'), ct: ct.toString('base64'),
  };
}

async function checkComposer(page) {
  const prompt = page.locator('#promptInput');
  const timeline = page.locator('#timeline');
  const assertFits = async bottom => {
    await page.waitForFunction(edge => {
      const box = document.querySelector('#composerBox').getBoundingClientRect();
      const send = document.querySelector('#btnSend').getBoundingClientRect();
      const chat = document.querySelector('#timeline');
      return box.bottom <= edge - 6 && send.bottom <= box.bottom && send.top >= box.top &&
        chat.scrollHeight - chat.scrollTop - chat.clientHeight <= 1;
    }, bottom);
  };
  await page.setViewportSize({width: 450, height: 892});
  await prompt.tap();
  await timeline.evaluate(chat => { chat.scrollTop = chat.scrollHeight; });
  // During keyboard animation the visual viewport can still include the
  // last 24px behind the keyboard. Only the keyboard boundary has moved.
  await page.evaluate(() => {
    Object.defineProperty(visualViewport, 'height', {configurable: true, value: 547});
    visualViewport.dispatchEvent(new Event('resize'));
    navigator.virtualKeyboard.boundingRect = new DOMRect(0, 523, 450, 369);
    navigator.virtualKeyboard.dispatchEvent(new Event('geometrychange'));
  });
  await assertFits(523);
  // Layout caught up. Clear the keyboard bounds while the visual viewport lags.
  await page.setViewportSize({width: 450, height: 523});
  await page.evaluate(() => {
    navigator.virtualKeyboard.boundingRect = new DOMRect();
    navigator.virtualKeyboard.dispatchEvent(new Event('geometrychange'));
  });
  await prompt.fill('A longer draft\n'.repeat(12));
  await assertFits(523);
  await page.evaluate(() => {
    delete visualViewport.height;
    visualViewport.dispatchEvent(new Event('resize'));
  });
  await page.setViewportSize({width: 320, height: 330});
  await prompt.fill('/');
  await page.locator('#slashMenu').waitFor();
  await assertFits(330);
  await prompt.fill('');
  await page.waitForFunction(() => document.querySelector('#timeline').scrollTop > 200);
  await timeline.evaluate(chat => { chat.scrollTop = 90; });
  await page.locator('#jumpBottomBtn.show').waitFor();
  await prompt.blur();
  await page.setViewportSize({width: 320, height: 780});
  await page.waitForFunction(() => document.querySelector('.app').clientHeight === 780);
  assert.equal(await timeline.evaluate(chat => chat.scrollTop), 90);
}

// Sessions can close while they are in the back and forward history. Starts and ends on the
// Office Mac mini, with the MacBook behind it.
async function checkClosedVisits(page) {
  const el = selector => page.locator(selector);
  const title = text => el('#sessTitle').getByText(text, {exact: true}).waitFor();
  const back = name => el(`#btnNavBack[aria-label="${name ? 'Back to ' + name : 'Back'}"]`);
  const forward = name => el(`#btnNavForward[aria-label="${name ? 'Forward to ' + name : 'Forward'}"]`);
  const attached = {state: 'attached'};
  // The page asks for the directory again when it comes back into view.
  const refresh = async () => {
    const answered = page.waitForResponse(res => res.url().endsWith('/api/workspace') && res.request().method() === 'GET');
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    await answered;
    await page.waitForTimeout(100);
  };
  const mac = hosts[0];
  const macSessions = mac.sessions;
  const other = {...macSessions[0], id: 'other', task_id: 'other', name: 'Other work'};

  // A list that was cut short doesn't show that a session closed, so it is still offered.
  await back('MacBook · Build app').waitFor();
  mac.sessions = [other];
  mac.session_count = 2;
  await refresh();
  await back('MacBook · Build app').waitFor();
  // It did close: the session that opens instead takes its place, and forward still works.
  await back('MacBook · Build app').tap();
  await title('Other work');
  await el('#toast').getByText('Session no longer available').waitFor();
  await forward('Office Mac mini · Review changes').waitFor();
  await back('').waitFor(attached);
  assert.ok(await back('').isDisabled(), 'every session behind it has closed');
  delete mac.session_count;
  await forward('Office Mac mini · Review changes').tap();
  await title('Review changes');
  await back('MacBook · Other work').waitFor();

  // The other computer going offline takes the arrow away, and it returns with it.
  mac.offline = true;
  await refresh();
  await back('').waitFor(attached);
  delete mac.offline;
  await refresh();
  await back('MacBook · Other work').waitFor();

  // Closed on the other computer while this one is on screen: skipped for the one before it.
  mac.sessions = macSessions;
  await refresh();
  await back('MacBook · Build app').waitFor();
  mac.sessions = [];
  await refresh();
  await back('').waitFor(attached);
  assert.ok(await back('').isDisabled(), 'nothing is left to go back to');
  mac.sessions = macSessions;
  await refresh();
  await back('MacBook · Build app').waitFor();
}

async function check(browser) {
  const page = await browser.newPage({
    viewport: {width: 320, height: 780}, isMobile: true, hasTouch: true, serviceWorkers: 'block',
  });
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', {value: {readText: async () => ''}});
    const keyboard = new EventTarget();
    keyboard.boundingRect = new DOMRect();
    Object.defineProperty(navigator, 'virtualKeyboard', {value: keyboard});
  });
  if (pages) {
    await page.route('https://pages.test/**', route => {
      const url = route.request().url();
      assert.ok(url.startsWith(app));
      assert.ok(!url.includes(key));
      assert.ok(!route.request().headers().authorization);
      return route.fulfill({ path: path.join(pagesDir, new URL(url).pathname.slice(5) || 'index.html') });
    });
  }
  await page.route(origin + '/**', route => {
    const req = route.request();
    if (pages) {
      const headers = {
        'Access-Control-Allow-Origin': new URL(app).origin, 'Access-Control-Allow-Headers': 'Authorization, If-None-Match',
      };
      assert.equal(new URL(req.url()).pathname, '/api/workspace');
      assert.ok(!req.headers().referer && !req.url().includes(key));
      if (req.method() === 'OPTIONS') return route.fulfill({status: 204, headers});
      if (req.headers().authorization !== bearer) return route.fulfill({status: 401, headers});
      return route.fulfill({json: hosts.map(packet), headers});
    }
    switch (new URL(req.url()).pathname) {
      case '/':
        return route.fulfill({path: path.join(__dirname, '../web/index.html'), contentType: 'text/html'});
      case '/api/workspace':
        if (req.headers().authorization !== bearer) return route.fulfill({status: 401});
        return route.fulfill({json: hosts.map(packet)});
      default:
        return route.fulfill({json: {}});
    }
  });
  let updateSessions;
  const setModelCalls = [];
  const sampleModels = [
    {
      harness: 'agy',
      effort_label: 'Thinking',
      live: true,
      models: [
        {id: 'gemini-4-neon', label: 'Gemini 4 Neon', default_effort: 'high', efforts: ['low', 'medium', 'high', 'xhigh'], combine_effort: true, is_default: true},
        {id: 'gemini-pro-orchestrator', label: 'Orchestrator (Carbon)', default_effort: '', efforts: []},
      ],
    },
    {
      harness: 'codex',
      effort_label: 'Reasoning',
      live: true,
      models: [
        {id: 'gpt-5.3-codex', label: 'gpt-5.3-codex', default_effort: 'medium', efforts: ['low', 'medium', 'high', 'xhigh'], is_default: true},
        {id: 'o3', label: 'o3', default_effort: 'high', efforts: ['low', 'medium', 'high', 'xhigh']},
      ],
    },
    {
      harness: 'claude',
      effort_label: 'Effort',
      live: true,
      models: [
        {id: 'claude-opus-5-5', label: 'Claude Opus 5.5', default_effort: 'high', efforts: ['low', 'medium', 'high', 'xhigh', 'max'], is_default: true},
        {id: 'claude-haiku-5-5', label: 'Claude Haiku 5.5', default_effort: 'low', efforts: []},
      ],
    },
  ];
  await page.routeWebSocket(/ws\/client/, ws => {
    assert.equal(new URL(ws.url()).origin, 'wss://dxh.test');
    const id = new URL(ws.url()).searchParams.get('tunnel');
    const host = hosts.find(h => h.tunnel_id === id);
    if (host === hosts[0]) {
      updateSessions = sessions => ws.send(JSON.stringify({type: 'task_update', sessions}));
    }
    const buildStateSync = task => ({
      type: 'state_sync', sessions: host.sessions, default_task_id: task.id, models: sampleModels,
      task: {...task, timeline: Array.from({length: 24}, (_, i) => {
        if (i === 20) {
          return {
            kind: 'user', text: '▸ 📎 1 image(s) (10 KB)',
            attachments: [{ref: sentArt1, name: 'sent-one.png', mime_type: 'image/png', size: 10240}],
          };
        }
        if (i === 22) {
          return {
            kind: 'user', text: '▸ 📎 2 image(s) (22 KB)\nMessage 22',
            attachments: [
              {ref: sentArt1, name: 'sent-one.png', mime_type: 'image/png', size: 10240},
              {ref: sentArt2, name: 'sent-two.png', mime_type: 'image/png', size: 12288},
            ],
          };
        }
        return {
          kind: i % 2 ? 'assistant' : 'user', text: i === 23 ? '[Phone mockup](' + artifact + ')' : 'Message ' + i,
        };
      })},
    });
    ws.onMessage(data => {
      const msg = JSON.parse(data);
      if (msg.type === 'auth') {
        ws.send(JSON.stringify({type: 'auth_ok', online: true, host_name: host.name}));
        ws.send(JSON.stringify(buildStateSync(host.sessions[0])));
      } else if (msg.type === 'read_file' && msg.path === artifact) {
        assert.ok(host.sessions.some(s => s.id === msg.task_id));
        ws.send(JSON.stringify({type: 'file_content', req_id: msg.req_id, ok: true, file: {
          name: 'phone.png', path: artifact, image_data: artifactData, mime_type: 'image/png',
        }}));
      } else if (msg.type === 'read_file' && (msg.path === sentArt1 || msg.path === sentArt2)) {
        assert.ok(host.sessions.some(s => s.id === msg.task_id));
        const isTwo = msg.path === sentArt2;
        ws.send(JSON.stringify({type: 'file_content', req_id: msg.req_id, ok: true, file: {
          name: isTwo ? 'sent-two.png' : 'sent-one.png',
          path: msg.path,
          image_data: isTwo ? sentData2 : artifactData,
          mime_type: 'image/png',
          size: isTwo ? 12288 : 10240,
        }}));
      } else if (msg.type === 'get_models') {
        ws.send(JSON.stringify({type: 'models_data', req_id: msg.req_id, models: sampleModels, loading: false}));
      } else if (msg.type === 'set_model') {
        setModelCalls.push({task_id: msg.task_id, model: msg.model, effort: msg.effort});
        const target = host.sessions.find(s => s.id === msg.task_id) || host.sessions[0];
        target.model = msg.model;
        target.effort = msg.effort;
        ws.send(JSON.stringify({type: 'action_result', req_id: msg.req_id, ok: true, task_id: target.id, message: 'Model updated'}));
        ws.send(JSON.stringify(buildStateSync(target)));
      }
    });
  });

  const el = selector => page.locator(selector);
  const tap = selector => el(selector).tap();
  const draft = el('#promptInput');
  if (pages) {
    await page.goto(app);
    if (process.env.TEST_QR_GENERATOR) {
      const buffer = require('node:child_process').execFileSync(process.env.TEST_QR_GENERATOR, [origin + '/#workspace=' + key]);
      await tap('#btnEmptyScan');
      await el('#qrFileInput').setInputFiles({name: 'code.png', mimeType: 'image/png', buffer});
    } else {
      await tap('#btnEmptyConnect');
      await el('#connectUrlInput').fill(origin + '/#workspace=' + key);
      await tap('#btnDoConnect');
    }
  } else {
    await page.goto(origin + '/#workspace=' + key);
  }
  await el('#drawer.open').waitFor();
  await el('#sessTitle').getByText('Build app').waitFor();
  assert.equal(new URL(page.url()).hash, '');
  assert.equal(await el('#sessList').isVisible(), false);
  await tap('#btnSwitchHost');
  await el('#drawerPage #connectSheet.open').waitFor();
  await tap('#btnDrawerBack');
  await el('#machineFilters').waitFor();
  await tap('[data-machine=machine0]');
  await el('#catalogScope').getByText('MacBook', {exact:true}).waitFor();
  assert.equal(await el('#sessList .sess-item').count(), 1);
  assert.equal(await el('.sess-item .sess-host').isVisible(), false);
  await tap('#btnBrowseCatalogHosts');
  await el('[data-machine=""]').waitFor();
  assert.match(await el('#machineFilters').innerText(), /2\/3 online/);
  await tap('[data-machine=""]');
  assert.equal(await el('.sess-item').count(), 2);
  const sessionLabels = await el('.sess-item').evaluateAll(items => items.map(item => {
    const host = item.querySelector('.sess-host');
    const name = item.querySelector('.sess-name');
    return {
      host: host.textContent,
      color: getComputedStyle(host).color,
      stacked: host.getBoundingClientRect().bottom <= name.getBoundingClientRect().top,
    };
  }));
  assert.deepEqual(sessionLabels.map(row => row.host).sort(), ['MacBook', 'Office Mac mini']);
  assert.ok(sessionLabels.every(row => row.stacked));
  assert.notEqual(sessionLabels[0].color, sessionLabels[1].color);
  // Needs you comes first, then running, alphabetical as output streams, then newest first.
  const baseMs = Date.now();
  const rows = [
    ['z', 'Zulu', 'running', -60000], ['b', 'alpha', 'running', -30000], ['c', 'alpha', 'running', -10000],
    ['d', 'Deploy', 'needs_input', -5000], ['e', 'backup', 'needs_input', -20000],
    ['f', 'Zoom', 'idle', -5000], ['g', 'archive', 'idle', -20000],
  ].map(([id, name, state, delta]) => ({
    ...hosts[0].sessions[0], id, task_id: id, name, state, updated_at: new Date(baseMs + delta).toISOString(),
  }));
  for (const [i, order] of [rows, [...rows].reverse()].entries()) {
    const stamp = new Date(baseMs + (i + 1) * 10000).toISOString();
    updateSessions([...hosts[0].sessions, {...order[0], updated_at: stamp}, ...order.slice(1)]);
    await el('.sess-name').getByText('Deploy').waitFor();
    if (i === 0) await tap('.folder-more');
    await el(`.sess-item .sess-time[data-rel-ts="${stamp}"]`).waitFor();
    const names = await el('.sess-name').allTextContents();
    assert.deepEqual(names.slice(0, 5), ['Deploy', 'backup', 'alpha', 'alpha', 'Zulu']);
    assert.deepEqual(names.slice(5, 7), i === 0 ? ['Zoom', 'archive'] : ['archive', 'Zoom']);
    const ids = await el('.sess-item').evaluateAll(items => items.map(b => b.dataset.skey.split(':')[3]));
    assert.deepEqual(ids.slice(2, 5), ['b', 'c', 'z']);
  }
  // Back and forward: start -> Deploy -> backup -> Deploy -> start -> Deploy.
  const startTitle = await el('#sessTitle').textContent();
  await tap('#btnCloseDrawer');
  await el('#attnPill').waitFor();
  await tap('#attnPill');
  await el('#sessTitle').getByText('Deploy').waitFor();
  await el(`#btnNavBack[aria-label="Back to ${startTitle}"]`).waitFor();
  assert.equal(await el('#btnNavForward').isVisible(), false, 'nowhere to go forward yet');
  await el('#attnPill').waitFor();
  await tap('#attnPill');
  await el('#sessTitle').getByText('backup').waitFor();
  await tap('#btnNavBack[aria-label="Back to Deploy"]');
  await el('#sessTitle').getByText('Deploy').waitFor();
  await el('#btnNavForward[aria-label="Forward to backup"]').waitFor();
  const titleBox = await el('#sessTitle').boundingBox();
  assert.ok(titleBox.width >= 60, 'the title keeps its room beside both arrows: ' + titleBox.width);
  await tap(`#btnNavBack[aria-label="Back to ${startTitle}"]`);
  await el('#sessTitle').getByText(startTitle).waitFor();
  await tap('#btnNavForward');
  await el('#sessTitle').getByText('Deploy').waitFor();
  // Opening something else from here drops the way forward.
  await el('#btnNavForward[aria-label="Forward to backup"]').waitFor();
  await tap('#btnDrawer');
  await page.locator('.sess-item', {has: page.locator('.sess-name', {hasText: startTitle})}).first().click();
  await el('#sessTitle').getByText(startTitle).waitFor();
  await el('#btnNavBack[aria-label="Back to Deploy"]').waitFor();
  assert.equal(await el('#btnNavForward').isVisible(), false, 'a new visit clears forward');
  await tap('#btnDrawer');
  updateSessions(hosts[0].sessions);
  await el('.sess-name').getByText('Zulu').waitFor({state: 'detached'});
  for (const id of ['btnNavBack', 'btnNavForward']) {
    assert.ok(await page.locator('#' + id).isDisabled(), id + ' skips sessions closed on this computer');
  }
  await tap('#btnBrowseCatalogHosts');
  await tap('[data-machine=machine2]');
  await page.getByText('Studio is offline.').waitFor();
  await tap('.drawer-empty button');
  await tap('[data-machine=""]');
  await tap('#btnCloseDrawer');
  await page.getByRole('button', {name: 'Phone mockup'}).tap();
  await page.waitForFunction(() => document.querySelector('#fileViewerBody img')?.naturalWidth === 180);
  await page.getByRole('button', {name: 'Actual size'}).tap();
  assert.equal(await page.locator('#fileViewerBody .actual-size').count(), 1);
  assert.equal(await page.getByRole('link', {name: 'Save image'}).getAttribute('download'), 'phone.png');
  const [download] = await Promise.all([
    page.waitForEvent('download'), page.getByRole('link', {name: 'Save image'}).tap(),
  ]);
  assert.equal(require('node:fs').readFileSync(await download.path()).toString('base64'), artifactData);
  await tap('#btnCloseFile');
  // Verify sent user image thumbnails loaded lazily via read_file and open in the lightbox.
  await page.waitForFunction(() => {
    const imgs = [...document.querySelectorAll('.sent-att-card.loaded img')];
    return imgs.length >= 2 && imgs.some(i => i.naturalWidth === 180) && imgs.some(i => i.naturalWidth === 192);
  });
  assert.equal(await el('#timelineInner').evaluate(node => node.textContent.includes('▸ 📎 2 image(s)')), false, 'redundant badge should be hidden when sent thumbnails render');
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), 'no horizontal overflow with sent image thumbnails');
  const sentMultiFirst = page.locator('.sent-atts.multi .sent-att-card').first();
  await sentMultiFirst.tap();
  await el('#attachmentPreview[open]').getByText('sent-one.png', {exact: true}).waitFor();
  await page.waitForFunction(() => document.getElementById('attachmentPreviewImage').naturalWidth === 180);
  await el('#attachmentPreviewCount').getByText('1 / 2', {exact: true}).waitFor();
  await tap('#btnAttPrevNext');
  await el('#attachmentPreview[open]').getByText('sent-two.png', {exact: true}).waitFor();
  await page.waitForFunction(() => document.getElementById('attachmentPreviewImage').naturalWidth === 192);
  await el('#attachmentPreviewCount').getByText('2 / 2', {exact: true}).waitFor();
  await tap('#btnAttPrevZoom');
  assert.equal(await el('#attachmentPreviewStage.actual-size').count(), 1);
  assert.equal(await el('#btnAttPrevSave').getAttribute('download'), 'sent-two.png');
  await el('#attachmentPreview').getByRole('button', {name: 'Done'}).tap();
  assert.equal(await el('#attachmentPreview').isVisible(), false);
  await checkComposer(page);
  await draft.fill('MacBook draft');
  await el('#imgFileInput').setInputFiles(['icon-180.png', 'icon-192.png'].map(name =>
    path.join(__dirname, '../web/icons', name)));
  const secondPreview = page.getByRole('button', {name: 'Preview icon-192.jpg'});
  await secondPreview.tap();
  await el('#attachmentPreview[open]').getByText('icon-192.jpg', {exact: true}).waitFor();
  await page.waitForFunction(() => document.getElementById('attachmentPreviewImage').naturalWidth === 192);
  assert.equal(await el('#attachmentPreviewImage').getAttribute('src'), await secondPreview.locator('img').getAttribute('src'));
  // Navigate to previous pending image via ‹ button, then back to 2/2.
  await el('#attachmentPreviewCount').getByText('2 / 2', {exact: true}).waitFor();
  await tap('#btnAttPrevPrev');
  await el('#attachmentPreview[open]').getByText('icon-180.jpg', {exact: true}).waitFor();
  await tap('#btnAttPrevNext');
  await el('#attachmentPreview[open]').getByText('icon-192.jpg', {exact: true}).waitFor();
  await el('#attachmentPreview').getByRole('button', {name: 'Done'}).tap();
  assert.equal(await el('#attachmentPreview').isVisible(), false);
  assert.equal(await draft.inputValue(), 'MacBook draft');
  assert.equal(await el('.attach-chip').count(), 2);
  await page.getByRole('button', {name: 'Remove icon-192.jpg'}).tap();
  await page.getByRole('button', {name: 'Remove icon-180.jpg'}).tap();
  assert.equal(await el('#attachStrip').isVisible(), false);
  await el('.topbar #hostBar').getByText('MacBook', {exact: true}).waitFor();
  await el('#hostBarDot.up').waitFor();
  assert.equal(await el('#hostBarState').isVisible(), false, 'online transport text (Relay) should stay hidden in the header');
  await tap('#btnHeaderActions');
  await tap('#btnNotesTop');
  await el('#notesSheet.open').waitFor();
  assert.equal(await el('#headerActions').isVisible(), false);
  await tap('#btnCloseNotes');
  await tap('#btnHeaderActions');
  await page.keyboard.press('Escape');
  await el('#headerActions').waitFor({state: 'hidden'});
  await tap('#btnHeaderActions');
  await tap('#btnControls');
  assert.equal(await el('#ctrlHarness').inputValue(), 'codex');
  assert.equal(await el('#ctrlPermissions').inputValue(), 'auto');
  assert.equal(await el('#ctrlModel').evaluate(node => node.tagName), 'SELECT');
  assert.equal(await el('#ctrlEffort').evaluate(node => node.tagName), 'SELECT');
  assert.equal(await el('#ctrlEffortLabel').innerText(), 'Reasoning');
  await el('#ctrlModel').selectOption('o3');
  assert.equal(await el('#ctrlEffort').inputValue(), 'high');
  await el('#ctrlEffort').selectOption('xhigh');
  assert.deepEqual(setModelCalls.slice(-2), [
    {task_id: 'a', model: 'o3', effort: 'high'},
    {task_id: 'a', model: 'o3', effort: 'xhigh'},
  ]);
  assert.ok(await el('#controlsSheet').evaluate(sheet => sheet.scrollWidth <= sheet.clientWidth));
  await tap('#btnControlsTheme');
  await page.getByText('Ember', {exact: true}).tap();
  await tap('#themeSheet button');
  await tap('#btnCloseControls');
  assert.equal(await draft.inputValue(), 'MacBook draft');
  await tap('#btnDrawer');
  await el('#sessFilter').fill('Review');
  // Simulate the software keyboard. Losing input focus on touch must not
  // shift the results between pointerup and click.
  await page.setViewportSize({width: 320, height: 410});
  await el('#machineFilters').waitFor({state: 'hidden'});
  await tap('.sess-item');
  await el('#sessTitle').getByText('Review changes').waitFor();
  assert.equal(await draft.inputValue(), '');
  assert.equal(await el('html').getAttribute('data-theme'), 'ember');
  await page.setViewportSize({width: 320, height: 780});
  // Back and forward cross computers too, and each keeps its draft.
  await tap('#btnNavBack[aria-label="Back to MacBook · Build app"]');
  await el('#sessTitle').getByText('Build app').waitFor();
  await page.waitForFunction(() => document.getElementById('promptInput').value === 'MacBook draft');
  await tap('#btnNavForward[aria-label="Forward to Office Mac mini · Review changes"]');
  await el('#sessTitle').getByText('Review changes').waitFor();
  assert.equal(await draft.inputValue(), '');
  await checkClosedVisits(page);

  await tap('#btnHeaderActions');
  await tap('#btnNewTop');
  await el('#newPrompt').fill('Review the build');
  await el('#newFolderCustom').fill('/office-only');
  await el('#newMachine').selectOption('machine0');
  await el('#newSheet.open').waitFor();
  assert.equal(await el('#newPrompt').inputValue(), 'Review the build');
  assert.equal(await el('#newFolderCustom').inputValue(), '');
  await tap('#btnCancelNew');
  assert.equal(await draft.inputValue(), 'MacBook draft');

  await tap('#hostBar');
  await tap('#btnPasteLink');
  await el('#connectUrlInput').fill(origin + '/#workspace=' + 'X'.repeat(43));
  page.once('dialog', dialog => dialog.accept());
  await tap('#btnDoConnect');
  await page.getByText(/Invalid workspace link/).waitFor();
  const saved = await page.evaluate(prefix => JSON.parse(localStorage.getItem(prefix + 'dxh_workspace_v1')), pages ? '/dxh/' : '');
  assert.equal(saved.key, key);
  if (pages) assert.equal(saved.relay, origin);
  assert.equal(await draft.inputValue(), 'MacBook draft');
  await tap('#btnDrawer');
  // Creating on a different host must keep the new-session form in the
  // drawer across the asynchronous host change, including on the way back.
  await tap('#btnBrowseCatalogHosts');
  for (const id of ['machine1', 'machine0']) {
    await tap('[data-machine=' + id + ']');
    await tap('#btnNewOnHost');
    await el('#drawerPage #newSheet.open').waitFor();
    assert.equal(await el('#newMachine').inputValue(), id);
    await tap('#btnCancelNew');
    await tap('#btnBrowseCatalogHosts');
  }
  await tap('[data-machine=""]');
  await page.evaluate(() => window.dispatchEvent(new Event('offline')));
  await tap('#btnBrowseCatalogHosts');
  assert.match(await el('#machineFilters').innerText(), /Unknown/);
  assert.equal(await el('#sessList').isVisible(), false);
  if (pages) {
    assert.equal(page.url(), app);
    await page.reload();
    await el('#sessTitle').getByText('Build app').waitFor();
    assert.equal(page.url(), app);
  }
  assert.deepEqual(errors, []);
}

(async () => {
  const engine = process.argv[2] || 'chromium';
  const browser = await playwright[engine].launch({executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH});
  try {
    await check(browser);
    console.log(engine, 'mobile workspace checks passed');
  } finally {
    await browser.close();
  }
})();
