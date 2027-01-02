// Optional browser check of Android's back gesture. With Playwright and its full Chromium
// installed, run node internal/remote/testdata/android-back.cjs
// (DXH_FULL_BROWSER_PATH picks another full Chromium; the headless shell has no extensions).
// The swipes go through an extension's tabs.goBack(), which skips steps added by a page nobody has
// tapped just as the gesture does; history.back() and Playwright's goBack() would not. Chrome may
// also skip steps added after a swipe and before the next tap, so the test counts those itself.
const pw = require('playwright'), http = require('http'), fs = require('fs'), os = require('os'), path = require('path'), assert = require('assert/strict');
const web = path.join(__dirname, '../web');
const srv = http.createServer((q, r) => {
  const url = q.url.split('?')[0];
  if (url === '/start') { r.writeHead(200, {'content-type': 'text/html'}); return r.end('<title>start</title>'); }
  if (url === '/untapped') { r.writeHead(200, {'content-type': 'text/html'}); return r.end("<title>untapped</title><script>history.pushState(1, '');</script>"); }
  let f = path.join(web, url); if (url.startsWith('/r/') || url === '/') f = web + '/index.html';
  if (!fs.existsSync(f) || fs.statSync(f).isDirectory()) { r.writeHead(404); return r.end(); }
  r.writeHead(200, {'content-type': f.endsWith('.html') ? 'text/html' : f.endsWith('.svg') ? 'image/svg+xml' : 'text/javascript'}); r.end(fs.readFileSync(f));
});
const android = 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36';
const ago = m => new Date(Date.now() - m * 60000).toISOString();
const mk = (id, name) => ({id, kind: 'task', task_id: id, name, cwd: '/Users/me/code/dxh', project_root: '/Users/me/code/dxh', folder: 'dxh', harness: 'claude', state: 'idle', updated_at: ago(3), last_message: 'Ready', last_role: 'assistant', machineName: 'mac'});
const S = [mk('a', 'alpha'), mk('b', 'beta'), mk('c', 'gamma')];
const task = id => ({id, name: S.find(s => s.id === id).name, cwd: '/Users/me/code/dxh', folder: 'dxh', harness: 'claude', state: 'idle', permission_mode: 'auto', live: true, updated_at: ago(3), timeline: [{kind: 'user', text: 'hello ' + id, timestamp: ago(4)}, {kind: 'assistant', text: 'See `docs/notes.md` and `docs/plan.md`.', timestamp: ago(3)}]});
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'dxh-back-'));

