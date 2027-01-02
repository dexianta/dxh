// Optional browser check of the folder list in the drawer. With Playwright and its browsers
// installed, run node internal/remote/testdata/folders-mobile.cjs [chromium|webkit].
const pw = require('playwright'), http = require('http'), fs = require('fs'), path = require('path');
const web = path.join(__dirname, '../web'), kind = process.argv[2] || 'chromium';
const srv = http.createServer((q, r) => { let f = path.join(web, q.url.split('?')[0]); if (q.url.startsWith('/r/')) f = web + '/index.html'; if (!fs.existsSync(f) || fs.statSync(f).isDirectory()) { r.writeHead(404); return r.end(); } r.writeHead(200, { 'content-type': f.endsWith('.html') ? 'text/html' : f.endsWith('.svg') ? 'image/svg+xml' : 'text/javascript' }); r.end(fs.readFileSync(f)); });
const ago = m => new Date(Date.now() - m * 60000).toISOString();
const mk = (id, dir, name, harness, state, min, msg, x = {}) => ({ id, kind: 'task', task_id: id, name, cwd: dir && '/Users/me/code/' + dir, project_root: dir && '/Users/me/code/' + dir, folder: dir, harness, state, updated_at: ago(min), last_message: msg, last_role: 'assistant', machineName: 'macbook-pro-3', ...x });
let S = [mk('r', 'dxh', 'refactor', 'claude', 'running', 0, 'Building the folder list', { last_activity: 'Editing index.html', working: true }), mk('d', 'dxh', 'deploy', 'codex', 'idle', 2, '', { needs_input: true, attention_note: 'Allow “git push origin main”?' }),
  mk('g', 'dxh', 'gateway', 'codex', 'idle', 47, 'PWA v92 is live — released with dxh v0.6.6. All CI and deployment checks passed.', { unread: true }), mk('f', 'dxh', 'fork', 'agy', 'idle', 60, 'Released v0.6.5 on top of origin/main (v0.6.4)'), mk('t', 'dxh', 'a rather long session name that will not fit on one line', 'agy', 'error', 180, 'Connection to the model was lost'),
  ...Array.from({ length: 15 }, (_, i) => mk('x' + i, 'dxh', 'older-' + i, ['claude', 'agy', 'codex'][i % 3], 'idle', 300 + i * 60, 'An older reply number ' + i)),
  ...Array.from({ length: 12 }, (_, i) => mk('m' + i, 'microset', 'pipeline-' + i, 'claude', i < 2 ? 'running' : 'idle', 10 + i * 30, 'Pipeline reply ' + i, i === 3 ? { needs_input: true, attention_note: 'Which dataset?' } : { unread: i === 4 || i === 5 })),
  ...['tllm', 'website', 'notes-api', 'infra', 'a-very-long-folder-name-for-a-project', 'docs', 'scratch'].flatMap((d, k) => Array.from({ length: 3 + k }, (_, i) => mk(d + i, d, d + '-' + i, 'codex', 'idle', 1500 + k * 900 + i * 60, 'Reply ' + i, { unread: k === 1 && i === 0 }))), mk('o', '', 'loose', 'agy', 'idle', 9000, 'No folder')];
