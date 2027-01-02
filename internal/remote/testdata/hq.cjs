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
  const agent = (p, name) => p.locator('#hqList [data-hq]').filter({has: p.getByText(name, {exact: true})});
  const native = p => p.locator('#hqList .hq-native', {hasText: 'Native reviewer'});
  const session = (p, name) => p.locator('#sessList .sess-item').filter({has: p.getByText(name, {exact: true})});
  const release = p => p.locator('.hq-topic', {hasText: 'Release readiness'});
  const msg = (p, text) => p.locator('#timelineInner .user-bubble', {hasText: text});
  const toast = (p, text) => p.locator('#toast.show', {hasText: text}).waitFor();
  const hidden = locator => locator.waitFor({state: 'hidden'});
  const shots = process.env.DXH_HQ_SHOTS;
  const shot = (p, name) => shots ? p.screenshot({path: path.join(shots, name + '.png')}) : Promise.resolve();
  const send = async (p, text) => {
    await p.fill('#promptInput', text);
    await p.click('#btnSend');
  };
  const openSession = async (p, name) => {
    if (!(await p.locator('#drawer.open').count())) await p.click('#btnDrawer'); // on desktop it is beside the chat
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
  const closeDrawer = async p => {
    await p.click('#btnCloseDrawer');
    await p.waitForFunction(() => document.querySelector('#drawer').getBoundingClientRect().right <= 0 &&
      getComputedStyle(document.querySelector('#backdrop')).opacity === '0');
  };
  const showTab = async (p, container, tab) => {
    const notes = tab === 'Notes';
    const panel = p.locator(container);
    const button = panel.getByRole('tab', {name: notes ? /^Notes/ : 'Topics and agents'});
    await button.click();
    assert.equal(await button.getAttribute('aria-selected'), 'true');
    await panel.locator(notes ? '#notesList' : '#hqList').waitFor();
    await hidden(panel.locator(notes ? '#hqList' : '#notesList'));
  };
  const checkAgents = async p => {
    for (const name of ['Build', 'Docs <strong>QA</strong>', 'Watch staging']) {
      await agent(p, name).waitFor();
      assert.equal(await agent(p, name).count(), 1, name);
    }
    await native(p).getByText('Reviewing deployment paths', {exact: true}).waitFor();
    await native(p).getByText('Working', {exact: true}).waitFor();
    await native(p).getByText('native', {exact: true}).waitFor();
    // Whatever is working has the walking light, and nothing else does.
    await native(p).locator('.hq-live .px-status.running').waitFor();
    assert.equal(await p.locator('#hqList .px-status').count(), await p.locator('#hqList .hq-live .px-status.running').count());
    assert.equal(await agent(p, 'Build').locator('.px-status').count(), 0, 'an agent that waits for you is not working');
    assert.equal(await p.locator('#hqList .hq-native').count(), 1);
    assert.equal(await p.locator('#hqList [data-hq]').count(), 3);
    await release(p).locator('[data-hq-ref]', {hasText: 'Build'}).waitFor();
    await agent(p, 'Build').locator('.hq-agent-topic', {hasText: 'Release readiness'}).waitFor();
    await agent(p, 'Watch staging').locator('.hq-agent-topic.is-orphan', {hasText: 'no topic'}).waitFor();
  };

  for (const p of [phone, desktop]) {
    p.setDefaultTimeout(6500);
    p.on('request', req => {
      if (new URL(req.url()).pathname.startsWith('/api/gateway/')) errors.push('Gateway request in personal mode');
    });
    p.on('pageerror', err => { errors.push(err.message); console.error(err.message); });
  }

  try {
    await Promise.all([phone, desktop].map(async p => {
      await p.goto(process.env.DXH_TEST_LINK);
      await title(p, 'Project chat');
      await hidden(p.locator('#hqRail'));
      await hidden(p.locator('#hqStrip'));
    }));
    const desktopWidths = await desktop.locator('.chat-layout').evaluate(el => [el.clientWidth, el.querySelector('main').clientWidth]);
    assert.equal(desktopWidths[0], desktopWidths[1]);
    await shot(phone, 'phone-plain');
    await shot(desktop, 'desktop-plain');

    await phone.click('#btnHeaderActions');
    assert.equal(await phone.getByText('Enable Topics & Sub-agents', {exact: true}).count(), 0);
    await phone.click('#btnNotesTop');
    await phone.locator('#notesSheet.open .note-card-title', {hasText: 'General note'}).waitFor();
    await phone.click('#btnCloseNotes');
    await send(desktop, '/topics');
    await desktop.locator('#hqRail').waitFor();
    const disclosure = desktop.locator('#hqRail details.hq-other');
    await disclosure.getByText('Other topics (1)').waitFor();
    await hidden(disclosure.getByText('Office', {exact: true}));
    await disclosure.locator('summary').click();
    await disclosure.getByText('Office', {exact: true}).waitFor();
    await desktop.click('#hqClose');
    await hidden(desktop.locator('#hqRail'));
    await phone.fill('#promptInput', '/ag');
    await phone.locator('#slashMenu [data-scmd=agents]').click();
    await phone.locator('#hqDialog[open]').waitFor();
    await phone.click('#hqClose');
    await hidden(phone.locator('#hqStrip'));
    console.log('Plain chats stay full-width with unrelated topics and a general note. /topics and the /agents menu open the panel.');

    await send(phone, 'A short question');
    await phone.locator('#timelineInner', {hasText: 'Short answer.'}).waitFor();
    assert.equal(await msg(phone, 'A short question').innerText(), 'A short question');
    await msg(desktop, 'A short question').waitFor();
    await send(phone, '/clear');
    await toast(phone, 'View cleared');
    await hidden(msg(phone, 'A short question'));
    await hidden(phone.locator('#hqStrip'));
    await msg(desktop, 'A short question').waitFor();
    await send(phone, '/find short question');
    await msg(phone, 'A short question').waitFor();
    await phone.click('#btnFindClose');
    await hidden(msg(phone, 'A short question'));
    await send(phone, '/restore');
    await msg(phone, 'A short question').waitFor();

    await openSession(desktop, 'Planning chat');
    await hidden(desktop.locator('#hqRail'));
    await send(desktop, 'Plan independently');
    await msg(desktop, 'Plan independently').waitFor();
    await desktop.locator('#timelineInner', {hasText: 'Remote echo:'}).waitFor();
    await send(desktop, '/clear --fresh');
    await toast(desktop, 'Fresh thread ready');
    await hidden(msg(desktop, 'Plan independently'));
    await hidden(desktop.locator('#hqRail'));
    await send(desktop, '/topics history independently');
    await desktop.locator('#hqResults', {hasText: 'Plan independently'}).waitFor();
    await desktop.click('#hqClose');
    await openSession(desktop, 'Project chat');
    await hidden(desktop.locator('#hqRail'));
    console.log('Ordinary threads support view clear, restore, fresh start, and history without a mode switch.');

    await send(phone, 'Review the release checklist');
    await msg(phone, 'Review the release checklist').waitFor();
    await phone.locator('#hqStrip').waitFor();
    await phone.click('#hqAgents');
    await native(phone).getByText('Reviewing deployment paths', {exact: true}).waitFor();
    assert.equal(await phone.locator('#hqList [data-hq]').count(), 0);
    await phone.click('#hqClose');
    await send(phone, '/topics add release Release readiness');
    await toast(phone, 'Topic linked');

    await desktop.locator('#hqRail').waitFor();
    await checkAgents(desktop);
    await desktop.locator('#hqMeta', {hasText: '2 live'}).locator('.px-status.running').waitFor();
    await desktop.locator('#hqNotesTab', {hasText: 'Notes (2)'}).waitFor();
    // The three tabs sit together; only Done is off to the side.
    const [notesTab, cronTab] = await Promise.all(['#hqNotesTab', '#hqCronTab'].map(id => desktop.locator(id).boundingBox()));
    assert.ok(cronTab.x - notesTab.x - notesTab.width < 30, 'Cron follows Notes');
    await shot(desktop, 'desktop');
    // The button shows that agents are working, and how many, without opening the panel.
    await phone.locator('#hqAgents.live .px-status.running').waitFor();
    assert.equal(await phone.locator('#hqAgents').innerText().then(s => s.replace(/\s+/g, ' ').trim()), 'topics 2');
    assert.match(await phone.locator('#hqAgents').getAttribute('aria-label'), /4 agents, 2 working, 1 waiting/);
    await shot(phone, 'phone-button-live');
    await phone.click('#btnDrawer');
    assert.equal(await phone.locator('#pwaVersionDrawer').textContent(), 'v155');
    await session(phone, 'Project chat').locator('.sess-hq-wait', {hasText: '1 waiting'}).waitFor();
    await session(phone, 'Project chat').locator('.sess-hq-working', {hasText: '1 working'}).waitFor();
    await session(phone, 'Planning chat').waitFor();
    await hidden(session(phone, 'Planning chat').locator('.sess-hq-rollup'));
    await phone.fill('#sessFilter', 'Docs');
    await session(phone, 'Docs <strong>QA</strong>').waitFor();
    await phone.fill('#sessFilter', '');
    await closeDrawer(phone);

    await phone.fill('#promptInput', 'draft in Main');
    // Tap "Needs you" to jump from Project chat -> Build, then go back and forward as in a browser.
    await phone.locator('#attnPill', {hasText: 'Needs you'}).click();
    await title(phone, 'Build');
    await phone.getByRole('button', {name: 'Back to Project chat'}).click();
    await title(phone, 'Project chat');
    assert.equal(await phone.inputValue('#promptInput'), 'draft in Main');
    await phone.getByRole('button', {name: 'Forward to Build'}).click();
    await title(phone, 'Build');
    await hidden(phone.locator('#btnNavForward'));
    // The input box says that you are typing to a sub-agent, and whose.
    await phone.locator('#subAgentLine').waitFor();
    assert.equal((await phone.locator('#subAgentLine').innerText()).replace(/\s+/g, ' '), '↳ sub-agent of Project chat');
    await shot(phone, 'phone-in-sub-agent');
    await phone.click('#hqBack');
    await title(phone, 'Project chat');
    await hidden(phone.locator('#subAgentLine'));

    await phone.click('#hqAgents');
    await checkAgents(phone);
    await release(phone).locator('.hq-topic-status', {hasText: 'Active'}).waitFor();
    assert.equal(await release(phone).locator('button.hq-topic-status').count(), 0, 'topic status badge should be read-only');
    await shot(phone, 'phone');
    await showTab(phone, '#hqDialog[open]', 'Notes');
    assert.deepEqual(await phone.locator('#notesList .note-card-title').allTextContents(), ['Release note']);
    await phone.locator('.note-card summary', {hasText: 'Release note'}).click();
    await phone.locator('.note-card-text', {hasText: 'Check the staging dashboard.'}).waitFor();
    await shot(phone, 'phone-notes');
    await showTab(phone, '#hqDialog[open]', 'Topics');
    await agent(phone, 'Build').click();
    await title(phone, 'Build');
    await phone.getByRole('button', {name: 'Allow once'}).waitFor();
    assert.equal(await phone.inputValue('#promptInput'), '');
    await phone.getByRole('button', {name: 'Back to main', exact: true}).waitFor();
    await send(phone, '/clear');
    await toast(phone, 'Return to Main');
    await phone.click('#hqAgents');
    await phone.locator('#hqMain').getByRole('button', {name: 'Back to Project chat', exact: true}).waitFor();
    // It is a row like those below it, not a bare browser button.
    assert.deepEqual(await phone.locator('#hqMain .hq-row').evaluate(el => {
      const c = getComputedStyle(el);
      return [c.backgroundColor, c.borderTopWidth, c.borderLeftWidth];
    }), ['rgba(0, 0, 0, 0)', '0px', '0px']);
    await hidden(phone.locator('#hqClear'));
    await shot(phone, 'phone-sub-agent');
    await phone.click('#hqClose');
    await phone.click('#hqBack');
    await title(phone, 'Project chat');
    assert.equal(await phone.inputValue('#promptInput'), 'draft in Main');

    await showTab(desktop, '#hqRail', 'Notes');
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
    console.log('One native worker and three DXH workers render once each. Topic status, Notes, and Main navigation work.');

    await send(desktop, '/topics history smoke stag');
    await desktop.getByRole('heading', {name: 'Topics & history'}).waitFor();
    const hit = desktop.locator('#hqResults section', {hasText: 'Smoke tests passed across the staging environment'});
    await hit.waitFor();
    for (const text of ['Release readiness', 'Active', 'Run staging checks', 'Use the staging environment', 'docs/release.md']) {
      assert((await hit.innerText()).includes(text), text + ' missing from the topic history');
    }
    await shot(desktop, 'desktop-history');
    await desktop.fill('#hqQuery', 'no such task');
    await desktop.locator('#hqResults', {hasText: 'No matching'}).waitFor();
    await desktop.click('#hqHistory');

    for (const width of [320, 390, 768, 979, 980, 1024, 1280, 1440]) {
      await desktop.setViewportSize({width, height: 800});
      const narrow = width < 980;
      const panel = narrow ? '#hqDialog[open]' : '#hqRail';
      await desktop.locator(narrow ? '#hqStrip' : '#hqRail').waitFor();
      await hidden(desktop.locator(narrow ? '#hqRail' : '#hqStrip'));
      const docked = width >= 1100;
      if (!docked) await desktop.click('#btnDrawer');
      await session(desktop, 'Project chat').waitFor();
      await desktop.locator('#drawer').evaluate(async el => {
        await Promise.all(el.getAnimations().map(animation => animation.finished));
      });
      await checkWidth(desktop, width, ['html', '#drawer', '#sessList', '.sess-item']);
      if (!docked) await closeDrawer(desktop);
      if (narrow) await desktop.click('#hqAgents');
      await showTab(desktop, panel, 'Topics');
      await checkWidth(desktop, width, ['html', '.topbar', '#navArrows', '.main-area', '#promptInput', '#hqStrip', '#hqRail', '#hqDialog', '#hqPanel', '.hq-tabs', '#hqTab', '#hqNotesTab', '#hqList', '#hqMeta', '.hq-actions']);
      if (!narrow) {
        const [top, right, bottom] = await desktop.locator('#hqRail').evaluate(rail => {
          const box = rail.getBoundingClientRect();
          const layout = rail.parentElement.getBoundingClientRect();
          return [box.top - layout.top, layout.right - box.right, layout.bottom - box.bottom];
        });
        assert(top > 0 && right > 0 && bottom > 0, 'panel should be inset at ' + width);
      }
      if (width === 320 || width === 980) await shot(desktop, 'width-' + width);
      await showTab(desktop, panel, 'Notes');
      await checkWidth(desktop, width, ['html', '#hqPanel', '#hq-notes', '#notesList', '#noteQuickInput']);
      await showTab(desktop, panel, 'Topics');
      if (narrow) await desktop.click('#hqClose');
    }
    console.log('Drawer, chat, Topics & Agents, and Notes fit all eight widths.');

    // The desktop panel is as tall as its content, and scrolls inside once the window is too short.
    const resize = async height => {
      await desktop.setViewportSize({width: 1280, height});
      await desktop.waitForFunction(h => Math.abs(document.querySelector('.app').getBoundingClientRect().bottom - h) < 2, height);
    };
    const railFit = () => desktop.locator('#hqRail').evaluate(rail => {
      const box = rail.getBoundingClientRect();
      const list = rail.querySelector('#hqList');
      return {
        below: rail.parentElement.getBoundingClientRect().bottom - box.bottom,
        slack: box.bottom - rail.querySelector('.hq-actions').getBoundingClientRect().bottom,
        scrolls: list.scrollHeight > list.clientHeight + 1,
      };
    });
    await resize(1600);
    const tall = await railFit();
    assert(tall.below > 200 && tall.slack < 16 && !tall.scrolls, 'panel should hug its content: ' + JSON.stringify(tall));
    await shot(desktop, 'height-tall');
    await resize(420);
    const short = await railFit();
    assert(short.below > 0 && short.slack >= 0 && short.slack < 16 && short.scrolls, 'panel should scroll inside a short window: ' + JSON.stringify(short));
    await shot(desktop, 'height-short');
    await desktop.setViewportSize({width: 1440, height: 800});

    await send(desktop, 'Finish native review');
    await native(desktop).getByText('Done', {exact: true}).waitFor();
    await desktop.locator('#timelineInner', {hasText: 'Native review finished.'}).waitFor();
    await phone.click('#hqAgents');
    await phone.click('#hqClear');
    await toast(phone, 'View cleared');
    await hidden(msg(phone, 'Review the release checklist'));
    await msg(desktop, 'Review the release checklist').waitFor();
    await phone.click('#hqAgents');
    await agent(phone, 'Build').waitFor();
    await agent(phone, 'Watch staging').waitFor();
    await hidden(agent(phone, 'Docs <strong>QA</strong>'));
    await hidden(native(phone));
    await phone.locator('#hqRestore').waitFor();
    await phone.click('#hqHistory');
    await phone.fill('#hqQuery', 'RELEASE NOTES');
    await phone.locator('#hqResults button', {hasText: 'Docs'}).waitFor();
    await phone.click('#hqClose');
    await send(phone, '/restore');
    await msg(phone, 'Review the release checklist').waitFor();
    await phone.click('#hqAgents');
    await agent(phone, 'Docs <strong>QA</strong>').waitFor();
    await native(phone).getByText('Done', {exact: true}).waitFor();
    await phone.click('#hqClose');

    await send(phone, '/clear --fresh');
    await toast(phone, 'Fresh thread ready');
    await hidden(msg(phone, 'Review the release checklist'));
    await phone.locator('#timelineInner .agent-msg', {hasText: 'Staging verification finished after the fresh thread.'}).waitFor();
    await send(phone, '/hq');
    await agent(phone, 'Build').waitFor();
    await hidden(agent(phone, 'Docs <strong>QA</strong>'));
    await hidden(native(phone));
    await phone.locator('#hqAgents:not(.live) #hqMark:empty').waitFor({state: 'attached'});
    await hidden(phone.locator('#hqLive'));
    await phone.click('#hqHistory');
    await phone.locator('#hqResults', {hasText: 'release checklist'}).waitFor();

    // #session picker and clickable session chips in Code mode (spaces quoted, headings/issue numbers ignored).
    await desktop.fill('#promptInput', '## Heading');
    await hidden(desktop.locator('#filePicker'));
    await desktop.fill('#promptInput', 'Issue #123');
    await hidden(desktop.locator('#filePicker'));
    await desktop.fill('#promptInput', 'Check #Plan');
    await desktop.locator('#filePicker[aria-label="Live sessions"] .session-option .file-choice', {hasText: '#Planning chat'}).waitFor();
    await desktop.locator('#promptInput').press('Tab');
    assert.equal(await desktop.inputValue('#promptInput'), 'Check #"Planning chat" ');
    await desktop.fill('#promptInput', 'Jump #Bui');
    await desktop.locator('#filePicker .session-option[data-session-name="Build"] .file-peek').click();
    await title(desktop, 'Build');
    await desktop.getByRole('button', {name: 'Back to Project chat'}).click();
    await title(desktop, 'Project chat');
    await send(desktop, 'Check #Build and #"Planning chat"');
    const sessLinks = desktop.locator('#timelineInner .user-bubble .session-link');
    await sessLinks.nth(1).waitFor();
    assert.deepEqual(await sessLinks.allTextContents(), ['#Build', '#"Planning chat"']);
    await sessLinks.first().click();
    await title(desktop, 'Build');
    assert.deepEqual(errors, []);
    console.log('Completed workers hide on clear and return on restore. A fresh thread receives the live worker’s pending reply.');
  } catch (e) {
    for (const p of [phone, desktop]) console.error(await p.evaluate(() => document.body.innerText.slice(0, 1400)));
    throw e;
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
