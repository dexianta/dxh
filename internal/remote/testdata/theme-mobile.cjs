// Run with Playwright against an unpaired local DXH server.
// node internal/remote/testdata/theme-mobile.cjs http://127.0.0.1:8787
const assert = require('node:assert/strict');
const {chromium, webkit, devices} = require('playwright');
const origin = new URL(process.argv[2] || 'http://127.0.0.1:8787').origin;

async function check(engine, device) {
  const browser = await engine.launch(engine === webkit && process.env.WEBKIT_PATH
    ? {executablePath: process.env.WEBKIT_PATH} : {});
  try {
    const page = await browser.newPage({...devices[device], viewport: {width: 320, height: 640}, colorScheme: 'dark'});
    const errors = [];
    page.on('pageerror', err => errors.push(err.message));
    page.setDefaultTimeout(5000);
    const el = selector => page.locator(selector);
    const expectTheme = async expected => {
      await page.waitForFunction(value => document.documentElement.dataset.theme === value, expected);
      assert.equal(await page.evaluate(() => document.querySelector('meta[name="theme-color"]').content),
        await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--surface').trim()));
    };
    const command = async cmd => {
      await el('#promptInput').fill(cmd);
      await el('#btnSend').tap();
    };
    await page.goto(origin);
    await expectTheme('midnight');
    await page.emulateMedia({colorScheme: 'light'});
    await expectTheme('daylight');
    await el('#btnDrawer').tap();
    await el('#btnDrawerTheme').tap();
    const options = el('#themeOptions');
    assert.equal(await options.locator('input:checked').inputValue(), 'system');
    assert.ok(await options.evaluate(grid => grid.scrollWidth <= grid.clientWidth));
    for (const name of ['Ember', 'Plum', 'Daylight', 'Midnight', 'Emerald', 'Paper']) {
      await options.getByText(name, {exact: true}).tap();
      await expectTheme(name.toLowerCase());
      assert.equal(await options.locator('input:checked').inputValue(), name.toLowerCase());
    }
    const face = () => page.evaluate(() => ['.session-title', '#promptInput'].map(s => getComputedStyle(document.querySelector(s)).fontFamily.split(',')[0]));
    assert.deepEqual(await face(), ['ui-monospace', 'ui-monospace']);
    await el('#fontOptions').getByText('Serif', {exact: true}).tap();
    assert.deepEqual(await face(), ['ui-serif', 'ui-monospace'], 'serif is for reading; the prompt stays mono');
    await el('#themeSheet button').tap();
    await page.emulateMedia({colorScheme: 'dark'});
    await page.reload();
    await expectTheme('paper');
    assert.deepEqual(await face(), ['ui-serif', 'ui-monospace'], 'the font is remembered');
    await command('/theme ember');
    await expectTheme('ember');
    await command('/theme');
    await el('#themeSheet[open]').waitFor();
    assert.equal(await options.locator('input:checked').inputValue(), 'ember');
    await page.setViewportSize({width: 640, height: 320});
    await page.waitForFunction(() => {
      const sheet = document.getElementById('themeSheet');
      return sheet.scrollHeight <= sheet.clientHeight && sheet.scrollWidth <= sheet.clientWidth;
    });
    await options.getByText('Follow device').tap();
    await expectTheme('midnight');
    await page.emulateMedia({colorScheme: 'light'});
    await expectTheme('daylight');
    await page.keyboard.press('Escape');
    await el('#themeSheet').waitFor({state: 'hidden'});
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
}

(async () => {
  await check(chromium, 'Pixel 7');
  await check(webkit, 'iPhone 13');
  console.log('Mobile theme checks passed');
})().catch(err => { console.error(err); process.exitCode = 1; });
