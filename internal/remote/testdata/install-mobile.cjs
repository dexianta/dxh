// Run against an unpaired local DXH server with Playwright and its browsers installed:
// node internal/remote/testdata/install-mobile.cjs http://127.0.0.1:8787
const assert = require('node:assert/strict');
const { chromium, webkit, devices } = require('playwright');
const origin = new URL(process.argv[2] || 'http://127.0.0.1:8787').origin;

async function check(browserType, device, standalone = false) {
  const b = await browserType.launch(browserType === webkit && process.env.WEBKIT_PATH
    ? {executablePath: process.env.WEBKIT_PATH} : {});
  try {
    const page = await b.newPage({...devices[device], viewport: {width: 320, height: 640}});
    const errors = [];
    page.on('pageerror', err => errors.push(err.message));
    page.setDefaultTimeout(5000);
    await page.addInitScript(installed => {
      Object.defineProperty(navigator, 'standalone', {value: installed});
    }, standalone);
    const el = selector => page.locator(selector);
    await page.goto(origin);
    await el('#btnDrawer').tap();
    await el('#drawer.open').waitFor();
    if (standalone) {
      assert.equal(await el('#btnInstallApp').isVisible(), false);
      return;
    }
    await el('#btnInstallApp').tap();
    await el('#installSheet[open]').waitFor();
    const status = () => el('#installStatus').textContent();
    assert.equal(await el('#installNative').isVisible(), false);
    if (browserType === webkit) {
      assert.match(await status(), /Share → Add to Home Screen/);
      assert.equal(await el('#installShortcut').isVisible(), false);
    } else {
      assert.match(await status(), /Chrome/);
      assert.ok(await el('#installShortcut').isVisible());
      for (const outcome of ['dismissed', 'failed', 'accepted']) {
        await page.evaluate(outcome => {
          const ev = new Event('beforeinstallprompt', {cancelable: true});
          ev.prompt = () => {
            if (outcome === 'failed') return Promise.reject(new Error('Prompt unavailable'));
            return Promise.resolve();
          };
          ev.userChoice = Promise.resolve({outcome});
          window.dispatchEvent(ev);
        }, outcome);
        await el('#installNative').tap();
        await el('#installNative').waitFor({state: 'hidden'});
        assert.match(await status(), {
          dismissed: /canceled/, failed: /didn’t open/, accepted: /requested/,
        }[outcome]);
        assert.ok(await el('#installShortcut').isVisible());
      }
      await page.evaluate(() => window.dispatchEvent(new Event('appinstalled')));
      assert.match(await status(), /your apps/);
    }
    await el('#closeInstall').tap();
    await el('#btnInstallApp').tap();
    assert.ok(await el('#installSheet').isVisible());
    assert.deepEqual(errors, []);
  } finally { await b.close(); }
}

(async () => {
  await check(chromium, 'Pixel 7');
  await check(webkit, 'iPhone 13');
  await check(webkit, 'iPhone 13', true);
  console.log('Install prompt, recovery, iOS and standalone checks passed');
})().catch(err => { console.error(err); process.exitCode = 1; });
