const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium, expect} = require('playwright/test');

const port = process.env.DXH_PREVIEW_PORT;
const widths = [320, 390, 768, 979, 980, 1024, 1280, 1440];
const shot = (page, name) => page.screenshot({
  path: path.join('/tmp/preview-pwa-review', name + '.png'),
  animations: 'disabled',
});

async function send(page, text) {
  await page.fill('#promptInput', text);
  await page.click('#btnSend');
}

async function assertNoOverflow(page, width) {
  const issues = await page.evaluate(port => {
    const selectors = [
      'html', 'body', '#previewDialog', '#previewForm', '#previewActive', '#previewListening',
      '.prose', `.preview-chip[data-preview-port="${port}"][data-preview-path="/app"]`,
    ];
    return selectors.flatMap(selector => {
      const nodes = [...document.querySelectorAll(selector)].filter(el => el.getClientRects().length);
      if (!nodes.length) return [selector + ' missing'];
      return nodes.flatMap(el => {
        const {left, right} = el.getBoundingClientRect();
        if (left >= -1 && right <= innerWidth + 1 && el.scrollWidth <= el.clientWidth + 1) return [];
        return [{selector, left, right, scrollWidth: el.scrollWidth, clientWidth: el.clientWidth}];
      });
    });
  }, port);
  assert.deepEqual(issues, [], `horizontal overflow at ${width}px`);
}

async function openPreview(page, click, destination) {
  const context = page.context();
  const authResponse = context.waitForEvent('response', res =>
    new URL(res.url()).pathname === '/_dxh_preview_auth');
  const opened = context.waitForEvent('page');
  await click();
  const [preview, auth] = await Promise.all([opened, authResponse]);
  assert.equal(auth.status(), 302);
  assert.equal(auth.headers().location, destination);
  await preview.waitForURL(url => url.hostname.endsWith('.preview.localhost') &&
    url.pathname + url.search === destination);
  await expect(preview.locator('#ping')).toHaveText('API ping received');
  await expect(preview.locator('#hmr')).toHaveText('HMR echo: browser ready');
  assert.equal(await preview.evaluate(() => window.opener), null);

  const previewCookies = (await context.cookies(preview.url())).filter(cookie => cookie.name.startsWith('_dxh_pv_'));
  assert.equal(previewCookies.length, 1);
  assert.equal(previewCookies[0].httpOnly, true);
  assert.equal(previewCookies[0].domain, new URL(preview.url()).hostname);
  assert.doesNotMatch(await preview.evaluate(() => document.cookie), /_dxh_pv/);
  assert.equal((await context.cookies(page.url())).some(cookie => cookie.name.startsWith('_dxh_pv')), false);
  await page.bringToFront();
  return preview;
}

async function assertStopped(preview) {
  const reload = await preview.reload();
  assert.equal(reload.status(), 404);
  await expect(preview.locator('body')).toContainText('Preview not found or stopped');
  await preview.close();
}

async function review(browser, name, options) {
  const main = await browser.newPage({...options, colorScheme: 'dark', serviceWorkers: 'block'});
  const context = main.context();
  const errors = [];
  context.on('page', page => page.on('pageerror', err => errors.push(err.message)));
  main.on('pageerror', err => errors.push(err.message));
  main.setDefaultTimeout(7500);
  context.setDefaultTimeout(7500);
  try {
    await main.goto(process.env.DXH_TEST_LINK);
    await expect(main.locator('#sessTitle')).toHaveText('Preview chat');
    const chip = main.locator(`.prose .preview-chip[data-preview-port="${port}"][data-preview-path="/app"]`);
    await expect(chip).toHaveText(`🌐 Preview :${port}`);
    const dashboard = main.locator('.prose').getByRole('link', {name: 'View dashboard'});
    await expect(dashboard).toHaveAttribute('href', `http://[::1]:${port}/dashboard?q=a&mode=dev`);
    const dashboardChip = main.locator('.prose [data-preview-path^="/dashboard"]');
    await expect(dashboardChip).toHaveAttribute('data-preview-path', '/dashboard?q=a&mode=dev');
    await expect(main.locator('.prose .file-link')).toHaveAttribute('data-fpath', '/tmp/README.md');
    await main.locator('.tool-group summary').click();
    await expect(main.locator('.tool-list [data-preview-path="/logs"]')).toBeVisible();
    await main.locator('.tool-group summary').click();

    const first = await openPreview(main, () => chip.click(), '/app');
    await expect(main.locator('#previewHeaderDot')).toBeVisible();
    await shot(main, name + '-chip');
    await main.click('#btnHeaderActions');
    await expect(main.locator('#previewCount')).toHaveText('1');
    await main.keyboard.press('Escape');

    await send(main, '/preview');
    const sheet = main.locator('#previewDialog');
    const active = sheet.locator('#previewActive .preview-row');
    const listener = sheet.locator('#previewListening .preview-row').filter({
      has: main.locator('.preview-port', {hasText: new RegExp(`^:${port}$`)}),
    });
    await expect(sheet).toBeVisible();
    await expect(active).toContainText(`:${port}`);
    await expect(active).toContainText('Relay');
    await expect(listener).toContainText('Active');
    await shot(main, name + '-sheet');
    if (name === 'desktop') {
      for (const width of widths) {
        await main.setViewportSize({width, height: options.viewport.height});
        await assertNoOverflow(main, width);
      }
      await main.setViewportSize(options.viewport);
    } else {
      await assertNoOverflow(main, options.viewport.width);
    }

    const fresh = await openPreview(main, () => active.locator('[data-preview-open]').click(), '/app');
    assert.equal(new URL(fresh.url()).origin, new URL(first.url()).origin);
    await active.getByRole('button', {name: `Stop preview :${port}`}).click();
    await expect(active).toHaveCount(0);
    await expect(listener.getByRole('button', {name: `Preview localhost :${port}`})).toBeVisible();
    await expect(main.locator('#previewHeaderDot')).toBeHidden();
    await assertStopped(first);
    await assertStopped(fresh);
    await sheet.getByRole('button', {name: 'Close preview sheet'}).click();

    const failure = context.waitForEvent('page');
    await send(main, '/preview 1');
    const failed = await failure;
    await expect(main.locator('#toast')).toHaveText('Nothing is listening on localhost:1');
    if (!failed.isClosed()) await failed.waitForEvent('close');
    assert.deepEqual(context.pages(), [main]);

    // Block the synchronous window.open and exercise a user-activated fallback link.
    await main.evaluate(() => { window.open = () => null; });
    await send(main, `/preview http://localhost:${port}/dashboard?q=a&mode=dev`);
    const ready = sheet.getByRole('link', {name: `Open Preview :${port} ↗`});
    await expect(ready).toBeVisible();
    assert.deepEqual(context.pages(), [main]);
    const fallback = await openPreview(main, () => ready.click(), '/dashboard?q=a&mode=dev');
    await expect(ready).toBeHidden();
    await sheet.getByRole('button', {name: 'Close preview sheet'}).click();
    await send(main, `/preview close ${port}`);
    await expect(main.locator('#previewHeaderDot')).toBeHidden();
    await assertStopped(fallback);

    console.log(`${name}: chips, API and HMR, cookie isolation, responsive sheet, Stop, errors and popup fallback passed`);
    assert.deepEqual(errors, []);
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({executablePath: process.env.DXH_HQ_BROWSER_PATH || process.env.PLAYWRIGHT_EXECUTABLE_PATH});
  try {
    await review(browser, 'desktop', {viewport: {width: 1280, height: 800}});
    await review(browser, 'phone', {viewport: {width: 390, height: 844}, isMobile: true, hasTouch: true});
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
