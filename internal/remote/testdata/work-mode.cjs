// End-to-end Playwright Chromium verification for DXH Work mode against a real `dxh work` backend.
const assert = require('assert');
const path = require('path');
const { chromium } = require('playwright');

const link = process.env.DXH_TEST_LINK;
const shotDir = process.env.DXH_WORK_SHOT_DIR || '/tmp/dxh-work-review';
assert.ok(link, 'DXH_TEST_LINK is required');

async function checkNoOverflow(page, label) {
  const res = await page.evaluate(() => ({
    docW: document.documentElement.scrollWidth,
    winW: window.innerWidth,
  }));
  assert.ok(res.docW <= res.winW + 1, `${label}: horizontal overflow ${res.docW} > ${res.winW}`);
}

(async () => {
  const browser = await chromium.launch();
  try {
    // 1. Desktop flow (1280x800)
    const dCtx = await browser.newContext({ viewport: { width: 1280, height: 800 }, deviceScaleFactor: 2, serviceWorkers: 'block', colorScheme: 'dark' });
    const page = await dCtx.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));

    await page.goto(link);
    await page.waitForFunction(() => document.documentElement.dataset.workMode === '1', { timeout: 15000 });
    assert.strictEqual(await page.title(), 'Acme Work');

    // Open left sidebar drawer and verify Hybrid Projects + Recent layout + Tools icon.
    await page.waitForSelector('#drawer.open');
    await page.waitForTimeout(320);

    assert.strictEqual(await page.locator('#catalogDrawerTitle').textContent(), 'Acme Work');
    assert.ok(await page.locator('#btnWorkQuickTask').isVisible(), '1-tap New task button visible');
    assert.ok(await page.locator('#workProjectsBar').isVisible(), 'Projects header visible');
    // Default inbox (General) appears as Recent section, NOT a duplicate folder under Projects.
    assert.ok(await page.locator('.folder-row-name', { hasText: 'Q2-Ops' }).isVisible(), 'Named project Q2-Ops visible');
    assert.strictEqual(await page.locator('.folder-row-name', { hasText: 'General' }).count(), 0, 'General inbox should live under Recent, not Projects');
    assert.ok(await page.locator('.work-recent-head', { hasText: 'Recent' }).isVisible(), 'Recent section visible');

    // Bottom bar has Files, Tools, Schedules, Notes, Theme; coding controls hidden.
    assert.ok(!(await page.locator('#btnDrawerScan').isVisible()), 'Scan hidden in Work Mode');
    assert.ok(!(await page.locator('#btnDrawerUsage').isVisible()), 'Usage hidden in Work Mode');
    assert.ok(await page.locator('#btnDrawerFiles').isVisible(), 'Files button visible');
    assert.ok(await page.locator('#btnDrawerTools').isVisible(), 'Tools button visible');
    assert.ok(await page.locator('#btnDrawerSchedules').isVisible(), 'Schedules button visible');

    // 1-tap New session creates a quick session immediately under Recent (zero modal friction).
    assert.ok((await page.locator('#btnWorkQuickTask').textContent()).includes('New session'));
    await page.click('#btnWorkQuickTask');
    await page.locator('#sessFolderName', { hasText: 'Quick session' }).waitFor({ timeout: 10000 });
    // Inherited upper-right panel shows Topics | Notes | Schedules right rail on desktop!
    assert.ok(await page.locator('#hqRail').isVisible(), 'Upper-right Topics/Notes/Schedules rail visible in Work Mode');
    assert.strictEqual(await page.locator('#hqTab').textContent(), 'Topics');
    assert.strictEqual(await page.locator('#hqCronTab').textContent(), 'Cron');
    await page.fill('#promptInput', 'Quick note check');
    await page.click('#btnSend');
    await page.locator('.prose', { hasText: 'Quick check complete.' }).waitFor({ timeout: 15000 });
    // Auto-titled from first user prompt!
    await page.locator('#sessTitle', { hasText: 'Quick note check' }).waitFor({ timeout: 10000 });

    // Tools are built in: compact list with icons, click in for details, and closing keeps the composer draft.
    await page.fill('#promptInput', 'Draft line 1');
    await page.click('#btnHeaderTools');
    await page.waitForSelector('#workToolsDialog');
    assert.ok(await page.locator('#workToolsBody .work-tool-row .work-tool-name', { hasText: 'Markfile' }).isVisible(), 'Markfile in Skills list');
    assert.ok(await page.locator('#workToolsBody .work-tool-row .work-tool-name', { hasText: 'weekly-report' }).isVisible(), 'weekly-report in Skills list');
    assert.ok(await page.locator('#workToolsBody .work-tool-row .work-tool-icon svg').first().isVisible(), 'Skill row renders an icon');
    assert.strictEqual(await page.locator('#workToolsBody .work-detail-desc').count(), 0, 'Compact list hides descriptions');
    await page.screenshot({ path: path.join(shotDir, 'desktop-tools.png') });
    await page.locator('#workToolsBody .work-tool-row', { hasText: 'Markfile' }).click();
    await page.locator('#workToolsBody .work-detail-desc').waitFor();
    assert.ok((await page.locator('#workToolsBody').textContent()).includes('search'));
    await page.screenshot({ path: path.join(shotDir, 'desktop-tool-detail.png') });
    assert.strictEqual(await page.locator('#workToolsBody', { hasText: 'Use in this chat' }).count(), 0, 'No per-chat enable button');
    assert.strictEqual(await page.locator('#workToolsBody [data-tool-new]').count(), 0, 'No New session button on tool/skill details');
    await page.click('#btnWorkAdminBack');
    await page.locator('#workToolsBody .work-tool-row', { hasText: 'weekly-report' }).click();
    await page.locator('#workToolsBody .work-detail-desc', { hasText: 'weekly briefs' }).waitFor();
    await page.click('#btnWorkAdminBack');
    await page.click('#btnCloseWorkTools');
    assert.strictEqual(await page.locator('#promptInput').inputValue(), 'Draft line 1');
    await page.fill('#promptInput', '');

    // Open drawer, create a named project Finance-2026, and verify Hybrid layout.
    await page.waitForSelector('#drawer.open');
    await page.waitForTimeout(250);
    assert.ok(await page.locator('.work-recent-sec .sess-item', { hasText: 'Quick note check' }).isVisible(), 'Quick task appears flat under Recent');

    await page.click('#btnWorkNewProj');
    await page.fill('#workNewProjInput', 'Finance 2026');
    await page.click('#btnWorkNewProjSave');
    await page.locator('.folder-row-name', { hasText: 'Finance-2026' }).waitFor({ timeout: 10000 });
    await page.waitForTimeout(250);
    await page.screenshot({ path: path.join(shotDir, 'desktop-drawer.png') });

    // Start a project session in Finance-2026 directly from its project row in the drawer.
    await page.locator('#sessList section', { hasText: 'Finance-2026' }).locator('.folder-new').click();
    await page.waitForSelector('#newSheet.open');
    assert.strictEqual(await page.locator('#newSheetTitle').textContent(), 'New Session');
    assert.ok(!(await page.locator('#newHarnessField').isVisible()), 'Harness picker hidden in Work Mode');
    assert.ok(!(await page.locator('#newFolderCustom').isVisible()), 'Raw path input hidden in Work Mode');

    // Verify clean project names in dropdown (no raw filesystem slashes).
    const optLabels = await page.locator('#newFolderSelect option').allTextContents();
    assert.ok(optLabels.some(t => t.includes('Quick sessions (Recent)')), 'Quick sessions label in picker: ' + optLabels.join(', '));
    assert.ok(optLabels.some(t => t.includes('Finance-2026')), 'Finance-2026 in project picker: ' + optLabels.join(', '));
    assert.ok(optLabels.every(t => !t.includes('/')), 'No raw filesystem paths in project picker: ' + optLabels.join(', '));

    await page.fill('#newName', 'Acme Renewal Brief');
    await page.fill('#newPrompt', 'Use Markfile to find Acme and write acme-report.md');
    await page.click('#btnCreateNew');

    // Wait for built-in agent loop to finish streaming and generating acme-report.md.
    await page.locator('.prose', { hasText: 'REC-42' }).waitFor({ timeout: 20000 });
    await page.waitForTimeout(250);

    // Assistant label says "Assistant", placeholder says "Message Assistant...", harness pill hidden.
    const whoText = await page.locator('.msg-head .who.work').first().textContent();
    assert.strictEqual(whoText, 'Assistant', 'Assistant sender label must say Assistant, got: ' + whoText);
    assert.strictEqual(await page.locator('#promptInput').getAttribute('placeholder'), 'Message Assistant or /command…');
    assert.ok(!(await page.locator('#sessHarness').isVisible()), 'Header harness label hidden');
    assert.strictEqual(await page.locator('#sessFolderName').textContent(), 'Finance-2026');

    // Check coding-only items are hidden in header ⋮ menu.
    await page.click('#btnHeaderActions');
    await page.waitForSelector('#headerActions[open]');
    assert.ok(!(await page.locator('#btnDiffTop').isVisible()), 'Git diff hidden');
    assert.ok(!(await page.locator('#btnPreviewTop').isVisible()), 'Preview localhost hidden');
    assert.strictEqual(await page.locator('#lblNewTop').textContent(), 'New session');
    await page.keyboard.press('Escape');

    await page.screenshot({ path: path.join(shotDir, 'desktop-chat.png') });

    // The model is chosen by the message box; the header does not repeat it.
    const modelBtn = page.locator('#btnModel');
    assert.strictEqual((await modelBtn.textContent()).trim(), 'DeepSeek V4.1 Flash');
    assert.ok(!(await page.locator('#sessSub .sub-model').isVisible()), 'model said once');
    assert.ok(await page.locator('#modelName').evaluate(n => n.scrollWidth <= n.clientWidth), 'the full model name fits');
    await page.fill('#promptInput', 'Half-written');
    await page.waitForFunction(() => getComputedStyle(document.getElementById('toast')).opacity === '0');
    await modelBtn.click();
    const rows = page.locator('#modelMenu [role=menuitemradio]');
    assert.deepStrictEqual((await rows.allTextContents()).map(s => s.trim()), ['DeepSeek V4.1 Flash', 'GLM 5.4', 'Kimi K3.1 Pro', 'DeepSeek V4.1 Flash (Fast) local', 'Qwen 3.6 35B local']);
    await page.screenshot({ path: path.join(shotDir, 'desktop-models.png') });
    await page.keyboard.press('Escape');
    assert.ok(!(await page.locator('#modelMenu').isVisible()), 'Escape closes the list');
    assert.deepStrictEqual(await rows.locator('.model-mark').evaluateAll(marks => marks.map(m => m.classList[1])), ['deepseek', 'glm', 'kimi', 'deepseek', 'qwen']);
    await modelBtn.press('Enter');
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('Enter');
    await page.locator('#modelName', { hasText: 'DeepSeek V4.1 Flash (Fast) local' }).waitFor();
    assert.strictEqual(await page.locator('#promptInput').inputValue(), 'Half-written');
    await page.click('#btnModel');
    await page.click('#timeline', { position: { x: 5, y: 5 } });
    assert.ok(!(await page.locator('#modelMenu').isVisible()), 'a click elsewhere closes the list');
    await page.reload();
    await page.locator('#modelName', { hasText: 'DeepSeek V4.1 Flash (Fast) local' }).waitFor();
    await page.fill('#promptInput', '');

    // Open generated file via header Files button.
    await page.click('#btnHeaderFiles');
    await page.waitForSelector('#fileSheet.open');
    await page.locator('#fileRows', { hasText: 'acme-report.md' }).waitFor({ timeout: 10000 });
    await page.locator('#fileRows button, #fileViewerBody button', { hasText: 'acme-report.md' }).first().click();
    await page.locator('#fileViewerBody', { hasText: 'Acme Q2 Summary' }).waitFor({ timeout: 10000 });
    await page.screenshot({ path: path.join(shotDir, 'desktop-files.png') });
    await page.click('#btnCloseFile');
    await page.waitForTimeout(200);

    // Turn 2: confirm-gated markfile delete -> mandatory confirmation card (NO "Always allow" button!) -> Allow once.
    await page.fill('#promptInput', 'Please delete REC-42 from Markfile');
    await page.click('#btnSend');
    await page.locator('#inputCard .input-card-title', { hasText: 'Allow Markfile action?' }).waitFor({ timeout: 15000 });
    assert.ok((await page.locator('#inputCard .input-card-details').textContent()).includes('markfile delete REC-42'));
    assert.strictEqual(await page.locator('#inputCard button', { hasText: 'Always allow' }).count(), 0, 'Mandatory admin confirmation must not offer Always allow');
    await page.screenshot({ path: path.join(shotDir, 'desktop-approval.png') });
    await page.locator('#inputCard button', { hasText: 'Allow once' }).click();
    await page.locator('.prose', { hasText: 'was deleted after your confirmation' }).waitFor({ timeout: 15000 });

    await checkNoOverflow(page, 'desktop-1280');
    await page.setViewportSize({ width: 768, height: 900 });
    await page.waitForTimeout(150);
    await checkNoOverflow(page, 'tablet-768');

    // 2. Phone flow (390x844 + 320px overflow check)
    const pCtx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, hasTouch: true, serviceWorkers: 'block', colorScheme: 'dark' });
    const phone = await pCtx.newPage();
    phone.on('pageerror', e => errors.push('phone: ' + e.message));

    await phone.goto(link);
    await phone.waitForFunction(() => document.documentElement.dataset.workMode === '1', { timeout: 15000 });
    await phone.click('#btnDrawer');
    await phone.waitForSelector('#drawer.open');
    await phone.waitForTimeout(320);
    assert.ok(await phone.locator('#btnWorkQuickTask').isVisible());
    assert.ok(await phone.locator('#btnDrawerTools').isVisible());
    assert.ok(await phone.locator('.work-recent-sec .sess-item', { hasText: 'Quick note check' }).isVisible());
    assert.ok(await phone.locator('.sess-item .pill:visible').count() === 0, 'No harness pills on task rows in Work Mode');
    await checkNoOverflow(phone, 'phone-390-drawer');
    await phone.screenshot({ path: path.join(shotDir, 'phone-drawer.png') });

    await phone.setViewportSize({ width: 320, height: 640 });
    await phone.waitForTimeout(150);
    await checkNoOverflow(phone, 'phone-320-drawer');
    await phone.setViewportSize({ width: 390, height: 844 });
    await phone.waitForTimeout(150);

    // Open Acme Renewal Brief from Finance-2026 on phone and check chat view.
    const finRow = phone.locator('.folder-row', { hasText: 'Finance-2026' });
    if ((await finRow.getAttribute('aria-expanded')) !== 'true') {
      await finRow.click();
    }
    await phone.locator('.sess-item', { hasText: 'Acme Renewal Brief' }).click();
    await phone.locator('.prose', { hasText: 'was deleted after your confirmation' }).waitFor({ timeout: 15000 });
    await phone.waitForTimeout(350);
    assert.ok(await phone.locator('#hqStrip').isVisible(), 'Upper-right Topics corner pill visible on phone in Work Mode');
    await phone.locator('#hqAgents:not(.live) #hqMark:empty').waitFor({ state: 'attached' });
    assert.strictEqual(await phone.locator('#hqCount').textContent(), 'topics');
    await checkNoOverflow(phone, 'phone-390-chat');
    await phone.screenshot({ path: path.join(shotDir, 'phone-chat.png') });
    await phone.locator('#btnModel').tap();
    await phone.locator('#modelMenu').waitFor();
    await checkNoOverflow(phone, 'phone-390-models');
    await phone.screenshot({ path: path.join(shotDir, 'phone-models.png') });
    await phone.locator('#modelMenu [data-model="company-reasoner"]').tap();
    await phone.locator('#modelName', { hasText: 'GLM 5.4' }).waitFor();
    assert.ok(!(await phone.locator('#toast').textContent()).includes('Model'), 'no message for what the button shows');
    await phone.screenshot({ path: path.join(shotDir, 'phone-chat.png') });
    await phone.setViewportSize({ width: 320, height: 640 });
    await checkNoOverflow(phone, 'phone-320-models');
    await phone.screenshot({ path: path.join(shotDir, 'phone-320.png') });
    await phone.fill('#promptInput', '#');
    assert.strictEqual(await phone.locator('#filePicker').isVisible(), false, '#session picker must stay hidden in Work Mode');
    await phone.fill('#promptInput', '');

    assert.strictEqual(errors.length, 0, 'Unexpected page errors: ' + errors.join('; '));
    console.log('DXH Work browser E2E passed! Screenshots saved to ' + shotDir);
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
