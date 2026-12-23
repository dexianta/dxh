// Optional browser integration test. Set DXH_DEVICE_BROWSER=1 and install
// Playwright with Chromium, then run go test ./internal/remote -run TestPhoneWorkspaceBrowser.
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
    let prompts = 0;
    page.on('dialog', async d => {
      prompts++;
      if (prompts === 1) await d.dismiss();
      else await d.accept();
    });
    await page.goto(process.env.DXH_TEST_LINK);
    const activeURL = new URL(process.env.DXH_TEST_LINK).pathname;
    const idOf = link => new URL(link).pathname.split('/').pop();
    const addHost = link => page.locator('[data-enroll-host="' + idOf(link) + '"]');
    const openHosts = () => page.locator('#hostBar').click();
    async function pasteLink(link) {
      await page.locator('#btnPasteLink').click();
      await page.locator('#connectUrlInput').fill(link);
      await page.locator('#btnDoConnect').click();
    }
    await page.locator('#sessTitle').getByText('Laptop work').waitFor().catch(async err => {
      console.error(await page.evaluate(() => ({
        title: document.getElementById('sessTitle').textContent,
        host: document.getElementById('hostBarState').textContent,
        toast: document.getElementById('toast').textContent,
      })));
      throw err;
    });
    await openHosts();
    await addHost(process.env.DXH_TEST_LINK).waitFor();
    assert.equal(prompts, 1);
    assert.deepEqual(actions, []);
    await pasteLink(process.env.DXH_TEST_OTHER_LINK);
    await addHost(process.env.DXH_TEST_OTHER_LINK).click();
    await page.locator('#deviceList button').first().waitFor();
    assert.ok(actions.includes('add'));
    assert.equal(new URL(page.url()).pathname, activeURL);
    await page.locator('#autoEnrollHosts').check();
    await pasteLink(process.env.DXH_TEST_THIRD_LINK);
    await page.waitForFunction(() => document.querySelectorAll('#deviceList button').length === 2);
    assert.equal(new URL(page.url()).pathname, activeURL);
    await page.locator('#btnCancelConnect').click();
    await page.locator('#btnDrawer').click();
    await page.locator('#machineFilters').waitFor();
    assert.equal(await page.locator('#sessList').isVisible(), false);
    await page.locator('[data-machine=""]').click();
    await page.locator('#sessList .sess-name').getByText('Mini work').waitFor();
    await page.locator('#sessList .sess-name').getByText('Studio work').waitFor();
    await page.locator('#btnBrowseCatalogHosts').click();
    await page.locator('[data-machine="' + idOf(process.env.DXH_TEST_OTHER_LINK) + '"]').click();
    assert.equal(new URL(page.url()).pathname, activeURL);
    assert.deepEqual(await page.locator('#sessList .sess-name').allTextContents(), ['Mini work']);
    await page.locator('#sessList .sess-item').click();
    await page.locator('#sessTitle').getByText('Mini work').waitFor().catch(async err => {
      console.error(await page.evaluate(() => ({
        title: document.getElementById('sessTitle').textContent,
        toast: document.getElementById('toast').textContent,
        drawer: document.getElementById('drawer').classList.contains('open'),
        row: document.querySelector('#sessList .sess-item')?.getAttribute('aria-label'),
      })));
      throw err;
    });
    assert.equal(new URL(page.url()).pathname, new URL(process.env.DXH_TEST_OTHER_LINK).pathname);
    await page.locator('#btnDrawer').click();
    assert.deepEqual(await page.locator('#sessList .sess-name').allTextContents(), ['Mini work']);
    await page.locator('#btnBrowseCatalogHosts').click();
    await page.locator('#machineFilters').waitFor();
    await page.reload();
    await openHosts();
    await page.locator('#deviceList button').first().click();
    await page.waitForFunction(() => document.querySelectorAll('#deviceList button').length === 1);
    assert.ok(actions.includes('remove'));
    assert.equal(prompts, 2);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
})().catch(err => {console.error(err); process.exitCode = 1;});
