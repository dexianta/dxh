// node internal/remote/testdata/supervise.cjs [chromium|webkit]
// /supervise: the form, the line that says it is on, the supervisor's messages, turning it off.
// SHOTS=dir saves pictures.
const assert = require('node:assert/strict');
const path = require('node:path');
const engine = process.argv[2] || 'chromium';

(async () => {
  const browser = await require('playwright')[engine].launch(process.env.PLAYWRIGHT_EXECUTABLE_PATH ? {executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH} : {});
  const errors = [];
  const at = m => new Date(Date.now() - m * 60000).toISOString();
  const round1 = '[Message from codex supervisor · round 1 of 5]: Not done yet. I ran the tests:\n\n- An empty file **crashes** it.\n- The name is cut at 320px.\n\nFix both.';
  const timeline = [
    {kind: 'user', text: 'Make the file reader open large files, and test it', timestamp: at(14)},
    {kind: 'assistant', harness: 'claude', text: 'Large files now open in parts. All tests pass.', timestamp: at(8)},
    {kind: 'user', text: round1, timestamp: at(6)},
    {kind: 'assistant', harness: 'claude', text: 'Fixed both. All tests pass.', timestamp: at(2)},
  ];
  const on = {phase: 'checking', supervisor_id: 'sup', harness: 'codex', model: 'gpt-5.3-codex', effort: 'high', round: 2, max_rounds: 10, instruction: 'get all tests passing'};

  async function open(viewport, mobile) {
    const page = await browser.newPage({viewport, serviceWorkers: 'block', ...(mobile ? {hasTouch: true, isMobile: engine !== 'firefox'} : {})});
    page.setDefaultTimeout(6000);
    page.on('pageerror', err => errors.push(err.message));
    const sent = [];
    let ws;
    let supervisors = ['codex', 'claude', 'agy'];
    const show = (extra, tl = timeline) => {
      const task = {id: 'a', task_id: 'a', name: 'file reader', cwd: '/code/dxh', folder: 'dxh', state: 'idle', harness: 'claude', model: 'claude-opus-5-5', kind: 'task', timeline: tl, ...extra};
      const row = {...task, timeline: undefined, supervision: undefined, supervised_by: task.supervision?.harness, updated_at: at(2), last_message: 'Fixed both. All tests pass.', last_role: 'assistant'};
      const other = {id: 'b', task_id: 'b', name: 'release notes', cwd: '/code/dxh', folder: 'dxh', state: 'idle', harness: 'agy', kind: 'task', updated_at: at(120)};
      ws.send(JSON.stringify({type: 'state_sync', task, sessions: [row, other], supervisors, default_task_id: 'a'}));
    };
    await page.route('https://dxh.test/**', r => r.fulfill({path: path.join(__dirname, '../web/index.html'), contentType: 'text/html'}));
    await page.routeWebSocket(/ws\/client/, w => {
      ws = w;
      w.onMessage(data => {
        const msg = JSON.parse(data);
        if (msg.type === 'auth') { w.send(JSON.stringify({type: 'auth_ok', online: true, host_name: 'Studio'})); show({}, timeline.slice(0, 2)); }
        else sent.push(msg);
      });
    });
    await page.goto('https://dxh.test/r/mobiletest#' + 'x'.repeat(43));
    await page.locator('.user-bubble').last().waitFor({state: 'attached'});
    if (await page.locator('#drawer.open').count()) await page.locator('.sess-item').first().click();
    const asked = async () => {
      for (let i = 0; i < 60; i++) {
        const m = sent.findIndex(m => m.type === 'supervise');
        if (m >= 0) { const [msg] = sent.splice(m, 1); return {action: msg.action, supervise: msg.supervise, task: msg.task_id}; }
        await page.waitForTimeout(25);
      }
      throw new Error('nothing sent');
    };
    const shot = async name => { if (process.env.SHOTS) await page.screenshot({path: path.join(process.env.SHOTS, `${name}.png`)}); };
    const run = async text => { await page.locator('#promptInput').fill(text); await page.locator('#promptInput').press('Control+Enter'); };
    const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth);
    const host = agents => { supervisors = agents; };
    const reply = msg => ws.send(JSON.stringify(msg));
    return {host, reply, page, el: (s, o) => page.locator(s, o), show, asked, shot, run, fits, sent};
  }

  try {
    const {page, el, show, asked, shot, run, sent, host, reply} = await open({width: 1100, height: 820});
    assert.equal(await el('#superviseLine').isVisible(), false);

    // The form: another agent by default, and Enter starts.
    await run('/supervise');
    await el('#superviseForm').waitFor();
    assert.equal(await el('#superviseForm [aria-pressed=true]').allInnerTexts().then(t => t.join()), 'codex');
    assert.ok(sent.some(m => m.type === 'get_models' && m.harness === 'codex'));
    await page.keyboard.press('Escape');
    assert.equal(await el('#superviseForm').isVisible(), false, 'Esc closes it');

    await run('/supervise fix <small> things\nyourself');
    assert.equal(await el('.sup-what').innerText(), '“fix <small> things yourself”');
    await el('[data-sup-agent=agy]').click();
    await el('[data-sup-agent=codex]').click();
    const model = await el('#supModel option').nth(1).getAttribute('value');
    await el('#supModel').selectOption(model);
    await shot('web-pick');
    show({}, timeline.slice(0, 2)); // an update must not undo what was picked
    await page.waitForTimeout(100);
    await el('.sup-go').press('Enter');
    const start = await asked();
    assert.equal(start.task, 'a');
    assert.equal(start.supervise.harness, 'codex');
    assert.ok(model.startsWith(start.supervise.model), start.supervise.model);
    assert.equal(start.supervise.instruction, 'fix <small> things\nyourself');
    assert.equal(await el('#superviseForm').isVisible(), false);

    // On: said by the message box, in the header, in the list and on its messages.
    show({supervision: on});
    await el('#superviseLine').waitFor();
    assert.match((await el('#superviseLine').innerText()).replace(/\s+/g, ' '), /supervised by codex · gpt-5.3-codex · round 2 of 10 · checking the work turn off/);
    assert.match(await el('#sessSub').innerText(), /supervised by codex/);
    assert.equal(await el('.sup .prose li').count(), 2);
    await el('.sup .msg-head', {hasText: /codex\s*supervisor · round 1 of 5/}).waitFor();
    assert.equal(await el('.user-bubble').count(), 1, 'the supervisor is not the user');
    assert.ok(!(await el('.sup').innerText()).includes('[Message from'));
    await el('#promptInput').press('ArrowUp');
    assert.equal(await el('#promptInput').inputValue(), timeline[0].text, '↑ recalls only what the user sent');
    await el('#promptInput').fill('');
    await shot('web-on');

    // Change it while it is on: the form starts from what is set.
    await run('/supervise');
    assert.equal(await el('.sup-what').innerText(), '“get all tests passing”');
    assert.equal(await el('#superviseLine').isVisible(), false);
    await el('[data-sup-cancel]').click();
    await el('#superviseLine').waitFor();

    show({supervision: {...on, phase: 'needs_you', note: 'publish v0.6.44?'}});
    await el('.sup-needs', {hasText: 'needs you: publish v0.6.44?'}).waitFor();
    await shot('web-needs');

    await el('[data-sup-off]').click();
    assert.deepEqual(await asked(), {action: 'off', supervise: undefined, task: 'a'});
    show({}, [...timeline, {kind: 'system', text: 'supervision by codex turned off after 2 rounds', timestamp: at(0)}]);
    await el('[data-supervise-again]').waitFor();
    assert.equal(await el('#superviseLine').isVisible(), false);
    await shot('web-off');
    await el('[data-supervise-again]').click();
    assert.deepEqual((await asked()).supervise, {again: true});

    show({}, [...timeline, {kind: 'system', text: '[Message from codex supervisor · done after 2 rounds]: Done. I ran all tests myself. Publishing is up to you.', timestamp: at(0)}]);
    await el('.sup', {hasText: 'done after 2 rounds'}).waitFor();
    await shot('web-done');

    // Only agents this computer has are offered, and a start that fails says so.
    host(['claude']);
    show({});
    await page.waitForTimeout(100);
    await run('/supervise');
    assert.equal(await el('[data-sup-agent]').allInnerTexts().then(t => t.join()), 'claude');
    await el('.sup-go').click();
    assert.equal((await asked()).supervise.harness, 'claude');
    reply({type: 'action_result', ok: false, error: 'claude could not start', task_id: 'a'});
    await el('.toast', {hasText: 'claude could not start'}).waitFor();
    host([]);
    show({});
    await page.waitForTimeout(100);
    await run('/supervise');
    await el('.toast', {hasText: 'may need a newer dxh'}).waitFor();
    assert.equal(await el('#superviseForm').isVisible(), false);
    host(['codex', 'claude', 'agy']);

    // Its own session can't be supervised.
    show({supervises: 'b'});
    await page.waitForTimeout(100);
    await run('/supervise');
    await el('.toast', {hasText: 'supervisor itself'}).waitFor();
    assert.equal(await el('#superviseForm').isVisible(), false);

    for (const width of [390, 320]) {
      const m = await open({width, height: 780}, true);
      m.show({supervision: on});
      await m.el('#superviseLine').waitFor();
      assert.equal(await m.fits(), true, `the line fits ${width}px`);
      assert.ok((await m.el('#superviseLine').boundingBox()).height < 44, 'one row');
      assert.ok(await m.el('.sup-round').isVisible());
      await m.shot(`phone-on-${width}`);
      m.show({supervision: {...on, phase: 'needs_you', note: 'publish v0.6.44 now, or wait for the other release?'}});
      await m.el('.sup-needs').waitFor();
      assert.equal(await m.fits(), true);
      await m.shot(`phone-needs-${width}`);
      m.show({});
      await m.run('/supervise keep going until all tests pass');

      await m.el('#superviseForm').waitFor();
      assert.equal(await m.fits(), true, `the form fits ${width}px`);
      await m.shot(`phone-pick-${width}`);
      await m.page.close();
    }
    assert.deepEqual(errors, []);
    console.log('supervise ok ' + engine);
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