let pinned = ['/Users/me/code/microset', '/Users/me/code/empty-pinned'], conn, log = [];
const task = { id: 'r', name: 'refactor', cwd: '/Users/me/code/dxh', folder: 'dxh', harness: 'claude', state: 'running', permission_mode: 'auto', live: true, updated_at: ago(0), running_since: ago(2), last_activity: 'Editing index.html', timeline: [{ kind: 'user', text: 'A is great, let’s go', timestamp: ago(3) }, { kind: 'tool', tool: { id: '1', name: 'Bash', info: 'grep', status: 'done' }, timestamp: ago(2) }, { kind: 'tool', tool: { id: '2', name: 'Edit', info: 'index.html', status: 'running' }, timestamp: ago(1) }] };
const push = () => conn.send(JSON.stringify({ type: 'task_update', sessions: S, pinned_folders: pinned, task }));
const fails = []; const ok = (c, w) => { if (!c) { fails.push(w); console.error('FAIL', w); } };
(async () => {
  await new Promise(r => srv.listen(0, r));
  const b = await pw[kind].launch();
  const run = async view => {
    const ctx = await b.newContext({ viewport: view, deviceScaleFactor: 2, hasTouch: view.width < 700, serviceWorkers: 'block', colorScheme: 'dark' });
    const page = await ctx.newPage(); page.on('pageerror', e => ok(false, 'page error ' + e.message));
    await page.routeWebSocket(/ws\/client/, ws => { conn = ws; ws.onMessage(raw => { const m = JSON.parse(raw); log.push(m); if (m.type === 'auth') { ws.send(JSON.stringify({ type: 'auth_ok', online: true, host_name: 'MacBook-Pro-3' })); } if (m.type === 'auth' || m.type === 'select_task') ws.send(JSON.stringify({ type: 'state_sync', boot_id: 'b', host_name: 'MacBook-Pro-3', sessions: S, pinned_folders: pinned, folders: [], task, default_task_id: 'r' })); if (m.type === 'ping') ws.send('{"type":"pong"}'); }); });
    await page.goto(`http://localhost:${srv.address().port}/r/tun1#secretsecretsecret`);
    await page.locator('#sessTitle', { hasText: 'refactor' }).waitFor();
    if (await page.locator('#btnDrawer').isVisible()) await page.click('#btnDrawer'); await page.waitForTimeout(450);
    return page;
  };
  const page = await run({ width: 390, height: 844 });
  const row = n => page.locator('.folder-row', { has: page.locator('.folder-row-name', { hasText: n }) });
  const open = () => page.locator('.folder-row[aria-expanded=true] .folder-row-name').allTextContents();
  const items = () => page.locator('.sess-item:visible .sess-name').allTextContents();
  ok((await open()).join() === 'dxh', 'folder of the session on screen starts open: ' + await open());
  ok((await items()).slice(0, 2).join() === 'deploy,refactor' && (await items()).length === 5, 'busy first, five rows: ' + await items());
  ok((await row('microset').innerText()).replace(/\s+/g, ' ').trim() === '1 needs you 2 new 12'.replace(/^/, 'microset '), 'microset: ' + (await row('microset').innerText()).replace(/\s+/g, ' '));
  ok(await page.locator('.sess-host:visible').count() === 0, 'no repeated computer name');
  const w = await page.evaluate(() => { const l = document.getElementById('sessList'); return l.scrollWidth <= l.clientWidth; }); ok(w, 'nothing sticks out sideways');
  // Sessions sit one step in: their names start under the folder's name, and the row below them stays one line.
  const left = async l => (await l.boundingBox()).x;
  const step = await left(page.locator('.sess-item:visible .sess-name').first()) - await left(row('dxh').locator('.folder-row-name'));
  ok(Math.abs(step) <= 1, `session names line up with the folder name: ${step}px off`);
  ok(await left(page.locator('.sess-item:visible').first()) > await left(row('dxh').locator('svg').first()), 'sessions are indented');
  for (const width of [320, 390]) { await page.setViewportSize({ width, height: 844 }); await page.waitForTimeout(100);
    ok(await page.evaluate(() => new Set([...document.querySelectorAll('.folder-foot button')].filter(e => e.offsetParent).map(e => Math.round(e.getBoundingClientRect().top))).size) === 1, `buttons below the sessions share one line at ${width}px`); }
  ok(!/ago|just/.test((await page.locator('.sess-item:visible .sess-time').allTextContents()).join()), 'short times in the list');
  await page.click('.folder-more:visible'); ok((await items()).length === 20, 'Show more lists all');
  // tapping a folder below: stays under the finger
  await page.evaluate(() => { const l = document.getElementById('sessList'); l.scrollTop = l.scrollHeight; }); await page.waitForTimeout(80);
  const y0 = (await row('tllm').boundingBox()).y; await row('tllm').click(); const y1 = (await row('tllm').boundingBox()).y;
  ok((await open()).join() === 'tllm' && y1 <= y0 + 1 && y1 > 100, `tapped folder stays put: ${Math.round(y0)} → ${Math.round(y1)}`); 
  ok(await page.locator('.sess-item:visible').last().evaluate(e => e.getBoundingClientRect().bottom <= document.getElementById('sessList').getBoundingClientRect().bottom + 1), 'its sessions are in view');
  await row('tllm').click(); ok(!(await open()).length, 'tap again closes it'); push(); await page.waitForTimeout(150); ok(!(await open()).length, 'stays closed on updates');
  await row('empty-pinned').click(); ok(/No sessions here yet\s*New session/.test(await page.locator('.folder-kids:visible').innerText()), 'empty pinned folder');
  await row('(other)').click(); ok((await items()).join() === 'loose', 'sessions without a folder');
  ok(!await page.locator('.folder-pin:visible').count(), 'and it cannot be pinned');
  await page.click('#btnNewDrawer'); await page.waitForTimeout(300); ok(!/__other__/.test(await page.evaluate(() => document.getElementById('newFolderCustom').value + document.getElementById('newFolderSelect').value)), 'new session there has no fake folder'); await page.locator('#btnDrawerBack:visible, #btnCloseNew:visible').first().click(); await page.waitForTimeout(300);
  await row('docs').click(); await page.click('.folder-pin:visible'); ok(log.some(m => m.type === 'toggle_folder_pin' && /docs/.test(m.cwd)), 'pin sent');
  pinned = [...pinned, '/Users/me/code/docs']; push(); await page.waitForTimeout(150); ok((await page.locator('.folder-row-name').allTextContents()).slice(0, 3).join() === 'microset,empty-pinned,docs', 'pinned moves up');
  // walking lights keep the same clock across redraws
  const clock = () => page.evaluate(() => [...document.querySelectorAll('.walk')].flatMap(e => e.getAnimations()).map(a => a.startTime));
  await row('dxh').click(); await page.waitForTimeout(200); const c = await clock(); ok(c.length > 8 && c.every(x => x === 0), `one clock for ${c.length} lights`);
  await page.fill('#sessFilter', 'dxh'); await page.waitForTimeout(150); ok(await page.locator('.folder-result').count() === 1, 'search finds the folder');
  await page.click('.folder-result'); ok((await open()).join() === 'dxh', 'and opens it');
  // Non-empty expanded folder still shows New session and prefills that folder.
  ok(await page.locator('.folder-new:visible').count() === 1, 'non-empty expanded folder shows New session button');
  await page.click('.folder-new:visible'); await page.waitForTimeout(250);
  ok(await page.locator('#newSheet.open').isVisible() && await page.evaluate(() => document.getElementById('newFolderSelect').value) === '/Users/me/code/dxh', 'folder footer New session prefills dxh');
  await page.locator('#btnDrawerBack:visible, #btnCloseNew:visible').first().click(); await page.waitForTimeout(250);
  // Press-and-hold a collapsed folder (microset) opens New session directly for microset without toggling it open.
  const holdFolder = async (name, ms, moveY = 0) => {
    const box = await row(name).boundingBox();
    const x = box.x + box.width / 2, y = box.y + box.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    if (moveY) { await page.waitForTimeout(120); await page.mouse.move(x, y + moveY); }
    await page.waitForTimeout(ms);
    await page.mouse.up();
  };
  await holdFolder('microset', 480); await page.waitForTimeout(250);
  ok(await page.locator('#newSheet.open').isVisible() && await page.evaluate(() => document.getElementById('newFolderSelect').value) === '/Users/me/code/microset', 'press-and-hold collapsed folder opens New session for microset');
  await page.locator('#btnDrawerBack:visible, #btnCloseNew:visible').first().click(); await page.waitForTimeout(250);
  ok((await open()).join() === 'dxh', 'press-and-hold did not toggle microset open');
  // Moving >10px during press cancels hold (safe for scrolling).
  await holdFolder('microset', 420, 60); await page.waitForTimeout(150);
  ok(!(await page.locator('#newSheet.open').isVisible()), 'dragging during hold cancels long-press');
  // Check no horizontal overflow at 320px with Show more + New session + Pin folder visible.
  await page.setViewportSize({ width: 320, height: 640 }); await page.waitForTimeout(150);
  ok(await page.evaluate(() => document.getElementById('sessList').scrollWidth <= document.getElementById('sessList').clientWidth + 1), 'no horizontal overflow at 320px with folder-new');
  await page.setViewportSize({ width: 390, height: 844 }); await page.waitForTimeout(150);
  // Close drawer and tap New session from inside the active chat (refactor in dxh): must default to dxh, not stale microset!
  await page.click('#btnCloseDrawer'); await page.waitForTimeout(250);
  await page.click('#btnHeaderActions'); await page.click('#btnNewTop'); await page.waitForTimeout(250);
  ok(await page.locator('#newSheet.open').isVisible() && await page.evaluate(() => document.getElementById('newFolderSelect').value) === '/Users/me/code/dxh', 'New session from inside chat defaults to current session folder (dxh), not stale microset');
  await page.click('#btnCancelNew'); await page.waitForTimeout(200);
  await page.click('#btnDrawer'); await page.waitForTimeout(300);
  await page.locator('.sess-item:visible', { hasText: 'gateway' }).click(); await page.waitForTimeout(300); ok(log.some(m => m.type === 'select_task' && m.task_id === 'g'), 'session opens');
  await b.close(); srv.close();
  if (fails.length) process.exit(1);
  console.log(kind + ' folder checks passed');
})().catch(e => { console.error(e); process.exit(1); });
