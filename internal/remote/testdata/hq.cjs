// DXH_DEVICE_BROWSER=1 go test ./internal/remote -run TestHQBrowser
const assert = require('node:assert/strict');
const path = require('node:path');
const engine = process.env.DXH_HQ_BROWSER || 'chromium';
const { [engine]: playwright } = require('playwright');

(async () => {
  const browser = await playwright.launch({executablePath: process.env.DXH_HQ_BROWSER_PATH});
  const phone = await browser.newPage({viewport: {width: 390, height: 844}, isMobile: true, hasTouch: true});
  const desktop = await browser.newPage({viewport: {width: 1280, height: 800}});
  const errors = [];
  const title = (p, name) => p.locator('#sessTitle', {hasText: name}).waitFor();
  const agent = (p, name) => p.locator('#hqList [data-hq]').filter({has: p.locator('.hq-title strong', {hasText: name})});
  const session = (p, name) => p.locator('#sessList .sess-item').filter({has: p.getByText(name, {exact: true})});
  const release = p => p.locator('.hq-topic', {hasText: 'Release readiness'});
  const msg = p => p.locator('#timelineInner .user-bubble', {hasText: 'Review the release checklist'});
  const toast = (p, text) => p.locator('#toast.show', {hasText: text}).waitFor();
  const shots = process.env.DXH_HQ_SHOTS;
  const shot = (p, name) => shots ? p.screenshot({path: path.join(shots, name + '.png')}) : Promise.resolve();
  const send = async (p, text) => {
    await p.fill('#promptInput', text);
    await p.click('#btnSend');
  };
  const openSession = async (p, name) => {
    await p.click('#btnDrawer');
    await session(p, name).click();
    await title(p, name);
  };
  const checkWidth = async (p, width, selectors) => {
    const clipped = await p.evaluate(selectors => selectors.flatMap(sel => {
      const el = document.querySelector(sel);
      if (!el || !el.getClientRects().length) return [];
      const box = el.getBoundingClientRect();
      if (box.right <= innerWidth + 1 && box.left >= -1 && el.scrollWidth <= el.clientWidth + 1) return [];
      return [[sel, box.left, box.right, el.scrollWidth, el.clientWidth]];
    }), selectors);
    assert.deepEqual(clipped, [], 'horizontal overflow at ' + width + ': ' + JSON.stringify(clipped));
  };
  const showNotes = async (p, container) => {
    const tab = p.locator(container + ' #hqNotesTab');
    await tab.click();
    assert.equal(await tab.getAttribute('aria-selected'), 'true');
    await p.locator(container + ' #notesList').waitFor();
    assert.equal(await p.locator(container + ' #hqList').isVisible(), false);
  };
  const showTopics = async (p, container) => {
    const tab = p.locator(container).getByRole('tab', {name: 'Topics and sub-agents'});
    await tab.click();
    assert.equal(await tab.getAttribute('aria-selected'), 'true');
    await p.locator(container + ' #hqList').waitFor();
    assert.equal(await p.locator(container + ' #notesList').isVisible(), false);
  };

  for (const p of [phone, desktop]) {
    p.setDefaultTimeout(6000);
    p.on('pageerror', err => { errors.push(err.message); console.error(err.message); });
  }

  try {
    await phone.goto(process.env.DXH_TEST_LINK);
    await title(phone, 'Project chat');
    assert.equal(await phone.locator('#hqStrip').isVisible(), false);
    await phone.click('#btnHeaderActions');
    await phone.click('#btnNotesTop');
    await phone.locator('#notesSheet.open .note-card-title', {hasText: 'General note'}).waitFor();
    await phone.click('#btnCloseNotes');
    await send(phone, 'Context before promotion');
    await phone.locator('#timelineInner .user-bubble', {hasText: 'Context before promotion'}).waitFor();
    await phone.fill('#promptInput', 'keep this draft');
    await phone.click('#btnHeaderActions');
    await phone.getByRole('button', {name: 'Enable Topics & Sub-agents', exact: true}).click();
    await toast(phone, 'Topics & sub-agents enabled');
    await phone.locator('#hqStrip').waitFor();
    await title(phone, 'Project chat');
    assert.equal(await phone.inputValue('#promptInput'), 'keep this draft');
    assert.equal(await phone.locator('#hqBack').isVisible(), false);
    await send(phone, 'Review the release checklist');
    await msg(phone).waitFor();
    assert.equal((await msg(phone).innerText()).includes('ADDITIONAL_METADATA'), false);
    await phone.locator('#hqWaiting', {hasText: '1 waiting'}).waitFor();
    await phone.locator('#hqCount', {hasText: '◈ 2 sub-agents'}).waitFor();
    assert.equal(await phone.locator('#attnBadge').textContent(), '1');

    await phone.click('#btnDrawer');
    assert.equal(await phone.locator('#pwaVersionDrawer').textContent(), 'v100');
    assert.equal(await session(phone, 'Project chat').locator('.sess-hq-badge').textContent(), '◈');
    await session(phone, 'Project chat').locator('.sess-hq-wait', {hasText: '1 waiting'}).waitFor();
    await session(phone, 'Planning chat').waitFor();
    await session(phone, 'Build').waitFor();
    await phone.locator('.folder-row[aria-expanded=true]').click();
    await session(phone, 'Build').waitFor();
    await phone.fill('#sessFilter', 'Docs');
    await session(phone, 'Docs <strong>QA</strong>').waitFor();
    await phone.fill('#sessFilter', '');
    const filter = phone.getByRole('button', {name: 'Sub-agents', exact: true});
    await filter.click();
    assert.equal(await filter.getAttribute('aria-pressed'), 'true');
    await session(phone, 'Docs <strong>QA</strong>').waitFor();
    assert.equal(await session(phone, 'Project chat').count(), 0);
    await filter.click();
    await phone.click('#btnCloseDrawer');

    await phone.fill('#promptInput', 'draft in Main');
    await phone.click('#hqAgents');
    await release(phone).locator('[data-hq]', {hasText: 'Build'}).waitFor();
    await agent(phone, 'Docs <strong>QA</strong>').waitFor();
    const phoneList = phone.locator('#hqList');
    assert.deepEqual(await phoneList.locator('.hq-kicker').allInnerTexts(), ['TOPICS', 'SUB-AGENTS']);
    const actions = phone.locator('.hq-actions');
    await actions.getByRole('button', {name: 'History', exact: true}).waitFor();
    await actions.getByRole('button', {name: 'Clear view', exact: true}).waitFor();
    await actions.getByRole('button', {name: 'Fresh thread', exact: true}).waitFor();
    await release(phone).locator('[data-topic]').press('s');
    await release(phone).getByRole('button', {name: 'Release readiness · Parked. Set done'}).waitFor();
    await showNotes(phone, '#hqDialog[open]');
    assert.equal(await phone.locator('#hqNotesTab').textContent(), 'Notes (2)');
    assert.deepEqual(await phone.locator('#notesList .note-card-title').allTextContents(), ['Release note']);
    await phone.locator('.note-card summary', {hasText: 'Release note'}).click();
    await phone.locator('.note-card-text', {hasText: 'Check the staging dashboard.'}).waitFor();
    await shot(phone, 'phone-notes');
    await showTopics(phone, '#hqDialog[open]');
    await shot(phone, 'phone');
    await agent(phone, 'Build').click();
    await title(phone, 'Build');
    await phone.getByRole('button', {name: 'Allow once'}).waitFor();
    assert.equal(await phone.inputValue('#promptInput'), '');
    await phone.getByRole('button', {name: '← Main', exact: true}).waitFor();
    await phone.click('#hqAgents');
    await phone.locator('#hqDialog[open] #hqFresh').waitFor();
    assert.equal(await phoneList.locator('.hq-kicker').first().innerText(), 'MAIN');
    await phoneList.getByRole('button', {name: /← Project chat/}).waitFor();
    await shot(phone, 'phone-sub-agent');
    await showNotes(phone, '#hqDialog[open]');
    await phone.click('#hqClose');
    await phone.click('#hqBack');
    await title(phone, 'Project chat');
    assert.equal(await phone.inputValue('#promptInput'), 'draft in Main');
    console.log('Unified drawer, promotion in place, mobile tabs, approval and draft verified');

    await desktop.goto(process.env.DXH_TEST_LINK);
    await title(desktop, 'Project chat');
    await desktop.locator('#hqRail').waitFor();
    await agent(desktop, 'Build').waitFor();
    assert.equal(await desktop.locator('#hqStrip').isVisible(), false);
    await desktop.locator('#hqMeta', {hasText: 'codex'}).waitFor();
    await shot(desktop, 'desktop');
    await showNotes(desktop, '#hqRail');
    await desktop.locator('#notesTabSeg [data-tab="park"]').click();
    await desktop.locator('.note-card-title', {hasText: 'Follow up on staging'}).waitFor();
    await desktop.locator('#notesTabSeg [data-tab="note"]').click();
    await desktop.fill('#noteQuickInput', 'Browser note\nReady for review.');
    await desktop.click('#btnSaveNoteQuick');
    await desktop.locator('#hqNotesTab', {hasText: 'Notes (3)'}).waitFor();
    const browserNote = desktop.locator('.note-card', {hasText: 'Browser note'});
    await browserNote.locator('summary').click();
    await browserNote.getByRole('button', {name: 'Use', exact: true}).click();
    assert.match(await desktop.inputValue('#promptInput'), /Ready for review/);
    await desktop.fill('#promptInput', '');
    await shot(desktop, 'desktop-notes');
    desktop.once('dialog', dialog => dialog.accept());
    await browserNote.getByRole('button', {name: 'Delete Browser note'}).click();
    await desktop.locator('#hqNotesTab', {hasText: 'Notes (2)'}).waitFor();
    await desktop.locator('#hqNotesTab').press('ArrowLeft');
    await desktop.locator('#hqRail #hqList').waitFor();
    assert.equal(await desktop.locator('#notesList').isVisible(), false);

    await send(desktop, '/hq new Release thread');
    await title(desktop, 'Release thread');
    await release(desktop).locator('[data-hq]', {hasText: 'Verify'}).waitFor();
    assert.equal(await agent(desktop, 'Build').count(), 0);
    assert.equal(await agent(desktop, 'Docs').count(), 0);
    assert.equal(await desktop.locator('#timelineInner .user-bubble').count(), 0);
    await desktop.click('#btnDrawer');
    for (const name of ['Project chat', 'Release thread']) {
      assert.equal(await session(desktop, name).locator('.sess-hq-badge').textContent(), '◈');
      await session(desktop, name).locator('.sess-hq-wait', {hasText: '1 waiting'}).waitFor();
    }
    await session(desktop, 'Release thread').locator('.sess-hq-working', {hasText: '1 working'}).waitFor();
    await session(desktop, 'Build').waitFor();
    await session(desktop, 'Verify').waitFor();
    await session(desktop, 'Planning chat').click();
    await title(desktop, 'Planning chat');
    assert.equal(await desktop.locator('#hqRail').isVisible(), false);
    await send(desktop, '/topics');
    await toast(desktop, 'Topics & sub-agents enabled');
    await desktop.locator('#hqRail').waitFor();
    await title(desktop, 'Planning chat');
    await desktop.locator('#timelineInner').getByText(/Give this thread a goal to organize topics and sub-agents/).waitFor();
    await openSession(desktop, 'Project chat');
    await release(desktop).locator('[data-hq]', {hasText: 'Build'}).waitFor();
    assert.equal(await agent(desktop, 'Verify').count(), 0);
    console.log('Desktop tabs, scoped Notes, and independent threads in one project verified');

    await phone.click('#hqAgents');
    await showTopics(phone, '#hqDialog[open]');
    await phone.click('#hqClear');
    await msg(phone).waitFor({state: 'detached'});
    await msg(desktop).waitFor();
    await phone.click('#hqAgents');
    await agent(phone, 'Build').waitFor();
    await actions.getByRole('button', {name: 'Restore', exact: true}).waitFor();
    assert.equal(await agent(phone, 'Docs').isVisible(), false);
    await phone.click('#hqClose');
    await send(desktop, '/agents history smoke staging');
    await desktop.getByRole('heading', {name: 'Topics & history'}).waitFor();
    await desktop.getByPlaceholder('Search topics and history').waitFor();
    const hit = desktop.locator('#hqResults section', {hasText: 'Smoke tests passed across the staging environment'});
    await hit.waitFor();
    for (const text of ['Release readiness', 'Parked', 'Run staging checks', 'Use the staging environment', 'docs/release.md']) {
      assert((await hit.innerText()).includes(text), text + ' missing from the topic history');
    }
    await shot(desktop, 'desktop-history');
    await desktop.fill('#hqQuery', 'RELEASE NOTES');
    await desktop.locator('#hqResults button', {hasText: 'Docs'}).waitFor();
    await desktop.fill('#hqQuery', 'no such task');
    await desktop.locator('#hqResults', {hasText: 'No matching'}).waitFor();
    await desktop.click('#hqHistory');
    await send(phone, '/find checklist');
    await msg(phone).waitFor();
    await phone.click('#btnFindClose');
    await msg(phone).waitFor({state: 'detached'});
    await send(phone, '/hq restore');
    await msg(phone).waitFor();

    for (const width of [320, 390, 768, 979, 980, 1024, 1280, 1440]) {
      await desktop.setViewportSize({width, height: 800});
      const narrow = width < 980;
      const panel = narrow ? '#hqDialog[open]' : '#hqRail';
      await desktop.locator(narrow ? '#hqStrip' : '#hqRail').waitFor();
      await desktop.click('#btnDrawer');
      await session(desktop, 'Project chat').waitFor();
      await desktop.locator('#drawer').evaluate(async el => {
        await Promise.all(el.getAnimations().map(animation => animation.finished));
      });
      await checkWidth(desktop, width, ['html', '#drawer', '#btnSubagentFilter', '#sessList', '.sess-item']);
      await desktop.click('#btnCloseDrawer');
      await desktop.waitForFunction(() => document.querySelector('#drawer').getBoundingClientRect().right <= 0 &&
        getComputedStyle(document.querySelector('#backdrop')).opacity === '0');
      if (narrow) await desktop.click('#hqAgents');
      await showTopics(desktop, panel);
      await checkWidth(desktop, width, ['html', '.topbar', '.main-area', '#promptInput', '#hqRail', '#hqPanel', '.hq-tabs', '#hqTab', '#hqNotesTab', '#hqList', '#hqMeta', '.hq-actions']);
      if (!narrow) {
        const [top, right, bottom] = await desktop.locator('#hqRail').evaluate(rail => {
          const box = rail.getBoundingClientRect();
          const layout = rail.parentElement.getBoundingClientRect();
          return [box.top - layout.top, layout.right - box.right, layout.bottom - box.bottom];
        });
        assert(top > 0 && right > 0 && bottom > 0, 'panel should be inset at ' + width);
      }
      if (width === 320 || width === 980) await shot(desktop, 'width-' + width);
      await showNotes(desktop, panel);
      await checkWidth(desktop, width, ['html', '#hqPanel', '#hq-notes', '#notesList', '#noteQuickInput']);
      await showTopics(desktop, panel);
      if (narrow) await desktop.click('#hqClose');
    }
    console.log('Drawer, chat, topics, sub-agents and Notes fit all eight widths');

    await phone.click('#hqAgents');
    await agent(phone, 'Build').click();
    await phone.getByRole('button', {name: 'Allow once'}).click();
    await phone.locator('#timelineInner', {hasText: 'Approved and finished.'}).waitFor();
    await phone.click('#hqBack');
    await title(phone, 'Project chat');
    await phone.locator('#hqWaiting', {hasText: 'waiting'}).waitFor({state: 'hidden'});
    await send(phone, '/hq clear --fresh');
    await toast(phone, 'Fresh thread ready · Topic index loaded');
    await msg(phone).waitFor({state: 'detached'});
    await phone.click('#hqAgents');
    await phone.click('#hqHistory');
    await phone.locator('#hqResults', {hasText: 'release checklist'}).waitFor();
    assert.doesNotMatch(await phone.locator('#hqPanel').innerText(), /\bHQ\b/);
    assert.deepEqual(errors, []);
    console.log('View clear, restore, history search, and Fresh thread verified');
  } catch (e) {
    for (const p of [phone, desktop]) console.error(await p.evaluate(() => document.body.innerText.slice(0, 900)));
    throw e;
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
