// node internal/remote/testdata/prompt-history.cjs [chromium|webkit]
// ↑ and ↓ in the message box step through what you sent in this chat.
const assert = require('node:assert/strict');
const path = require('node:path');
const engine = process.argv[2] || 'chromium';

(async () => {
  const browser = await require('playwright')[engine].launch(process.env.PLAYWRIGHT_EXECUTABLE_PATH ? {executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH} : {});
  try {
    const page = await browser.newPage({viewport: {width: 1100, height: 760}, serviceWorkers: 'block'});
    page.setDefaultTimeout(6000);
    const errors = [];
    page.on('pageerror', err => errors.push(err.message));
    const say = (...texts) => texts.flatMap(text => [{kind: 'user', text}, {kind: 'assistant', text: 'ok'}]);
    const task = (id, timeline, extra) => ({id, task_id: id, name: 'Chat ' + id, cwd: '/' + id, state: 'idle', harness: 'codex', kind: 'task', timeline, ...extra});
    const a = task('a', say('first question', '/compact', 'line one\nline two\nline three',
      'Attached file: /tmp/dxh-remote-uploads/file-12-plan.pdf\nread the plan', '▸ 📎 1 image(s) (2 KB)\nlook at this', '▸ 📎 1 image(s) (2 KB)'),
      {queued_prompts: ['queued one']});
    const b = task('b', []);
    let send;
    await page.route('https://dxh.test/**', r => r.fulfill({path: path.join(__dirname, '../web/index.html'), contentType: 'text/html'}));
    await page.routeWebSocket(/ws\/client/, ws => {
      send = task => ws.send(JSON.stringify({type: 'state_sync', task, sessions: [a, b], default_task_id: 'a'}));
      ws.onMessage(data => {
        const msg = JSON.parse(data);
        if (msg.type === 'auth') { ws.send(JSON.stringify({type: 'auth_ok', online: true, host_name: 'Studio'})); send(a); }
      });
    });
    await page.goto('https://dxh.test/r/mobiletest#' + 'x'.repeat(43));
    const box = page.locator('#promptInput');
    await page.locator('.user-bubble').last().waitFor({state: 'attached'});
    if (await page.locator('#drawer.open').count()) await page.locator('.sess-item').first().click();
    const press = async (key, want, why) => { await box.press(key); assert.equal(await box.inputValue(), want, why || key); };
    const menu = () => page.locator('#slashMenu').isVisible();

    // Newest first, without attachment lines or messages that were only a picture; stops at the oldest.
    await box.fill('my draft');
    await press('ArrowUp', 'queued one');
    await press('ArrowUp', 'look at this');
    await press('ArrowUp', 'read the plan');
    await press('ArrowUp', 'line one\nline two\nline three');
    await press('ArrowUp', '/compact', 'steps past a message of several lines');
    assert.equal(await menu(), false, 'a recalled command does not open the menu');
    send(a);
    await page.waitForTimeout(100);
    assert.equal(await menu(), false, 'nor after an update');
    await press('ArrowUp', 'first question');
    await press('ArrowUp', 'first question', 'stops at the oldest');
    await press('ArrowDown', '/compact');
    await press('ArrowDown', 'line one\nline two\nline three');
    assert.ok(await box.evaluate(e => e.clientHeight > 50), 'the box grows with the message');

    // Inside a taller message the arrows move the cursor.
    await box.press('ArrowLeft');
    await press('ArrowUp', 'line one\nline two\nline three', 'moves the cursor');
    assert.equal(await box.evaluate(e => e.value.slice(0, e.selectionStart).split('\n').length), 2);
    await box.evaluate(e => e.setSelectionRange(e.value.length, e.value.length));
    await press('ArrowDown', 'read the plan');
    await press('ArrowDown', 'look at this');
    await press('ArrowDown', 'queued one');
    await press('ArrowDown', 'my draft', 'back to what was being written');
    await press('ArrowDown', 'my draft');

    // An edited message is a new draft.
    await press('ArrowUp', 'queued one');
    await box.press('!');
    await press('ArrowDown', 'queued one!');
    await press('ArrowUp', 'queued one');
    await press('ArrowDown', 'queued one!');

    // A draft of several lines keeps its arrows until the cursor is at the very start.
    await box.fill('one\ntwo');
    await press('ArrowUp', 'one\ntwo');
    await box.evaluate(e => e.setSelectionRange(0, 0));
    await press('ArrowUp', 'queued one');
    await press('ArrowDown', 'one\ntwo');

    // Selecting with Shift, and picking a command, work as before.
    await box.fill('hello');
    await press('Shift+ArrowUp', 'hello');
    await box.fill('/');
    assert.equal(await menu(), true);
    await press('ArrowUp', '/');
    assert.equal(await menu(), true);

    // Leaving in the middle keeps the draft, and another chat has its own messages.
    await box.fill('kept draft');
    await press('ArrowUp', 'queued one');
    send(b);
    await page.waitForFunction(() => document.getElementById('headerTitle').textContent.includes('Chat b'));
    assert.equal(await box.inputValue(), '');
    await press('ArrowUp', '', 'nothing sent here yet');
    send(a);
    await page.waitForFunction(() => document.getElementById('promptInput').value === 'kept draft');
    await press('ArrowUp', 'queued one');
    await press('ArrowDown', 'kept draft');

    // What was just sent is there at once, before it is in the conversation.
    await box.fill('just sent');
    await box.press('ControlOrMeta+Enter');
    await page.waitForFunction(() => document.getElementById('promptInput').value === '');
    await press('ArrowUp', 'just sent');
    await press('ArrowUp', 'queued one');
    await press('ArrowDown', 'just sent');
    await press('ArrowDown', '');

    // Enter sends, Shift+Enter breaks the line, and Enter alone sends nothing when it's empty.
    await box.fill('first line');
    await press('Shift+Enter', 'first line\n');
    await box.pressSequentially('second line');
    await press('Enter', '', 'Enter sends');
    await press('Enter', '', 'nothing to send');
    await press('ArrowUp', 'first line\nsecond line', 'both lines went');
    await press('ArrowDown', '');
    // An Enter that only picks a word (Chinese, Japanese…) sends nothing.
    await box.fill('nihao');
    await box.evaluate(e => e.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', isComposing: true, bubbles: true, cancelable: true})));
    assert.equal(await box.inputValue(), 'nihao');
    await box.fill('');

    // A phone has no Shift+Enter: its Enter breaks the line, and the button sends.
    const phone = await browser.newPage({viewport: {width: 390, height: 780}, hasTouch: true, isMobile: true, serviceWorkers: 'block'});
    await phone.setContent('<textarea></textarea>');
    assert.equal(await phone.evaluate(() => matchMedia('(hover: hover) and (pointer: fine)').matches), false);
    await phone.close();
    assert.deepEqual(errors, []);
    console.log('prompt history ok', engine);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exit(1); });