(async () => {
  await new Promise(r => srv.listen(0, '127.0.0.1', r));
  const origin = `http://127.0.0.1:${srv.address().port}`;
  const ext = path.join(tmp, 'ext'); fs.mkdirSync(ext);
  fs.writeFileSync(path.join(ext, 'manifest.json'), JSON.stringify({manifest_version: 3, name: 'back', version: '1', permissions: ['tabs'], host_permissions: ['<all_urls>'], background: {service_worker: 'sw.js'}}));
  fs.writeFileSync(path.join(ext, 'sw.js'), 'self.ready = 1;');
  const open = async (dir, options) => {
    const ctx = await pw.chromium.launchPersistentContext(path.join(tmp, dir), {executablePath: process.env.DXH_FULL_BROWSER_PATH, headless: false,
      args: ['--headless=new', '--disable-extensions-except=' + ext, '--load-extension=' + ext], viewport: {width: 412, height: 860}, hasTouch: true, serviceWorkers: 'allow', ...options});
    const worker = ctx.serviceWorkers()[0] || await ctx.waitForEvent('serviceworker');
    const page = ctx.pages()[0] || await ctx.newPage();
    page.setDefaultTimeout(5000);
    page.on('pageerror', e => { throw e; });
    // One swipe. False when nothing is left and Android would leave the app.
    const swipe = async () => {
      const ok = await worker.evaluate(async () => {
        const [tab] = await chrome.tabs.query({active: true});
        return chrome.tabs.goBack(tab.id).then(() => true, () => false);
      });
      await page.waitForTimeout(250);
      return ok;
    };
    return {ctx, page, swipe};
  };
  const {ctx, page, swipe} = await open('phone', {userAgent: android});

  // First, that these swipes do skip.
  await page.goto(origin + '/start'); await page.goto(origin + '/untapped'); await swipe();
  assert.equal(await page.title(), 'start', 'a step added by an untapped page is skipped');

  let work = null;
  const early = [];
  await page.exposeFunction('earlyStep', where => early.push(where));
  await page.addInitScript(() => {
    let tapped = false;
    addEventListener('click', ev => { if (ev.isTrusted) tapped = true; }, true);
    addEventListener('popstate', () => { tapped = false; }, true);
    const push = history.pushState;
    history.pushState = function (...args) { if (!tapped) earlyStep(new Error().stack); return push.apply(this, args); };
  });
  await page.routeWebSocket(/ws\/client/, ws => ws.onMessage(raw => {
    const m = JSON.parse(raw), sync = id => ws.send(JSON.stringify({type: 'state_sync', work_mode: work, boot_id: 'b', host_name: 'mac', sessions: S, pinned_folders: [], folders: ['/Users/me/code/dxh'], task: task(id), default_task_id: id}));
    if (m.type === 'auth') { ws.send(JSON.stringify({type: 'auth_ok', online: true, host_name: 'mac'})); sync('a'); }
    if (m.type === 'select_task') sync(m.task_id);
    if (m.type === 'read_file') ws.send(JSON.stringify({type: 'file_content', req_id: m.req_id, ok: true, file: m.path === '/Users/me/code/dxh' ? {path: m.path, name: 'dxh', is_dir: true, entries: []} : {path: m.path, name: m.path.split('/').pop(), content: 'See [plan](plan.md)', lines: 1}}));
    if (m.type === 'list_files') ws.send(JSON.stringify({type: 'file_list', req_id: m.req_id, ok: true, root: '/Users/me/code/dxh', entries: [{path: '/Users/me/code/dxh/plan.md', rel_path: 'plan.md', name: 'plan.md', size: 9, mod_time: ago(9)}]}));
    if (m.type === 'ping') ws.send('{"type":"pong"}');
  }));
  const el = s => page.locator(s);
  const on = name => el('#sessTitle').filter({hasText: name}).waitFor({timeout: 4000}).catch(async () => { throw new Error(`${name} is not on screen, but ${await el('#sessTitle').textContent()} at ${page.url()}`, {cause: await toast()}); });
  const toast = () => page.evaluate(() => document.getElementById('toast').classList.contains('show') ? document.getElementById('toast').textContent : '');
  const pick = async name => { await page.tap('#btnDrawer'); await page.waitForTimeout(350); await el('.sess-item:visible').filter({hasText: name}).tap(); await on(name); await page.waitForTimeout(350); };
  const isOpen = s => page.evaluate(s => !!document.querySelector(s), s);
  const start = async () => { await page.goto(origin + '/start'); await page.goto(origin + '/r/tun1#secretsecretsecret'); await on(/alpha|beta/); };
  await start();
  assert.ok(!page.url().includes('secret'));

  // Three swipes in a row, no tap between: back through the sessions, then a word, then out.
  await pick('beta'); await pick('gamma');
  await swipe(); await on('beta');
  await swipe(); await on('alpha');
  await swipe(); await on('alpha');
  assert.match(await toast(), /Go back once more/);
  assert.equal(await page.evaluate(() => history.state.dxhBack), 0);
  await swipe();
  assert.equal(await page.title(), 'start', 'the next one leaves');

  // A tap after the warning means staying.
  await start(); await page.tap('#timeline'); await swipe();
  assert.match(await toast(), /Go back once more/);
  await page.tap('#timeline'); await page.waitForTimeout(2800); await swipe();
  assert.match(await toast(), /Go back once more/); await on('alpha');

  // Whatever is open goes first, one at a time.
  await page.tap('#btnDrawer'); await page.waitForTimeout(350); await page.tap('#btnDrawerNotes');
  await el('#drawerPage #notesSheet.open').waitFor();
  await swipe(); assert.ok(await isOpen('#drawer.open') && !await isOpen('#notesSheet.open'), 'notes → sessions');
  await page.tap('#sessFilter'); await page.keyboard.type('bet'); await swipe();
  assert.ok(await isOpen('#drawer.open') && await el('#sessFilter').inputValue() === '', 'search → sessions');
  await swipe(); assert.ok(!await isOpen('#drawer.open') && !await isOpen('.backdrop.open'), 'sessions → chat'); await on('alpha');
  await page.tap('#btnHeaderActions'); await el('#headerActions[open]').waitFor();
  await swipe(); assert.ok(!await isOpen('dialog[open]'), 'menu → chat');
  await page.tap('#btnHeaderActions'); await page.tap('#btnFindTop'); await el('#chatFindBar:visible').waitFor();
  await swipe(); assert.ok(!await el('#chatFindBar').isVisible(), 'find → chat');
  await page.tap('#btnHelpSheet'); await el('#helpSheet.open').waitFor();
  await swipe(); assert.ok(!await isOpen('.sheet.open'), 'help → chat');
  await el('#timeline [data-fpath]').filter({hasText: 'notes.md'}).first().tap(); await el('#fileSheet.open').waitFor();
  await el('#fileViewerBody').getByText('plan').first().tap(); await el('#fileSheetName').filter({hasText: 'plan.md'}).waitFor();
  await swipe(); await el('#fileSheetName').filter({hasText: 'notes.md'}).waitFor();
  await swipe(); assert.ok(!await isOpen('#fileSheet.open'), 'file → file → chat'); await on('alpha');

  // Closing something by hand leaves no dead swipes behind.
  await pick('beta'); await page.tap('#btnDrawer'); await page.waitForTimeout(350); await page.tap('#btnCloseDrawer');
  await swipe(); await on('alpha');

  // A new address is kept on every step, and a reload keeps the steps.
  await page.evaluate(() => setAddress('/r/tun1?moved')); await swipe();
  assert.ok(page.url().endsWith('?moved'), 'the address follows: ' + page.url());
  await start(); await pick('beta'); await page.reload(); await page.waitForTimeout(600);
  assert.equal(await page.evaluate(() => backAt), 20);
  await swipe(); assert.match(await toast(), /Go back once more/); await swipe();
  assert.equal(await page.title(), 'start', 'and leaves after a reload too');
  await start(); await page.tap('#timeline'); await page.evaluate(() => replacePage('/r/tun1?_r=1')); await page.waitForTimeout(900);
  assert.equal(await page.evaluate(() => backAt), 0); await swipe();
  assert.equal(await page.title(), 'start', 'nothing of the old page is left behind');

  // Work mode's pages: a file, then the list, then the chat; the same for a skill.
  work = {enabled: true, title: 'Work', is_admin: true, default_project: '/Users/me/code/dxh', integrations: [], skills: [{name: 'reports', description: 'Writes reports'}]};
  await start();
  const fromDrawer = async button => { await page.tap('#btnDrawer'); await page.waitForTimeout(350); await page.tap(button); await el('#workPane').waitFor(); await page.waitForTimeout(300); };
  const pane = () => el('#workPane').isVisible();
  await fromDrawer('#btnDrawerFiles'); await el('#fileRows [data-rel="plan.md"]').tap();
  await el('#btnFileBack').waitFor();
  await swipe(); assert.ok(await pane() && !await el('#btnFileBack').isVisible(), 'file → files');
  await swipe(); assert.ok(!await pane(), 'files → chat');
  await fromDrawer('#btnDrawerTools'); await el('[data-tool-open]').first().tap(); await el('#btnWorkAdminBack').waitFor();
  await swipe(); assert.ok(await pane() && await el('[data-tool-open]').first().isVisible(), 'skill → skills');
  await page.tap('#btnWorkAdminAdd'); await el('[data-admin-addmode="mcp"]').tap();
  await swipe(); assert.ok(await pane() && await el('[data-tool-open]').first().isVisible(), 'nothing typed → skills');
  await page.tap('#btnWorkAdminAdd'); await el('[data-admin-addmode="mcp"]').tap(); await el('#workToolsAdmin input:visible').first().fill('half written');
  await swipe(); assert.ok(!await pane(), 'something typed → chat');
  await fromDrawer('#btnDrawerTools'); assert.equal(await el('#workToolsAdmin input:visible').first().inputValue(), 'half written', 'and it is still there');

  assert.deepEqual(early, [], 'steps are only added on a tap');
  await ctx.close();

  // Elsewhere the browser's history is left alone.
  const desk = await open('desk', {viewport: {width: 1280, height: 800}});
  await desk.page.goto(origin + '/r/tun1#secretsecretsecret'); await desk.page.waitForTimeout(500);
  const n = await desk.page.evaluate(() => history.length); await desk.page.click('body');
  assert.equal(await desk.page.evaluate(() => history.length), n); await desk.ctx.close();
  console.log('android back checks passed');
})().then(() => 0, e => { console.error(e); return 1; }).then(code => { srv.close(); fs.rmSync(tmp, {recursive: true, force: true}); process.exit(code); });
