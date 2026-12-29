  // DXH Work mode: Hybrid Projects + Recent sidebar and on-demand Tools & Skills dialog.
  const WORK_HIDDEN_COMMANDS = new Set([
    'sub', 'diff', 'preview', 'review', 'usage', 'scan', 'update', 'reload', 'agents', 'compact', 'clear', 'restore',
  ]);

  function isWorkMode() {
    return !!(state.workMode && state.workMode.enabled);
  }

  function workDefaultProject() {
    if (!isWorkMode()) return '';
    return projectRootForCwd(state.workMode.default_project || '');
  }

  function senderDisplayName(h) {
    if (h === 'work' || isWorkMode()) return 'Assistant';
    return h || 'assistant';
  }

  function workTypeLabel(t) {
    if (t === 'cli') return 'CLI';
    if (t === 'http') return 'API';
    if (t === 'skill') return 'Guide';
    return 'Skill';
  }

  function applyWorkMode(wm) {
    const prev = isWorkMode();
    state.workMode = (wm && wm.enabled) ? wm : null;
    const on = isWorkMode();
    if (on) {
      document.documentElement.dataset.workMode = '1';
      state.newHarness = 'work';
    } else {
      delete document.documentElement.dataset.workMode;
      if (state.newHarness === 'work') state.newHarness = 'agy';
      // Remove any injected 'work' harness option when switching back to a coding host.
      const cronH = $('cronHarness');
      if (cronH) {
        for (const opt of Array.from(cronH.options)) {
          if (opt.value === 'work') opt.remove();
        }
      }
      const dlg = $('workToolsDialog');
      if (dlg?.open) dlg.close();
      resetWorkAdminEditor();
      if ($('workToolsBody')) $('workToolsBody').innerHTML = '';
      if ($('workToolsAdmin')) $('workToolsAdmin').innerHTML = '';
    }

    const title = on ? (state.workMode.title || 'DXH Work') : 'Sessions';
    if ($('catalogDrawerTitle')) $('catalogDrawerTitle').textContent = title;
    if ($('sessFilter')) $('sessFilter').placeholder = on ? 'Search projects & sessions' : 'Search sessions';
    if ($('lblNewTop')) $('lblNewTop').textContent = 'New session';
    if ($('btnNewOnHost')) $('btnNewOnHost').textContent = '+ New session';
    if ($('newSheetTitle')) $('newSheetTitle').textContent = 'New Session';
    if ($('newFolderLabel')) $('newFolderLabel').textContent = on ? 'Project' : 'Project folder';
    if ($('cronCwdLabel')) $('cronCwdLabel').textContent = on ? 'Project' : 'Working directory';
    if ($('hqTab')) $('hqTab').textContent = 'Topics';
    if ($('hqCronTab')) $('hqCronTab').textContent = on ? 'Schedules' : 'Cron';
    if ($('hqHistoryHeading')) $('hqHistoryHeading').textContent = 'Topics & history';
    if ($('btnHeaderFiles')) $('btnHeaderFiles').hidden = !on;
    if ($('btnHeaderTools')) $('btnHeaderTools').hidden = !on;
    if ($('workQuickWrap')) $('workQuickWrap').hidden = !on;
    if ($('workProjectsBar')) $('workProjectsBar').hidden = !on;
    if (!on && $('workNewProjForm')) $('workNewProjForm').hidden = true;
    const needsAuth = on && Array.isArray(state.workMode.integrations) &&
      state.workMode.integrations.some(ig => ig.ready && ig.auth_supported && !ig.connected);
    $('btnHeaderTools')?.classList.toggle('needs-auth', needsAuth);
    $('btnDrawerTools')?.classList.toggle('needs-auth', needsAuth);
    document.title = on ? (state.workMode.title || 'DXH Work') : 'DXH remote';

    if (prev !== on) {
      state.renderedSessionsSig = '';
      state.renderedDrawerMode = '';
      state.renderedSignature = '';
      const helpList = $('helpCmdList');
      if (helpList) delete helpList.dataset.built;
    }
    if ($('workToolsDialog')?.open && workAdminState.mode !== 'edit') {
      renderWorkToolsDialog();
    }
  }

  let workToolsTab = 'all';
  let workToolsQuery = '';

  const workAdminState = {
    mode: 'list', // 'list' | 'edit'
    editingName: '', // non-empty when editing an existing integration
    type: 'cli',
    saving: false,
    error: '',
    output: '',
    banner: null, // { ok: boolean, text: string, output?: string }
  };

  function isWorkAdmin() {
    return !!(isWorkMode() && state.workMode && state.workMode.is_admin);
  }

  function workAdminRecordMap() {
    const map = new Map();
    const recs = Array.isArray(state.workMode?.admin_integrations) ? state.workMode.admin_integrations : [];
    for (const r of recs) {
      if (r && r.config && r.config.name) {
        map.set(String(r.config.name).toLowerCase(), r);
      }
    }
    return map;
  }

  function resetWorkAdminEditor() {
    workAdminState.mode = 'list';
    workAdminState.editingName = '';
    workAdminState.type = 'cli';
    workAdminState.saving = false;
    workAdminState.error = '';
    workAdminState.output = '';
    $('workToolsDialog')?.classList.remove('admin-editing');
  }

  function parseListInput(raw) {
    return String(raw || '')
      .split(/[\n,]+/)
      .map(s => s.trim())
      .filter(Boolean);
  }

  function openWorkAdminEditor(existingName = '') {
    if (!isWorkAdmin()) return;
    const rec = existingName ? workAdminRecordMap().get(String(existingName).toLowerCase()) : null;
    const cfg = rec?.config || null;
    workAdminState.mode = 'edit';
    workAdminState.editingName = cfg ? cfg.name : '';
    workAdminState.type = cfg?.type || 'cli';
    workAdminState.saving = false;
    workAdminState.error = '';
    workAdminState.output = '';
    workAdminState.banner = null;
    renderWorkAdminEditor(cfg);
  }

  function renderWorkAdminEditor(initialCfg) {
    const dlg = $('workToolsDialog');
    const titleEl = $('workToolsTitle');
    const subEl = $('workToolsSub');
    const backBtn = $('btnWorkAdminBack');
    const addBtn = $('btnWorkAdminAdd');
    const barEl = $('workToolsBar');
    const bodyEl = $('workToolsBody');
    const wrapEl = $('workToolsAdmin');
    if (!wrapEl) return;

    dlg?.classList.add('admin-editing');
    if (backBtn) backBtn.hidden = false;
    if (addBtn) addBtn.hidden = true;
    if (barEl) barEl.hidden = true;
    if (bodyEl) bodyEl.hidden = true;
    wrapEl.hidden = false;

    const editing = !!workAdminState.editingName;
    const cfg = initialCfg || {};
    const type = workAdminState.type || cfg.type || 'cli';
    if (titleEl) titleEl.textContent = editing ? `Edit ${cfg.label || cfg.name || workAdminState.editingName}` : 'Add tool or skill';
    if (subEl) subEl.textContent = 'Published live to every user on this Work server';

    const da = cfg.device_auth || null;
    const hasDeviceAuth = !!da;
    const endpointsJSON = Array.isArray(cfg.endpoints) && cfg.endpoints.length
      ? JSON.stringify(cfg.endpoints, null, 2)
      : '[\n  {\n    "name": "list",\n    "method": "GET",\n    "path": "/items",\n    "description": "List items"\n  }\n]';

    wrapEl.innerHTML = `<form id="workAdminForm" class="work-admin-form" novalidate>` +
      `<div class="work-admin-field">` +
        `<label>Type</label>` +
        `<div class="work-tools-tabs" role="group" aria-label="Tool type">` +
          `<button type="button" class="work-tools-tab" data-admin-type="cli" aria-pressed="${type === 'cli'}">CLI tool</button>` +
          `<button type="button" class="work-tools-tab" data-admin-type="http" aria-pressed="${type === 'http'}">HTTP API</button>` +
          `<button type="button" class="work-tools-tab" data-admin-type="skill" aria-pressed="${type === 'skill'}">Skill</button>` +
        `</div>` +
      `</div>` +
      `<div class="work-admin-row">` +
        `<div class="work-admin-field">` +
          `<label for="waName">ID</label>` +
          `<input id="waName" type="text" placeholder="e.g. acme" value="${esc(cfg.name || workAdminState.editingName || '')}" ${editing ? 'readonly' : ''} autocomplete="off" spellcheck="false" required>` +
        `</div>` +
        `<div class="work-admin-field">` +
          `<label for="waLabel">Display name</label>` +
          `<input id="waLabel" type="text" placeholder="e.g. Acme" value="${esc(cfg.label || '')}" autocomplete="off">` +
        `</div>` +
      `</div>` +
      `<div class="work-admin-field">` +
        `<label for="waDesc">Description</label>` +
        `<input id="waDesc" type="text" placeholder="What this tool lets teammates do" value="${esc(cfg.description || '')}">` +
      `</div>` +
      `<div id="waCliFields" ${type !== 'cli' ? 'hidden' : ''}>` +
        `<div class="work-admin-form">` +
          `<div class="work-admin-row">` +
            `<div class="work-admin-field">` +
              `<label for="waCommand">Executable command</label>` +
              `<input id="waCommand" type="text" placeholder="e.g. acme" value="${esc(cfg.command || '')}" autocomplete="off" spellcheck="false">` +
            `</div>` +
            `<div class="work-admin-field">` +
              `<label for="waSkillCli">Skill path (optional)</label>` +
              `<input id="waSkillCli" type="text" placeholder="Auto-detects $DXH_WORK_SKILL_DIR/&lt;id&gt;/SKILL.md" value="${esc(cfg.skill || '')}" autocomplete="off" spellcheck="false">` +
            `</div>` +
          `</div>` +
          `<div class="work-admin-field">` +
            `<label for="waReadOnly">Read-only subcommands (safe in VSH exec, optional)</label>` +
            `<input id="waReadOnly" type="text" placeholder="e.g. folders, tags, list, read" value="${esc((cfg.read_only_subcommands || []).join(', '))}" autocomplete="off" spellcheck="false">` +
          `</div>` +
          `<div class="work-admin-field">` +
            `<label for="waAllow">Allowed subcommands (comma or newline separated)</label>` +
            `<input id="waAllow" type="text" placeholder="e.g. search, get, list" value="${esc((cfg.allow_subcommands || []).join(', '))}" autocomplete="off" spellcheck="false">` +
          `</div>` +
          `<div class="work-admin-field">` +
            `<label for="waConfirm">Require approval subcommands (optional)</label>` +
            `<input id="waConfirm" type="text" placeholder="e.g. create, update, delete" value="${esc((cfg.confirm_subcommands || []).join(', '))}" autocomplete="off" spellcheck="false">` +
          `</div>` +
          `<label class="work-admin-check">` +
            `<input id="waPerUser" type="checkbox" ${cfg.per_user_config ? 'checked' : ''}>` +
            `<span>Each user signs in with their own isolated account &amp; config dir</span>` +
          `</label>` +
          `<details class="work-admin-section" id="waDeviceAuthDetails" ${hasDeviceAuth ? 'open' : ''}>` +
            `<summary>Browser device sign-in &amp; advanced options</summary>` +
            `<div class="work-admin-field">` +
              `<label for="waDaServer">Device auth server URL (https://…)</label>` +
              `<input id="waDaServer" type="url" placeholder="https://service.example.com" value="${esc(da?.server_url || '')}" autocomplete="off" spellcheck="false">` +
            `</div>` +
            `<div class="work-admin-row">` +
              `<div class="work-admin-field">` +
                `<label for="waDaStart">Start path</label>` +
                `<input id="waDaStart" type="text" placeholder="/api/v1/auth/cli/start" value="${esc(da?.start_path || '')}" autocomplete="off" spellcheck="false">` +
              `</div>` +
              `<div class="work-admin-field">` +
                `<label for="waDaToken">Token path</label>` +
                `<input id="waDaToken" type="text" placeholder="/api/v1/auth/cli/token" value="${esc(da?.token_path || '')}" autocomplete="off" spellcheck="false">` +
              `</div>` +
            `</div>` +
            `<div class="work-admin-row">` +
              `<div class="work-admin-field">` +
                `<label for="waDaVerify">Approve URL path (must include {code})</label>` +
                `<input id="waDaVerify" type="text" placeholder="/?cli={code}" value="${esc(da?.verify_path || '')}" autocomplete="off" spellcheck="false">` +
              `</div>` +
              `<div class="work-admin-field">` +
                `<label for="waDaRelPath">Config file path</label>` +
                `<input id="waDaRelPath" type="text" placeholder="&lt;id&gt;/config.json" value="${esc(da?.config_rel_path || '')}" autocomplete="off" spellcheck="false">` +
              `</div>` +
            `</div>` +
            `<div class="work-admin-row">` +
              `<div class="work-admin-field">` +
                `<label for="waDaLogout">Logout subcommand (optional)</label>` +
                `<input id="waDaLogout" type="text" placeholder="logout" value="${esc(da?.logout_command || '')}" autocomplete="off" spellcheck="false">` +
              `</div>` +
              `<div class="work-admin-field">` +
                `<label for="waEnvPass">Env passthrough (non-secret)</label>` +
                `<input id="waEnvPass" type="text" placeholder="e.g. ACME_REGION" value="${esc((cfg.env_passthrough || []).join(', '))}" autocomplete="off" spellcheck="false">` +
              `</div>` +
            `</div>` +
          `</details>` +
        `</div>` +
      `</div>` +
      `<div id="waHttpFields" ${type !== 'http' ? 'hidden' : ''}>` +
        `<div class="work-admin-form">` +
          `<div class="work-admin-field">` +
            `<label for="waBaseUrl">Base URL</label>` +
            `<input id="waBaseUrl" type="url" placeholder="https://api.example.com" value="${esc(cfg.base_url || '')}" autocomplete="off" spellcheck="false">` +
          `</div>` +
          `<div class="work-admin-row">` +
            `<div class="work-admin-field">` +
              `<label for="waAuthHeader">Auth header (optional)</label>` +
              `<input id="waAuthHeader" type="text" placeholder="Authorization" value="${esc(cfg.auth_header || '')}" autocomplete="off" spellcheck="false">` +
            `</div>` +
            `<div class="work-admin-field">` +
              `<label for="waAuthEnv">Server env var for token (optional)</label>` +
              `<input id="waAuthEnv" type="text" placeholder="ACME_API_TOKEN" value="${esc(cfg.auth_env || '')}" autocomplete="off" spellcheck="false">` +
            `</div>` +
          `</div>` +
          `<div class="work-admin-field">` +
            `<label for="waEndpoints">Endpoints (JSON array)</label>` +
            `<textarea id="waEndpoints" rows="6" spellcheck="false">${esc(endpointsJSON)}</textarea>` +
          `</div>` +
        `</div>` +
      `</div>` +
      `<div id="waSkillFields" ${type !== 'skill' ? 'hidden' : ''}>` +
        `<div class="work-admin-field">` +
          `<label for="waSkillOnly">Skill path (SKILL.md or folder)</label>` +
          `<input id="waSkillOnly" type="text" placeholder="my-skill/SKILL.md" value="${esc(cfg.skill || '')}" autocomplete="off" spellcheck="false">` +
        `</div>` +
      `</div>` +
      `<div class="work-admin-field" id="waScriptWrap" ${type === 'http' ? 'hidden' : ''}>` +
        `<label for="waScript">One-time setup script (optional, bash)</label>` +
        `<textarea id="waScript" rows="4" placeholder="curl -fsSL https://example.com/install.sh | sh" spellcheck="false"></textarea>` +
        `<div class="work-admin-hint">Runs once on the Work host with a clean env (no LLM or server secrets). Install binaries to <code>$DXH_WORK_BIN_DIR</code> and skills to <code>$DXH_WORK_SKILL_DIR</code>. Nothing publishes if the script fails.</div>` +
      `</div>` +
      `<div id="waFeedback" class="work-admin-feedback" hidden></div>` +
      `<div class="work-admin-actions">` +
        `<button type="button" class="opt-btn" id="btnWorkAdminCancel">Cancel</button>` +
        `<button type="submit" class="opt-btn primary" id="btnWorkAdminSave">${editing ? 'Save changes' : 'Install & publish'}</button>` +
      `</div>` +
    `</form>`;

    const updateTypeVisibility = nextType => {
      workAdminState.type = nextType;
      wrapEl.querySelectorAll('[data-admin-type]').forEach(b => {
        b.setAttribute('aria-pressed', String(b.dataset.adminType === nextType));
      });
      if ($('waCliFields')) $('waCliFields').hidden = nextType !== 'cli';
      if ($('waHttpFields')) $('waHttpFields').hidden = nextType !== 'http';
      if ($('waSkillFields')) $('waSkillFields').hidden = nextType !== 'skill';
      if ($('waScriptWrap')) $('waScriptWrap').hidden = nextType === 'http';
    };
    wrapEl.querySelectorAll('[data-admin-type]').forEach(b => {
      b.onclick = () => updateTypeVisibility(b.dataset.adminType || 'cli');
    });
    $('btnWorkAdminCancel')?.addEventListener('click', () => {
      resetWorkAdminEditor();
      renderWorkToolsDialog();
    });
    $('workAdminForm')?.addEventListener('submit', submitWorkAdminForm);
    renderWorkAdminFeedback();
    if (!editing) $('waName')?.focus();
  }

  function renderWorkAdminFeedback() {
    const box = $('waFeedback');
    const saveBtn = $('btnWorkAdminSave');
    if (saveBtn) {
      saveBtn.disabled = workAdminState.saving;
      if (workAdminState.saving) {
        saveBtn.textContent = 'Running setup…';
      } else {
        saveBtn.textContent = workAdminState.editingName ? 'Save changes' : 'Install & publish';
      }
    }
    if (!box) return;
    if (workAdminState.saving) {
      box.hidden = false;
      box.className = 'work-admin-feedback';
      box.innerHTML = '<div>Running setup and verifying on server…</div>';
      return;
    }
    if (workAdminState.error) {
      box.hidden = false;
      box.className = 'work-admin-feedback error';
      box.innerHTML = `<div>${esc(workAdminState.error)}</div>` +
        (workAdminState.output ? `<pre class="work-admin-output">${esc(workAdminState.output)}</pre>` : '');
      return;
    }
    box.hidden = true;
    box.innerHTML = '';
  }

  function submitWorkAdminForm(ev) {
    ev.preventDefault();
    if (workAdminState.saving) return;
    if (!state.connected || !state.hostOnline) {
      workAdminState.error = 'Server offline — cannot save tool right now.';
      renderWorkAdminFeedback();
      return;
    }
    const type = workAdminState.type || 'cli';
    const name = ($('waName')?.value || '').trim().toLowerCase();
    const label = ($('waLabel')?.value || '').trim();
    const description = ($('waDesc')?.value || '').trim();
    const setupScript = type === 'http' ? '' : ($('waScript')?.value || '').trim();

    if (!name) {
      workAdminState.error = 'Tool ID is required (lowercase letters, numbers, dashes).';
      renderWorkAdminFeedback();
      $('waName')?.focus();
      return;
    }

    const ig = { name, label: label || name, description, type };
    if (type === 'cli') {
      ig.command = ($('waCommand')?.value || '').trim();
      const skill = ($('waSkillCli')?.value || '').trim();
      if (skill) ig.skill = skill;
      const readOnly = parseListInput($('waReadOnly')?.value || '');
      const allow = parseListInput($('waAllow')?.value || '');
      const confirm = parseListInput($('waConfirm')?.value || '');
      if (readOnly.length) ig.read_only_subcommands = readOnly;
      if (allow.length) ig.allow_subcommands = allow;
      if (confirm.length) ig.confirm_subcommands = confirm;
      if ($('waPerUser')?.checked) ig.per_user_config = true;
      const envPass = parseListInput($('waEnvPass')?.value || '');
      if (envPass.length) ig.env_passthrough = envPass;
      const daServer = ($('waDaServer')?.value || '').trim();
      if (daServer) {
        ig.per_user_config = true;
        ig.device_auth = { server_url: daServer };
        const daStart = ($('waDaStart')?.value || '').trim();
        const daToken = ($('waDaToken')?.value || '').trim();
        const daVerify = ($('waDaVerify')?.value || '').trim();
        const daRel = ($('waDaRelPath')?.value || '').trim();
        const daLogout = ($('waDaLogout')?.value || '').trim();
        if (daStart) ig.device_auth.start_path = daStart;
        if (daToken) ig.device_auth.token_path = daToken;
        if (daVerify) ig.device_auth.verify_path = daVerify;
        if (daRel) ig.device_auth.config_rel_path = daRel;
        if (daLogout) ig.device_auth.logout_command = daLogout;
      }
    } else if (type === 'http') {
      ig.base_url = ($('waBaseUrl')?.value || '').trim();
      const ah = ($('waAuthHeader')?.value || '').trim();
      const ae = ($('waAuthEnv')?.value || '').trim();
      if (ah) ig.auth_header = ah;
      if (ae) ig.auth_env = ae;
      try {
        const parsed = JSON.parse(($('waEndpoints')?.value || '').trim() || '[]');
        if (!Array.isArray(parsed) || parsed.length === 0) {
          throw new Error('Endpoints must be a non-empty JSON array.');
        }
        ig.endpoints = parsed;
      } catch (err) {
        workAdminState.error = 'Endpoints JSON: ' + (err?.message || 'invalid JSON');
        renderWorkAdminFeedback();
        $('waEndpoints')?.focus();
        return;
      }
    } else if (type === 'skill') {
      ig.skill = ($('waSkillOnly')?.value || '').trim();
    }

    workAdminState.saving = true;
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminFeedback();

    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        workAdminState.saving = false;
        workAdminState.error = 'Timed out waiting for server setup — check host logs and try again.';
        renderWorkAdminFeedback();
      }
    }, 130000);
    state.bgActionReqIds.set(reqId, { kind: 'work_admin_save_integration', name: ig.name, label: ig.label, timer });
    if (!sendWS({
      type: 'work_admin_save_integration',
      req_id: reqId,
      integration: ig,
      setup_script: setupScript,
    })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      workAdminState.saving = false;
      workAdminState.error = 'Not connected to server.';
      renderWorkAdminFeedback();
    }
  }

  function handleWorkAdminSaveResult(msg, bgAct) {
    workAdminState.saving = false;
    if (msg.ok) {
      const out = String(msg.message || '').trim();
      resetWorkAdminEditor();
      workAdminState.banner = {
        ok: true,
        text: `Published ${bgAct?.label || bgAct?.name || 'tool'} live to all users.`,
        output: out,
      };
      renderWorkToolsDialog();
      showToast(`Published ${bgAct?.label || bgAct?.name || 'tool'}`);
      return;
    }
    workAdminState.error = msg.error || 'Could not install tool';
    workAdminState.output = String(msg.message || '').trim();
    renderWorkAdminFeedback();
  }

  function handleWorkAdminDeleteResult(msg, bgAct) {
    if (msg.ok) {
      workAdminState.banner = { ok: true, text: msg.message || `Removed ${bgAct?.name || 'tool'}.` };
      renderWorkToolsDialog();
      showToast(msg.message || 'Removed tool');
    } else {
      renderWorkToolsDialog();
      showToast('Error: ' + (msg.error || 'Could not remove tool'));
    }
  }

  function renderWorkToolsDialog() {
    const dlg = $('workToolsDialog');
    const titleEl = $('workToolsTitle');
    const body = $('workToolsBody');
    const wrapEl = $('workToolsAdmin');
    const sub = $('workToolsSub');
    const bar = $('workToolsBar');
    const tabsEl = $('workToolsTabs');
    const filterEl = $('workToolsFilter');
    const backBtn = $('btnWorkAdminBack');
    const addBtn = $('btnWorkAdminAdd');
    if (!body) return;
    if (!isWorkMode()) {
      body.innerHTML = '';
      if (wrapEl) { wrapEl.innerHTML = ''; wrapEl.hidden = true; }
      if (bar) bar.hidden = true;
      return;
    }
    if (workAdminState.mode === 'edit') return;

    dlg?.classList.remove('admin-editing');
    if (titleEl) titleEl.textContent = 'Tools & Skills';
    if (backBtn) backBtn.hidden = true;
    if (wrapEl) wrapEl.hidden = true;
    body.hidden = false;

    const admin = isWorkAdmin();
    if (addBtn) addBtn.hidden = !admin;
    const adminMap = admin ? workAdminRecordMap() : new Map();

    const integrations = Array.isArray(state.workMode.integrations) ? state.workMode.integrations : [];
    const allSkills = Array.isArray(state.workMode.skills) ? state.workMode.skills : [];
    const standaloneSkills = allSkills.filter(sk => !sk.integration);
    const linkedSkillsByIntegration = new Map();
    for (const sk of allSkills) {
      if (sk.integration) {
        const key = String(sk.integration).toLowerCase();
        if (!linkedSkillsByIntegration.has(key)) linkedSkillsByIntegration.set(key, []);
        linkedSkillsByIntegration.get(key).push(sk);
      }
    }
    if (sub) {
      const parts = [];
      if (integrations.length) {
        const hasPerUserAuth = integrations.some(i => i.auth_supported);
        const readyCount = integrations.filter(i => i.ready && (!i.auth_supported || i.connected)).length;
        parts.push(`${readyCount}/${integrations.length} ${hasPerUserAuth ? 'connected' : 'ready'}`);
      }
      if (standaloneSkills.length) parts.push(`${standaloneSkills.length} ${standaloneSkills.length === 1 ? 'skill' : 'skills'}`);
      sub.textContent = parts.join(' · ') || 'No tools or skills configured yet';
    }

    const bannerHtml = workAdminState.banner
      ? `<div class="work-admin-feedback ${workAdminState.banner.ok ? 'ok' : 'error'}">` +
          `<div>${esc(workAdminState.banner.text)}</div>` +
          (workAdminState.banner.output ? `<pre class="work-admin-output">${esc(workAdminState.banner.output)}</pre>` : '') +
        `</div>`
      : '';

    if (!integrations.length && !standaloneSkills.length) {
      if (bar) bar.hidden = true;
      body.innerHTML = bannerHtml +
        `<div class="work-tools-empty">${admin ? 'No tools or skills configured yet. Click “+ Add tool” to install one for your team.' : 'No tools or skills are configured on this server yet.'}</div>`;
      return;
    }

    const totalVisible = integrations.length + standaloneSkills.length;
    const showTabs = integrations.length > 0 && standaloneSkills.length > 0;
    const showFilter = totalVisible >= 4;
    if (!showTabs) workToolsTab = 'all';
    if (bar) bar.hidden = !showTabs && !showFilter;
    if (tabsEl) {
      tabsEl.hidden = !showTabs;
      if (showTabs) {
        const tabs = [
          { id: 'all', label: 'All', count: totalVisible },
          { id: 'connections', label: 'Connections', count: integrations.length },
          { id: 'skills', label: 'Skills', count: standaloneSkills.length },
        ];
        const sig = tabs.map(t => `${t.id}:${t.count}`).join(',');
        if (tabsEl.dataset.sig !== sig) {
          tabsEl.dataset.sig = sig;
          tabsEl.innerHTML = tabs.map(t =>
            `<button type="button" class="work-tools-tab" data-tools-tab="${t.id}" aria-pressed="${workToolsTab === t.id}">${t.label}<span class="work-tools-tab-count">${t.count}</span></button>`
          ).join('');
          tabsEl.querySelectorAll('[data-tools-tab]').forEach(btn => {
            btn.onclick = () => {
              workToolsTab = btn.dataset.toolsTab || 'all';
              renderWorkToolsDialog();
            };
          });
        } else {
          // Update aria-pressed in place so keyboard focus stays on the clicked filter pill.
          tabsEl.querySelectorAll('[data-tools-tab]').forEach(btn => {
            btn.setAttribute('aria-pressed', String(btn.dataset.toolsTab === workToolsTab));
          });
        }
      }
    }
    if (filterEl) {
      filterEl.hidden = !showFilter;
      if (filterEl.value !== workToolsQuery) filterEl.value = workToolsQuery;
    }

    const q = workToolsQuery.trim().toLowerCase();
    const matchesQ = (...fields) => !q || fields.some(f => String(f || '').toLowerCase().includes(q));
    const filteredIntegrations = integrations
      .map((ig, idx) => ({ ig, idx }))
      .filter(({ ig }) => (workToolsTab === 'all' || workToolsTab === 'connections') &&
        matchesQ(ig.label, ig.name, ig.description, ...(Array.isArray(ig.subcommands) ? ig.subcommands : [])));
    const filteredSkills = standaloneSkills
      .map((sk, idx) => ({ sk, idx }))
      .filter(({ sk }) => workToolsTab !== 'connections' && matchesQ(sk.name, sk.description));

    if (!filteredIntegrations.length && !filteredSkills.length) {
      body.innerHTML = bannerHtml + `<div class="work-tools-empty">No matching tools or skills${q ? ` for “${esc(workToolsQuery.trim())}”` : ''}.</div>`;
      return;
    }

    let html = bannerHtml;
    if (filteredIntegrations.length) {
      html += `<div class="work-tools-group"><div class="work-tools-kicker"><span>Connections</span><span>${filteredIntegrations.length}</span></div>`;
      html += filteredIntegrations.map(({ ig }) => {
        const subs = Array.isArray(ig.subcommands) ? ig.subcommands : [];
        const linked = linkedSkillsByIntegration.get(String(ig.name || '').toLowerCase()) || [];
        const needsAuth = !!ig.auth_supported && !ig.connected;
        const pending = needsAuth && !!ig.auth_pending_url;
        let dotClass = ig.ready ? 'ready' : 'warn';
        let pillClass = ig.ready ? 'ready' : 'warn';
        let pillText = ig.ready ? 'Available' : 'Unavailable';
        let accountBar = '';
        let setupNote = '';
        if (ig.ready && ig.auth_supported) {
          if (ig.connected) {
            dotClass = 'ready';
            pillClass = 'ready';
            pillText = 'Connected';
            accountBar = `<div class="work-tool-acct-bar"><span class="work-tool-acct">${esc(ig.account || 'Signed in')}</span><button type="button" class="work-tool-link-btn" data-tool-disconnect="${esc(ig.name)}" data-tool-label="${esc(ig.label || ig.name)}">Disconnect</button></div>`;
          } else if (pending) {
            dotClass = 'pending';
            pillClass = 'warn';
            pillText = 'Waiting for approval';
          } else {
            dotClass = 'warn';
            pillClass = 'warn';
            pillText = 'Sign in needed';
          }
        } else if (!ig.ready) {
          setupNote = `<div class="work-tool-setup">Needs setup by your administrator.${ig.status_note ? `<details class="work-tool-caps"><summary>Details</summary><code class="work-tool-tech">${esc(ig.status_note)}</code></details>` : ''}</div>`;
        }
        const monogram = (ig.label || ig.name || '?').trim().slice(0, 1).toUpperCase();
        const pendingBox = pending
          ? `<div class="work-auth-box">` +
              `<div class="work-auth-actions">` +
                `<a class="opt-btn primary work-auth-link" href="${esc(ig.auth_pending_url)}" target="_blank" rel="noopener noreferrer">Open ${esc(ig.label || ig.name)} to approve ↗</a>` +
                `<button type="button" class="opt-btn" data-tool-cancel-auth="${esc(ig.name)}">Cancel</button>` +
              `</div>` +
            `</div>`
          : '';
        let actionsHtml = '';
        if (ig.ready && needsAuth && !pending) {
          actionsHtml = `<div class="work-tool-actions"><button type="button" class="opt-btn primary" data-tool-connect="${esc(ig.name)}">Connect ${esc(ig.label || ig.name)}</button></div>`;
        }
        const capLabel = linked.length
          ? `Allowed actions (${subs.length}) · Includes ${linked.length === 1 ? linked[0].name + ' skill' : linked.length + ' skills'}`
          : `Allowed actions (${subs.length})`;
        const capsHtml = (!needsAuth && subs.length)
          ? `<details class="work-tool-caps"><summary>${esc(capLabel)}</summary>` +
              `<div class="work-tool-chips">${subs.map(s => `<span class="work-chip">${esc(s)}</span>`).join('')}</div>` +
            `</details>`
          : '';
        let adminBar = '';
        if (admin) {
          const rec = adminMap.get(String(ig.name || '').toLowerCase());
          const tag = rec?.managed ? 'Admin managed' : 'Config file';
          adminBar = `<div class="work-tool-admin-bar">` +
            `<span class="work-tool-admin-tag">${esc(tag)}</span>` +
            `<button type="button" class="work-tool-link-btn" data-admin-edit="${esc(ig.name)}">Edit</button>` +
            `<button type="button" class="work-tool-link-btn" data-admin-delete="${esc(ig.name)}">Remove</button>` +
          `</div>`;
        }
        return `<div class="work-tool-card">` +
          `<div class="work-tool-top">` +
            `<span class="work-tool-icon" aria-hidden="true">${esc(monogram)}</span>` +
            `<div class="work-tool-head-meta">` +
              `<span class="work-tool-name">${esc(ig.label || ig.name)}</span>` +
            `</div>` +
            `<span class="work-status-pill ${pillClass}"><span class="work-dot ${dotClass}" aria-hidden="true"></span>${esc(pillText)}</span>` +
          `</div>` +
          accountBar +
          setupNote +
          (ig.description ? `<p class="work-tool-desc">${esc(ig.description)}</p>` : '') +
          pendingBox +
          capsHtml +
          actionsHtml +
          adminBar +
        `</div>`;
      }).join('');
      html += `</div>`;
    }
    if (filteredSkills.length) {
      html += `<div class="work-tools-group"><div class="work-tools-kicker"><span>Skills</span><span>${filteredSkills.length}</span></div>`;
      html += filteredSkills.map(({ sk }) =>
        `<div class="work-tool-card">` +
          `<div class="work-tool-top">` +
            `<span class="work-tool-icon skill" aria-hidden="true">✦</span>` +
            `<div class="work-tool-head-meta"><span class="work-tool-name">${esc(sk.name)}</span></div>` +
          `</div>` +
          (sk.description ? `<p class="work-tool-desc">${esc(sk.description)}</p>` : '') +
        `</div>`
      ).join('');
      html += `</div>`;
    }
    body.innerHTML = html;

    body.querySelectorAll('[data-admin-edit]').forEach(btn => {
      btn.onclick = () => openWorkAdminEditor(btn.dataset.adminEdit || '');
    });
    body.querySelectorAll('[data-admin-delete]').forEach(btn => {
      btn.onclick = () => {
        const name = btn.dataset.adminDelete || '';
        if (!name || !state.connected || !state.hostOnline) {
          showToast('Server offline');
          return;
        }
        if (btn.dataset.confirming !== '1') {
          btn.dataset.confirming = '1';
          btn.textContent = 'Confirm remove';
          btn.classList.add('confirming');
          setTimeout(() => {
            if (btn.isConnected && btn.dataset.confirming === '1') {
              delete btn.dataset.confirming;
              btn.textContent = 'Remove';
              btn.classList.remove('confirming');
            }
          }, 4500);
          return;
        }
        btn.disabled = true;
        btn.textContent = 'Removing…';
        const reqId = nextReqId();
        const timer = setTimeout(() => {
          if (state.bgActionReqIds.delete(reqId)) {
            renderWorkToolsDialog();
            showToast('Timed out removing tool');
          }
        }, 15000);
        state.bgActionReqIds.set(reqId, { kind: 'work_admin_delete_integration', name, timer });
        if (!sendWS({ type: 'work_admin_delete_integration', req_id: reqId, name })) {
          clearTimeout(timer);
          state.bgActionReqIds.delete(reqId);
          renderWorkToolsDialog();
          showToast('Not connected to server');
        }
      };
    });
    body.querySelectorAll('[data-tool-connect]').forEach(btn => {
      btn.onclick = () => {
        const name = btn.dataset.toolConnect || '';
        if (!name || !state.connected || !state.hostOnline) {
          showToast('Server offline — cannot start sign-in');
          return;
        }
        btn.disabled = true;
        btn.textContent = 'Starting sign-in…';
        const reqId = nextReqId();
        const timer = setTimeout(() => {
          if (state.bgActionReqIds.delete(reqId)) {
            renderWorkToolsDialog();
            showToast('Timed out starting sign-in — try again');
          }
        }, 12000);
        state.bgActionReqIds.set(reqId, { kind: 'work_connect_integration', name, timer });
        if (!sendWS({ type: 'work_connect_integration', req_id: reqId, name })) {
          clearTimeout(timer);
          state.bgActionReqIds.delete(reqId);
          renderWorkToolsDialog();
          showToast('Not connected to server');
        }
      };
    });
    const sendDisconnect = (btn, name) => {
      if (!name || !state.connected || !state.hostOnline) {
        showToast('Server offline');
        return;
      }
      btn.disabled = true;
      const reqId = nextReqId();
      const timer = setTimeout(() => {
        if (state.bgActionReqIds.delete(reqId)) {
          renderWorkToolsDialog();
          showToast('Timed out disconnecting — try again');
        }
      }, 12000);
      state.bgActionReqIds.set(reqId, { kind: 'work_disconnect_integration', name, timer });
      if (!sendWS({ type: 'work_disconnect_integration', req_id: reqId, name })) {
        clearTimeout(timer);
        state.bgActionReqIds.delete(reqId);
        renderWorkToolsDialog();
        showToast('Not connected to server');
      }
    };
    body.querySelectorAll('[data-tool-cancel-auth]').forEach(btn => {
      btn.onclick = () => sendDisconnect(btn, btn.dataset.toolCancelAuth || '');
    });
    body.querySelectorAll('[data-tool-disconnect]').forEach(btn => {
      btn.onclick = () => {
        const name = btn.dataset.toolDisconnect || '';
        // Two-tap inline confirmation prevents accidental disconnects without native alert modals.
        if (btn.dataset.confirming !== '1') {
          btn.dataset.confirming = '1';
          btn.textContent = 'Confirm disconnect';
          btn.classList.add('confirming');
          setTimeout(() => {
            if (btn.isConnected && btn.dataset.confirming === '1') {
              delete btn.dataset.confirming;
              btn.textContent = 'Disconnect';
              btn.classList.remove('confirming');
            }
          }, 4500);
          return;
        }
        sendDisconnect(btn, name);
      };
    });
  }

  function openWorkToolsDialog() {
    const dlg = $('workToolsDialog');
    if (!dlg || !isWorkMode()) return;
    resetWorkAdminEditor();
    workAdminState.banner = null;
    workToolsTab = 'all';
    workToolsQuery = '';
    renderWorkToolsDialog();
    dlg.showModal();
  }

  $('btnWorkAdminAdd')?.addEventListener('click', () => openWorkAdminEditor(''));
  $('btnWorkAdminBack')?.addEventListener('click', () => {
    resetWorkAdminEditor();
    renderWorkToolsDialog();
  });

  $('workToolsFilter')?.addEventListener('input', ev => {
    workToolsQuery = ev.target.value || '';
    renderWorkToolsDialog();
  });

  $('btnHeaderTools')?.addEventListener('click', openWorkToolsDialog);
  $('btnDrawerTools')?.addEventListener('click', openWorkToolsDialog);
  $('btnToolsTop')?.addEventListener('click', () => {
    elHeaderActions?.close();
    openWorkToolsDialog();
  });
  $('btnCloseWorkTools')?.addEventListener('click', () => {
    resetWorkAdminEditor();
    $('workToolsDialog')?.close();
  });
  $('workToolsDialog')?.addEventListener('close', () => resetWorkAdminEditor());
  $('workToolsDialog')?.addEventListener('click', ev => {
    if (ev.target === $('workToolsDialog')) $('workToolsDialog').close();
  });

  function openWorkFiles() {
    const target = state.task?.cwd || state.selectedFolder || workDefaultProject() || (state.folders && state.folders[0]) || '';
    if (!target) { showToast('Create or pick a project first'); return; }
    closeOverlays();
    openFileViewer(target);
  }

  $('btnHeaderFiles')?.addEventListener('click', openWorkFiles);
  $('btnDrawerFiles')?.addEventListener('click', openWorkFiles);
  $('btnDrawerSchedules')?.addEventListener('click', () => {
    closeOverlays();
    showHQPanel('cron');
  });

  // 1-tap New session starts straight into the default recent sessions workspace with zero modal friction.
  $('btnWorkQuickTask')?.addEventListener('click', () => {
    const btn = $('btnWorkQuickTask');
    if (!state.connected || !state.hostOnline) {
      showToast('Server offline — cannot start a session');
      return;
    }
    const cwd = workDefaultProject() || (state.folders && state.folders[0]) || '';
    if (!cwd) {
      openNewSheet();
      return;
    }
    const reqId = nextReqId();
    if (btn) btn.disabled = true;
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        if (btn) btn.disabled = false;
        showToast('Server did not reply — try again');
      }
    }, 10000);
    state.bgActionReqIds.set(reqId, { kind: 'quick_work_task', timer });
    if (!sendWS({ type: 'create_task', req_id: reqId, harness: 'work', cwd, name: '', prompt: '' })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      if (btn) btn.disabled = false;
      showToast('Not connected to server');
    }
  });

  function toggleWorkNewProjectForm(show, returnFocus = false) {
    const form = $('workNewProjForm');
    const inp = $('workNewProjInput');
    if (!form || !inp) return;
    form.hidden = !show;
    if (show) {
      inp.value = '';
      inp.focus();
    } else if (returnFocus) {
      $('btnWorkNewProj')?.focus();
    }
  }

  $('btnWorkNewProj')?.addEventListener('click', () => {
    const form = $('workNewProjForm');
    toggleWorkNewProjectForm(form ? form.hidden : true);
  });
  $('btnWorkNewProjCancel')?.addEventListener('click', () => toggleWorkNewProjectForm(false, true));
  $('workNewProjInput')?.addEventListener('keydown', ev => {
    if (ev.key === 'Escape') {
      ev.preventDefault();
      ev.stopPropagation();
      toggleWorkNewProjectForm(false, true);
    }
  });
  $('workNewProjForm')?.addEventListener('submit', ev => {
    ev.preventDefault();
    const inp = $('workNewProjInput');
    const saveBtn = $('btnWorkNewProjSave');
    const name = (inp?.value || '').trim();
    if (!name) return;
    if (!state.connected || !state.hostOnline) {
      showToast('Server offline — cannot create project');
      return;
    }
    const reqId = nextReqId();
    if (saveBtn) saveBtn.disabled = true;
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        if (saveBtn) saveBtn.disabled = false;
        showToast('Timed out creating project — try again');
      }
    }, 10000);
    state.bgActionReqIds.set(reqId, { kind: 'create_project', name, timer });
    if (!sendWS({ type: 'create_project', req_id: reqId, name })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      if (saveBtn) saveBtn.disabled = false;
      showToast('Not connected to server');
    }
  });
