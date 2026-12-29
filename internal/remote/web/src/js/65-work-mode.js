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

  // Files and Skills open beside the chat, in the place of Topics. Narrow screens
  // have no room beside it, so there the same pane is a full page.
  const workPane = $('workPane');
  let workPaneCwd = '', workPaneTask = '', workPaneTurn = '';

  function workPaneView() {
    return workPane.hidden ? '' : workPane.dataset.view;
  }

  function showWorkPane(view) {
    if (view !== 'files' && workPaneView() === 'files') resetFileViewer();
    if (view === 'files' && elFileSheet.parentNode !== workPane) workPane.append(elFileSheet);
    workPane.hidden = !view;
    workPane.dataset.view = view;
    $('workToolsDialog').hidden = view !== 'skills';
    workPaneCwd = state.task?.cwd || '';
    workPaneTask = state.task?.id || '';
    workPaneTurn = workTurnMark() || workPaneTurn;
    $('btnHeaderFiles').setAttribute('aria-pressed', String(view === 'files'));
    $('btnHeaderTools').setAttribute('aria-pressed', String(view === 'skills'));
  }

  function closeWorkPane() {
    const view = workPaneView();
    if (!view) return;
    const inside = workPane.contains(document.activeElement);
    showWorkPane('');
    if (inside) $(view === 'files' ? 'btnHeaderFiles' : 'btnHeaderTools').focus({preventScroll:true});
  }

  // Identifies the last finished reply; '' while one is being written.
  function workTurnMark() {
    const t = state.task;
    return !t || isWorkingSession(t) ? '' : `${(t.timeline || []).length}|${t.updated_at || ''}`;
  }

  // Follow the session on screen: its project's files, refreshed when a reply ends.
  function syncWorkPane() {
    const turn = workTurnMark(), finished = !!turn && turn !== workPaneTurn;
    if (turn) workPaneTurn = turn;
    const view = workPaneView();
    if (!view) return;
    const cwd = state.task?.cwd || '', id = state.task?.id || '';
    if (id !== workPaneTask) {
      if (!hqWide.matches) return closeWorkPane();
      workPaneTask = id;
      if (view === 'files' && cwd !== workPaneCwd) {
        if (!cwd) return closeWorkPane();
        openFileViewer(workFilesRoot());
      } else if (view === 'files') renderFileTree(fileIndex());
      workPaneCwd = cwd;
    } else if (finished && view === 'files') fileIndex(true);
  }

  function workFilesRoot() {
    return state.task?.cwd || state.selectedFolder || workDefaultProject() || (state.folders && state.folders[0]) || '';
  }

  function isWorkFilesRoot(path) {
    return !!path && [workFilesRoot(), fileIndexes.get(indexKey())?.root].includes(path);
  }

  function isWorkFileList(f) {
    return !!f.is_dir && (!f.rel_path || f.rel_path === '.' || isWorkFilesRoot(f.path));
  }

  // Attachments are saved as uploads/file-<number>-<name>.
  function workFileName(rel) {
    return rel.split('/').pop().replace(/^file-\d+-(?=.)/, '');
  }

  function renderWorkFileHead(list) {
    const back = $('btnFileBack');
    back.style.display = list ? 'none' : '';
    const prev = state.fileHistory.at(-1);
    back.textContent = !prev || isWorkFilesRoot(prev.path || prev) ? '← Files' : '← Back';
    if (list) {
      $('fileSheetName').textContent = 'Files';
      $('fileSheetPath').textContent = projectRootForCwd(workFilesRoot()) === workDefaultProject() ? 'shared by quick sessions' : folderBaseLabel(workFilesRoot());
      $('btnFileFull').hidden = true;
    } else {
      const name = $('fileSheetName');
      name.textContent = workFileName(name.textContent);
      name.title = name.textContent;
    }
  }

  function renderWorkFileList(index) {
    const made = [], attached = [];
    const all = [...index.entries.values()].sort((a, b) => Number(!!b.is_dir) - Number(!!a.is_dir) || a.rel_path.localeCompare(b.rel_path));
    const row = (e, name, depth) => {
      const current = e.path === state.fileView?.path;
      return `<button type="button" class="fv-row${current ? ' active' : ''}" data-rel="${esc(e.rel_path)}" style="--indent:${Math.min(depth, 8) * 13}px"` +
        `${e.is_dir ? ` aria-expanded="${index.expanded.has(e.rel_path)}"` : ''}${current ? ' aria-current="true"' : ''}>` +
        `<span>${esc(name)}</span>${e.is_dir || !e.size ? '' : `<small>${esc(formatFileSize(e.size))}</small>`}</button>`;
    };
    const branch = (parent, depth) => {
      for (const e of all) {
        const cut = e.rel_path.lastIndexOf('/');
        if ((cut < 0 ? '' : e.rel_path.slice(0, cut)) !== parent || e.rel_path === 'uploads') continue;
        made.push(row(e, e.rel_path.slice(cut + 1), depth));
        if (e.is_dir && index.expanded.has(e.rel_path)) branch(e.rel_path, depth + 1);
      }
    };
    branch('', 0);
    for (const e of all) if (!e.is_dir && e.rel_path.startsWith('uploads/')) attached.push(row(e, workFileName(e.rel_path), 0));
    const group = (title, rows) => rows.length ? `<h2 class="hq-kicker">${title}</h2>` + rows.join('') : '';
    const none = !made.length && !attached.length;
    const empty = index.error ? esc(index.error) : index.request ? 'Loading files…'
      : 'No files yet.<br>Attach one in the chat, or ask the assistant to make a report, spreadsheet or summary.';
    $('fileRows').classList.toggle('empty', none);
    $('fileRows').innerHTML = group('made by the assistant', made) + group('you attached', attached) || `<div class="fv-status">${empty}</div>`;
    const note = $('fileTreeNote');
    note.hidden = !index.truncated;
    note.textContent = 'Showing the first files. Open a folder to load more.';
    $('btnFileRefresh').disabled = !!index.request;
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
      closeWorkPane();
      if (elFileSheet.parentNode === workPane) document.body.append(elFileSheet);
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
    if (workPaneView() === 'skills' && workAdminState.mode !== 'edit') {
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
    runningScript: false,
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
    workAdminState.runningScript = false;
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
    workAdminState.runningScript = false;
    workAdminState.error = '';
    workAdminState.output = '';
    workAdminState.banner = null;
    renderWorkAdminEditor(rec);
  }

  const WORK_SKILL_TEMPLATES = {
    cli: {
      name: 'my-skill',
      label: 'My Skill',
      description: 'What this skill lets teammates do',
      type: 'cli',
      command: 'my-cli',
      read_only_subcommands: ['list', 'read'],
      allow_subcommands: ['list', 'read'],
      confirm_subcommands: ['create', 'update', 'delete'],
      per_user_config: false,
    },
    http: {
      name: 'my-api',
      label: 'My API',
      description: 'Query an internal REST API',
      type: 'http',
      base_url: 'https://api.example.com',
      auth_header: 'Authorization',
      auth_env: 'MY_API_TOKEN',
      endpoints: [
        {
          name: 'list',
          method: 'GET',
          path: '/items',
          description: 'List items',
        },
      ],
    },
    skill: {
      name: 'weekly-report',
      label: 'Weekly Report',
      description: 'Step-by-step guide for generating weekly reports',
      type: 'skill',
      skill: 'weekly-report/SKILL.md',
    },
  };

  const WORK_SKILL_AGENT_PROMPT = [
    'Generate a DXH Work skill JSON config (and optional bash setup script) for <TOOL_NAME>.',
    'Required top-level fields:',
    '- name: lowercase id ([a-z0-9_-]+)',
    '- label: display name',
    '- description: one-line summary for team members',
    '- type: "cli" | "http" | "skill"',
    'For type="cli": command, read_only_subcommands (safe inside VSH exec), allow_subcommands, confirm_subcommands (always require human approval), optional skill (SKILL.md path), per_user_config (bool), device_auth ({server_url, start_path, token_path, verify_path, config_rel_path, logout_command}), env_passthrough (non-secret env vars).',
    'For type="http": base_url, optional auth_header/auth_env, endpoints ([{name, method, path, description, confirm, read_only (a POST that changes nothing, e.g. search), rows_field (response key holding the result list), retryable_4xx, params:[{name, in:"query"|"path"|"body", required}]}]).',
    'For type="skill": skill (path to SKILL.md).',
    'If a one-time bash setup script is needed, install binaries to $DXH_WORK_BIN_DIR and skills to $DXH_WORK_SKILL_DIR without interactive login.',
  ].join('\n');

  function validateWorkSkillJSON(raw) {
    const text = String(raw || '').trim();
    if (!text) return { ok: false, msg: 'JSON is empty' };
    let obj;
    try {
      obj = JSON.parse(text);
    } catch (err) {
      return { ok: false, msg: err?.message || 'Invalid JSON' };
    }
    if (!obj || typeof obj !== 'object' || Array.isArray(obj)) {
      return { ok: false, msg: 'Must be a JSON object { … }' };
    }
    const name = String(obj.name || '').trim();
    if (!name) return { ok: false, msg: 'Missing "name"' };
    if (!/^[a-z0-9][a-z0-9_-]{0,47}$/.test(name.toLowerCase())) {
      return { ok: false, msg: '"name" must be lowercase letters, numbers, - or _' };
    }
    const t = String(obj.type || (obj.command ? 'cli' : obj.base_url ? 'http' : obj.skill ? 'skill' : '')).trim().toLowerCase();
    if (t === 'cli') {
      if (!String(obj.command || '').trim()) return { ok: false, msg: 'CLI skill requires "command"' };
      const ro = Array.isArray(obj.read_only_subcommands) ? obj.read_only_subcommands.length : 0;
      const al = Array.isArray(obj.allow_subcommands) ? obj.allow_subcommands.length : 0;
      const cf = Array.isArray(obj.confirm_subcommands) ? obj.confirm_subcommands.length : 0;
      if (ro + al + cf === 0) return { ok: false, msg: 'Add read_only_subcommands, allow_subcommands, or confirm_subcommands' };
    } else if (t === 'http') {
      if (!String(obj.base_url || '').trim()) return { ok: false, msg: 'HTTP skill requires "base_url"' };
      if (!Array.isArray(obj.endpoints) || obj.endpoints.length === 0) return { ok: false, msg: 'HTTP skill requires non-empty "endpoints"' };
    } else if (t === 'skill') {
      if (!String(obj.skill || '').trim()) return { ok: false, msg: 'Guide requires "skill" path' };
    } else {
      return { ok: false, msg: 'Set "type" to "cli", "http", or "skill"' };
    }
    return { ok: true, msg: `Valid ${t.toUpperCase()} config`, obj };
  }

  function renderWorkAdminEditor(initialRec) {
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
    const cfg = initialRec?.config || null;
    const savedScript = String(initialRec?.setup_script || '');
    const hasSavedScript = !!savedScript.trim();
    const type = workAdminState.type || cfg?.type || 'cli';
    if (titleEl) titleEl.textContent = editing ? `Edit ${cfg?.label || cfg?.name || workAdminState.editingName}` : 'Add skill';
    if (subEl) subEl.textContent = 'for everyone on this server';

    const initialJSON = JSON.stringify(cfg || WORK_SKILL_TEMPLATES[type] || WORK_SKILL_TEMPLATES.cli, null, 2);

    wrapEl.innerHTML = `<form id="workAdminForm" class="work-admin-form" novalidate>` +
      (!editing
        ? `<div class="work-admin-field">` +
            `<label>Starter template</label>` +
            `<div class="work-tools-tabs" role="group" aria-label="Skill template">` +
              `<button type="button" class="work-tools-tab" data-admin-tpl="cli" aria-pressed="${type === 'cli'}">CLI skill</button>` +
              `<button type="button" class="work-tools-tab" data-admin-tpl="http" aria-pressed="${type === 'http'}">HTTP API</button>` +
              `<button type="button" class="work-tools-tab" data-admin-tpl="skill" aria-pressed="${type === 'skill'}">Guide (SKILL.md)</button>` +
            `</div>` +
          `</div>`
        : '') +
      `<div class="work-admin-field">` +
        `<div class="work-admin-label-row">` +
          `<label for="waJson">Skill config (JSON)</label>` +
          `<div class="work-admin-label-actions">` +
            `<span id="waJsonStatus" class="work-admin-status"></span>` +
            `<button type="button" class="work-tool-link-btn" id="btnWorkAdminFmt">Format</button>` +
            `<button type="button" class="work-tool-link-btn" id="btnWorkAdminPrompt">Copy agent prompt</button>` +
          `</div>` +
        `</div>` +
        `<textarea id="waJson" class="work-admin-json" rows="14" spellcheck="false" autocomplete="off">${esc(initialJSON)}</textarea>` +
      `</div>` +
      `<details class="work-admin-section">` +
        `<summary>Field reference</summary>` +
        `<dl class="work-admin-schema">` +
          `<dt>name / label / type</dt><dd>Lowercase ID, display name, and <code>"cli"</code>, <code>"http"</code>, or <code>"skill"</code>.</dd>` +
          `<dt>command / skill</dt><dd>Executable name on server PATH (or <code>$DXH_WORK_BIN_DIR</code>) and optional <code>SKILL.md</code> path.</dd>` +
          `<dt>read_only_subcommands</dt><dd>CLI commands safe to run directly inside VSH <code>exec</code> without approval.</dd>` +
          `<dt>allow_subcommands</dt><dd>CLI commands allowed in classic mode (staged for approval in VSH unless also read-only).</dd>` +
          `<dt>confirm_subcommands</dt><dd>Mutating CLI commands that always require explicit human approval.</dd>` +
          `<dt>per_user_config / device_auth</dt><dd>Isolates each user's HOME/XDG credentials and enables browser Connect sign-in.</dd>` +
          `<dt>base_url / auth_env / endpoints</dt><dd>For <code>"http"</code>: origin URL, server env var name for token, and typed endpoint list.</dd>` +
          `<dt>read_only / rows_field</dt><dd>Per endpoint: a POST that changes nothing (e.g. a search) may run without approval, and the response key whose list becomes a table.</dd>` +
        `</dl>` +
      `</details>` +
      `<details class="work-admin-section" id="waScriptSection" ${!editing || hasSavedScript ? 'open' : ''}>` +
        `<summary>Setup script (bash, admin-only)</summary>` +
        `<div class="work-admin-field">` +
          `<textarea id="waScript" rows="4" placeholder="curl -fsSL https://example.com/install.sh | sh" spellcheck="false">${esc(savedScript)}</textarea>` +
          `<label class="work-admin-check">` +
            `<input type="checkbox" id="waRunSetup" ${!editing ? 'checked' : ''}>` +
            `<span>Run setup script on save</span>` +
          `</label>` +
          `<div class="work-admin-hint">Saved for admin only (never exposed to teammates or the agent). Runs with a clean env — install binaries to <code>$DXH_WORK_BIN_DIR</code> and skills to <code>$DXH_WORK_SKILL_DIR</code>. Nothing publishes if the script fails.</div>` +
        `</div>` +
      `</details>` +
      `<div id="waFeedback" class="work-admin-feedback" hidden></div>` +
      `<div class="work-admin-actions">` +
        (editing ? `<button type="button" class="work-tool-link-btn" id="btnWorkAdminRemove">Remove for everyone</button>` : '') +
        `<button type="button" class="opt-btn" id="btnWorkAdminCancel">Cancel</button>` +
        `<button type="submit" class="opt-btn primary" id="btnWorkAdminSave">${editing ? 'Save changes' : 'Install & publish'}</button>` +
      `</div>` +
    `</form>`;

    const updateLiveStatus = () => {
      const stEl = $('waJsonStatus');
      const ta = $('waJson');
      if (!stEl || !ta) return;
      const v = validateWorkSkillJSON(ta.value);
      stEl.className = 'work-admin-status ' + (v.ok ? 'ok' : 'err');
      stEl.textContent = v.ok ? `✓ ${v.msg}` : v.msg;
    };

    const syncRunToggle = (scriptEdited = false) => {
      const ta = $('waScript');
      const cb = $('waRunSetup');
      if (!ta || !cb) return;
      const trimmed = ta.value.trim();
      if (!trimmed) {
        cb.checked = false;
        cb.disabled = true;
      } else {
        cb.disabled = false;
        if (scriptEdited && trimmed !== savedScript.trim()) {
          cb.checked = true;
        }
      }
      renderWorkAdminFeedback();
    };

    wrapEl.querySelectorAll('[data-admin-tpl]').forEach(b => {
      b.onclick = () => {
        const nextType = b.dataset.adminTpl || 'cli';
        workAdminState.type = nextType;
        wrapEl.querySelectorAll('[data-admin-tpl]').forEach(btn => {
          btn.setAttribute('aria-pressed', String(btn.dataset.adminTpl === nextType));
        });
        const ta = $('waJson');
        if (ta) ta.value = JSON.stringify(WORK_SKILL_TEMPLATES[nextType] || WORK_SKILL_TEMPLATES.cli, null, 2);
        workAdminState.error = '';
        renderWorkAdminFeedback();
        updateLiveStatus();
      };
    });
    $('waJson')?.addEventListener('input', updateLiveStatus);
    $('waScript')?.addEventListener('input', () => syncRunToggle(true));
    $('waRunSetup')?.addEventListener('change', () => renderWorkAdminFeedback());
    $('btnWorkAdminFmt')?.addEventListener('click', () => {
      const ta = $('waJson');
      if (!ta) return;
      try {
        const parsed = JSON.parse(ta.value);
        ta.value = JSON.stringify(parsed, null, 2);
        workAdminState.error = '';
      } catch (err) {
        workAdminState.error = 'Invalid JSON: ' + (err?.message || 'parse error');
      }
      renderWorkAdminFeedback();
      updateLiveStatus();
    });
    $('btnWorkAdminPrompt')?.addEventListener('click', () => {
      if (navigator.clipboard?.writeText) {
        navigator.clipboard.writeText(WORK_SKILL_AGENT_PROMPT)
          .then(() => showToast('Copied skill schema prompt for your agent'))
          .catch(() => showToast('Could not copy to clipboard'));
      } else {
        showToast('Clipboard unavailable');
      }
    });
    $('btnWorkAdminCancel')?.addEventListener('click', () => {
      resetWorkAdminEditor();
      renderWorkToolsDialog();
    });
    $('btnWorkAdminRemove')?.addEventListener('click', ev => removeWorkSkill(ev.currentTarget, workAdminState.editingName));
    $('workAdminForm')?.addEventListener('submit', submitWorkAdminForm);
    syncRunToggle(false);
    updateLiveStatus();
    $('waJson')?.focus();
  }

  function renderWorkAdminFeedback() {
    const box = $('waFeedback');
    const saveBtn = $('btnWorkAdminSave');
    const willRunScript = Boolean(($('waScript')?.value || '').trim() && $('waRunSetup')?.checked);
    if (saveBtn) {
      saveBtn.disabled = workAdminState.saving;
      if (workAdminState.saving) {
        saveBtn.textContent = workAdminState.runningScript ? 'Running setup…' : 'Saving…';
      } else if (workAdminState.editingName) {
        saveBtn.textContent = willRunScript ? 'Run script & save' : 'Save changes';
      } else {
        saveBtn.textContent = 'Install & publish';
      }
    }
    if (!box) return;
    if (workAdminState.saving) {
      box.hidden = false;
      box.className = 'work-admin-feedback';
      box.innerHTML = workAdminState.runningScript
        ? '<div>Running setup script and verifying on server…</div>'
        : '<div>Saving and verifying on server…</div>';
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
      workAdminState.error = 'Server offline — cannot save skill right now.';
      renderWorkAdminFeedback();
      return;
    }
    const rawJSON = ($('waJson')?.value || '').trim();
    let ig;
    try {
      ig = JSON.parse(rawJSON);
      if (!ig || typeof ig !== 'object' || Array.isArray(ig)) {
        throw new Error('Config must be a JSON object.');
      }
    } catch (err) {
      workAdminState.error = 'Invalid JSON: ' + (err?.message || 'parse error');
      renderWorkAdminFeedback();
      $('waJson')?.focus();
      return;
    }
    const name = String(ig.name || '').trim().toLowerCase();
    if (!name) {
      workAdminState.error = 'JSON must include a non-empty "name" field (lowercase letters, numbers, dashes).';
      renderWorkAdminFeedback();
      $('waJson')?.focus();
      return;
    }
    ig.name = name;
    const setupScript = ($('waScript')?.value || '').trim();
    const runSetup = Boolean(setupScript && $('waRunSetup')?.checked);

    workAdminState.saving = true;
    workAdminState.runningScript = runSetup;
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminFeedback();

    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        workAdminState.saving = false;
        workAdminState.runningScript = false;
        workAdminState.error = 'Timed out waiting for server setup — check host logs and try again.';
        renderWorkAdminFeedback();
      }
    }, 130000);
    state.bgActionReqIds.set(reqId, { kind: 'work_admin_save_integration', name: ig.name, label: ig.label || ig.name, timer });
    if (!sendWS({
      type: 'work_admin_save_integration',
      req_id: reqId,
      integration: ig,
      setup_script: setupScript,
      run_setup: runSetup,
    })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      workAdminState.saving = false;
      workAdminState.runningScript = false;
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
        text: `Published ${bgAct?.label || bgAct?.name || 'skill'} live to all users.`,
        output: out,
      };
      renderWorkToolsDialog();
      showToast(`Published ${bgAct?.label || bgAct?.name || 'skill'}`);
      return;
    }
    workAdminState.error = msg.error || 'Could not install skill';
    workAdminState.output = String(msg.message || '').trim();
    renderWorkAdminFeedback();
  }

  function removeWorkSkill(btn, name) {
    if (!name || workAdminState.saving) return;
    if (!state.connected || !state.hostOnline) { showToast('Server offline'); return; }
    if (btn.dataset.confirming !== '1') {
      btn.dataset.confirming = '1';
      btn.textContent = 'Confirm: remove for everyone';
      btn.classList.add('confirming');
      setTimeout(() => { if (btn.dataset.confirming === '1') resetWorkRemoveButton(btn); }, 4500);
      return;
    }
    delete btn.dataset.confirming;
    btn.disabled = true;
    btn.textContent = 'Removing…';
    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) handleWorkAdminDeleteResult({ error: 'Timed out removing skill' }, { name });
    }, 15000);
    state.bgActionReqIds.set(reqId, { kind: 'work_admin_delete_integration', name, timer });
    if (!sendWS({ type: 'work_admin_delete_integration', req_id: reqId, name })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      handleWorkAdminDeleteResult({ error: 'Not connected to server' }, { name });
    }
  }

  function resetWorkRemoveButton(btn = $('btnWorkAdminRemove')) {
    if (!btn) return;
    delete btn.dataset.confirming;
    btn.disabled = false;
    btn.textContent = 'Remove for everyone';
    btn.classList.remove('confirming');
  }

  function handleWorkAdminDeleteResult(msg, bgAct) {
    resetWorkRemoveButton();
    if (msg.ok) {
      if (workAdminState.editingName === bgAct?.name) resetWorkAdminEditor();
      workAdminState.banner = { ok: true, text: msg.message || `Removed ${bgAct?.name || 'skill'}.` };
      renderWorkToolsDialog();
      showToast(msg.message || 'Removed skill');
    } else {
      renderWorkToolsDialog();
      showToast('Error: ' + (msg.error || 'Could not remove skill'));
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
    if (titleEl) titleEl.textContent = 'Skills';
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
        parts.push(`${readyCount < integrations.length ? readyCount + ' of ' + integrations.length : readyCount} ${hasPerUserAuth ? 'connected' : 'ready'}`);
      }
      if (standaloneSkills.length) parts.push(`${standaloneSkills.length} ${standaloneSkills.length === 1 ? 'guide' : 'guides'}`);
      sub.textContent = parts.join(' · ') || 'No skills configured yet';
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
        `<div class="work-tools-empty">${admin ? 'No skills configured yet. Click “+ Add” to install one for your team.' : 'No skills are configured on this server yet.'}</div>`;
      return;
    }

    const totalVisible = integrations.length + standaloneSkills.length;
    const showTabs = integrations.length > 0 && standaloneSkills.length > 0;
    const showFilter = totalVisible >= 4;
    if (!showTabs) workToolsTab = 'all';
    if (bar) bar.hidden = !showFilter;
    if (tabsEl) {
      tabsEl.hidden = !showTabs;
      if (showTabs) {
        const tabs = [
          { id: 'all', label: 'All', count: totalVisible },
          { id: 'connections', label: 'Connected', count: integrations.length },
          { id: 'skills', label: 'Guides', count: standaloneSkills.length },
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
      body.innerHTML = bannerHtml + `<div class="work-tools-empty">No matching skills${q ? ` for “${esc(workToolsQuery.trim())}”` : ''}.</div>`;
      return;
    }

    let html = bannerHtml;
    if (filteredIntegrations.length) {
      html += `<div class="work-tools-group">` + (showTabs ? '<h2 class="hq-kicker">connections</h2>' : '');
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
          ? `${subs.length} allowed actions · ${linked.length === 1 ? 'guide' : linked.length + ' guides'} included`
          : `${subs.length} allowed actions`;
        const capsHtml = (!needsAuth && subs.length)
          ? `<details class="work-tool-caps"><summary>${esc(capLabel)}</summary>` +
              `<div class="work-tool-chips">${subs.map(s => `<span class="work-chip">${esc(s)}</span>`).join('')}</div>` +
            `</details>`
          : '';
        const managed = adminMap.get(String(ig.name || '').toLowerCase())?.managed;
        const editBtn = admin
          ? `<button type="button" class="work-tool-link-btn" data-admin-edit="${esc(ig.name)}" title="${managed ? 'Change this skill for everyone' : 'From the server’s config file'}">Edit</button>`
          : '';
        const footHtml = capsHtml || editBtn ? `<div class="work-tool-foot">${capsHtml}${editBtn}</div>` : '';
        return `<div class="work-tool-card">` +
          `<div class="work-tool-top">` +
            `<div class="work-tool-head-meta">` +
              `<span class="work-tool-name">${esc(ig.label || ig.name)}</span>` +
            `</div>` +
            `<span class="work-status-pill ${pillClass}"><span class="work-dot ${dotClass}" aria-hidden="true"></span>${esc(pillText)}</span>` +
          `</div>` +
          (ig.description ? `<p class="work-tool-desc">${esc(ig.description)}</p>` : '') +
          accountBar +
          setupNote +
          pendingBox +
          actionsHtml +
          footHtml +
        `</div>`;
      }).join('');
      html += `</div>`;
    }
    if (filteredSkills.length) {
      html += `<div class="work-tools-group"><h2 class="hq-kicker">guides</h2>`;
      html += filteredSkills.map(({ sk }) =>
        `<div class="work-tool-card">` +
          `<div class="work-tool-top">` +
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

  function openWorkSkills() {
    if (!isWorkMode()) return;
    closeOverlays();
    // A half-written skill is still there when you come back to it.
    if (workAdminState.mode !== 'edit') {
      resetWorkAdminEditor();
      workAdminState.banner = null;
      workToolsTab = 'all';
      workToolsQuery = '';
      if ($('workToolsFilter')) $('workToolsFilter').value = '';
      renderWorkToolsDialog();
    }
    showWorkPane('skills');
    if (!hqWide.matches) workPane.querySelector('#workToolsDialog [data-pane-close]').focus({preventScroll:true});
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

  function openWorkFiles() {
    const target = workFilesRoot();
    if (!target) { showToast('Create or pick a project first'); return; }
    closeOverlays();
    const seen = fileIndexes.has(indexKey());
    openFileViewer(target);
    // Show what's there now, not what was there last time.
    if (seen && state.fileReqId) fileIndex(true);
  }

  $('btnHeaderTools')?.addEventListener('click', () => { if (workPaneView() === 'skills') closeWorkPane(); else openWorkSkills(); });
  $('btnHeaderFiles')?.addEventListener('click', () => { if (workPaneView() === 'files') closeWorkPane(); else openWorkFiles(); });
  $('btnDrawerTools')?.addEventListener('click', openWorkSkills);
  $('btnToolsTop')?.addEventListener('click', openWorkSkills);
  $('btnCloseWorkTools')?.addEventListener('click', closeWorkPane);
  document.querySelectorAll('[data-pane-close]').forEach(btn => btn.addEventListener('click', closeWorkPane));
  // Safari doesn't focus a clicked button, so the key can arrive on the page itself.
  document.addEventListener('keydown', ev => {
    if (ev.key !== 'Escape' || ev.defaultPrevented || ev.isComposing || !workPaneView()) return;
    if (ev.target !== document.body && !ev.target.closest?.('#workPane, #btnHeaderFiles, #btnHeaderTools')) return;
    if (drawerPages.length || document.querySelector('dialog[open], .backdrop.open')) return;
    ev.preventDefault();
    if (elFileSheet.classList.contains('fullscreen')) setReaderFull(false);
    else closeWorkPane();
  });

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
