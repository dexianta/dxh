// DXH_DEVICE_BROWSER=1 go test -race -run TestFileReaderBrowser ./internal/remote
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const {chromium} = require('playwright');

const python = 'src/tllm/embedding.py';
const shot = (page, name) => page.screenshot({path:path.join('/tmp/file-reader-review',name+'.png'),animations:'disabled'});
const row = (p,rel) => p.locator('#fileRows [data-rel="'+rel+'"]');
const code = p => p.locator('.fv-line[data-ln="10"] .tok-kw').first().waitFor();
const hide = locator => locator.waitFor({state:'hidden'});

async function bounds(p, full) {
  const size = await p.evaluate(() => {
    const sheet = document.querySelector('#fileSheet');
    const {x,y,width,height} = sheet.getBoundingClientRect();
    const overflow = [...document.querySelectorAll('html,body,#fileSheet,.file-sheet-head,.file-sheet-actions,.fv-workspace,#fileTree,#fileRows')].filter(el => {
      const r = el.getBoundingClientRect();
      return r.width && (el.scrollWidth>el.clientWidth+1 || r.left < -1 || r.right>innerWidth+1);
    }).map(el => el.id || el.className || el.tagName);
    return {overflow,full:x===0 && y===0 && width===innerWidth && height===innerHeight};
  });
  assert.deepEqual(size,{overflow:[],full},'viewport '+p.viewportSize().width+': '+JSON.stringify(size));
}
async function tree(p) {
  for (const dir of ['src','src/tllm']) assert.equal(await row(p,dir).getAttribute('aria-expanded'),'true');
  await row(p,python).and(p.locator('.active')).waitFor();
  await p.fill('#fileFilter','embpy');
  assert.equal(await p.locator('#fileRows .fv-row').count(),1);
  assert.equal(await row(p,python).textContent(),python);
  assert.equal(await row(p,python).locator('mark').count(),5);
  await p.fill('#fileFilter','');
  await row(p,python).waitFor();
  await row(p,'src').click();
  await hide(row(p,python));
  await row(p,'src').click();
  await row(p,python).waitFor();
}
async function peek(p) {
  await p.fill('#promptInput','Read @embpy');
  await p.locator('.file-peek').waitFor();
  assert.equal(await p.locator('.file-choice').textContent(),python);
  await p.click('.file-peek');
  await code(p);
  assert.equal(await p.inputValue('#promptInput'),'Read @embpy');
  assert.equal(await p.locator('.user-bubble').count(),0);
}
async function focus(p) {
  await p.locator('.fv-md .file-link',{hasText:'Embedding lookup'}).click();
  await code(p);
  assert.deepEqual(await p.locator('.fv-line.focus').evaluateAll(rows=>rows.map(r=>+r.dataset.ln)),[10,11,12,13,14]);
  for (const [ln,kind] of [[1,'doc'],[4,'doc'],[8,'com'],[9,'dec'],[9,'num'],[10,'kw'],[10,'fn'],[10,'type'],[12,'doc'],[13,'str']]) {
    await p.locator('.fv-line[data-ln="'+ln+'"] .tok-'+kind).first().waitFor();
  }
  assert.equal(await p.locator('.fv-code-wrap').evaluate(el=>new Set(['doc','kw','com','str','num','fn','dec','type'].map(t=>getComputedStyle(el.querySelector('.tok-'+t)).color)).size),8);
  await p.waitForFunction(()=>{
    const r=document.querySelector('.fv-line.focus').getBoundingClientRect();
    const b=document.querySelector('#fileViewerBody').getBoundingClientRect();
    return r.top >= b.top && r.bottom<=b.bottom && r.top-b.top<=b.height*.31;
  });
  await p.click('#btnFileWrap');
  await p.locator('.fv-code-wrap.wrap .fv-line.focus').first().waitFor();
}

