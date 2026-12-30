// node internal/remote/testdata/multi-topic.cjs [chromium|webkit]
// Verifies multi-topic shared agents in PWA Topics panel:
// - Secondary topics retain accurate live status pills (working / sub-agent count)
// - Shared agents appear as clickable chips (data-hq-ref) under secondary topics without duplicating [data-hq] rows
// - Primary agent row shows "+N topics" badge; clicking a shared chip opens that agent session.
const assert = require('node:assert/strict');
const path = require('node:path');
const engine = process.argv[2] || 'chromium';

(async () => {
  const browser = await require('playwright')[engine].launch(
    process.env.PLAYWRIGHT_EXECUTABLE_PATH ? { executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH } : {}
  );
  const errors = [];
  const at = m => new Date(Date.now() - m * 60000).toISOString();

  const mainTask = {
    id: 'main1', task_id: 'main1', name: 'Main Chat', cwd: '/code/dxh', folder: 'dxh',
    state: 'idle', harness: 'agy', kind: 'task',
    timeline: [{ kind: 'user', text: 'check topics', timestamp: at(10) }, { kind: 'assistant', text: 'ok', timestamp: at(9) }],
  };
  const astra = {
    id: 'ag1', task_id: 'ag1', name: 'ds-e2e-astra', cwd: '/code/dxh', folder: 'dxh',
    hq_root: 'main1', state: 'running', harness: 'codex', kind: 'task',
    last_activity: 'writing cleanup tests', updated_at: at(1), hq_message_at: at(1),
    timeline: [{ kind: 'user', text: 'clean up vsh', timestamp: at(5) }],
  };
  const fable = {
    id: 'ag2', task_id: 'ag2', name: 'vsh-fable', cwd: '/code/dxh', folder: 'dxh',
    hq_root: 'main1', state: 'idle', unread: true, harness: 'claude', kind: 'task',
    summary: 'Reviewed VSH cleanup', updated_at: at(3), hq_message_at: at(3),
    timeline: [{ kind: 'user', text: 'review', timestamp: at(4) }],
  };
  const topics = [
    { slug: 'vsh-slim', title: 'VSH Retirement vs Slim', status: 'active', summary: 'Astra implementing cleanup', updated_at: at(1), task_ids: ['main1', 'ag1', 'ag2'] },
    { slug: 'rssb-data', title: 'RSSB Historical Data', status: 'active', summary: 'Pipeline check', updated_at: at(4), task_ids: ['main1', 'ag1', 'ag2'] },
    { slug: 'vsh-routing', title: 'VSH Saved-Read Routing', status: 'active', summary: 'Routing checks', updated_at: at(7), task_ids: ['main1', 'ag1'] },
  ];

  async function check(viewport, mobile) {
    const page = await browser.newPage({
      viewport,
      serviceWorkers: 'block',
      ...(mobile ? { hasTouch: true, isMobile: engine !== 'firefox' } : {}),
    });
    page.setDefaultTimeout(6000);
    page.on('pageerror', err => errors.push(err.message));

    const tasks = { main1: mainTask, ag1: astra, ag2: fable };
    let activeId = 'main1';
    await page.route('https://dxh.test/**', r => r.fulfill({
      path: path.join(__dirname, '../web/index.html'), contentType: 'text/html',
    }));
    await page.routeWebSocket(/ws\/client/, ws => {
      const send = msg => ws.send(JSON.stringify(msg));
      const sync = () => {
        const cur = tasks[activeId];
        send({
          type: 'state_sync',
          task: cur,
          sessions: [mainTask, astra, fable].map(s => ({ ...s, timeline: undefined })),
          hq_topics: topics,
          default_task_id: activeId,
        });
      };
      ws.onMessage(data => {
        const msg = JSON.parse(data);
        if (msg.type === 'auth') {
          send({ type: 'auth_ok', online: true, host_name: 'Studio' });
          sync();
        } else if (msg.type === 'select_task' && tasks[msg.task_id]) {
          activeId = msg.task_id;
          sync();
        }
      });
    });

    await page.goto('https://dxh.test/r/mobiletest#' + 'x'.repeat(43));
    await page.locator('.user-bubble').first().waitFor();
    if (await page.locator('#drawer.open').count()) await page.locator('.sess-item').first().click();

    if (mobile) {
      await page.locator('#hqAgents').click();
      await page.locator('#hqDialog[open] #hqList').waitFor();
    } else {
      await page.locator('#hqRail #hqList').waitFor();
    }

    // Each unique worker still renders only ONCE as [data-hq].
    assert.equal(await page.locator('#hqList [data-hq]').count(), 2);

    // Primary agent row for ds-e2e-astra indicates it spans 2 additional topics ("+2 topics").
    const astraRow = page.locator('#hqList [data-hq="ag1"]');
    await astraRow.locator('.hq-multi-topics', { hasText: '+2 topics' }).waitFor();

    // Secondary topic "RSSB Historical Data" shows accurate pills (1 working, 2 sub-agents) AND clickable shared chips!
    const rssbCard = page.locator('#hqList .hq-topic[data-topic="rssb-data"]');
    await rssbCard.locator('.hq-live-pill', { hasText: '1 working' }).waitFor();
    await rssbCard.locator('.hq-meta-pill', { hasText: '2 sub-agents' }).waitFor();
    assert.equal(await rssbCard.locator('.hq-shared-chip').count(), 2);
    await rssbCard.locator('.hq-shared-chip[data-hq-ref="ag1"]', { hasText: 'ds-e2e-astra' }).waitFor();
    await rssbCard.locator('.hq-shared-chip[data-hq-ref="ag2"]', { hasText: 'vsh-fable' }).waitFor();

    // Walking pixel invariant matches hq.cjs: every .px-status inside #hqList lives under .hq-live.
    const totalPx = await page.locator('#hqList .px-status').count();
    const livePx = await page.locator('#hqList .hq-live .px-status.running').count();
    assert.equal(totalPx, livePx, 'every .px-status inside #hqList should be a live running indicator');

    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, `no overflow at ${viewport.width}px`);

    // Clicking the shared chip under RSSB Historical Data jumps directly to ds-e2e-astra!
    await rssbCard.locator('.hq-shared-chip[data-hq-ref="ag1"]').click();
    await page.locator('#sessTitle', { hasText: 'ds-e2e-astra' }).waitFor();

    await page.close();
  }

  try {
    await check({ width: 390, height: 844 }, true);
    await check({ width: 320, height: 640 }, true);
    await check({ width: 1280, height: 800 }, false);
    assert.deepEqual(errors, [], 'Unexpected page errors: ' + errors.join('; '));
    console.log('multi-topic checks passed:', engine);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
