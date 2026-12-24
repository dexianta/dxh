// node internal/remote/testdata/files-desktop.cjs [chromium|webkit]
// Paired host fixture, no real relay, model or account needed.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const engine = process.argv[2] || 'chromium';

async function until(ready) {
  for (let i = 0; i < 250 && !ready(); i++) await new Promise(done => setTimeout(done, 20));
  assert.ok(ready());
}

async function check(browser) {
  const page = await browser.newPage({viewport: {width: 1164, height: 900}, colorScheme: 'dark', serviceWorkers:'block'});
  page.setDefaultTimeout(5000);
  const errors = [], sent = [], uploads = [];
  const chunkBytes = 256 * 1024;
  let failUpload = '', holdUpload = false, releaseUpload, holdDownload = false, releaseDownload, connections = 0;
  page.on('pageerror', err => errors.push(err.message));
  const file = Buffer.concat([Buffer.from('%PDF-1.6\n'), Buffer.alloc(1250000, 0xab)]);
  const task = {id: 'a', task_id: 'a', name: 'Quarterly report', cwd: '/reports', state: 'idle',
    harness: 'codex', kind: 'task', timeline: [
      {kind:'user', text:'How did subscriptions change this quarter?'},
      {kind:'assistant', text:'Paid subscriptions **grew 18%** this quarter. Most of the growth came from annual plans.\n\n| Plan | Last quarter | This quarter |\n| --- | --- | --- |\n| Annual | 750 | 920 |\n| Monthly | 250 | 260 |'},
      {kind:'user', text:'Can you prepare a short report for the team?'},
      {kind:'assistant', text:'I saved the summary in [Quarterly report](report.pdf) and [notes](notes.md). It includes a breakdown by plan and a chart showing monthly growth.'},
    ].map((it,i) => ({...it, timestamp:new Date(Date.now() - 60000 * (6-i)).toISOString()}))};
  await page.route('https://dxh.test/**', r => r.fulfill({
    path: path.join(__dirname, '../web/index.html'), contentType: 'text/html',
  }));
  await page.routeWebSocket(/ws\/client/, ws => {
    const reply = msg => ws.send(JSON.stringify(msg));
    ws.onMessage(data => {
      const m = JSON.parse(data);
      const req_id = m.req_id;
      switch (m.type) {
        case 'auth':
          connections++;
          reply({type:'auth_ok', online:true, host_name:'Studio'});
          reply({type:'state_sync', file_limit:32<<20, task, sessions:[task], default_task_id:'a'});
          break;
        case 'upload_file': {
          const {offset, data, size} = m.chunk;
          const part = Buffer.from(data, 'base64');
          assert.ok(part.length <= chunkBytes);
          if (m.name === failUpload) {
            failUpload = '';
            reply({type:'file_result', req_id, ok:false, error:'disk full'});
            break;
          }
          uploads.push({name:m.name, part});
          const answer = () => reply({type:'file_result', req_id, ok:true, path:offset+part.length === size ? '/uploads/' + m.name : ''});
          if (holdUpload) { holdUpload = false; releaseUpload = answer; } else answer();
          break;
        }
        case 'send_prompt':
          sent.push(m);
          reply({type:'action_result', req_id, ok:true});
          break;
        case 'read_file':
          reply({type:'file_content', req_id, ok:true, file: m.path === task.cwd
            ? {path:task.cwd, name:'reports', is_dir:true, entries:[{name:'report.pdf',path:'/reports/report.pdf',size:file.length}]}
            : m.path === 'notes.md' ? {path:'/reports/notes.md',name:'notes.md',size:file.length,content:'# Notes',total_lines:1}
            : {path:'/reports/report.pdf',name:'report.pdf',size:file.length,download_only:true}});
          break;
        case 'download_file': {
          const {offset,size} = m.chunk;
          const answer = () => reply({type:'file_result',req_id,ok:true,chunk:{offset,size,data:file.subarray(offset,offset+chunkBytes).toString('base64')}});
          if (holdDownload) { holdDownload = false; releaseDownload = answer; } else answer();
          break;
        }
      }
    });
  });
  await page.clock.install();
  await page.goto('https://dxh.test/r/mobiletest#' + 'x'.repeat(43));
  const el = selector => page.locator(selector);
  await el('#btnVoice').waitFor();
  if (await el('#drawer.open').count()) await el('.sess-item').first().click();
  await el('#promptInput').fill('Compare this with the original budget.\nHighlight any changes to the forecast.');
  await page.evaluate(() => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File(['id,value'], 'data.csv', {type:'text/csv'}));
    document.dispatchEvent(new DragEvent('drop',{dataTransfer}));
  });
  await page.getByRole('button', {name:'Remove data.csv'}).click();
  await el('#imgFileInput').setInputFiles({name:'budget.pdf',mimeType:'application/pdf',buffer:file});
  await el('.attach-file').waitFor();
  for (const width of [1440, 1164, 800, 390, 320]) {
    await page.setViewportSize({width,height:900});
    const box = await el('#composerBox').boundingBox();
    const timeline = await el('#timelineInner').boundingBox();
    assert.ok(box.x >= 0 && box.x+box.width <= width);
    if (width > 600) {
      assert.ok(Math.abs(box.x - timeline.x) < 1);
      assert.ok(Math.abs(box.width - timeline.width) < 1);
      assert.equal(await el('.composer-wrap').evaluate(e => getComputedStyle(e).borderTopWidth), '0px');
    }
    if (process.env.SCREENSHOTS) await page.screenshot({animations:'disabled',path:path.join(process.env.SCREENSHOTS,engine+'-'+width+'.png')});
  }
  await page.setViewportSize({width:1164,height:900});
  assert.equal(uploads.length,0);
  await el('#btnSend').click();
  await el('.attach-chip').waitFor({state:'detached'});
  assert.equal(uploads.length,Math.ceil(file.length / chunkBytes));
  assert.deepEqual(Buffer.concat(uploads.map(u => u.part)),file);
  assert.equal(sent.length,1);
  assert.ok(sent[0].text.endsWith('/uploads/budget.pdf'));
  await el('#btnHeaderActions').click();
  await el('#btnBrowseFiles').click();
  await el('.fv-dir-item').click();
  await el('#btnDownload').waitFor();
  assert.ok((await el('#fileSheet').boundingBox()).height < 180);
  if (process.env.SCREENSHOTS) await page.screenshot({path:path.join(process.env.SCREENSHOTS,engine+'-download.png')});
  const download = page.waitForEvent('download');
  await el('#btnDownload').click();
  const saved = await download;
  assert.equal(saved.suggestedFilename(), 'report.pdf');
  assert.deepEqual(fs.readFileSync(await saved.path()),file);
  await el('#btnCloseFile').click();
  await el('.file-link').first().click();
  await el('#btnDownload').waitFor();
  await el('#btnCloseFile').click();

  // Redrawing the viewer must not hide progress or allow a second download.
  await el('.file-link').nth(1).click();
  await el('#btnFileMdMode').waitFor();
  holdDownload = true;
  const notes = page.waitForEvent('download');
  await el('#btnDownload').click();
  await until(() => releaseDownload);
  await el('#btnFileMdMode').click();
  assert.equal(await el('#btnDownload').isDisabled(), true);
  assert.match(await el('#btnDownload').innerText(), /Saving/);
  releaseDownload();
  assert.equal((await notes).suggestedFilename(), 'notes.md');
  await page.waitForFunction(() => document.getElementById('btnDownload').textContent === 'Download');
  await el('#btnCloseFile').click();

  // An oversized file or folder must not discard the rest of a drop.
  await el('#promptInput').fill('Use both');
  await page.evaluate(() => {
    const big = new File(['x'], 'big.zip');
    Object.defineProperty(big, 'size', {value: 33 << 20});
    const item = (file, isDirectory) => ({kind:'file', webkitGetAsEntry:() => ({isDirectory}), getAsFile:() => file});
    const ev = new Event('drop', {cancelable:true});
    ev.dataTransfer = {types:['Files'], items:[
      item(big), item(new File([], 'folder'), true), item(new File(['one'], 'one.txt')), item(new File(['two'], 'two.txt')),
      item(new File(['not an image'], 'photo.heic', {type:'image/heic'})),
    ]};
    document.dispatchEvent(ev);
  });
  await el('.attach-chip').nth(2).waitFor();
  assert.deepEqual(await el('.attach-chip-name').allTextContents(), ['one.txt', 'two.txt', 'photo.heic']);

  // A failed send keeps the draft, and a retry skips files already uploaded.
  uploads.length = 0;
  failUpload = 'two.txt';
  await el('#btnSend').click();
  await el('#toast').getByText('disk full').waitFor();
  assert.equal(await el('#promptInput').inputValue(), 'Use both');
  assert.equal(sent.length, 1);
  holdUpload = true;
  await el('#btnSend').click();
  await until(() => releaseUpload);
  // Pongs wait behind the chunk on a slow link. Heartbeats must not reconnect.
  await page.clock.runFor(27000);
  assert.equal(connections, 1);
  releaseUpload();
  await el('.attach-chip').first().waitFor({state:'detached'});
  assert.deepEqual(uploads.map(u => u.name), ['one.txt', 'two.txt', 'photo.heic']);
  assert.equal(sent.length, 2);
  assert.ok(sent[1].text.endsWith(['one.txt', 'two.txt', 'photo.heic'].map(n => 'Attached file: /uploads/' + n).join('\n')));

  // Spreadsheet cells carry a picture as well as text. Keep the text.
  const paste = html => page.evaluate(html => {
    const clipboardData = {files:[new File(['x'], 'cells.txt')], getData:type => type === 'text/html' ? html : 'cells'};
    const ev = new Event('paste', {cancelable:true});
    ev.clipboardData = clipboardData;
    document.getElementById('promptInput').dispatchEvent(ev);
    return ev.defaultPrevented;
  }, html);
  assert.equal(await paste('<table></table>'), false);
  assert.equal(await el('.attach-chip').count(), 0);
  assert.equal(await paste(''), true);
  assert.equal(await el('.attach-chip').count(), 1);
  assert.deepEqual(errors,[]);
}

(async () => {
  const browser = await require('playwright')[engine].launch(engine === 'webkit' && process.env.WEBKIT_PATH
    ? {executablePath:process.env.WEBKIT_PATH} : {});
  try { await check(browser); console.log(engine, 'desktop file checks passed'); }
  finally { await browser.close(); }
})().catch(err => {console.error(err); process.exitCode = 1;});