(async () => {
  const browser=await chromium.launch({executablePath:process.env.DXH_HQ_BROWSER_PATH || process.env.PLAYWRIGHT_EXECUTABLE_PATH});
  const errors=[];
  const desktop=await browser.newPage({viewport:{width:1280,height:800},colorScheme:'dark'});
  const phone=await browser.newPage({viewport:{width:390,height:844},isMobile:true,hasTouch:true,colorScheme:'dark'});
  try {
    for (const p of [desktop,phone]) {
      p.setDefaultTimeout(7500);
      p.on('pageerror',e=>errors.push(e.message));
      p.on('console',m=>{if(m.type()==='error') console.log(m.text().slice(0,240));});
      await p.goto(process.env.DXH_TEST_LINK);
      await p.locator('#sessTitle',{hasText:'Reading room'}).waitFor();
      await peek(p);
    }
    // Standalone ZIP hosts serve the unmodified HTML with no launcher asset.
    const flat = await browser.newPage({permissions:['local-network-access']});
    flat.setDefaultTimeout(7500);
    flat.on('pageerror',e=>errors.push(e.message));
    await flat.route('**/sw.js',route=>route.abort());
    await flat.route('**/r/*',route=>route.fulfill({path:path.join(__dirname,'../web/index.html'),contentType:'text/html'}));
    await flat.goto(process.env.DXH_TEST_LINK);
    await flat.locator('#sessTitle',{hasText:'Reading room'}).waitFor();
    await flat.fill('#promptInput','@bpehtml');
    await flat.click('.file-peek');
    await flat.click('#btnFileScripts');
    const interactive = flat.frameLocator('.fv-html-frame');
    await interactive.getByText('Ready').waitFor();
    await interactive.locator('button').click();
    await interactive.getByText('Merged a + n').waitFor();
    const url = await flat.locator('.fv-html-frame').getAttribute('src');
    assert.match(url,/^blob:/);
    await flat.click('#btnCloseFile');
    assert.equal(await flat.evaluate(url=>fetch(url).then(()=>true,()=>false),url),false);
    await flat.close();

    const p=desktop;
    await tree(p);
    await shot(p,'tree-desktop');
    await p.click('#btnFileTree');
    await hide(p.locator('#fileTree'));
    await p.click('#btnFileTree');
    await p.click('#btnCloseFile');
    await p.fill('#promptInput','See @emb');
    await p.click('.file-choice');
    assert.equal(await p.inputValue('#promptInput'),'See @'+python+' ');
    await p.locator('#promptInput').click({position:{x:80,y:10}});
    await code(p);
    await p.click('#btnCloseFile');
    await p.click('#btnSend');
    await p.locator('#timelineInner .user-bubble .file-link').first().click();
    await code(p);
    await p.click('#btnFileRefresh');
    await row(p,'README.md').click();
    await p.locator('.fv-md').waitFor();
    assert.equal(await p.locator('.fv-md a').getAttribute('rel'),'noopener noreferrer');
    assert.equal(await p.locator('.fv-md a').getAttribute('target'),'_blank');
    await focus(p);
    await shot(p,'python-desktop');
    for (const width of [320,390,768,980,1280,1440]) {
      await p.setViewportSize({width,height:800});
      await p.waitForFunction(()=>matchMedia('(min-width:768px)').matches===!!document.querySelector('.file-sheet.tree-open'));
      await bounds(p,false);
      await p.click('#btnFileFull');
      await bounds(p,true);
      await p.click('#btnFileFull');
      await bounds(p,false);
    }
    await p.click('#btnFileBack');
    await p.locator('.fv-md h1').waitFor();
    assert.equal(await p.locator('#fileSheetName').textContent(),'README.md');
    for (const label of ['Byte pair encoding','Continue','Home']) await p.locator('.fv-md .file-link',{hasText:label}).click();
    await p.locator('.fv-md h1').waitFor();

    await hide(phone.locator('#fileTree'));
    await phone.click('#btnFileTree');
    await tree(phone);
    await shot(phone,'tree-phone');
    await row(phone,'README.md').click();
    await hide(phone.locator('#fileTree'));
    await focus(phone);
    await phone.click('#btnFileFull');
    await bounds(phone,true);
    await shot(phone,'fullscreen-phone');
    await phone.click('#btnFileFull');
    await bounds(phone,false);

    await row(p,'src/offset.go').click();
    await p.locator('.fv-line[data-ln="1500"]').waitFor();
    await p.click('#btnCloseFile');
    await p.fill('#promptInput','@src/offset.go#L1602');
    await p.locator('#promptInput').click({position:{x:65,y:10}});
    await p.locator('.fv-line.focus[data-ln="1602"] .tok-com').waitFor();
    await p.waitForFunction(()=>document.querySelector('#fileViewerBody').scrollTop>0);
    await row(p,'viz').click();
    const viz = row(p,'viz/bpe.html');
    const iframe = p.locator('.fv-html-frame');
    const frame = p.frameLocator('.fv-html-frame');
    async function staticPreview() {
      await frame.getByText('Static preview').waitFor();
      assert.equal(await iframe.getAttribute('sandbox'),'');
      assert.equal(await p.locator('#btnFileScripts').getAttribute('aria-pressed'),'false');
      await frame.locator('button').click();
      assert.equal(await frame.locator('output').textContent(),'b a n a n a');
    }
    await viz.click();
    await staticPreview();
    await p.click('#btnFileScripts');
    await frame.getByText('Ready').waitFor();
    assert.equal(await iframe.getAttribute('sandbox'),'allow-scripts');
    assert.equal(await iframe.getAttribute('referrerpolicy'),'no-referrer');
    assert.deepEqual(await frame.locator('body').evaluate(()=>{
      let parentBlocked=false,storageBlocked=false;
      try { void parent.document; } catch(e) { parentBlocked=e.name==='SecurityError'; }
      try { void localStorage; } catch(e) { storageBlocked=e.name==='SecurityError'; }
      return [location.protocol,self.origin,parentBlocked,storageBlocked];
    }),['blob:','null',true,true]);
    await frame.locator('button').click();
    await frame.getByText('Merged a + n').waitFor();
    assert.equal(await frame.locator('output').textContent(),'b an an a');
    await shot(p,'viz-scripts-desktop');
    await p.click('#btnFileScripts');
    await staticPreview();
    await p.click('#btnFileScripts');
    await frame.getByText('Ready').waitFor();
    await row(p,'README.md').click();
    await p.locator('.fv-md').waitFor();
    await hide(p.locator('#btnFileScripts'));
    await p.click('#btnFileBack');
    await staticPreview();
    // Grow the fixture after the cache is warm. The final folder is in the
    // dirs-first index but its child falls outside the response cap.
    const root = process.env.DXH_TEST_CWD;
    const bulk = path.join(root,'z-bulk');
    fs.mkdirSync(bulk);
    for (let i=0; i<1500; i++) fs.writeFileSync(path.join(bulk,i+'.txt'),'');
    fs.mkdirSync(path.join(root,'zz-last'));
    fs.writeFileSync(path.join(root,'zz-last','last.md'),'# Lazy chapter');
    assert.equal(await row(p,'zz-last').count(),0);
    await p.click('#btnFileRefresh');
    await p.locator('#fileTreeNote').waitFor();
    await row(p,'zz-last').click();
    await row(p,'zz-last/last.md').click();
    await p.locator('.fv-md h1',{hasText:'Lazy chapter'}).waitFor();
    assert.deepEqual(errors,[]);
    console.log('Passed picker, tree, Markdown history, tokens, offsets, wrap, six widths, fullscreen and script sandbox.');
  } catch(e) {
    console.error(errors);
    for(const p of [desktop,phone]) console.error(await p.evaluate(()=>document.querySelector('#fileSheet').innerText.slice(0,400)),p.frames().map(f=>f.url().split('#')[0]));
    throw e;
  } finally { await browser.close(); }
})().catch(err=>{ console.error(err); process.exitCode=1; });
