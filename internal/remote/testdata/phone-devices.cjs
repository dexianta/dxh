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
    page.on('pageerror', err => errors.push(err.message));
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
    const openHosts = () => page.evaluate(() => document.getElementById('btnSwitchHost').click());
    await page.waitForFunction(() => document.querySelector('#addComputer') && !location.hash);
    await openHosts();
    await page.locator('#addComputer').waitFor();
    assert.equal(prompts, 1);
    assert.deepEqual(actions, []);
    await page.locator('#addComputer').click();
    await page.locator('#deviceList button').waitFor();
    assert.ok(actions.includes('add'));
    await page.reload();
    await openHosts();
    await page.locator('#deviceList button').click();
    await page.locator('#deviceList').getByText(/No computers/).waitFor();
    assert.ok(actions.includes('remove'));
    assert.equal(prompts, 3);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
})().catch(err => {console.error(err); process.exitCode = 1;});
