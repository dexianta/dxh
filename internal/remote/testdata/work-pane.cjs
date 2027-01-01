// Files and Skills beside the chat, against a real `dxh work` backend.
const assert = require('assert');
const path = require('path');
const playwright = require('playwright');
const shots = process.env.DXH_WORK_SHOT_DIR;

(async () => {
  const kind = process.env.DXH_PANE_BROWSER || 'chromium';
  const browser = await playwright[kind].launch(process.env.PLAYWRIGHT_EXECUTABLE_PATH ? {executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH} : {});
  try {
    const ctx = await browser.newContext({viewport: {width: 1280, height: 800}, deviceScaleFactor: 2, serviceWorkers: 'block', colorScheme: 'dark'});
    const page = await ctx.newPage();
    page.setDefaultTimeout(8000);
    const errors = [];
    // Playwright's own service-worker blocker trips inside the sandboxed HTML preview.
    page.on('pageerror', e => { if (!/'serviceWorker' property from 'Navigator'|^Service Worker is disabled because the context is sandboxed/.test(e.message)) errors.push(e.stack || e.message); });
    const el = s => page.locator(s);
    const shot = name => shots ? page.screenshot({path: path.join(shots, name + '.png')}) : null;
    const width = s => page.locator(s).evaluate(e => e.getBoundingClientRect().width);
    const noPopup = async where => assert.strictEqual(await page.evaluate(() =>
      document.querySelectorAll('.backdrop.open, dialog[open]').length), 0, where + ': no pop-up');
    const row = name => page.locator('#fileRows .fv-row', {hasText: name});
    const back = async () => { await page.click('#btnFileBack'); await row('report.md').first().waitFor(); };

    await page.goto(process.env.DXH_TEST_LINK);
    await page.waitForFunction(() => document.documentElement.dataset.workMode === '1', null, {timeout: 15000});
    // On a wide screen the session list is a column of its own: nothing slides over the chat.
    const box = s => el(s).boundingBox();
    const beside = async why => {
      const [side, main] = [await box('#drawer'), await box('.app')];
      assert.ok(side.width >= 272 && Math.abs(side.x) < 1 && Math.abs(main.x - side.width) <= 1, why + ' ' + JSON.stringify([side, main]));
      assert.strictEqual(await page.locator('.backdrop.open').count(), 0, why);
    };
    const away = async why => {
      assert.strictEqual((await box('.app')).x, 0, why);
      assert.ok(!(await el('#drawer.open').count()), why);
    };
    await beside('shown at first');
    assert.strictEqual(await el('#btnDrawer').getAttribute('aria-expanded'), 'true');
    await page.click('#btnWorkQuickTask');
    await el('#sessFolderName', {hasText: 'Quick session'}).waitFor();
    await page.fill('#promptInput', 'hello');
    await page.click('#btnSend');
    await page.locator('.prose', {hasText: 'All done.'}).waitFor({timeout: 15000});
    await page.waitForTimeout(300);

    await beside('stays after opening a session');
    await page.click('#btnDrawer');
    await away('hidden with the button');
    await page.reload();
    await page.locator('.prose', {hasText: 'All done.'}).waitFor({timeout: 15000});
    await away('and stays hidden');
    assert.strictEqual(await el('#btnDrawer').getAttribute('aria-expanded'), 'false');
    await page.click('#btnDrawer');
    await beside('back again');
    await page.setViewportSize({width: 1000, height: 800});
    await page.waitForFunction(() => !document.querySelector('#drawer.open'));
    await page.click('#btnDrawer');
    assert.strictEqual(await page.locator('.backdrop.open').count(), 1, 'no room: slides over');
    assert.strictEqual((await box('.app')).x, 0);
    await page.setViewportSize({width: 1280, height: 800});
    await page.waitForFunction(() => document.documentElement.classList.contains('side-docked'));
    await beside('room again');
    await page.click('#btnDrawerTheme');
    await el('#drawerPage #themeSheet').waitFor();
    await beside('its tools open in the column');
    await page.click('#btnDrawerBack');
    assert.ok(await el('#sessList').isVisible());

    // Files take the place of Topics, and the chat stays usable.
    assert.ok(await el('#hqRail').isVisible());
    await page.click('#btnHeaderFiles');
    await row('report.md').waitFor();
    assert.ok(!(await el('#hqRail').isVisible()), 'Topics step aside');
    await noPopup('files');
    assert.strictEqual(await page.getAttribute('#btnHeaderFiles', 'aria-pressed'), 'true');
    const kicks = await page.locator('#fileRows .hq-kicker').allTextContents();
    assert.deepStrictEqual(kicks, ['made by the assistant', 'you attached']);
    assert.ok(await row('a-long-quote.pdf').isVisible());
    assert.ok(!(await el('#fileRows').innerText()).includes('file-123'), 'upload names are cleaned');
    assert.strictEqual(await row('uploads').count(), 0, 'no uploads folder on top of the group');
    assert.ok((await row('report.md').innerText()).includes('B'), 'size shown');
    await shot('files');
    await row('notes').click();
    await row('deep.txt').waitFor();
    await page.fill('#fileFilter', 'numb');
    assert.strictEqual(await page.locator('#fileRows .fv-row').count(), 1);
    await page.fill('#fileFilter', '');

    // A file widens the pane; the reader follows links, and Back returns to the list.
    const narrow = await width('#workPane');
    const atBottom = () => page.evaluate(() => { const t = document.getElementById('timeline'); return t.scrollHeight - t.scrollTop - t.clientHeight; });
    await page.evaluate(() => { const t = document.getElementById('timeline'); t.scrollTop = t.scrollHeight; });
    await page.waitForTimeout(200);
    assert.ok(await atBottom() < 40, 'chat starts at the bottom');
    await row('report.md').click();
    await page.locator('#fileViewerBody', {hasText: 'Quarterly report'}).waitFor();
    assert.ok(await width('#workPane') > narrow + 100, 'wider for reading');
    await page.waitForTimeout(150);
    assert.ok(await atBottom() < 40, 'chat keeps its place when it narrows');
    await shot('file-open');
    await page.locator('#fileViewerBody :is(a, button)', {hasText: 'the numbers'}).click();
    await page.locator('#fileViewerBody', {hasText: '48000'}).waitFor();
    assert.strictEqual(await el('#btnFileBack').innerText(), '← Back');
    await page.click('#btnFileBack');
    await page.locator('#fileViewerBody', {hasText: 'Quarterly report'}).waitFor();
    assert.strictEqual(await el('#btnFileBack').innerText(), '← Files');
    await back();
    assert.ok(Math.abs(await width('#workPane') - narrow) < 2, 'narrow again');
    for (const [name, sel] of [['chart.png', '#fileViewerBody img'], ['page.html', '#fileViewerBody iframe'], ['a-long-quote.pdf', '#btnDownload']]) {
      await row(name).click();
      await el(sel).waitFor();
      assert.ok((await el('#fileSheetName').innerText()).includes(name), name);
      if (name.endsWith('pdf')) {
        assert.ok((await el('#fileViewerBody').innerText()).includes('Download it'));
        const [dl] = await Promise.all([page.waitForEvent('download'), page.click('#btnDownload')]);
        assert.ok(dl.suggestedFilename().endsWith('a-long-quote.pdf'));
        await shot('file-pdf');
      }
      await back();
    }
    await row('report.md').click();
    await page.click('#btnFileFull');
    assert.ok(await width('#fileSheet') > 1270, 'full screen covers the window');
    await page.keyboard.press('Escape');
    assert.ok(await width('#fileSheet') < 800);

    // Chatting with a file open; the menu and drawer don't close it.
    await page.fill('#promptInput', 'make a report');
    await page.click('#btnSend');
    await page.click('#btnHeaderActions');
    await page.keyboard.press('Escape');
    await page.click('#btnDrawer');
    await page.click('#btnDrawer');
    assert.ok(await page.locator('#fileViewerBody', {hasText: 'Quarterly report'}).isVisible(), 'file stays open');
    await back();
    await row('new-report.md').waitFor({timeout: 10000}); // appears by itself when the reply ends
    await page.click('#btnHeaderFiles');
    assert.ok(await el('#hqRail').isVisible(), 'Topics come back');
    assert.ok(!(await el('#workPane').isVisible()));

    // A link in the chat opens there too.
    await page.locator('.prose a, .prose button', {hasText: 'report.md'}).last().click();
    await page.locator('#fileViewerBody', {hasText: 'Quarterly report'}).waitFor();
    await noPopup('chat link');

    // Skills replace files: compact list with icons, click in for details; half-written edit survives a look at files.
    await page.click('#btnHeaderTools');
    await page.locator('.work-tool-row .work-tool-name', {hasText: 'Markfile'}).waitFor();
    assert.ok(!(await el('#fileSheet').isVisible()));
    await noPopup('skills');
    assert.ok(await page.locator('.work-tool-row .work-tool-icon svg').first().isVisible(), 'skill icon rendered on list row');
    assert.strictEqual(await page.locator('#workToolsBody .work-detail-desc').count(), 0, 'list view omits descriptions');
    assert.strictEqual(await page.locator('#workToolsBody', {hasText: 'Disconnect'}).count(), 0, 'Disconnect hidden in list view');
    assert.strictEqual(await page.locator('#workToolsBody', {hasText: 'Remove'}).count(), 0, 'Remove is not on the list');
    await shot('skills');
    await page.locator('.work-tool-row', {hasText: 'Markfile'}).click();
    await page.locator('#workToolsBody .work-detail-desc').waitFor();
    assert.strictEqual(await el('#btnWorkAdminBack').innerText(), '← Skills');
    assert.ok(await page.locator('#workToolsBody', {hasText: 'someone@example.com'}).isVisible(), 'account shown in detail view');
    assert.ok(await el('#btnWorkDetailEdit').isVisible(), 'admin Edit button shown in detail view');
    await page.locator('.work-tool-caps summary').click();
    assert.ok(await page.locator('.work-chip', {hasText: 'search'}).isVisible());
    await shot('skill-detail');
    await page.click('#btnWorkAdminBack');
    await page.locator('.work-tool-row .work-tool-name', {hasText: 'Markfile'}).waitFor();
    await page.click('#btnWorkAdminAdd');
    // Default Add view opens the Integrations catalog (Google Calendar, Gmail, Google Drive, Slack).
    assert.ok(await el('[data-catalog-pick="google-calendar"]').isVisible(), 'Google Calendar listed in catalog');
    assert.ok(await el('[data-catalog-pick="slack"]').isVisible(), 'Slack listed in catalog');
    await shot('skill-catalog');
    await page.click('[data-catalog-pick="google-calendar"]');
    assert.ok(await el('#waOAuthClientId').isVisible(), 'guided Google OAuth client ID input shown');
    assert.ok(await el('#waOAuthClientSecret').isVisible(), 'guided Google OAuth client secret input shown');
    assert.ok(!(await el('#waJson').isVisible()), 'advanced JSON stays collapsed on guided OAuth setup');
    await shot('skill-google');
    await page.click('#btnWorkCatalogBack');
    assert.ok(await el('[data-catalog-pick="gmail"]').isVisible(), 'back returns to catalog');
    // Install CLI tab starts cleanly on Install command (no raw JSON box shown yet).
    await page.click('[data-admin-addmode="install"]');
    assert.ok(await el('#waScript').isVisible(), 'install command box shown first');
    assert.equal(await el('#waJson').count(), 0, 'JSON hidden until detected or manual');
    await page.fill('#waScript', 'curl -fsSL https://vaca.fdry.dev/install.sh | sh');
    await page.click('#btnWorkAdminDetect');
    await page.locator('.work-detect-banner', {hasText: 'Detected CLI'}).waitFor();
    assert.equal(await page.inputValue('#waLabel'), 'Vaca');
    const autoAction = name => el('#waAutoList').getByRole('checkbox', {name, exact: true});
    assert.ok(await el('#waAutoActions').isVisible(), 'automatic actions open after detect');
    assert.ok(!(await el('#waJson').isVisible()), 'advanced JSON stays collapsed after detect');
    assert.equal(await el('#waAutoCount').textContent(), '2 of 2');
    assert.ok(await el('#btnWorkAutoAll').isDisabled(), 'select all disabled when all selected');
    assert.ok(await el('#btnWorkAutoNone').isEnabled(), 'deselect all enabled when all selected');
    await page.click('#btnWorkAutoNone');
    assert.equal(await el('#waAutoCount').textContent(), '0 of 2');
    assert.ok(await el('#btnWorkAutoNone').isDisabled(), 'deselect all disabled when none selected');
    assert.ok(await el('#btnWorkAutoAll').isEnabled(), 'select all enabled when none selected');
    await page.click('#btnWorkAutoAll');
    assert.equal(await el('#waAutoCount').textContent(), '2 of 2');
    await autoAction('requests create').uncheck();
    assert.equal(await el('#waAutoCount').textContent(), '1 of 2');
    await page.click('#waScriptSection summary');
    assert.ok(!(await el('#waRunSetup').isChecked()), 'setup does not re-run by default after detect');
    // Remote MCP tab shows URL input and static OAuth callback URL.
    await page.click('[data-admin-addmode="mcp"]');
    assert.ok(await el('#waMcpUrl').isVisible(), 'MCP URL field shown');
    assert.ok(await el('.work-oauth-cb-bar').isVisible(), 'OAuth callback URL hint shown');
    // Custom tab: CLI / HTTP / MCP / Guide starter templates.
    await page.click('[data-admin-addmode="manual"]');
    await page.click('[data-admin-tpl="cli"]');
    const starter = JSON.parse(await page.inputValue('#waJson'));
    assert.deepStrictEqual(starter.allow_subcommands, ['create', 'update', 'delete']);
    assert.deepStrictEqual(starter.confirm_subcommands || [], []);
    assert.equal(await el('#waAutoCount').textContent(), '3 of 3');
    assert.ok(await autoAction('create').isChecked());
    await page.click('[data-admin-tpl="http"]');
    assert.ok(await el('#waAutoActions').isHidden());
    await page.click('#btnWorkAdminCancel');
    await page.locator('.work-tool-row', {hasText: 'Markfile'}).click();
    await page.click('[data-admin-edit]');
    // Edit view opens Automatic actions by default and keeps Advanced JSON collapsed.
    assert.ok(await autoAction('create').isVisible(), 'edit opens automatic actions by default');
    assert.ok(!(await el('#waJson').isVisible()), 'edit keeps advanced JSON collapsed by default');
    assert.equal(await el('#waAutoCount').textContent(), '0 of 2');
    assert.equal(await autoAction('search').count(), 0);
    await page.click('#btnWorkAutoAll');
    assert.equal(await el('#waAutoCount').textContent(), '2 of 2');
    await page.click('#btnWorkAutoNone');
    assert.equal(await el('#waAutoCount').textContent(), '0 of 2');
    await autoAction('create').check();
    assert.equal(await el('#waAutoCount').textContent(), '1 of 2');
    await page.click('#waAdvancedSection summary');
    const draft = JSON.parse(await page.inputValue('#waJson'));
    assert.deepStrictEqual(draft.allow_subcommands, ['create']);
    assert.deepStrictEqual(draft.confirm_subcommands, ['base row delete']);
    assert.deepStrictEqual(draft.read_only_subcommands, ['search']);
    await page.click('#waScriptSection summary');
    assert.ok(!(await el('#waRunSetup').isChecked()));
    await shot('skill-actions');
    await autoAction('create').uncheck();
    const reverted = JSON.parse(await page.inputValue('#waJson'));
    assert.deepStrictEqual(reverted.allow_subcommands || [], []);
    assert.deepStrictEqual(reverted.confirm_subcommands.sort(), ['base row delete', 'create']);
    await page.fill('#waJson', JSON.stringify(draft));
    assert.ok(await autoAction('create').isChecked());
    await page.fill('#waJson', '{"name":"half');
    assert.ok(await el('#waAutoActions').isHidden());
    assert.ok(await el('#btnWorkAdminRemove').isVisible());
    await shot('skill-edit');
    await page.click('#btnHeaderFiles');
    await row('report.md').first().waitFor();
    await page.click('#btnHeaderTools');
    assert.strictEqual(await page.inputValue('#waJson'), '{"name":"half');
    await page.click('#btnWorkAdminBack');
    await page.locator('.work-tool-detail .work-tool-name', {hasText: 'Markfile'}).waitFor();
    await page.click('#btnWorkAdminBack');
    await page.locator('.work-tool-row .work-tool-name', {hasText: 'Markfile'}).waitFor();
    await page.click('#btnHeaderFiles');
    await row('report.md').first().waitFor();

    // The pane follows the session to another project.
    await page.locator('.folder-row', {hasText: 'Q2-Ops'}).click();
    await page.locator('#sessList section', {hasText: 'Q2-Ops'}).locator('.folder-new').click();
    await page.waitForSelector('#newSheet.open');
    await page.click('#btnCreateNew');
    await row('ops.md').waitFor({timeout: 10000});
    assert.strictEqual(await row('report.md').count(), 0, 'only this project');
    await page.click('#btnDrawerSchedules');
    assert.ok(await el('#hq-cron').isVisible(), 'schedules bring the panel back');

    // Todos tab: on-demand Scan button proposes todos, manual Add works, Schedule daily pre-fills Cron.
    await page.click('#hqTodosTab');
    assert.ok(await el('#hq-todos').isVisible(), 'todos tab opens');
    await page.click('#todoScanBtn');
    await page.locator('.todo-title', {hasText: 'Approve Babs leave request'}).waitFor();
    await page.click('#todoAddToggle');
    await page.fill('#todoAddInput', 'Send Q2 summary');
    await page.click('#todoAddSave');
    await page.locator('.todo-title', {hasText: 'Send Q2 summary'}).waitFor();
    const tabFit = await page.evaluate(() => {
      const bar = document.querySelector('.hq-tabs').getBoundingClientRect();
      const todo = document.getElementById('hqTodosTab').getBoundingClientRect();
      const cron = document.getElementById('hqCronTab').getBoundingClientRect();
      return { rightOverflow: todo.right - bar.right, topDiff: Math.abs(todo.top - cron.top) };
    });
    assert.ok(tabFit.rightOverflow <= 1, 'todos tab fits inside tab bar: ' + JSON.stringify(tabFit));
    assert.ok(tabFit.topDiff <= 1, 'todos tab aligns with other tabs: ' + JSON.stringify(tabFit));
    await shot('todos');
    await page.locator('.todo-card', {hasText: 'Send Q2 summary'}).locator('[data-todo-status="done"]').click();
    await page.locator('.todo-done-group summary', {hasText: 'Done (1)'}).waitFor();
    await page.click('#todoScheduleBtn');
    assert.ok(await el('#cronDialog').isVisible(), 'schedule daily opens cron modal');
    assert.equal(await page.inputValue('#cronName'), 'Morning todo scan');
    assert.equal(await page.inputValue('#cronSchedule'), '0 9 * * 1-5');
    await page.click('#cronCancel');

    // Personal memory stays behind the scenes (no user-facing MEMORY.md file button or editor).
    assert.equal(await el('#btnDrawerMemory').count(), 0, 'no drawer Memory file button');
    assert.equal(await el('#btnMemoryTop').count(), 0, 'no header Memory file button');
    assert.equal(await el('#workMemoryDialog').count(), 0, 'no Memory file editor dialog');

    // From wide to narrow with the pane open: the same pane as a full page.
    await page.click('#btnHeaderFiles');
    await row('ops.md').waitFor();
    for (const [w, h] of [[800, 900], [390, 800], [320, 640]]) {
      await page.setViewportSize({width: w, height: h});
      await page.waitForTimeout(150);
      assert.ok(await width('#workPane') === w, 'full page at ' + w);
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'no sideways scroll at ' + w);
      await row('ops.md').click();
      await page.locator('#fileViewerBody', {hasText: 'Ops'}).waitFor();
      if (w === 390) await shot('phone-file');
      await page.click('#btnFileBack');
      await row('ops.md').waitFor();
      if (w === 390) await shot('phone-files');
    }
    await page.setViewportSize({width: 390, height: 800});
    await page.locator('#fileSheet [data-pane-close]').click();
    assert.ok(await el('#promptInput').isVisible() && !(await el('#workPane').isVisible()));
    await page.click('#btnHeaderActions');
    await page.click('#btnToolsTop');
    await page.locator('.work-tool-row .work-tool-name', {hasText: 'Markfile'}).waitFor();
    await noPopup('phone skills');
    await shot('phone-skills');
    await page.locator('.work-tool-row', {hasText: 'Markfile'}).click();
    await page.locator('#workToolsBody .work-detail-desc').waitFor();
    assert.strictEqual(await el('#btnWorkAdminBack').innerText(), '← Skills');
    assert.ok(!(await page.locator('#workToolsDialog [data-pane-close]').isVisible()), 'phone detail uses ← Skills, not ← Chat');
    await shot('phone-skill-detail');
    await page.click('[data-admin-edit]');
    await autoAction('create').check();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'actions fit phone');
    await shot('phone-skill-actions');
    await page.click('#btnWorkAdminBack');
    await page.locator('.work-tool-detail .work-tool-name', {hasText: 'Markfile'}).waitFor();
    await page.click('#btnWorkAdminBack');
    await page.locator('.work-tool-row .work-tool-name', {hasText: 'Markfile'}).waitFor();
    await page.locator('#workToolsDialog [data-pane-close]').click();
    assert.ok(!(await el('#workPane').isVisible()));

    // Nothing there yet.
    await page.setViewportSize({width: 1280, height: 800});
    await page.click('#btnWorkNewProj');
    await page.fill('#workNewProjInput', 'Empty');
    await page.click('#btnWorkNewProjSave');
    await page.locator('#sessList section', {hasText: 'Empty'}).locator('.folder-new').click();
    await page.waitForSelector('#newSheet.open');
    await page.click('#btnCreateNew');
    await el('#sessFolderName', {hasText: 'Empty'}).waitFor();
    await page.waitForFunction(() => !document.querySelector('#newSheet.open') && document.getElementById('sessFolderName').textContent === 'Empty');
    await page.click('#btnHeaderFiles');
    await page.locator('#fileRows', {hasText: 'No files yet.'}).waitFor();
    assert.ok(!(await el('#fileFilter').isVisible()), 'no search over nothing');
    await shot('files-empty');
    assert.strictEqual(errors.join('\n'), '');
    console.log('work pane: ok (' + kind + ')');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exit(1); });
