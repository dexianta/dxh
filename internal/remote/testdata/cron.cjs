// DXH_DEVICE_BROWSER=1 go test -race -run TestCronBrowser ./internal/remote
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');

(async () => {
  const browser = await chromium.launch({executablePath: process.env.DXH_HQ_BROWSER_PATH || process.env.PLAYWRIGHT_EXECUTABLE_PATH});
  const desktop = await browser.newPage({viewport: {width: 1280, height: 800}, colorScheme: 'dark'});
  const phone = await browser.newPage({viewport: {width: 390, height: 844}, isMobile: true, hasTouch: true, colorScheme: 'dark'});
  const errors = [];
  const shot = (p, name) => p.screenshot({path: path.join('/tmp/cron-pwa-review', name + '.png'), animations: 'disabled'});
  const hide = locator => locator.waitFor({state: 'hidden'});
  const send = async (p, text) => {
    await p.fill('#promptInput', text);
    await p.click('#btnSend');
  };
  const save = async p => {
    await p.click('#cronSave');
    await hide(p.locator('#cronDialog'));
  };
  const remove = async (p, row) => {
    p.once('dialog', d => d.accept());
    await row.locator('[data-cron=delete]').click();
    await hide(row);
  };
  async function checkWidth(width, selectors) {
    const overflow = await desktop.evaluate(selectors => selectors.flatMap(sel => {
      const nodes = [...document.querySelectorAll(sel)].filter(el => el.getClientRects().length);
      if (!nodes.length) return [sel + ' hidden'];
      return nodes.flatMap(el => {
        const box = el.getBoundingClientRect();
        if (box.left >= -1 && box.right <= innerWidth+1 && el.scrollWidth <= el.clientWidth+1) return [];
        return [[sel,box.left,box.right,el.scrollWidth,el.clientWidth]];
      });
    }), ['html','body',...selectors]);
    assert.deepEqual(overflow, [], 'overflow at ' + width + ': ' + JSON.stringify(overflow));
  }

  try {
    await Promise.all([desktop, phone].map(async p => {
      p.setDefaultTimeout(7500);
      p.on('pageerror', e => errors.push(e.message));
      p.on('request', req => {
        if (new URL(req.url()).pathname.startsWith('/api/gateway/')) errors.push('Gateway request in personal mode');
      });
      await p.goto(process.env.DXH_TEST_LINK);
      await p.locator('#sessTitle', {hasText: 'Project chat'}).waitFor();
      await hide(p.locator('#hqRail'));
      await hide(p.locator('#hqStrip'));
      assert(await p.locator('.chat-layout').evaluate(el => el.clientWidth === el.querySelector('main').clientWidth));
    }));
    console.log('Plain chat has no card or mobile strip.');
    await desktop.fill('#promptInput', '/cr');
    await desktop.locator('#slashMenu [data-scmd=cron]', {hasText:'run|pause|enable|rm'}).waitFor();
    await desktop.locator('#slashMenu [data-scmd=cron]').click();
    await desktop.locator('#hqRail #hqCronTab[aria-selected=true]').waitFor();
    await desktop.click('#hqClose');
    await hide(desktop.locator('#hqRail'));

    const naturalPrompt = "check each day at 6pm Barcelona time, of that days agent activity on Microset, and check if there's something to improve";
    // Plain `/cron <sentence>` asks the active agent to inspect and propose first (does not pop the form).
    await send(desktop, '/cron ' + naturalPrompt);
    await desktop.locator('#timelineInner .user-bubble', {hasText:'/cron ' + naturalPrompt}).waitFor();
    await desktop.locator('#timelineInner', {hasText:'Remote echo: /cron ' + naturalPrompt}).waitFor();
    assert.equal(await desktop.locator('#cronDialog').evaluate(el => el.open), false);

    // `/cron add <sentence>` is the fast-path manual form pre-filled by cron_draft.
    await send(desktop, '/cron add ' + naturalPrompt);
    await desktop.locator('#cronDialog[open] #cronHeading', {hasText:'Add cron'}).waitFor();
    assert.ok(await desktop.inputValue('#cronName'));
    assert.equal(await desktop.inputValue('#cronSchedule'), '0 18 * * *');
    assert.equal(await desktop.inputValue('#cronTimezone'), 'Europe/Madrid');
    assert.equal(await desktop.inputValue('#cronPrompt'), naturalPrompt);
    assert.equal(await desktop.evaluate(() => document.activeElement.id), 'cronName');
    await desktop.locator('#cronDraftHint', {hasText:'Schedule detected'}).waitFor();
    const naturalName = 'Microset activity review';
    await desktop.fill('#cronName', naturalName);
    await desktop.fill('#cronTimezone', ' Europe/Madrid ');
    await save(desktop);
    const naturalRow = desktop.locator('.cron-job', {hasText:naturalName});
    const scheduleLabel = 'Daily at 18:00 · Europe/Madrid';
    await naturalRow.getByText(scheduleLabel).waitFor();
    await naturalRow.locator('.cron-toggle').click();
    await naturalRow.locator('.cron-details').getByText(scheduleLabel).waitFor();
    await naturalRow.getByRole('button', {name:'Edit'}).click();
    assert.equal(await desktop.inputValue('#cronTimezone'), 'Europe/Madrid');
    await desktop.fill('#cronTimezone', '');
    await save(desktop);
    await hide(naturalRow.getByText('Europe/Madrid'));

    await send(desktop, '/cron pause');
    await desktop.locator('#toast', {hasText:'Usage: /cron pause <name or id>'}).waitFor();
    await send(desktop, '/cron pause ' + naturalName.toUpperCase());
    await naturalRow.locator('.cron-dot.paused').waitFor();
    await desktop.locator('#toast', {hasText:'Paused “' + naturalName + '”'}).waitFor();
    await send(desktop, '/cron enable ' + naturalName);
    await naturalRow.locator('.cron-dot.enabled').waitFor();
    await send(desktop, '/cron run ' + naturalName);
    await naturalRow.locator('.cron-run', {hasText:'ok · manual'}).waitFor();
    await send(desktop, '/cron rm ' + naturalName);
    await hide(naturalRow);
    await desktop.locator('#toast', {hasText:'Deleted “' + naturalName + '”'}).waitFor();

    await send(desktop, '/cron add audit slow queries');
    await desktop.locator('#cronDialog[open]').waitFor();
    assert.equal(await desktop.inputValue('#cronPrompt'), 'audit slow queries');
    assert.equal(await desktop.inputValue('#cronSchedule'), '');
    assert.equal(await desktop.inputValue('#cronTimezone'), '');
    assert.equal(await desktop.evaluate(() => document.activeElement.id), 'cronSchedule');
    await desktop.locator('#cronDraftHint', {hasText:'Enter a schedule'}).waitFor();
    await desktop.click('#cronCancel');
    await send(desktop, '/schedule add @daily review alerts');
    await desktop.locator('#cronDialog[open]').waitFor();
    assert.equal(await desktop.inputValue('#cronSchedule'), '@daily');
    assert.equal(await desktop.inputValue('#cronPrompt'), 'review alerts');
    await desktop.click('#cronCancel');
    console.log('Sent /cron sentence to agent, drafted via /cron add, cleared timezone, ran slash actions and preserved an unmatched prompt.');

    await send(desktop, '/cron');
    await desktop.click('#cronAdd');
    assert.equal(await desktop.locator('#cronAdvanced').evaluate(el => el.open), false, 'advanced starts collapsed');
    await desktop.click('#cronAdvanced summary');
    assert.equal(await desktop.inputValue('#cronCwd'), process.env.DXH_TEST_CWD);
    assert.equal(await desktop.inputValue('#cronHarness'), 'codex');
    for (const id of ['cronName', 'cronSchedule', 'cronTimezone', 'cronPrompt', 'cronTopic']) {
      assert.equal(await desktop.inputValue('#' + id), '');
    }
    const name = 'Release review';
    const prompt = 'Review open pull requests and flag any blockers for the next release.';
    await desktop.fill('#cronName', name);
    await desktop.fill('#cronTopic', 'release');
    await desktop.fill('#cronPrompt', prompt);
    await desktop.fill('#cronTimezone', 'Europe/Madrid');
    await desktop.selectOption('#cronMode', 'reuse');
    await desktop.selectOption('#cronOverlap', 'queue');
    await desktop.fill('#cronSchedule', 'not a schedule');
    await desktop.click('#cronSave');
    await desktop.locator('#cronError', {hasText:'schedule'}).waitFor();
    await desktop.getByText('Weekdays 9:00', {exact:true}).click();
    assert.equal(await desktop.inputValue('#cronSchedule'), '0 9 * * 1-5');
    await save(desktop);

    const row = desktop.locator('.cron-job', {hasText:name});
    await row.getByText('Weekdays at 09:00 · Europe/Madrid').waitFor();
    await phone.locator('#hqStrip').waitFor();
    await phone.click('#hqAgents');
    await phone.locator('#hqDialog .cron-job', {hasText:name}).waitFor();
    await row.locator('.cron-toggle').click();
    await row.getByText(prompt).waitFor();
    await row.getByText(/Session · reuse.*Overlap · queue/).waitFor();
    await row.getByText('No runs yet').first().waitFor(); // the summary and the details both say it
    await row.getByText('Pause', {exact:true}).click();
    await phone.locator('.cron-dot.paused').waitFor();
    await row.getByText('Resume', {exact:true}).click();
    await phone.locator('.cron-dot.enabled').waitFor();
    await row.getByText('Run now').click();
    await row.locator('.cron-run', {hasText:'ok · manual'}).getByText('Remote echo: ' + prompt).waitFor();
    await desktop.locator('#hqList [data-topic=release]').waitFor({state:'attached'});
    await row.getByText('#release').click();
    await desktop.locator('#hqList [data-topic=release]').waitFor();
    await desktop.locator('#hqTab').press('End');
    await desktop.locator('#hqCronTab[aria-selected=true]').waitFor();
    await phone.locator('.cron-toggle').click();
    await phone.locator('.cron-run', {hasText:'ok · manual'}).waitFor();
    console.log('Created, paused, resumed and ran the job. A second client received live updates and history.');

    await phone.click('#hqClose');
    await send(phone, '/schedule add');
    await phone.fill('#cronName', 'Design check');
    await phone.click('#cronAdvanced summary');
    await phone.fill('#cronCwd', process.env.DXH_TEST_OTHER);
    await phone.fill('#cronPrompt', 'Check the design handoff.');
    await phone.getByText('Every 30m', {exact:true}).click();
    await save(phone);
    const other = desktop.locator('#cronList details');
    await other.getByText('Other projects (1)').waitFor();
    await hide(other.locator('.cron-job'));
    await other.locator('summary').click();
    await other.getByText('Design check').waitFor();
    assert.equal(await desktop.locator('.cron-job strong').first().textContent(), name);
    await other.locator('summary').click();
    await shot(desktop, 'cron-desktop');
    await shot(phone, 'cron-phone');
    await row.getByText('Edit', {exact:true}).click();
    await shot(desktop, 'cron-modal-desktop');
    await desktop.click('#cronCancel');
    for (const width of [320,390,768,979,980,1024,1280,1440]) {
      await desktop.setViewportSize({width, height:800});
      await desktop.fill('#promptInput', '/schedule');
      await checkWidth(width, ['#slashMenu','.slash-row','#cmdHintRow','#cmdHintPill']);
      await desktop.fill('#promptInput', '');
      const narrow = width < 980;
      if (narrow) await desktop.click('#hqAgents');
      await desktop.locator(narrow ? '#hqDialog[open]' : '#hqRail').waitFor();
      await desktop.click('#hqCronTab');
      await row.locator('.cron-run').waitFor();
      await checkWidth(width, ['.topbar','.chat-layout','#promptInput',narrow ? '#hqDialog' : '#hqRail',
        '#hqPanel','.hq-tabs','.hq-tabs button','#hq-cron','#cronList','.cron-job','.cron-toggle','.cron-details','.cron-actions','.cron-run']);
      await row.getByText('Edit', {exact:true}).click();
      await checkWidth(width, ['#cronDialog','#cronForm','.cron-presets','.cron-advanced','#cronForm .field']);
      await desktop.click('#cronCancel');
      if (narrow) await desktop.click('#hqClose');
    }
    console.log('Slash hints, expanded jobs and editor fit all eight widths.');
    await row.locator('[data-cron=session]').click();
    await desktop.locator('#sessTitle', {hasText:name}).waitFor();
    await desktop.locator('#timelineInner .user-bubble', {hasText:prompt}).waitFor();
    await send(desktop, '/cron add');
    await desktop.locator('#cronDialog[open]').waitFor();
    await desktop.click('#cronCancel');
    await row.locator('.cron-toggle').click();
    await row.getByText('Edit', {exact:true}).click();
    assert.equal(await desktop.inputValue('#cronPrompt'), prompt);
    await desktop.fill('#cronName', 'Morning review');
    // Test multi-schedule preset + editing one of the extra schedule rows (3x daily with custom minute).
    await desktop.getByText('3× daily', {exact:true}).click();
    assert.equal(await desktop.locator('#cronExtraSchedules .cron-sched-extra').count(), 2);
    await desktop.locator('#cronExtraSchedules .cron-sched-extra').first().fill('30 14 * * *');
    await save(desktop);
    const edited = desktop.locator('.cron-job', {hasText:'Morning review'});
    await edited.getByText('Daily at 09:00, 14:30, 19:00').waitFor();
    await phone.locator('.cron-job', {hasText:'Morning review'}).waitFor();
    // Re-open edit to verify all 3 schedule rows hydrate cleanly, then switch back to single Daily 9:00.
    await edited.getByText('Edit', {exact:true}).click();
    assert.equal(await desktop.inputValue('#cronSchedule'), '0 9 * * *');
    assert.equal(await desktop.locator('#cronExtraSchedules .cron-sched-extra').count(), 2);
    assert.equal(await desktop.locator('#cronExtraSchedules .cron-sched-extra').first().inputValue(), '30 14 * * *');
    await desktop.getByText('Daily 9:00', {exact:true}).click();
    assert.equal(await desktop.locator('#cronExtraSchedules .cron-sched-extra').count(), 0);
    await save(desktop);
    await edited.getByText('Daily at 09:00').waitFor();
    desktop.once('dialog', d => d.dismiss());
    await edited.getByText('Delete').click();
    await edited.waitFor();
    await remove(desktop, edited);
    await other.locator('summary').click();
    await other.locator('.cron-toggle').click();
    await remove(desktop, other.locator('.cron-job'));
    // The run session still owns the topic. The original chat has no linked content.
    await desktop.locator('#hqRail').waitFor();
    await desktop.locator('#sessList .sess-item',{hasText:'Project chat'}).click();
    await desktop.locator('#sessTitle', {hasText:'Project chat'}).waitFor();
    await hide(desktop.locator('#hqRail'));
    await hide(phone.locator('#hqStrip'));
    await hide(phone.locator('#hqDialog'));
    await desktop.context().setOffline(true);
    await desktop.waitForFunction(() => !navigator.onLine);
    const offline = 'check alerts daily at 6pm';
    await send(desktop, '/schedule add ' + offline);
    await desktop.locator('#cronDialog[open]').waitFor({timeout:2000});
    assert.equal(await desktop.inputValue('#cronPrompt'), offline);
    assert.equal(await desktop.inputValue('#cronSchedule'), '');
    await desktop.click('#cronCancel');
    assert.deepEqual(errors, []);
    console.log('Opened the run session, edited, confirmed deletion and preserved a draft offline.');
  } catch (e) {
    for (const p of [desktop,phone]) console.error(await p.evaluate(() => document.body.innerText.slice(0,1600)));
    throw e;
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
