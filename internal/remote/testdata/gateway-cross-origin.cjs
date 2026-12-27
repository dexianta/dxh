// DXH_DEVICE_BROWSER=1 go test -race -run TestGatewayCrossOriginBrowser ./internal/gateway
const assert = require('node:assert/strict');
const path = require('node:path');
const readline = require('node:readline');
const {chromium} = require('playwright');
const control = readline.createInterface({input:process.stdin});
const replies = control[Symbol.asyncIterator]();
async function admin(action) {
  process.stdout.write(action + '\n');
  return JSON.parse((await replies.next()).value);
}

(async () => {
  const app = process.env.DXH_PWA_TEST_URL;
  const gateway = process.env.DXH_GATEWAY_TEST_URL;
  const second = process.env.DXH_SECOND_GATEWAY;
  const shots = process.env.DXH_GATEWAY_DYNAMIC_SHOTS || '/tmp/gateway-dynamic-review';
  const browser = await chromium.launch({executablePath:process.env.DXH_HQ_BROWSER_PATH || process.env.PLAYWRIGHT_EXECUTABLE_PATH});
  const page = await browser.newPage({colorScheme:'dark'});
  await page.context().addCookies([{url:gateway,name:'portal',value:'cookie-must-stay-local'}]);
  // Keep the saved personal pairing offline throughout this test.
  await page.route('https://personal.invalid/**', route => route.abort());
  await page.routeWebSocket('wss://personal.invalid/**', ws => ws.close());
  page.setDefaultTimeout(7500);
  const errors = [], requests = [], sockets = [], received = [], sent = [];
  await page.addInitScript(base => {
    if (!location.href.startsWith(base + '#gw_gateway=')) return;
    const params = new URLSearchParams(location.hash.slice(1));
    if (!params.get('gw_code')?.startsWith('gwcode_')) return;
    const send = window.fetch;
    window.fetch = function(url, options) {
      if (String(url).endsWith('/auth/exchange') && location.href === base) {
        sessionStorage.setItem('test_scrubbed',params.get('gw_gateway'));
      }
      return send.apply(this, arguments);
    };
  }, app);
  page.on('pageerror', e => errors.push(e.message));
  page.on('request', r => {
    const u = new URL(r.url());
    if (u.pathname.startsWith('/api/gateway/')) requests.push(r);
  });
  page.on('websocket', ws => {
    const socket = {url:ws.url()};
    sockets.push(socket);
    ws.on('framereceived', f => received.push(JSON.parse(f.payload).type));
    ws.on('framesent', f => {
      const msg = JSON.parse(f.payload);
      socket.first ||= msg;
      sent.push(msg.type);
    });
  });
  const visible = sel => page.locator(sel).waitFor({state:'visible'});
  const accounts = () => page.evaluate(() => JSON.parse(localStorage.getItem('/dxh/dxh_gateway_accounts') || '[]'));
  async function resize(width) {
    await page.setViewportSize({width,height:width < 700 ? 844 : 860});
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  }
  async function checkWidths(...selectors) {
    for (const width of [320,390,768,980,1280,1440]) {
      await resize(width);
      const overflow = await page.evaluate(list => list.flatMap(sel => {
        const el = document.querySelector(sel);
        if (!el?.getClientRects().length) return [sel + ' hidden'];
        const rect = el.getBoundingClientRect();
        return rect.left >= -1 && rect.right <= innerWidth+1 && el.scrollWidth <= el.clientWidth+1
          ? [] : [[sel,rect.left,rect.right,el.scrollWidth,el.clientWidth]];
      }), ['html','body',...selectors]);
      assert.deepEqual(overflow, [], 'overflow at ' + width + ': ' + JSON.stringify(overflow));
    }
  }
  async function shot(name,width=1440) {
    await resize(width);
    await page.screenshot({path:path.join(shots,name+'.png'),animations:'disabled'});
  }
  async function google(url) {
    await page.fill('#gwURL',url);
    await page.press('#gwURL','Enter');
    await visible('#gwGoogle');
    const google = new URL(await page.getAttribute('#gwGoogle','href'));
    assert.equal(google.origin,url);
    assert.equal(google.searchParams.get('return_to'),app);
    const exchange = page.waitForRequest(r => r.url() === url + '/api/gateway/auth/exchange' && r.method() === 'POST');
    await page.click('#gwGoogle');
    const req = await exchange;
    assert.ok(req.postDataJSON().code.startsWith('gwcode_'));
    await page.waitForFunction(({app,url}) => location.href === app &&
      sessionStorage.getItem('test_scrubbed') === url,{app,url});
  }
  try {
    await page.goto(app);
    await visible('#btnEmptyGateway');
    assert.equal(await page.locator('meta[name="dxh-gateway"]').count(),0);
    await checkWidths('#timelineInner','.empty-state','#btnEmptyGateway');
    await shot('welcome-desktop');
    assert.equal(requests.length,0);
    assert.equal(sockets.length,0);
    await page.click('#btnEmptyGateway');
    await page.fill('#gwURL','http://example.org');
    await page.press('#gwURL','Enter');
    await visible('#gwBanner');
    assert.equal(requests.length,0);
    await page.click('#gwDismiss');
    await page.click('#hostBar');
    await page.click('#btnConnectGateway');
    await visible('#gwURL');
    await page.route('https://disabled.invalid/api/gateway/config', route => route.fulfill({
      json:{gateway:true,public_pwa_enabled:false,providers:{email:true}},
      headers:{'Access-Control-Allow-Origin':new URL(app).origin},
    }));
    await page.fill('#gwURL','disabled.invalid');
    await page.press('#gwURL','Enter');
    await page.locator('#gwBanner',{hasText:'does not allow'}).waitFor();
    await page.click('#gwDismiss');
    await page.click('#btnCancelConnect');
    requests.length = 0;
    await page.goto(app + '#gateway=' + encodeURIComponent(gateway));
    await visible('#gwURL');
    assert.equal(page.url(),app);
    assert.equal(await page.inputValue('#gwURL'),gateway);
    await checkWidths('#gwDynamic','.gw-card','#gwServerForm');
    await page.press('#gwURL','Enter');
    await visible('#gwGoogle');
    assert.equal(requests[0].url(),gateway+'/api/gateway/config');
    await checkWidths('#gwDynamic','#gwEmailForm');
    await shot('modal-desktop');
    await page.fill('#gwEmail','alice@example.org');
    await page.press('#gwEmail','Enter');
    await visible('#gwCode');
    await checkWidths('#gwDynamic','#gwCodeForm');
    await page.fill('#gwCode',(await admin('mail')).code);
    await page.press('#gwCode','Enter');
    await visible('#gwCheck');
    assert.equal(await page.innerText('#gwTitle'),'Waiting for a server');
    assert.equal(await page.innerText('#gwDestination'),gateway);
    assert.equal(await page.innerText('#gwEmailLabel'),'alice@example.org');
    await checkWidths('#gwDynamic','#gwWaiting');
    const [account] = await accounts();
    assert.ok(account.token && account.url === gateway);
    const hosts = requests.find(r => r.url() === gateway + '/api/gateway/hosts');
    assert.ok(hosts.headers().authorization === 'Bearer '+account.token);
    for (const request of requests) assert.equal((await request.allHeaders()).cookie,undefined);
    const id = await admin('alice');
    await page.click('#gwCheck');
    await page.locator('#sessTitle',{hasText:'Alice'}).waitFor();
    await page.locator('#timelineInner',{hasText:'dashboard'}).waitFor();
    assert.equal(sockets[0].url,gateway.replace(/^http/,'ws')+'/ws/gateway/client?host='+id);
    assert.ok(sockets[0].first.type === 'auth' && sockets[0].first.token === account.token);
    assert.equal(received[0],'authed');
    assert.ok(received.includes('state_sync'));
    await page.fill('#promptInput','@dxhdb');
    await page.locator('#filePicker [data-rel="dxh.db"]').waitFor();
    assert.ok(sent.includes('list_files') && received.includes('file_list'));
    await page.fill('#promptInput','');
    await checkWidths('.app','.topbar','#timeline','#timelineInner');
    await shot('connected-desktop');
    await page.fill('#promptInput','/rename Gateway release notes');
    await page.click('#btnSend');
    await page.locator('#sessTitle',{hasText:'Gateway release notes'}).waitFor();
    assert.ok(sent.includes('rename_task') && received.includes('action_result'));

    await page.fill('#promptInput','/schedule add every day at 6pm Barcelona time, Review the dashboard.');
    await page.click('#btnSend');
    await visible('#cronDialog[open]');
    assert.ok(sent.includes('cron_draft'));
    assert.equal(await page.inputValue('#cronSchedule'),'0 18 * * *');
    assert.equal(await page.inputValue('#cronTimezone'),'Europe/Madrid');
    assert.equal(await page.inputValue('#cronPrompt'),'Review the dashboard.');
    await page.click('#cronCancel');
    await page.click('#hqClose');

    // Older hosts can reject a new action without echoing its name, or ignore it.
    const rejected = 'review alerts every day at 9am';
    const ignored = 'review alerts every day at 6pm';
    await page.evaluate(({rejected, ignored}) => {
      const send = WebSocket.prototype.send;
      WebSocket.prototype.send = function(data) {
        const msg = typeof data === 'string' && JSON.parse(data);
        if (msg?.type === 'cron_draft' && msg.text === rejected) {
          queueMicrotask(() => this.dispatchEvent(new MessageEvent('message', {
            data: JSON.stringify({type:'action_result', req_id:msg.req_id, error:'unknown action'}),
          })));
          return;
        }
        if (msg?.type === 'cron_draft' && msg.text === ignored) {
          WebSocket.prototype.send = send;
          return;
        }
        return send.call(this, data);
      };
    }, {rejected, ignored});
    for (const prompt of [rejected, ignored]) {
      const command = '/cron add ' + prompt;
      await page.fill('#promptInput',command);
      await page.click('#btnSend');
      if (prompt === ignored) assert.equal(await page.inputValue('#promptInput'),command);
      await page.locator('#cronDialog[open]').waitFor({timeout:prompt === rejected ? 2500 : 7500});
      assert.equal(await page.inputValue('#cronPrompt'),prompt);
      assert.equal(await page.inputValue('#cronSchedule'),'');
      await page.click('#cronCancel');
      await page.click('#hqClose');
    }

    // A personal pairing on the same installation must survive all gateway actions.
    const personal = JSON.stringify([{tunnelId:'personal',hostName:'Home laptop',secret:'private',relay:'https://personal.invalid'}]);
    await page.evaluate(value => localStorage.setItem('/dxh/dxh_remote_hosts_v1',value),personal);
    await resize(390);
    await page.click('#btnDrawer');
    await page.click('#drawerHostCard');
    await visible('#gwHosts .gw-option.online');
    assert.match(await page.innerText('#gwOptions'),/Home laptop/);
    await checkWidths('#gwHosts','#gwOptions');
    await shot('switcher-phone',390);
    await page.getByRole('button',{name:/Build server/}).click();
    await visible('#gwCheck');
    assert.match(await page.innerText('#gwTitle'),/Build server is offline/);
    await checkWidths('#gwDynamic','#gwWaiting');
    await page.click('#gwSwitch');
    await page.click('#gwAdd');
    await google(second);
    await visible('#gwCheck');
    assert.equal(await page.innerText('#gwDestination'),second);
    assert.equal((await accounts()).length,2);
    await page.click('#gwSwitch');
    await visible('#gwHosts .gw-option.online');
    assert.equal(await page.locator('#gwOptions .gw-group').count(),3);
    await page.getByRole('button',{name:/Studio Mac/}).click();
    await page.locator('#sessTitle',{hasText:'Gateway release notes'}).waitFor();
    await page.fill('#promptInput','private gateway draft');
    const count = sockets.length;
    await admin('revoke');
    await visible('#gwURL');
    assert.match(await page.innerText('#gwBanner'),/revoked/i);
    assert.equal(await page.inputValue('#gwURL'),gateway);
    assert.ok(received.includes('revoked'));
    assert.ok(!(await accounts()).find(a => a.url === gateway)?.token);
    assert.ok((await accounts()).find(a => a.url === second)?.token);
    assert.equal(await page.inputValue('#promptInput'),'');
    assert.equal(await page.evaluate(() => localStorage.getItem('/dxh/dxh_remote_hosts_v1')),personal);
    assert.ok(!sockets.slice(count).some(s => s.url.includes('/ws/gateway/')));
    await google(gateway);
    await page.locator('#sessTitle',{hasText:'Gateway release notes'}).waitFor();
    assert.equal(page.url(),app);
    assert.equal((await accounts()).length,2);
    await page.click('#hostBar');
    await page.locator('#gwOptions .gw-group').filter({hasText:new URL(gateway).host}).getByText('Sign out').click();
    await visible('#gwCheck');
    assert.equal(await page.innerText('#gwDestination'),second);
    assert.deepEqual((await accounts()).map(a=>a.url),[second]);
    assert.ok(requests.some(r => r.url() === gateway+'/api/gateway/auth/logout' && r.headers().authorization?.startsWith('Bearer ')));
    assert.ok(sockets.filter(s=>s.url.includes('/ws/gateway/')).every(s=>s.first?.type==='auth' && !s.url.includes('token=')));
    // Restore the selection from persistent storage and force a real HTTP 401.
    await page.evaluate(() => {
      sessionStorage.clear();
      const key = '/dxh/dxh_gateway_accounts';
      const list = JSON.parse(localStorage.getItem(key));
      list[0].token = 'expired';
      localStorage.setItem(key,JSON.stringify(list));
    });
    await page.reload();
    await visible('#gwURL');
    assert.equal(await page.inputValue('#gwURL'),second);
    assert.match(await page.innerText('#gwBanner'),/expired/i);
    assert.ok(!(await accounts())[0].token);
    await page.click('#gwDismiss');
    await page.click('#hostBar');
    await visible('#gwGroups .gw-link');
    assert.match(await page.innerText('#savedHostsList'),/Home laptop/);
    await checkWidths('#connectSheet','#gwGroups','#btnConnectGateway');
    assert.deepEqual(errors,[]);
    console.error('Cross-origin OTP, first-frame auth, rename, two Google gateways, offline, switching, revocation and logout passed.');
  } catch (e) {
    console.error(errors,await page.locator('body').innerText().catch(()=>''),received.slice(-8));
    throw e;
  } finally { await browser.close(); control.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
