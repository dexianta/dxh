// node internal/remote/testdata/agent-message.cjs [chromium|webkit]
// Cross-session agent messages ([Message from ...], [Reply from ...], [Side sub-agent ...]):
// clean sender header, stripped [dxh-meta: ...], Markdown rendering, folded by default when long
// on mobile & desktop, preserved across live state_sync, auto-expanded by /grep, skipped by ↑ recall.
const assert = require('node:assert/strict');
const path = require('node:path');
const engine = process.argv[2] || 'chromium';

(async () => {
  const browser = await require('playwright')[engine].launch(
    process.env.PLAYWRIGHT_EXECUTABLE_PATH ? { executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH } : {}
  );
  const errors = [];
  const at = m => new Date(Date.now() - m * 60000).toISOString();

  const longAstraReply =
    '[Reply from work-review-astra]: **GO — enable VSH on shared CF Work.**\n\n' +
    Array.from({ length: 24 }, (_, i) => `- Finding check ${i + 1}: verified bounded memory and safe fallback.`).join('\n') +
    '\n\nFinal secret needle: **pineapple-verdict-42**.\n\n' +
    '[dxh-meta: from="work-review-astra" id="t_1234" mode="reply" — Automatic reply from work-review-astra.]';

  const shortPeerMsg =
    '[Message from pixel-art]: Released v0.6.44, ready for rebase.\n\n' +
    '[dxh-meta: from="pixel-art" id="t_999" mode="async" — Sender is not blocked waiting.]';

  const sidePlusUser =
    '[Side sub-agent done: "add --interrupt flag" (agy, id:t_sub1)]\n' +
    'User asked: add --interrupt to dxh send\n' +
    'Result:\n' +
    Array.from({ length: 16 }, (_, i) => `- Updated file ${i + 1} with interrupt support.`).join('\n') +
    '\n---\nUser request:\nplease deploy now';

  const timeline = [
    { kind: 'user', text: 'first user prompt', timestamp: at(30) },
    { kind: 'assistant', harness: 'agy', text: 'Started checking.', timestamp: at(28) },
    { kind: 'user', text: longAstraReply, timestamp: at(20) },
    { kind: 'assistant', harness: 'agy', text: 'Deploying now.', timestamp: at(18) },
    { kind: 'user', text: shortPeerMsg, timestamp: at(10) },
    { kind: 'assistant', harness: 'agy', text: 'Rebased cleanly.', timestamp: at(9) },
    { kind: 'user', text: sidePlusUser, timestamp: at(4) },
    { kind: 'assistant', harness: 'agy', text: 'Deployed live.', timestamp: at(2) },
  ];

  async function runViewport(viewport, mobile) {
    const page = await browser.newPage({
      viewport,
      serviceWorkers: 'block',
      ...(mobile ? { hasTouch: true, isMobile: engine !== 'firefox' } : {}),
    });
    page.setDefaultTimeout(6000);
    page.on('pageerror', err => errors.push(err.message));

    let sendSync;
    const task = {
      id: 'chat1', task_id: 'chat1', name: 'Work deploy', cwd: '/code/dxh', folder: 'dxh',
      state: 'idle', harness: 'agy', kind: 'task', timeline,
    };
    await page.route('https://dxh.test/**', r => r.fulfill({
      path: path.join(__dirname, '../web/index.html'), contentType: 'text/html',
    }));
    await page.routeWebSocket(/ws\/client/, ws => {
      sendSync = (tl = timeline) => ws.send(JSON.stringify({
        type: 'state_sync',
        task: { ...task, timeline: tl },
        sessions: [{ ...task, timeline: undefined }],
        default_task_id: 'chat1',
      }));
      ws.onMessage(data => {
        if (JSON.parse(data).type !== 'auth') return;
        ws.send(JSON.stringify({ type: 'auth_ok', online: true, host_name: 'Studio' }));
        sendSync();
      });
    });

    await page.goto('https://dxh.test/r/mobiletest#' + 'x'.repeat(43));
    await page.locator('.agent-msg').first().waitFor();
    if (await page.locator('#drawer.open').count()) await page.locator('.sess-item').first().click();

    // No raw [Message from / [Reply from / [dxh-meta: / [Side sub-agent envelopes leak into UI.
    const timelineText = await page.locator('#timelineInner').innerText();
    for (const raw of ['[Reply from', '[Message from', '[dxh-meta:', '[Side sub-agent']) {
      assert.ok(!timelineText.includes(raw), `raw envelope leaked: ${raw}`);
    }

    // Only the 2 actual user prompts render as .user-bubble ("first user prompt" + "please deploy now").
    assert.deepEqual(
      (await page.locator('.user-bubble').allInnerTexts()).map(s => s.trim()),
      ['first user prompt', 'please deploy now']
    );

    // Three agent/side cards: long Astra reply (folded), short pixel-art msg (unfolded), side sub-agent (folded).
    assert.equal(await page.locator('.agent-msg').count(), 3);
    const astraCard = page.locator('.agent-msg.is-reply');
    const shortCard = page.locator('.agent-msg:not(.is-reply):not(.is-side)');
    const sideCard = page.locator('.agent-msg.is-side');

    await astraCard.locator('.agent-msg-who', { hasText: 'work-review-astra' }).waitFor();
    assert.equal(await astraCard.evaluate(el => el.classList.contains('is-folded')), true, 'long reply starts folded');
    assert.equal(await shortCard.evaluate(el => el.classList.contains('is-folded')), false, 'short message stays unfolded');
    assert.equal(await shortCard.locator('.agent-msg-toggle').count(), 0, 'short message has no fold button');
    assert.equal(await sideCard.evaluate(el => el.classList.contains('is-folded')), true, 'long side sub-agent starts folded');

    // Folded body is compact on mobile (well under 200px) and grows dramatically when expanded.
    const foldedH = (await astraCard.locator('.agent-msg-body').boundingBox()).height;
    assert.ok(foldedH < (mobile ? 150 : 230), `expected compact folded height on ${viewport.width}px, got ${foldedH}`);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, `no horizontal overflow at ${viewport.width}px`);

    // Expanding works, updates aria-expanded + label, and survives a live state_sync patch.
    const toggleBtn = astraCard.locator('.agent-msg-toggle');
    assert.equal(await toggleBtn.getAttribute('aria-expanded'), 'false');
    await toggleBtn.click();
    assert.equal(await toggleBtn.getAttribute('aria-expanded'), 'true');
    assert.equal(await toggleBtn.innerText().then(s => s.replace(/\s+/g, ' ').trim()), '▸ Collapse');
    const expandedH = (await astraCard.locator('.agent-msg-body').boundingBox()).height;
    assert.ok(expandedH > foldedH * 2, `expected expanded height (${expandedH}) >> folded height (${foldedH})`);

    // Streaming update must NOT snap an expanded agent message back shut.
    sendSync([...timeline.slice(0, -1), { kind: 'assistant', harness: 'agy', text: 'Deployed live and verified.', timestamp: at(1) }]);
    await page.locator('.prose', { hasText: 'Deployed live and verified.' }).waitFor();
    assert.equal(await astraCard.evaluate(el => el.classList.contains('is-folded')), false, 'expanded state survives state_sync');

    // Collapse it again, then verify /grep automatically unfolds it to reveal hidden match!
    await toggleBtn.click();
    assert.equal(await astraCard.evaluate(el => el.classList.contains('is-folded')), true, 'collapsed back cleanly');
    await page.locator('#promptInput').fill('/grep pineapple-verdict-42');
    await page.locator('#btnSend').click();
    await page.waitForFunction(() => document.getElementById('chatFindCount').textContent === '1/1');
    assert.equal(await astraCard.evaluate(el => el.classList.contains('is-folded')), false, '/grep auto-expands folded agent message');
    await page.locator('#chatFindInput').press('Escape');

    // ↑ recall in composer only recalls user prompts ("please deploy now" -> "first user prompt"), never agent messages!
    const box = page.locator('#promptInput');
    await box.fill('');
    await box.press('ArrowUp');
    assert.equal(await box.inputValue(), 'please deploy now');
    await box.press('ArrowUp');
    assert.equal(await box.inputValue(), 'first user prompt');
    await box.press('ArrowUp');
    assert.equal(await box.inputValue(), 'first user prompt');

    await page.close();
  }

  try {
    await runViewport({ width: 390, height: 844 }, true);
    await runViewport({ width: 320, height: 640 }, true);
    await runViewport({ width: 1200, height: 800 }, false);
    assert.deepEqual(errors, [], 'Unexpected page errors: ' + errors.join('; '));
    console.log('agent-message checks passed:', engine);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
