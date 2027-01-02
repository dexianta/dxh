// DXH_DEVICE_BROWSER=1 go test -race -run TestGatewayBrowser ./internal/gateway
const assert = require('node:assert/strict');
const path = require('node:path');
const readline = require('node:readline');
const {chromium} = require('playwright');
const control = readline.createInterface({input: process.stdin});
const replies = control[Symbol.asyncIterator]();
async function admin(action) {
  process.stdout.write(action + '\n');
  return JSON.parse((await replies.next()).value);
}

(async () => {
  const browser = await chromium.launch({executablePath: process.env.DXH_HQ_BROWSER_PATH || process.env.PLAYWRIGHT_EXECUTABLE_PATH});
  const base = process.env.DXH_GATEWAY_TEST_URL;
  const shots = process.env.DXH_GATEWAY_SHOTS;
  const page = await browser.newPage({colorScheme:'dark'});
  page.setDefaultTimeout(7500);
  const errors = [], requests = [], frames = [], sent = [], sockets = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('request', r => requests.push([r.method(), new URL(r.url()).pathname]));
  page.on('websocket', ws => {
    sockets.push(ws.url());
    ws.on('framereceived', f => frames.push(JSON.parse(f.payload).type));
    ws.on('framesent', f => sent.push(JSON.parse(f.payload).type));
  });
  const visible = selector => page.locator(selector).waitFor({state:'visible'});
  const resize = async width => {
    await page.setViewportSize({width,height:width < 700 ? 844 : 860});
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    // Measure the drawer where it comes to rest, not halfway through sliding in.
    await page.evaluate(() => Promise.all((document.getElementById('drawer')?.getAnimations() || []).map(a => a.finished.catch(() => {}))));
  };
  async function checkWidths(...selectors) {
    for (const width of [320,390,768,979,980,1024,1280,1440]) {
      await resize(width);
      const overflow = await page.evaluate(selectors => selectors.flatMap(sel => {
        const el = document.querySelector(sel);
        if (!el || !el.getClientRects().length) return [sel + ' hidden'];
        const rect = el.getBoundingClientRect();
        if (rect.left >= -1 && rect.right <= innerWidth+1 && el.scrollWidth <= el.clientWidth+1) return [];
        return [[sel,rect.left,rect.right,el.scrollWidth,el.clientWidth]];
      }), ['html','body',...selectors]);
      assert.deepEqual(overflow, [], 'overflow at ' + width + ': ' + JSON.stringify(overflow));
    }
  }
  async function shot(name, width, scheme = 'dark') {
    if (!shots) return;
    await page.emulateMedia({colorScheme:scheme});
    await page.waitForFunction(theme => document.documentElement.dataset.theme === theme, scheme === 'light' ? 'daylight' : 'midnight');
    await resize(width);
    await page.screenshot({path:path.join(shots,name+'.png'),animations:'disabled'});
  }
  async function noPairing() {
    for (const sel of ['#btnDrawerScan','#btnSwitchHost','#qrSheet','#connectSheet','#pairByLink','#btnEmptyScan']) {
      assert.equal(await page.locator(sel).isVisible(), false, sel);
    }
    assert.doesNotMatch(await page.locator('body').innerText(),/Personal laptop|Scan QR|Paste link/i);
  }
  async function email(address) {
    await page.fill('#gwEmail',address);
    await page.press('#gwEmail','Enter');
    await visible('#gwCode');
    return admin('mail');
  }
  try {
    await page.goto(base + '/?auth_error=access_denied');
    await visible('#gwEmail');
    assert.match(await page.innerText('#gwBanner'), /cancelled/);
    assert.equal(page.url(),base+'/');
    await page.evaluate(() => {
      localStorage.setItem('dxh_remote_hosts_v1', JSON.stringify([{tunnelId:'personal',secret:'private',hostName:'Personal laptop'}]));
      localStorage.setItem('dxh_remote_active_v1','personal');
    });
    await page.goto(base + '/?magic=invalid');
    await visible('#gwEmail');
    assert.match(await page.innerText('#gwBanner'), /expired or was already used/);
    assert.equal(page.url(),base+'/');
    await page.reload();
    await visible('#gwEmail');
    assert.equal(await page.innerText('#gwTitle'), 'Sign in to DXH');
    assert.equal(await page.getAttribute('#gwGoogle','href'), '/api/gateway/auth/google/start');
    await visible('#gwGoogle');
    await noPairing();
    await checkWidths('#gwPortal','.gw-card','#gwEmailForm');
    await shot('signin-desktop',1440);
    await shot('signin-phone',390,'light');

    const alice = 'alice@example.org';
    await email(alice);
    await page.click('#gwChange');
    await email(alice);
    await page.click('#gwResend');
    const {code} = await admin('mail');
    await visible('#gwBanner');
    assert.match(await page.innerText('#gwDescription'), /alice@example.org/);
    await checkWidths('#gwPortal','.gw-card','#gwCodeForm');
    await page.locator('#gwCode').evaluate((input,code) => {
      const transfer = new DataTransfer();
      transfer.setData('text',code.slice(0,3)+' - '+code.slice(3));
      input.dispatchEvent(new ClipboardEvent('paste',{clipboardData:transfer,cancelable:true}));
    }, code);
    assert.equal(await page.inputValue('#gwCode'),code);
    await page.press('#gwCode','Enter');
    await visible('#gwWaiting');
    assert.equal(await page.innerText('#gwEmailLabel'),alice);
    assert.match(await page.innerText('#gwStatus'), /Account registered · No server connected yet/);
    await noPairing();
    await checkWidths('#gwPortal','.gw-card','#gwWaiting');
    await shot('waiting-desktop',1440);
    const id = await admin('alice');
    await page.click('#gwCheck');
    await visible('#sessTitle');
    await page.locator('#sessTitle',{hasText:'Alice'}).waitFor();
    await page.locator('#timelineInner',{hasText:'dashboard'}).waitFor();
    assert.equal(await page.innerText('#hostBarName'),'Studio Mac');
    assert.equal(await page.evaluate(() => sessionStorage.getItem('dxh_gateway_host')), id);
    assert.equal(frames[0],'authed');
    assert.ok(frames.includes('state_sync'));
    await page.fill('#promptInput','@dxhdb');
    await page.locator('#filePicker [data-rel="dxh.db"]').waitFor();
    assert.ok(sent.includes('list_files') && frames.includes('file_list'));
    await page.fill('#promptInput','');
    await checkWidths('.app','.topbar','#timeline','#timelineInner');
    await shot('connected-desktop',1440);
    await shot('connected-phone',390);
    // Exercise the same editor over the authenticated Gateway socket. This
    // job should follow its host across switches, and never follow a logout.
    await page.fill('#promptInput','/cron add every day at 9am Barcelona time, Review the release plan.');
    await page.click('#btnSend');
    await visible('#cronDialog[open]');
    assert.ok(sent.includes('cron_draft'));
    assert.equal(await page.inputValue('#cronSchedule'),'0 9 * * *');
    assert.equal(await page.inputValue('#cronTimezone'),'Europe/Madrid');
    assert.equal(await page.inputValue('#cronPrompt'),'Review the release plan.');
    await page.fill('#cronName','Alice scheduled review');
    await page.click('#cronSave');
    await page.locator('.cron-job',{hasText:'Alice scheduled review'}).getByText('Europe/Madrid').waitFor();
    assert.ok(sent.includes('cron_create') && frames.includes('cron_update'));
    if (await page.locator('#hqDialog[open]').count()) await page.click('#hqClose');
    await resize(390); // open it as a phone does: a docked sidebar slides away when the window shrinks
    await page.click('#btnDrawer');
    await page.locator('#sessList',{hasText:'API documentation'}).waitFor();
    await noPairing();
    await page.waitForFunction(() => document.getElementById('drawer').getBoundingClientRect().left >= -1);
    await checkWidths('#drawer','#drawerCatalog','#sessList');
    await page.click('#drawerHostCard');
    await visible('#gwHosts');
    await checkWidths('#gwHosts','#gwOptions');
    assert.equal(await page.locator('.gw-option.online').count(),1);
    await shot('switcher-phone',390);
    await page.getByRole('button',{name:/Build server/}).click();
    await visible('#gwCheck');
    assert.match(await page.innerText('#gwTitle'), /Build server is offline/);
    await checkWidths('#gwPortal','.gw-card','#gwWaiting');
    await shot('offline-desktop',1440);
    await page.click('#gwSwitch');
    await page.getByRole('button',{name:/Studio Mac/}).click();
    await page.locator('#sessTitle',{hasText:'Alice'}).waitFor();
    await page.locator('#hqRail .cron-job',{hasText:'Alice scheduled review'}).waitFor();
    await resize(390);
    await page.click('#btnDrawer');
    await page.locator('#sessList .sess-item',{hasText:'API documentation'}).click();
    await page.locator('#sessTitle',{hasText:'API documentation'}).waitFor();
    assert.ok(sent.includes('select_task'));
    await page.fill('#promptInput','/rename Alice API notes');
    await page.click('#btnSend');
    await page.locator('#sessTitle',{hasText:'Alice API notes'}).waitFor();
    assert.ok(sent.includes('rename_task') && frames.includes('action_result'));
    const count = frames.filter(t => t==='authed').length;
    const reconnect = page.waitForEvent('websocket');
    await admin('drop');
    await reconnect;
    await page.waitForFunction(() => document.querySelector('#hostBarState').textContent==='Gateway');
    assert.ok(frames.filter(t=>t==='authed').length>count);
    await page.fill('#promptInput','Alice private draft');
    assert.equal(await page.evaluate(() => JSON.stringify(localStorage).includes('gw_')),false);
    await page.click('#btnHeaderActions');
    assert.equal(await page.innerText('#gwMenuEmail'),alice);
    await page.click('#gwMenuLogout');
    await visible('#gwEmail');
    assert.equal(await page.evaluate(() => sessionStorage.length),0);
    const bob = 'bob@example.org';
    const {link} = await email(bob);
    await page.goto(base+link);
    await visible('#gwWaiting');
    assert.equal(page.url(),base+'/');
    assert.equal(await page.innerText('#gwEmailLabel'),bob);
    assert.match(await page.innerText('#gwStatus'), /No server connected yet/);
    assert.ok(requests.some(([method,p])=>method==='POST' && p==='/api/gateway/auth/magic'));
    assert.doesNotMatch(await page.evaluate(() => document.body.textContent + JSON.stringify(localStorage) + JSON.stringify(sessionStorage) + document.querySelector('#promptInput').value),/alice|Studio Mac|API documentation/i);
    await admin('bob');
    // Let the waiting screen discover Bob's server on its own.
    await page.locator('#sessTitle',{hasText:'Bob'}).waitFor({timeout:16000});
    await page.locator('#hqRail').waitFor({state:'hidden'});
    assert.equal(await page.locator('.cron-job').count(),0);
    const before = sockets.length;
    await admin('revoke');
    await visible('#gwEmail');
    assert.match(await page.innerText('#gwBanner'), /revoked/i);
    assert.ok(frames.includes('revoked'));
    await page.waitForTimeout(1200);
    assert.equal(sockets.length,before);
    assert.ok(sockets.every(url=>url.includes('/ws/gateway/client?host=gw_')));
    assert.ok(!sent.includes('auth') && !sent.includes('e2e'));
    assert.ok(!requests.some(([,p])=>p.startsWith('/api/') && !p.startsWith('/api/gateway/')));
    assert.deepEqual(errors,[]);
    console.error('Gateway OTP, waiting, live sessions, switching, reconnect, sign-out, magic, revocation and eight widths passed.');
  } catch (e) {
    console.error(errors,await page.locator('body').innerText().catch(()=>''),frames.slice(-6));
    throw e;
  } finally { await browser.close(); control.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
