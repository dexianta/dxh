// DXH_DEVICE_BROWSER=1 go test ./internal/remote -run TestHQBrowser
const assert = require('node:assert/strict');
const engine = process.env.DXH_HQ_BROWSER || 'chromium';
const { [engine]: playwright } = require('playwright');

(async () => {
  const browser = await playwright.launch({executablePath:process.env.DXH_HQ_BROWSER_PATH});
  const errors = [];
  const page = await browser.newPage({viewport: {width: 390, height: 844}, isMobile: true, hasTouch: true});
  const desktop = await browser.newPage({viewport: {width: 1280, height: 800}});
  const title = (p, name) => p.locator('#sessTitle', {hasText:name}).waitFor();
  const row = (p, name) => p.locator('#hqList button', {hasText:name});
  const send = async (p, text) => {
    await p.fill('#promptInput', text);
    await p.locator('#btnSend').click();
  };
  const msg = p => p.locator('#timelineInner .user-bubble', {hasText:'release checklist'});
  for (const p of [page,desktop]) {
    p.setDefaultTimeout(6000);
    p.on('pageerror', err => { errors.push(err.message); console.error(err.message); });
  }
  try {
    await page.goto(process.env.DXH_TEST_LINK);
    await title(page,'Project chat');
    await page.click('#btnHeaderActions');
    await page.click('#btnHQTop');
    await title(page,'HQ · atlas');
    assert.equal(await page.locator('#timelineInner .user-bubble').count(),0);
    await send(page,'Review the release checklist');
    await msg(page).waitFor();
    assert.equal((await msg(page).innerText()).includes('ADDITIONAL_METADATA'),false);
    await page.locator('#hqWaiting', {hasText:'1 waiting'}).waitFor();
    await page.fill('#promptInput','draft in HQ');
    await page.tap('#hqAgents');
    await row(page,'Build').waitFor();
    assert.deepEqual(await page.locator('#hqList .hq-title strong').allTextContents(),['Coordinator','Build','Docs <strong>QA</strong>']);
    await row(page,'Build').tap();
    await title(page,'Build');
    await page.getByRole('button',{name:'Allow once'}).waitFor();
    assert.equal(await page.inputValue('#promptInput'),'');
    await page.tap('#hqBack');
    await title(page,'HQ · atlas');
    assert.equal(await page.inputValue('#promptInput'),'draft in HQ');
    console.log('Approval and draft survived navigation');

    await desktop.goto(process.env.DXH_TEST_LINK);
    await title(desktop,'Project chat');
    await send(desktop,'/hq');
    await msg(desktop).waitFor();
    await row(desktop,'Build').waitFor();
    assert.equal(await desktop.locator('#hqStrip').isVisible(),false);
    // 3-pane desktop layout (1280px >= 1120px): Left Folders rail + Center dialog + Right Metadata & Agents rail.
    await desktop.locator('#hqFoldersRail').waitFor();
    await desktop.locator('#hqFoldersList button', {hasText:'atlas'}).waitFor();
    const folderRows = await desktop.locator('#hqFoldersList button').allTextContents();
    assert.equal(folderRows.some(t => t.includes('Build') || t.includes('Docs') || t.includes('Project chat')), false, 'left folders rail must not leak sessions: ' + folderRows);
    await desktop.locator('#hqMeta', {hasText:'codex'}).waitFor();
    await page.tap('#hqAgents');
    if (process.env.DXH_HQ_SHOTS) {
      await page.screenshot({path:process.env.DXH_HQ_SHOTS+'-phone.png'});
      await desktop.screenshot({path:process.env.DXH_HQ_SHOTS+'-desktop.png'});
    }
    await page.tap('#hqClear');
    await msg(page).waitFor({state:'detached'});
    assert(await msg(desktop).isVisible());
    await page.tap('#hqAgents');
    await row(page,'Build').waitFor();
    assert.equal(await page.locator('#hqList button').count(),2);
    await page.tap('#hqClose');
    await desktop.click('#hqHistory');
    await desktop.fill('#hqQuery','RELEASE NOTES');
    await desktop.locator('#hqResults button',{hasText:'Docs'}).waitFor();
    await desktop.fill('#hqQuery','no such task');
    await desktop.locator('#hqResults',{hasText:'No matching'}).waitFor();
    await desktop.click('#hqHistory');
    console.log('Independent clear and shared history');
    await send(page,'/find checklist');
    await msg(page).waitFor();
    await page.tap('#btnFindClose');
    await msg(page).waitFor({state:'detached'});
    await send(page,'/hq restore');
    await msg(page).waitFor();
    await page.tap('#hqAgents');
    await row(page,'Build').tap();
    await page.getByRole('button',{name:'Allow once'}).tap();
    await page.locator('#timelineInner',{hasText:'Approved and finished.'}).waitFor();
    await page.tap('#hqBack');
    await title(page,'HQ · atlas');
    await page.locator('#hqWaiting',{hasText:'waiting'}).waitFor({state:'hidden'});
    await send(page,'/clear');
    await msg(page).waitFor({state:'detached'});
    await row(desktop,'Docs').click();
    await title(desktop,'Docs');
    await send(desktop,'Updated docs');
    await desktop.locator('#timelineInner',{hasText:'Updated docs'}).waitFor();
    await page.tap('#hqAgents');
    await row(page,'Docs').waitFor();
    assert.equal(await page.locator('#hqList button').count(),2);
    await page.tap('#hqClose');
    await page.tap('#hqBack');
    await page.locator('#sessList .sess-name',{hasText:'HQ agent · Build'}).waitFor();
    await page.tap('#btnHQDrawer');
    await title(page,'HQ · atlas');
    await send(page,'/hq history checklist');
    await page.locator('#hqResults button',{hasText:'Coordinator'}).tap();
    await msg(page).waitFor();
    console.log('Restore, approval, active agent return, drawer and history navigation');
    for (const width of [320,390,768,979,980,1024,1120,1280,1440]) {
      await desktop.setViewportSize({width,height:800});
      await desktop.locator(width<980?'#hqStrip':'#hqRail').waitFor();
      if (width>=1120) await desktop.locator('#hqFoldersRail').waitFor();
      else assert.equal(await desktop.locator('#hqFoldersRail').isVisible(),false);
      if (width<980) await desktop.click('#hqAgents');
      await row(desktop,'Build').waitFor();
      const clipped = await desktop.evaluate(() => ['#hqPanel','#hqList','#hqMeta','#hqFoldersPanel','#hqFoldersList','.main-area','#promptInput','#hqCount','#hqAgents'].filter(sel=>{
        const el=document.querySelector(sel);
        if (!el || el.offsetParent === null) return false;
        const box=el.getBoundingClientRect();
        return box.right > innerWidth+1 || box.left < -1 || el.scrollWidth>el.clientWidth+1;
      }));
      assert.deepEqual(clipped,[], 'overflow at '+width+': '+clipped);
      if (width<980) await desktop.click('#hqClose');
    }
    await page.reload();
    await title(page,'HQ · atlas');
    await msg(page).waitFor();
    await send(page,'/hq history release notes');
    await page.locator('#hqResults button',{hasText:'Docs'}).tap();
    await title(page,'Docs');
    await send(page,'/clear');
    await page.locator('#toast', {hasText:'in the coordinator'}).waitFor();
    await title(page,'Docs');
    await send(page,'/hq');
    await title(page,'HQ · atlas');
    await send(page,'/clear');
    await msg(page).waitFor({state:'detached'});
    await send(page,'Next assignment');
    await page.locator('#timelineInner .user-bubble',{hasText:'Next assignment'}).waitFor();
    assert.equal(await msg(page).count(),0);
    await send(page,'/hq restore');
    await msg(page).waitFor();
    assert.equal(await page.locator('#timelineInner .user-bubble').count(),2);
    console.log('Reopen, search after reload, and continue the cleared conversation');
    assert.deepEqual(errors,[]);
  } catch (e) {
    for (const p of [page,desktop]) console.error(await p.evaluate(()=>document.body.innerText.slice(0,720)));
    throw e;
  } finally {await browser.close();}
})().catch(err=>{console.error(err);process.exitCode=1;});
