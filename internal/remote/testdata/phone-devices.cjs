// Optional browser integration test. Set DXH_DEVICE_BROWSER=1 and install
// Playwright with Chromium, then run go test ./internal/remote -run TestPhoneWorkspaceBrowser.
// The test uses a temporary HOME: set PLAYWRIGHT_BROWSERS_PATH to where the browsers are installed.
// Set DXH_TEST_SHOTS to a directory for screenshots.
const { chromium } = require('playwright');
const assert = require('node:assert/strict');

(async () => {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({viewport: {width: 390, height: 844}, isMobile: true, hasTouch: true});
    page.setDefaultTimeout(7500);
    const errors = [];
    page.on('pageerror', err => {
      errors.push(err.message);
      console.error(err.message);
    });
    page.on('console', msg => { if (msg.type() === 'error') console.error(msg.text()); });
    const actions = [];
    page.on('request', req => {
      if (new URL(req.url()).pathname === '/api/devices') actions.push(req.postDataJSON().action);
    });
    const prompts = [];
    page.on('dialog', d => { prompts.push(d.message()); d.accept(); });
    const links = [process.env.DXH_TEST_LINK, process.env.DXH_TEST_OTHER_LINK, process.env.DXH_TEST_THIRD_LINK];
    const ids = links.map(link => new URL(link).pathname.split('/').pop());
    const reachable = id => page.locator('[data-link-host="' + id + '"]');
    const shot = name => process.env.DXH_TEST_SHOTS && page.screenshot({path:process.env.DXH_TEST_SHOTS + '/link-' + name + '.png'});
    const openHosts = () => page.locator('#hostBar').click();
    // What the relay says, not what the page shows.
    const members = () => page.evaluate(async () => {
      const key = Object.keys(localStorage).find(k => k.includes('dxh_device_owner_v1:'));
      if (!key) return [];
      const res = await fetch('/api/devices', {method:'POST', headers:{Authorization:'Bearer ' + localStorage.getItem(key)}, body:'{"action":"list"}'});
      return (await res.json()).members.map(m => m.id).sort();
    });
    async function linked(want) {
      want = [...want].sort();
      for (let i = 0; i < 40; i++) {
        if (JSON.stringify(await members()) === JSON.stringify(want)) return;
        await page.waitForTimeout(200);
      }
      assert.deepEqual(await members(), want);
    }
    async function pasteLink(link) {
      if (await page.locator('#pairByLink').isHidden()) await page.locator('#btnPasteLink').click();
      await page.locator('#connectUrlInput').fill(link);
      await page.locator('#btnDoConnect').click();
    }

    // Opening a link doesn't link the computer, and one computer alone isn't asked about.
    await page.goto(links[0]);
    const activeURL = new URL(links[0]).pathname;
    await page.locator('#sessTitle').getByText('Laptop work').waitFor();
    await openHosts();
    await reachable(ids[0]).waitFor();
    assert.equal(await reachable(ids[0]).isChecked(), false);
    assert.equal(await page.locator('.link-ask').count(), 0);
    assert.deepEqual(actions, []);

    // Adding one here links it by itself; the first is then asked about, once.
    await pasteLink(links[1]);
    await linked([ids[1]]);
    assert.equal(new URL(page.url()).pathname, activeURL);
    await page.locator('.link-ask', {hasText:'already linked'}).waitFor();
    await shot('ask');
    await page.locator('[data-link-all="1"]').click();
    await linked([ids[0], ids[1]]);
    await page.locator('.link-ask').waitFor({state:'detached'});
    assert.equal(await reachable(ids[0]).isChecked(), true);

    // The third says so, and can be undone on the spot. That sticks, also when scanned again.
    await pasteLink(links[2]);
    await page.locator('#toast.show', {hasText:'is linked with your other computers'}).waitFor();
    await linked(ids);
    await page.waitForTimeout(2500); // it reconnects meanwhile, which must not cover the note
    await shot('toast');
    await page.locator('#toast button').click();
    await linked([ids[0], ids[1]]);
    await page.waitForFunction(id => !document.querySelector('[data-link-host="' + id + '"]').checked, ids[2]);
    await page.reload();
    await page.locator('#sessTitle').getByText('Laptop work').waitFor();
    await openHosts();
    await pasteLink(links[2]);
    await page.waitForTimeout(1500);
    await linked([ids[0], ids[1]]);
    assert.equal(await reachable(ids[2]).isChecked(), false);
    assert.equal(await page.locator('.link-ask').count(), 0);

    // The switch works both ways.
    await reachable(ids[2]).click();
    await linked(ids);
    await page.locator('#btnCancelConnect').click();

    // Every computer's sessions are in the drawer, and opening one goes to its computer.
    await page.locator('#btnDrawer').click();
    await page.locator('#machineFilters').waitFor();
    await page.locator('[data-machine=""]').click();
    await page.waitForFunction(() => document.querySelectorAll('#sessList .folder-row').length === 3);
    await page.locator('#btnBrowseCatalogHosts').click();
    await page.locator('[data-machine="' + ids[1] + '"]').click();
    assert.equal(new URL(page.url()).pathname, activeURL);
    await page.locator('#sessList .sess-name').getByText('Mini work').click();
    await page.locator('#sessTitle').getByText('Mini work').waitFor();
    assert.equal(new URL(page.url()).pathname, new URL(links[1]).pathname);

    // Forgetting a computer unlinks it too.
    assert.deepEqual(prompts, []);
    await openHosts();
    await page.locator('[data-del-host="' + ids[2] + '"]').click();
    await linked([ids[0], ids[1]]);
    await page.locator('[data-pick-host="' + ids[2] + '"]').waitFor({state:'detached'});
    assert.equal(prompts.length, 1);
    assert.match(prompts[0], /unlink it from your other computers/);
    assert.equal(await page.locator('.host-row.orphan').count(), 0);
    assert.deepEqual(errors, []);
    console.log('phone devices checks passed');
  } finally { await browser.close(); }
})().catch(err => {console.error(err); process.exitCode = 1;});
