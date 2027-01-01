  // DXH Work mode: Hybrid Projects + Recent sidebar and on-demand Tools & Skills dialog.
  const WORK_HIDDEN_COMMANDS = new Set([
    'sub', 'diff', 'preview', 'review', 'usage', 'scan', 'update', 'reload', 'agents', 'compact', 'clear', 'restore',
  ]);

  function isWorkMode() {
    return !!(state.workMode && state.workMode.enabled);
  }

  // The model picker sits by the message box, where the choice is made.
  const btnModel = $('btnModel'), modelMenu = $('modelMenu');
  let modelKey = '';

  function workModels() {
    if (!isWorkMode() || !state.task) return null;
    return buildModelPickerData('work', state.task.model || state.workMode.default_model, state.task.effort);
  }

  // Makers' marks from Lobe Icons (MIT, github.com/lobehub/lobe-icons).
  const MODEL_MARKS = [
    ['deepseek', /deepseek/i, 'M23.748 4.482c-.254-.124-.364.113-.512.234-.051.039-.094.09-.137.136-.372.397-.806.657-1.373.626-.829-.046-1.537.214-2.163.848-.133-.782-.575-1.248-1.247-1.548-.352-.156-.708-.311-.955-.65-.172-.241-.219-.51-.305-.774-.055-.16-.11-.323-.293-.35-.2-.031-.278.136-.356.276-.313.572-.434 1.202-.422 1.84.027 1.436.633 2.58 1.838 3.393.137.093.172.187.129.323-.082.28-.18.552-.266.833-.055.179-.137.217-.329.14a5.526 5.526 0 01-1.736-1.18c-.857-.828-1.631-1.742-2.597-2.458a11.365 11.365 0 00-.689-.471c-.985-.957.13-1.743.388-1.836.27-.098.093-.432-.779-.428-.872.004-1.67.295-2.687.684a3.055 3.055 0 01-.465.137 9.597 9.597 0 00-2.883-.102c-1.885.21-3.39 1.102-4.497 2.623C.082 8.606-.231 10.684.152 12.85c.403 2.284 1.569 4.175 3.36 5.653 1.858 1.533 3.997 2.284 6.438 2.14 1.482-.085 3.133-.284 4.994-1.86.47.234.962.327 1.78.397.63.059 1.236-.03 1.705-.128.735-.156.684-.837.419-.961-2.155-1.004-1.682-.595-2.113-.926 1.096-1.296 2.746-2.642 3.392-7.003.05-.347.007-.565 0-.845-.004-.17.035-.237.23-.256a4.173 4.173 0 001.545-.475c1.396-.763 1.96-2.015 2.093-3.517.02-.23-.004-.467-.247-.588zM11.581 18c-2.089-1.642-3.102-2.183-3.52-2.16-.392.024-.321.471-.235.763.09.288.207.486.371.739.114.167.192.416-.113.603-.673.416-1.842-.14-1.897-.167-1.361-.802-2.5-1.86-3.301-3.307-.774-1.393-1.224-2.887-1.298-4.482-.02-.386.093-.522.477-.592a4.696 4.696 0 011.529-.039c2.132.312 3.946 1.265 5.468 2.774.868.86 1.525 1.887 2.202 2.891.72 1.066 1.494 2.082 2.48 2.914.348.292.625.514.891.677-.802.09-2.14.11-3.054-.614zm1-6.44a.306.306 0 01.415-.287.302.302 0 01.2.288.306.306 0 01-.31.307.303.303 0 01-.304-.308zm3.11 1.596c-.2.081-.399.151-.59.16a1.245 1.245 0 01-.798-.254c-.274-.23-.47-.358-.552-.758a1.73 1.73 0 01.016-.588c.07-.327-.008-.537-.239-.727-.187-.156-.426-.199-.688-.199a.559.559 0 01-.254-.078c-.11-.054-.2-.19-.114-.358.028-.054.16-.186.192-.21.356-.202.767-.136 1.146.016.352.144.618.408 1.001.782.391.451.462.576.685.914.176.265.336.537.445.848.067.195-.019.354-.25.452z'],
    ['glm', /\bglm|zai-org|z\.ai/i, 'M12.105 2L9.927 4.953H.653L2.83 2h9.276zM23.254 19.048L21.078 22h-9.242l2.174-2.952h9.244zM24 2L9.264 22H0L14.736 2H24z'],
    ['qwen', /qwen/i, 'M19.713 2.825h-5.907c0-.251-.066-.503-.196-.728L12.819.728A1.46 1.46 0 0 0 11.559 0h-1.58c-.52 0-1 .275-1.26.728l-2.42 4.19a1.45 1.45 0 0 0 0 1.453l.791 1.37c.26.448.74.727 1.26.727h11.36c.52 0 1-.275 1.26-.728l.79-1.37a1.45 1.45 0 0 0 0-1.451l-.79-1.37a1.46 1.46 0 0 0-1.26-.728zM.195 9.905l2.951 5.115a1.46 1.46 0 0 0-.531.531l-.791 1.37a1.45 1.45 0 0 0 0 1.452l.79 1.37c.26.448.74.727 1.26.727h4.84c.52 0 1-.275 1.26-.728l.79-1.37a1.45 1.45 0 0 0 0-1.451L5.086 7.083a1.46 1.46 0 0 0-1.26-.728h-1.58c-.52 0-1 .276-1.26.728l-.79 1.37a1.45 1.45 0 0 0 0 1.452m15.888 13.367 2.951-5.115c.217.125.469.196.728.196h1.582c.52 0 1-.275 1.26-.728l.79-1.37a1.45 1.45 0 0 0 0-1.451l-2.42-4.191a1.46 1.46 0 0 0-1.259-.728h-1.582c-.52 0-1 .276-1.259.728l-5.678 9.838a1.45 1.45 0 0 0 0 1.452l.79 1.37c.26.448.74.727 1.26.727h1.582c.52 0 1-.275 1.26-.728z'],
    ['kimi', /kimi|moonshot/i, 'M21.846 0a1.923 1.923 0 110 3.846H20.15a.226.226 0 01-.227-.226V1.923C19.923.861 20.784 0 21.846 0zM11.065 11.199l7.257-7.2c.137-.136.06-.41-.116-.41H14.3a.164.164 0 00-.117.051l-7.82 7.756c-.122.12-.302.013-.302-.179V3.82c0-.127-.083-.23-.185-.23H3.186c-.103 0-.186.103-.186.23V19.77c0 .128.083.23.186.23h2.69c.103 0 .186-.102.186-.23v-3.25c0-.069.025-.135.069-.178l2.424-2.406a.158.158 0 01.205-.023l6.484 4.772a7.677 7.677 0 003.453 1.283c.108.012.2-.095.2-.23v-3.06c0-.117-.07-.212-.164-.227a5.028 5.028 0 01-2.027-.807l-5.613-4.064c-.117-.078-.132-.279-.028-.381z'],
  ];
  const PLAIN_MARK = 'M12 2l8.7 5v10L12 22l-8.7-5V7zm0 2.3L6.3 7.6 12 10.9l5.7-3.3zM5.3 9.3v6.5l5.7 3.3v-6.5zm13.4 0L13 12.6v6.5l5.7-3.3z';

  function modelMarkHTML(o) {
    const [maker, , path] = MODEL_MARKS.find(([, re]) => re.test(o.id + ' ' + o.label)) || ['', null, PLAIN_MARK];
    return `<svg class="model-mark ${maker}" viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd" aria-hidden="true"><path d="${path}"/></svg>`;
  }

  // "GLM 5.3 · local": the part after the dot is said more quietly.
  function modelLabelHTML(o) {
    const [name, ...rest] = String(o.label).split(' · ');
    return modelMarkHTML(o) + esc(name) + (rest.length ? ` <small>${esc(rest.join(' · '))}</small>` : '');
  }

  function syncModelPicker() {
    const data = workModels();
    const pick = !!data && data.options.length > 1;
    btnModel.hidden = !pick;
    btnModel.disabled = !(state.connected && state.hostOnline);
    document.documentElement.classList.toggle('model-picker', pick);
    if (!pick || btnModel.disabled) closeModelMenu();
    if (!pick) { modelKey = ''; return; }
    const current = data.selectedOpt;
    const key = JSON.stringify([current.id, data.options.map(o => [o.id, o.label])]);
    if (key === modelKey) return;
    modelKey = key;
    $('modelName').innerHTML = modelLabelHTML(current);
    btnModel.title = 'Model: ' + current.label;
    btnModel.setAttribute('aria-label', 'Model: ' + current.label);
    modelMenu.innerHTML = data.options.map(o =>
      `<button type="button" role="menuitemradio" tabindex="-1" data-model="${esc(o.id)}" aria-checked="${o.id === current.id}"><span>${modelLabelHTML(o)}</span></button>`).join('');
  }

  function openModelMenu() {
    modelMenu.hidden = false;
    btnModel.setAttribute('aria-expanded', 'true');
    modelMenu.querySelector('[aria-checked="true"]')?.focus();
  }

  function closeModelMenu() {
    if (modelMenu.hidden) return;
    modelMenu.hidden = true;
    btnModel.setAttribute('aria-expanded', 'false');
  }

  btnModel.onclick = () => { if (modelMenu.hidden) openModelMenu(); else closeModelMenu(); };
  modelMenu.onclick = ev => {
    const row = ev.target.closest('[data-model]');
    if (!row) return;
    closeModelMenu();
    // Back to writing, except where that would raise the on-screen keyboard.
    (matchMedia('(hover: hover)').matches ? elInput : btnModel).focus({preventScroll: true});
    if (row.getAttribute('aria-checked') === 'true' || !state.task) return;
    const opt = workModels().options.find(o => o.id === row.dataset.model);
    if (!opt) return;
    const reqId = nextReqId();
    state.bgActionReqIds.set(reqId, {kind: 'pick_model'});
    sendWS({type: 'set_model', req_id: reqId, task_id: state.task.id, ...resolveModelEffort(opt, opt.default_effort)});
  };
  modelMenu.onkeydown = ev => {
    const rows = [...modelMenu.children], at = rows.indexOf(document.activeElement);
    const next = {ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: -1}[ev.key];
    if (next !== undefined) { ev.preventDefault(); rows.at(next % rows.length)?.focus(); }
    else if (ev.key === 'Tab') closeModelMenu();
  };
  document.addEventListener('keydown', ev => {
    if (ev.key !== 'Escape' || modelMenu.hidden) return;
    ev.preventDefault(); ev.stopPropagation();
    closeModelMenu();
    btnModel.focus({preventScroll: true});
  }, true);
  document.addEventListener('pointerdown', ev => {
    if (!modelMenu.hidden && !modelMenu.contains(ev.target) && !btnModel.contains(ev.target)) closeModelMenu();
  }, true);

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
    if (t === 'mcp') return 'MCP';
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
      workDetailItem = null;
      workDetailLastKey = '';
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
    if ($('hqCronTab')) $('hqCronTab').textContent = 'Cron';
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
    if (on) {
      renderWorkTodos();
    }
    if (on && pendingWorkOAuthCallback && state.connected && state.hostOnline) {
      flushPendingWorkOAuthCallback();
    }
  }

  const handledWorkOAuthStates = new Set();
  let activeWorkOAuthName = '';
  let activeWorkOAuthPopup = null;

  function workOAuthRedirectURI() {
    return location.origin + '/oauth/callback';
  }

  function isStandaloneMobileOAuth() {
    const standalone = window.navigator.standalone === true || matchMedia('(display-mode: standalone)').matches;
    const narrowTouch = matchMedia('(pointer: coarse) and (max-width: 768px)').matches;
    return standalone || narrowTouch;
  }

  function handleWorkConnectResult(msg, bgAct) {
    const popup = bgAct?.popup || null;
    if (!msg.ok) {
      if (popup && !popup.closed) { try { popup.close(); } catch (_) {} }
      renderWorkToolsDialog();
      showToast('Error: ' + (msg.error || 'Could not start sign-in'));
      return;
    }
    if (msg.auth_type === 'oauth' && msg.message) {
      activeWorkOAuthName = msg.name || bgAct?.name || '';
      activeWorkOAuthPopup = popup;
      const authURL = String(msg.message);
      if (popup && !popup.closed) {
        try {
          popup.location.href = authURL;
          popup.focus();
          renderWorkToolsDialog();
          showToast('Complete sign-in in the pop-up window');
          return;
        } catch (_) {}
      }
      if (!isStandaloneMobileOAuth()) {
        const win = window.open(authURL, 'dxh_work_oauth', 'popup,width=560,height=720');
        if (win) {
          activeWorkOAuthPopup = win;
          renderWorkToolsDialog();
          showToast('Complete sign-in in the pop-up window');
          return;
        }
      }
      window.location.assign(authURL);
      return;
    }
    if (popup && !popup.closed) { try { popup.close(); } catch (_) {} }
  }

  function receiveWorkOAuthCallback(payload) {
    if (!payload || typeof payload !== 'object') return;
    const code = String(payload.code || '').trim();
    const oauthState = String(payload.state || '').trim();
    const err = String(payload.error || '').trim();
    const errDesc = String(payload.error_description || '').trim();
    const dedupeKey = oauthState || (err + ':' + code);
    if (dedupeKey && handledWorkOAuthStates.has(dedupeKey)) return;
    if (dedupeKey) handledWorkOAuthStates.add(dedupeKey);

    if (activeWorkOAuthPopup && !activeWorkOAuthPopup.closed) {
      try { activeWorkOAuthPopup.close(); } catch (_) {}
    }
    activeWorkOAuthPopup = null;

    if (err) {
      renderWorkToolsDialog();
      showToast('Sign-in cancelled: ' + (errDesc || err));
      return;
    }
    if (!code || !oauthState) return;
    if (!isWorkMode() || !state.connected || !state.hostOnline) {
      pendingWorkOAuthCallback = { code, state: oauthState, error: '', error_description: '' };
      return;
    }
    submitWorkOAuthComplete(activeWorkOAuthName, code, oauthState);
  }

  function flushPendingWorkOAuthCallback() {
    const cb = pendingWorkOAuthCallback;
    if (!cb) return;
    pendingWorkOAuthCallback = null;
    receiveWorkOAuthCallback(cb);
  }

  function submitWorkOAuthComplete(name, code, oauthState) {
    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        renderWorkToolsDialog();
        showToast('Timed out completing sign-in — try again');
      }
    }, 25000);
    state.bgActionReqIds.set(reqId, { kind: 'work_oauth_complete', name, timer });
    if (!sendWS({
      type: 'work_oauth_complete',
      req_id: reqId,
      name: name || '',
      oauth_code: code,
      oauth_state: oauthState,
    })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      pendingWorkOAuthCallback = { code, state: oauthState, error: '', error_description: '' };
      showToast('Reconnecting to finish sign-in…');
    } else {
      showToast('Completing sign-in…');
    }
  }

  function handleWorkOAuthCompleteResult(msg) {
    activeWorkOAuthName = '';
    if (msg.ok) {
      renderWorkToolsDialog();
      showToast(msg.message || 'Connected');
    } else {
      renderWorkToolsDialog();
      showToast('Error: ' + (msg.error || 'Could not complete sign-in'));
    }
  }

  window.addEventListener('message', ev => {
    if (ev.origin !== location.origin) return;
    if (ev.data && ev.data.type === 'dxh_work_oauth_callback') {
      receiveWorkOAuthCallback(ev.data);
    }
  });
  if (typeof BroadcastChannel === 'function') {
    try {
      const oauthCh = new BroadcastChannel('dxh_work_oauth');
      oauthCh.onmessage = ev => {
        if (ev?.data?.type === 'dxh_work_oauth_callback') {
          try { oauthCh.postMessage({ type: 'dxh_work_oauth_ack', state: ev.data.state || '' }); } catch (_) {}
          receiveWorkOAuthCallback(ev.data);
        }
      };
    } catch (_) {}
  }

  let workToolsTab = 'all';
  let workToolsQuery = '';
  let workDetailItem = null; // { kind: 'integration' | 'skill', name: string }
  let workDetailLastKey = '';

  const workAdminState = {
    mode: 'list', // 'list' | 'edit'
    editingName: '', // non-empty when editing an existing integration
    type: 'cli',
    saving: false,
    detecting: false,
    detected: false,
    addMode: 'catalog', // 'catalog' (Google/Slack picker) | 'install' (curl | sh) | 'manual' (MCP / custom JSON)
    selectedPreset: '',
    editOAuthCreds: false,
    runningScript: false,
    detectNote: '',
    detectOutput: '',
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
    workAdminState.addMode = 'catalog';
    workAdminState.selectedPreset = '';
    workAdminState.editOAuthCreds = false;
    workAdminState.saving = false;
    workAdminState.detecting = false;
    workAdminState.detected = false;
    workAdminState.runningScript = false;
    workAdminState.detectNote = '';
    workAdminState.detectOutput = '';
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
    workAdminState.type = cfg?.type || 'http';
    workAdminState.addMode = cfg ? 'manual' : 'catalog';
    workAdminState.selectedPreset = '';
    workAdminState.editOAuthCreds = false;
    workAdminState.saving = false;
    workAdminState.detecting = false;
    workAdminState.detected = false;
    workAdminState.runningScript = false;
    workAdminState.detectNote = '';
    workAdminState.detectOutput = '';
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
      allow_subcommands: ['create', 'update', 'delete'],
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
    mcp: {
      name: 'linear',
      label: 'Linear',
      description: 'Search and update Linear issues via Remote MCP',
      type: 'mcp',
      mcp_url: 'https://mcp.linear.app/mcp',
      mcp_auth: 'oauth',
    },
    skill: {
      name: 'weekly-report',
      label: 'Weekly Report',
      description: 'Step-by-step guide for generating weekly reports',
      type: 'skill',
      skill: 'weekly-report/SKILL.md',
    },
  };

  const WORK_MCP_PRESETS = [
    { id: 'linear', label: 'Linear', url: 'https://mcp.linear.app/mcp' },
    { id: 'notion', label: 'Notion', url: 'https://mcp.notion.com/mcp' },
    { id: 'github', label: 'GitHub', url: 'https://api.githubcopilot.com/mcp/' },
    { id: 'atlassian', label: 'Atlassian', url: 'https://mcp.atlassian.com/v1/mcp' },
    { id: 'sentry', label: 'Sentry', url: 'https://mcp.sentry.dev/mcp' },
    { id: 'stripe', label: 'Stripe', url: 'https://mcp.stripe.com' },
    { id: 'slack', label: 'Slack MCP', url: 'https://mcp.slack.com/mcp' },
    { id: 'figma', label: 'Figma', url: 'https://mcp.figma.com/mcp' },
  ];

  const WORK_OAUTH_PRESETS = {
    'google-calendar': {
      id: 'google-calendar',
      group: 'Google Workspace',
      provider: 'google',
      providerLabel: 'Google',
      apiName: 'Google Calendar API',
      label: 'Google Calendar',
      tagline: 'View upcoming events and create calendar invites',
      icon: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="18" rx="3"/><path d="M16 2v4M8 2v4M3 10h18M8 14h.01M12 14h.01M16 14h.01M8 18h.01M12 18h.01"/></svg>',
      config: {
        name: 'google-calendar',
        label: 'Google Calendar',
        description: 'View upcoming events and create calendar invites with your Google account',
        type: 'http',
        base_url: 'https://www.googleapis.com/calendar/v3',
        oauth: {
          provider: 'google',
          authorize_url: 'https://accounts.google.com/o/oauth2/v2/auth',
          token_url: 'https://oauth2.googleapis.com/token',
          revoke_url: 'https://oauth2.googleapis.com/revoke',
          userinfo_url: 'https://www.googleapis.com/oauth2/v3/userinfo',
          userinfo_field: 'email',
          scopes: ['openid', 'email', 'https://www.googleapis.com/auth/calendar.readonly', 'https://www.googleapis.com/auth/calendar.events'],
          extra_auth_params: { access_type: 'offline', prompt: 'consent' },
        },
        endpoints: [
          {
            name: 'list_events',
            method: 'GET',
            path: '/calendars/primary/events',
            description: 'List upcoming calendar events',
            rows_field: 'items',
            params: [
              { name: 'timeMin', in: 'query' },
              { name: 'timeMax', in: 'query' },
              { name: 'maxResults', in: 'query' },
              { name: 'singleEvents', in: 'query' },
              { name: 'orderBy', in: 'query' },
              { name: 'q', in: 'query' },
            ],
          },
          {
            name: 'get_event',
            method: 'GET',
            path: '/calendars/primary/events/{eventId}',
            description: 'Read details of one calendar event',
            params: [
              { name: 'eventId', in: 'path', required: true },
            ],
          },
          {
            name: 'create_event',
            method: 'POST',
            path: '/calendars/primary/events',
            description: 'Create a new calendar event',
            confirm: true,
            params: [
              { name: 'summary', in: 'body', required: true },
              { name: 'description', in: 'body' },
              { name: 'start', in: 'body', required: true },
              { name: 'end', in: 'body', required: true },
              { name: 'attendees', in: 'body' },
            ],
          },
        ],
      },
    },
    gmail: {
      id: 'gmail',
      group: 'Google Workspace',
      provider: 'google',
      providerLabel: 'Google',
      apiName: 'Gmail API',
      label: 'Gmail',
      tagline: 'Search threads, read emails, and create drafts',
      icon: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="5" width="18" height="14" rx="2.5"/><path d="m3 7 9 6 9-6"/></svg>',
      config: {
        name: 'gmail',
        label: 'Gmail',
        description: 'Search threads, read emails, and create Gmail drafts with your Google account',
        type: 'http',
        base_url: 'https://gmail.googleapis.com/gmail/v1',
        oauth: {
          provider: 'google',
          authorize_url: 'https://accounts.google.com/o/oauth2/v2/auth',
          token_url: 'https://oauth2.googleapis.com/token',
          revoke_url: 'https://oauth2.googleapis.com/revoke',
          userinfo_url: 'https://www.googleapis.com/oauth2/v3/userinfo',
          userinfo_field: 'email',
          scopes: ['openid', 'email', 'https://www.googleapis.com/auth/gmail.readonly', 'https://www.googleapis.com/auth/gmail.compose'],
          extra_auth_params: { access_type: 'offline', prompt: 'consent' },
        },
        endpoints: [
          {
            name: 'list_messages',
            method: 'GET',
            path: '/users/me/messages',
            description: 'Search or list recent Gmail messages',
            rows_field: 'messages',
            params: [
              { name: 'q', in: 'query' },
              { name: 'maxResults', in: 'query' },
            ],
          },
          {
            name: 'get_message',
            method: 'GET',
            path: '/users/me/messages/{id}',
            description: 'Read a specific Gmail message by ID',
            params: [
              { name: 'id', in: 'path', required: true },
              { name: 'format', in: 'query' },
            ],
          },
          {
            name: 'list_threads',
            method: 'GET',
            path: '/users/me/threads',
            description: 'Search or list recent Gmail threads',
            rows_field: 'threads',
            params: [
              { name: 'q', in: 'query' },
              { name: 'maxResults', in: 'query' },
            ],
          },
          {
            name: 'get_thread',
            method: 'GET',
            path: '/users/me/threads/{id}',
            description: 'Read all messages in a Gmail thread',
            params: [
              { name: 'id', in: 'path', required: true },
              { name: 'format', in: 'query' },
            ],
          },
          {
            name: 'create_draft',
            method: 'POST',
            path: '/users/me/drafts',
            description: 'Create a Gmail draft (does not send)',
            confirm: false,
            params: [
              { name: 'message', in: 'body', required: true },
            ],
          },
        ],
      },
    },
    'google-drive': {
      id: 'google-drive',
      group: 'Google Workspace',
      provider: 'google',
      providerLabel: 'Google',
      apiName: 'Google Drive API',
      label: 'Google Drive',
      tagline: 'Search, read, and export Docs, Sheets & Drive files',
      icon: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3 4 17l3 4h10l3-4L12 3Z"/><path d="M7.5 11h9M10 17h4"/></svg>',
      config: {
        name: 'google-drive',
        label: 'Google Drive',
        description: 'Search and inspect Google Drive files with your Google account',
        type: 'http',
        base_url: 'https://www.googleapis.com/drive/v3',
        oauth: {
          provider: 'google',
          authorize_url: 'https://accounts.google.com/o/oauth2/v2/auth',
          token_url: 'https://oauth2.googleapis.com/token',
          revoke_url: 'https://oauth2.googleapis.com/revoke',
          userinfo_url: 'https://www.googleapis.com/oauth2/v3/userinfo',
          userinfo_field: 'email',
          scopes: ['openid', 'email', 'https://www.googleapis.com/auth/drive.readonly'],
          extra_auth_params: { access_type: 'offline', prompt: 'consent' },
        },
        endpoints: [
          {
            name: 'list_files',
            method: 'GET',
            path: '/files',
            description: 'Search Google Drive files',
            rows_field: 'files',
            params: [
              { name: 'q', in: 'query' },
              { name: 'pageSize', in: 'query' },
              { name: 'fields', in: 'query' },
              { name: 'orderBy', in: 'query' },
            ],
          },
          {
            name: 'get_file',
            method: 'GET',
            path: '/files/{fileId}',
            description: 'Get metadata for a Drive file',
            params: [
              { name: 'fileId', in: 'path', required: true },
              { name: 'fields', in: 'query' },
            ],
          },
          {
            name: 'export_file',
            method: 'GET',
            path: '/files/{fileId}/export',
            description: 'Export a Google Doc or Sheet as text/plain or text/csv',
            params: [
              { name: 'fileId', in: 'path', required: true },
              { name: 'mimeType', in: 'query', required: true },
            ],
          },
        ],
      },
    },
    slack: {
      id: 'slack',
      group: 'Team Chat',
      provider: 'slack',
      providerLabel: 'Slack',
      apiName: 'Slack App',
      label: 'Slack',
      tagline: 'Search messages, read channels & threads, and post updates',
      icon: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 3v18M16 3v18M3 8h18M3 16h18"/></svg>',
      config: {
        name: 'slack',
        label: 'Slack',
        description: 'Search Slack messages, browse channels, and post updates as yourself',
        type: 'http',
        base_url: 'https://slack.com/api',
        oauth: {
          provider: 'slack',
          authorize_url: 'https://slack.com/oauth/v2/authorize',
          token_url: 'https://slack.com/api/oauth.v2.access',
          revoke_url: 'https://slack.com/api/auth.revoke',
          userinfo_url: 'https://slack.com/api/auth.test',
          userinfo_field: 'user',
          extra_auth_params: { user_scope: 'channels:read,channels:history,groups:read,groups:history,im:read,im:history,mpim:read,mpim:history,users:read,search:read,chat:write' },
          token_field: 'authed_user.access_token',
          refresh_token_field: 'authed_user.refresh_token',
        },
        endpoints: [
          {
            name: 'search_messages',
            method: 'GET',
            path: '/search.messages',
            description: 'Search Slack messages visible to the user',
            params: [
              { name: 'query', in: 'query', required: true },
              { name: 'count', in: 'query' },
              { name: 'sort', in: 'query' },
            ],
          },
          {
            name: 'list_channels',
            method: 'GET',
            path: '/conversations.list',
            description: 'List Slack channels and DMs',
            rows_field: 'channels',
            params: [
              { name: 'types', in: 'query' },
              { name: 'limit', in: 'query' },
              { name: 'exclude_archived', in: 'query' },
            ],
          },
          {
            name: 'channel_history',
            method: 'GET',
            path: '/conversations.history',
            description: 'Read recent messages in a Slack channel or DM',
            rows_field: 'messages',
            params: [
              { name: 'channel', in: 'query', required: true },
              { name: 'limit', in: 'query' },
              { name: 'oldest', in: 'query' },
            ],
          },
          {
            name: 'thread_replies',
            method: 'GET',
            path: '/conversations.replies',
            description: 'Read replies in a Slack thread',
            rows_field: 'messages',
            params: [
              { name: 'channel', in: 'query', required: true },
              { name: 'ts', in: 'query', required: true },
              { name: 'limit', in: 'query' },
            ],
          },
          {
            name: 'list_users',
            method: 'GET',
            path: '/users.list',
            description: 'List workspace members to resolve user names',
            rows_field: 'members',
            params: [
              { name: 'limit', in: 'query' },
            ],
          },
          {
            name: 'post_message',
            method: 'POST',
            path: '/chat.postMessage',
            description: 'Post a message to a Slack channel or DM',
            confirm: true,
            params: [
              { name: 'channel', in: 'body', required: true },
              { name: 'text', in: 'body', required: true },
              { name: 'thread_ts', in: 'body' },
            ],
          },
        ],
      },
    },
  };

  const WORK_CATALOG_GROUPS = [
    { title: 'Google Workspace', provider: 'google', items: ['google-calendar', 'gmail', 'google-drive'] },
    { title: 'Team Chat', provider: 'slack', items: ['slack'] },
  ];

  const WORK_CHEVRON_SVG = '<svg class="work-tool-chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m9 6 6 6-6 6"/></svg>';

  const WORK_SKILL_ICONS = {
    markfile: {
      tone: 'mono',
      svg: '<svg viewBox="76 76 360 360" fill="currentColor" aria-hidden="true"><path d="M104 112h60l84 76q8 8 16 0l72-72v68q0 16 16 16h64v192q0 8-8 8h-80q-8 0-8-8V284l-56 52q-8 8-16 0l-56-52v108q0 8-8 8h-80q-8 0-8-8V120q0-8 8-8Z M352 112l64 72h-56q-8 0-8-8Z"/></svg>',
    },
    microset: {
      tone: 'microset',
      svg: '<svg viewBox="-8 -8 181 181" fill="currentColor" aria-hidden="true"><path d="M82.82 104.39C95.54 104.39 105.85 94.08 105.85 81.36C105.85 68.64 95.54 58.33 82.82 58.33C70.1 58.33 59.79 68.64 59.79 81.36C59.79 94.08 70.1 104.39 82.82 104.39Z"/><path d="M22.61 25.76C35.74 11.9 53.26 3.03 72.2 .65C91.14 -1.74 110.32 2.52 126.47 12.69C132 16.18 133.66 23.49 130.18 29.03C126.69 34.56 119.38 36.22 113.85 32.73C102.33 25.48 88.66 22.45 75.16 24.14C61.66 25.84 49.16 32.17 39.81 42.05C30.45 51.93 24.8 64.74 23.83 78.32C22.87 91.89 26.63 105.38 34.5 116.48C42.36 127.59 53.83 135.63 66.95 139.22C80.07 142.82 94.04 141.76 106.47 136.21C118.89 130.67 129.01 120.99 135.1 108.82C141.19 96.65 142.87 82.74 139.85 69.47C138.41 63.1 142.4 56.75 148.78 55.3C155.16 53.85 161.5 57.85 162.95 64.23C167.18 82.84 164.82 102.34 156.28 119.41C147.74 136.48 133.55 150.06 116.12 157.84C98.69 165.62 79.1 167.11 60.69 162.07C42.28 157.02 26.19 145.75 15.16 130.17C4.14 114.59 -1.15 95.67 .21 76.63C1.57 57.59 9.48 39.61 22.61 25.76Z"/></svg>',
    },
    vaca: {
      tone: 'vaca',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2.5v2.2M12 19.3v2.2M4.9 4.9l1.6 1.6M17.5 17.5l1.6 1.6M2.5 12h2.2M19.3 12h2.2M4.9 19.1l1.6-1.6M17.5 6.5l1.6-1.6"/></svg>',
    },
    'web-search': {
      tone: 'web',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M3.6 9h16.8M3.6 15h16.8M12 3a13.5 13.5 0 0 0 0 18M12 3a13.5 13.5 0 0 1 0 18"/></svg>',
    },
    'google-calendar': { tone: 'gcal', svg: WORK_OAUTH_PRESETS['google-calendar'].icon },
    gmail: { tone: 'gmail', svg: WORK_OAUTH_PRESETS.gmail.icon },
    'google-drive': { tone: 'gdrive', svg: WORK_OAUTH_PRESETS['google-drive'].icon },
    slack: { tone: 'slack', svg: WORK_OAUTH_PRESETS.slack.icon },
    linear: {
      tone: 'linear',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M5.5 14.5 9.5 18.5M4.5 10.5 13.5 19.5"/></svg>',
    },
    notion: {
      tone: 'mono',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="4" y="3" width="16" height="18" rx="2.5"/><path d="M9 16V8l6 8V8"/></svg>',
    },
    github: {
      tone: 'mono',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="6" cy="6" r="2.5"/><circle cx="18" cy="6" r="2.5"/><circle cx="6" cy="18" r="2.5"/><path d="M6 8.5v7M18 8.5c0 4-3 5.5-12 5.5"/></svg>',
    },
    atlassian: {
      tone: 'gcal',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3 3.5 19h5.2L12 12.2 15.3 19h5.2L12 3Z"/></svg>',
    },
    sentry: {
      tone: 'slack',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 4 3.5 19h17L12 4Z"/><path d="M12 10v4M12 17h.01"/></svg>',
    },
    stripe: {
      tone: 'microset',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="5" width="18" height="14" rx="2.5"/><path d="M3 10h18M7 15h4"/></svg>',
    },
    figma: {
      tone: 'gmail',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9 3h3v6H9a3 3 0 0 1 0-6ZM12 3h3a3 3 0 0 1 0 6h-3V3ZM9 9h3v6H9a3 3 0 0 1 0-6ZM12 12a3 3 0 1 1 6 0 3 3 0 0 1-6 0ZM9 15h3v3a3 3 0 1 1-3-3Z"/></svg>',
    },
    database: {
      tone: 'microset',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><ellipse cx="12" cy="6" rx="7.5" ry="3"/><path d="M4.5 6v12c0 1.66 3.36 3 7.5 3s7.5-1.34 7.5-3V6M4.5 12c0 1.66 3.36 3 7.5 3s7.5-1.34 7.5-3"/></svg>',
    },
    sheet: {
      tone: 'gdrive',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M3 10h18M3 15h18M9 4v16"/></svg>',
    },
    guide: {
      tone: 'guide',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8Z"/><path d="M14 3v5h5M9 13h6M9 17h4"/></svg>',
    },
    mcp: {
      tone: 'mcp',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 22v-5M9 8V2M15 8V2M18 8v5a6 6 0 0 1-12 0V8Z"/></svg>',
    },
    http: {
      tone: 'http',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>',
    },
    cli: {
      tone: 'mono',
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="m7.5 9.5 3 2.5-3 2.5M12.5 14.5h4"/></svg>',
    },
  };

  function resolveWorkSkillIcon(item, kind) {
    const key = String(item?.name || '').trim().toLowerCase().replace(/_/g, '-');
    if (WORK_SKILL_ICONS[key]) return WORK_SKILL_ICONS[key];
    const hay = `${key} ${String(item?.label || '').toLowerCase()}`;
    if (/\bmarkfile\b/.test(hay)) return WORK_SKILL_ICONS.markfile;
    if (/\bmicroset\b/.test(hay)) return WORK_SKILL_ICONS.microset;
    if (/\bvaca\b|time.?off|vacation|\bpto\b/.test(hay)) return WORK_SKILL_ICONS.vaca;
    if (/web.?search|\bsearch\b/.test(hay)) return WORK_SKILL_ICONS['web-search'];
    if (/calendar|\bgcal\b/.test(hay)) return WORK_SKILL_ICONS['google-calendar'];
    if (/\bgmail\b|\bmail\b|email/.test(hay)) return WORK_SKILL_ICONS.gmail;
    if (/\bdrive\b|gdrive/.test(hay)) return WORK_SKILL_ICONS['google-drive'];
    if (/\bslack\b/.test(hay)) return WORK_SKILL_ICONS.slack;
    if (/\blinear\b/.test(hay)) return WORK_SKILL_ICONS.linear;
    if (/\bnotion\b/.test(hay)) return WORK_SKILL_ICONS.notion;
    if (/\bgithub\b/.test(hay)) return WORK_SKILL_ICONS.github;
    if (/atlassian|\bjira\b|confluence/.test(hay)) return WORK_SKILL_ICONS.atlassian;
    if (/\bsentry\b/.test(hay)) return WORK_SKILL_ICONS.sentry;
    if (/\bstripe\b/.test(hay)) return WORK_SKILL_ICONS.stripe;
    if (/\bfigma\b/.test(hay)) return WORK_SKILL_ICONS.figma;
    if (/postgres|mysql|duckdb|bigquery|snowflake|\bsql\b|database/.test(hay)) return WORK_SKILL_ICONS.database;
    if (/sheet|excel|\bcsv\b|airtable/.test(hay)) return WORK_SKILL_ICONS.sheet;
    if (kind === 'skill' || item?.type === 'skill') return WORK_SKILL_ICONS.guide;
    if (item?.type === 'mcp') return WORK_SKILL_ICONS.mcp;
    if (item?.type === 'http') return WORK_SKILL_ICONS.http;
    return WORK_SKILL_ICONS.cli;
  }

  function workSkillIconHTML(item, kind, sizeClass = '') {
    const ic = resolveWorkSkillIcon(item, kind);
    const cls = `work-tool-icon tone-${ic.tone}${sizeClass ? ' ' + sizeClass : ''}`;
    return `<span class="${cls}" aria-hidden="true">${ic.svg}</span>`;
  }

  const WORK_SKILL_AGENT_PROMPT = [
    'Generate a DXH Work skill JSON config (and optional bash setup script) for <TOOL_NAME>.',
    'Required top-level fields:',
    '- name: lowercase id ([a-z0-9_-]+)',
    '- label: display name',
    '- description: one-line summary for team members',
    '- type: "cli" | "http" | "skill"',
    'For type="cli": command, optional skill (SKILL.md path), per_user_config (bool), device_auth ({server_url, start_path, token_path, verify_path, config_rel_path, logout_command}), env_passthrough (non-secret env vars).',
    'List each permitted CLI command once. Use read_only_subcommands for reads, allow_subcommands for routine actions like creating a draft (automatic in Auto mode), and confirm_subcommands for sensitive actions such as deleting, sharing or publishing (always ask).',
    'For type="http": base_url, optional auth_header/auth_env, endpoints ([{name, method, path, description, confirm, read_only (a POST that changes nothing, e.g. search), rows_field (response key holding the result list), params:[{name, in:"query"|"path"|"body", required}]}]).',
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
    const t = String(obj.type || (obj.command ? 'cli' : obj.mcp_url ? 'mcp' : obj.base_url ? 'http' : obj.skill ? 'skill' : '')).trim().toLowerCase();
    if (t === 'cli') {
      if (!String(obj.command || '').trim()) return { ok: false, msg: 'CLI skill requires "command"' };
      const ro = Array.isArray(obj.read_only_subcommands) ? obj.read_only_subcommands.length : 0;
      const al = Array.isArray(obj.allow_subcommands) ? obj.allow_subcommands.length : 0;
      const cf = Array.isArray(obj.confirm_subcommands) ? obj.confirm_subcommands.length : 0;
      if (ro + al + cf === 0) return { ok: false, msg: 'Add read_only_subcommands, allow_subcommands, or confirm_subcommands' };
    } else if (t === 'mcp') {
      const u = String(obj.mcp_url || '').trim();
      if (!u) return { ok: false, msg: 'Remote MCP requires "mcp_url"' };
      if (!/^https:\/\//i.test(u) && !/^http:\/\/(localhost|127\.0\.0\.1|\[::1\])(?::\d+)?(\/|$)/i.test(u)) {
        return { ok: false, msg: '"mcp_url" must use https://' };
      }
    } else if (t === 'http') {
      if (!String(obj.base_url || '').trim()) return { ok: false, msg: 'HTTP skill requires "base_url"' };
      if (!Array.isArray(obj.endpoints) || obj.endpoints.length === 0) return { ok: false, msg: 'HTTP skill requires non-empty "endpoints"' };
    } else if (t === 'skill') {
      if (!String(obj.skill || '').trim()) return { ok: false, msg: 'Guide requires "skill" path' };
    } else {
      return { ok: false, msg: 'Set "type" to "cli", "mcp", "http", or "skill"' };
    }
    return { ok: true, msg: `Valid ${t.toUpperCase()} config`, obj };
  }

  function workSkillMetaText(config) {
    if (!config || typeof config !== 'object') return '';
    const t = String(config.type || (config.command ? 'cli' : config.mcp_url ? 'mcp' : config.base_url ? 'http' : config.skill ? 'skill' : '')).trim().toLowerCase();
    const parts = [];
    if (t === 'cli') {
      parts.push('CLI');
      if (config.command) parts.push(String(config.command));
      if (config.skill) parts.push('SKILL.md');
      const reads = Array.isArray(config.read_only_subcommands) ? config.read_only_subcommands.length : 0;
      if (reads) parts.push(`${reads} read-only`);
      if (config.device_auth || config.per_user_config) parts.push('per-user sign-in');
    } else if (t === 'mcp') {
      parts.push('Remote MCP');
      if (config.mcp_url) parts.push(String(config.mcp_url).replace(/^https?:\/\//, ''));
      const reads = Array.isArray(config.read_only_tools) ? config.read_only_tools.length : 0;
      if (reads) parts.push(`${reads} read-only`);
      if (config.mcp_auth === 'oauth' || config.oauth || (!config.auth_env && config.mcp_auth !== 'none')) parts.push('per-user OAuth');
      else if (config.auth_env) parts.push('server key');
    } else if (t === 'http') {
      parts.push('HTTP API');
      if (config.base_url) parts.push(String(config.base_url).replace(/^https?:\/\//, ''));
      const eps = Array.isArray(config.endpoints) ? config.endpoints.length : 0;
      if (eps) parts.push(`${eps} endpoint${eps === 1 ? '' : 's'}`);
      if (config.oauth) parts.push('per-user OAuth');
    } else if (t === 'skill') {
      parts.push('Guide');
      if (config.skill) parts.push(String(config.skill).split('/').slice(-2).join('/'));
    }
    return parts.join(' · ');
  }

  // Edit action confirmations in the JSON draft (CLI subcommands, MCP tools, and mutating HTTP endpoints).
  // Saving still goes through the normal admin validation and live catalog update.
  function renderWorkAutoActions(config, editor) {
    const section = $('waAutoActions');
    const list = $('waAutoList');
    if (!section || !list) return;
    section.hidden = true;
    list.replaceChildren();
    if (!config) return;
    const t = String(config.type || (config.command ? 'cli' : config.mcp_url ? 'mcp' : config.base_url ? 'http' : '')).trim().toLowerCase();
    if (t === 'http') {
      const eps = Array.isArray(config.endpoints) ? config.endpoints : [];
      const mutating = eps.filter(ep => ep && ep.name && String(ep.method || 'GET').toUpperCase() !== 'GET' && !ep.read_only);
      if (!mutating.length) return;
      section.hidden = false;
      const refresh = () => {
        const checked = list.querySelectorAll('input:checked').length;
        const cnt = $('waAutoCount');
        if (cnt) cnt.textContent = checked + ' of ' + mutating.length;
        const allBtn = $('btnWorkAutoAll');
        const noneBtn = $('btnWorkAutoNone');
        if (allBtn) allBtn.disabled = checked === mutating.length;
        if (noneBtn) noneBtn.disabled = checked === 0;
      };
      const setAll = selected => {
        for (const ep of mutating) ep.confirm = !selected;
        list.querySelectorAll('input[type="checkbox"]').forEach(cb => { cb.checked = selected; });
        editor.value = JSON.stringify(config, null, 2);
        refresh();
      };
      const allBtn = $('btnWorkAutoAll');
      const noneBtn = $('btnWorkAutoNone');
      if (allBtn?.parentElement) allBtn.parentElement.hidden = mutating.length < 2;
      if (allBtn) allBtn.onclick = () => setAll(true);
      if (noneBtn) noneBtn.onclick = () => setAll(false);
      for (const ep of mutating) {
        const label = document.createElement('label');
        label.className = 'work-action-pill';
        const box = document.createElement('input');
        box.type = 'checkbox';
        box.checked = !ep.confirm;
        box.onchange = () => {
          ep.confirm = !box.checked;
          editor.value = JSON.stringify(config, null, 2);
          refresh();
        };
        const text = document.createElement('span');
        text.textContent = ep.name;
        label.append(box, text);
        list.append(label);
      }
      refresh();
      return;
    }
    if (t !== 'cli' && t !== 'mcp') return;
    const roKey = t === 'mcp' ? 'read_only_tools' : 'read_only_subcommands';
    const allowKey = t === 'mcp' ? 'allow_tools' : 'allow_subcommands';
    const confirmKey = t === 'mcp' ? 'confirm_tools' : 'confirm_subcommands';
    const groups = [roKey, allowKey, confirmKey];
    const valid = items => Array.isArray(items) && items.every(s => typeof s === 'string');
    if (!groups.every(key => config[key] == null || valid(config[key]))) return;
    const normalize = s => s.trim().replace(/\s+/g, ' ');
    const [reads, allowed, confirmed] = groups.map(key => new Set((config[key] || []).map(normalize)));
    const extraMcpMutating = t === 'mcp' && Array.isArray(config.mcp_tools)
      ? config.mcp_tools.filter(spec => spec && spec.name && !spec.read_only).map(spec => normalize(spec.name))
      : [];
    const commands = [...new Set([...allowed, ...confirmed, ...extraMcpMutating])].filter(s => s && !reads.has(s)).sort();
    if (!commands.length) return;
    section.hidden = false;
    const refresh = () => {
      const checked = list.querySelectorAll('input:checked').length;
      const cnt = $('waAutoCount');
      if (cnt) cnt.textContent = checked + ' of ' + commands.length;
      const allBtn = $('btnWorkAutoAll');
      const noneBtn = $('btnWorkAutoNone');
      if (allBtn) allBtn.disabled = checked === commands.length;
      if (noneBtn) noneBtn.disabled = checked === 0;
    };
    const setAll = selected => {
      const cmdSet = new Set(commands);
      const target = selected ? allowKey : confirmKey;
      for (const key of [allowKey, confirmKey]) {
        const items = (config[key] || []).filter(s => !cmdSet.has(normalize(s)));
        if (key === target) items.push(...commands);
        if (items.length) config[key] = items;
        else delete config[key];
      }
      list.querySelectorAll('input[type="checkbox"]').forEach(cb => { cb.checked = selected; });
      editor.value = JSON.stringify(config, null, 2);
      refresh();
    };
    const allBtn = $('btnWorkAutoAll');
    const noneBtn = $('btnWorkAutoNone');
    if (allBtn?.parentElement) allBtn.parentElement.hidden = commands.length < 2;
    if (allBtn) allBtn.onclick = () => setAll(true);
    if (noneBtn) noneBtn.onclick = () => setAll(false);
    for (const command of commands) {
      const label = document.createElement('label');
      label.className = 'work-action-pill';
      const box = document.createElement('input');
      box.type = 'checkbox';
      box.checked = allowed.has(command) || (!confirmed.has(command) && t === 'cli');
      box.onchange = () => {
        const target = box.checked ? allowKey : confirmKey;
        for (const key of [allowKey, confirmKey]) {
          const items = (config[key] || []).filter(s => normalize(s) !== command);
          if (key === target) items.push(command);
          if (items.length) config[key] = items;
          else delete config[key];
        }
        editor.value = JSON.stringify(config, null, 2);
        refresh();
      };
      const text = document.createElement('span');
      text.textContent = command;
      label.append(box, text);
      list.append(label);
    }
    refresh();
  }

  function renderWorkAdminEditor(initialRec, opts = {}) {
    const dlg = $('workToolsDialog');
    const titleEl = $('workToolsTitle');
    const subEl = $('workToolsSub');
    const backBtn = $('btnWorkAdminBack');
    const addBtn = $('btnWorkAdminAdd');
    const editHeadBtn = $('btnWorkDetailEdit');
    const barEl = $('workToolsBar');
    const bodyEl = $('workToolsBody');
    const wrapEl = $('workToolsAdmin');
    if (!wrapEl) return;

    dlg?.classList.remove('skill-detail');
    dlg?.classList.add('admin-editing');
    if (backBtn) {
      backBtn.hidden = false;
      backBtn.textContent = '← Back';
    }
    if (addBtn) addBtn.hidden = true;
    if (editHeadBtn) {
      editHeadBtn.hidden = true;
      delete editHeadBtn.dataset.adminEdit;
    }
    if (barEl) barEl.hidden = true;
    if (bodyEl) bodyEl.hidden = true;
    wrapEl.hidden = false;

    const editing = !!workAdminState.editingName;
    const presetObj = !editing && workAdminState.selectedPreset ? WORK_OAUTH_PRESETS[workAdminState.selectedPreset] : null;
    const cfg = opts.configOverride || initialRec?.config || (presetObj ? structuredClone(presetObj.config) : null);
    const savedScript = opts.scriptOverride != null ? String(opts.scriptOverride) : String(initialRec?.setup_script || '');
    const savedMcpUrl = opts.mcpUrlOverride != null ? String(opts.mcpUrlOverride) : String(cfg?.mcp_url || '');
    const type = (cfg?.type || workAdminState.type || 'cli').toLowerCase();
    const isCatalogPicker = !editing && workAdminState.addMode === 'catalog' && !presetObj;
    const isInstallFlow = !editing && workAdminState.addMode === 'install';
    const isMcpFlow = !editing && workAdminState.addMode === 'mcp';
    const awaitingDetect = isInstallFlow && !workAdminState.detected;
    const awaitingMcpDiscover = isMcpFlow && !workAdminState.detected;
    const showDetailsForm = !isCatalogPicker && !awaitingDetect && !awaitingMcpDiscover;
    const oauthProvider = String(cfg?.oauth?.provider || presetObj?.provider || '').toLowerCase();
    const oauthProviderStatus = oauthProvider ? (state.workMode?.admin_oauth_providers?.[oauthProvider] || null) : null;
    const hasGuidedOAuth = showDetailsForm && type === 'http' && !!cfg?.oauth && (oauthProvider === 'google' || oauthProvider === 'slack');
    const showCredInputs = hasGuidedOAuth && (!oauthProviderStatus?.configured || workAdminState.editOAuthCreds);
    const openAdvanced = (!editing && workAdminState.addMode === 'manual') || (editing && !hasGuidedOAuth && (type === 'http' || type === 'mcp'));
    const showOAuthHint = !hasGuidedOAuth && (type === 'mcp' || (type === 'http' && !!cfg?.oauth));

    if (titleEl) {
      titleEl.textContent = editing
        ? `Edit ${cfg?.label || cfg?.name || workAdminState.editingName}`
        : presetObj ? `Add ${presetObj.label}` : 'Add skill';
    }
    if (subEl) subEl.textContent = 'for everyone on this server';

    const initialObj = cfg || WORK_SKILL_TEMPLATES[type] || WORK_SKILL_TEMPLATES.cli;
    const initialJSON = JSON.stringify(initialObj, null, 2);
    const initialLabel = String(initialObj.label || initialObj.name || '');
    const initialDesc = String(initialObj.description || '');
    const initialRunSetup = editing || workAdminState.detected ? false : Boolean(savedScript.trim());
    const adminMap = workAdminRecordMap();

    const catalogHtml = isCatalogPicker
      ? WORK_CATALOG_GROUPS.map(grp => {
          const pSt = state.workMode?.admin_oauth_providers?.[grp.provider];
          const badge = pSt?.configured
            ? `<span class="work-catalog-ready">✓ OAuth ready</span>`
            : '';
          const rows = grp.items.map(id => {
            const p = WORK_OAUTH_PRESETS[id];
            if (!p) return '';
            const installed = adminMap.has(id);
            return `<button type="button" class="work-catalog-row${installed ? ' is-added' : ''}" data-catalog-pick="${esc(id)}">` +
              `<span class="work-catalog-icon" aria-hidden="true">${p.icon}</span>` +
              `<span class="work-catalog-text">` +
                `<strong>${esc(p.label)}</strong>` +
                `<small>${esc(p.tagline)}</small>` +
              `</span>` +
              `<span class="work-catalog-action">${installed ? 'Added · Edit' : 'Set up →'}</span>` +
            `</button>`;
          }).join('');
          return `<div class="work-catalog-group">` +
            `<div class="work-catalog-head"><h3>${esc(grp.title)}</h3>${badge}</div>` +
            `<div class="work-catalog-list">${rows}</div>` +
          `</div>`;
        }).join('') +
        `<div class="work-admin-hint">Installing an internal CLI (<code>curl … | sh</code>), Remote MCP server, or custom HTTP API? Switch tabs above.</div>`
      : '';

    const guidedOAuthHtml = hasGuidedOAuth
      ? (() => {
          const pName = oauthProvider === 'google' ? 'Google' : 'Slack';
          const apiName = presetObj?.apiName || (oauthProvider === 'google' ? 'the Google API' : 'Slack');
          const hint = oauthProviderStatus?.client_id_hint || '';
          const steps = oauthProvider === 'google'
            ? `<ol class="work-oauth-steps">` +
                `<li>Open <strong>Google Cloud Console → APIs &amp; Services → Credentials</strong> (you can reuse your existing Sign in with Google OAuth Web Client).</li>` +
                `<li>Add the redirect URI below and enable <strong>${esc(apiName)}</strong> in that project.</li>` +
                `<li>Paste the Client ID &amp; Client Secret once — shared across Calendar, Gmail &amp; Drive.</li>` +
              `</ol>`
            : `<ol class="work-oauth-steps">` +
                `<li>Open <strong>api.slack.com/apps</strong> → your Slack app → <strong>OAuth &amp; Permissions</strong>.</li>` +
                `<li>Add the redirect URL below and add User Token Scopes (<code>channels:read</code>, <code>channels:history</code>, <code>groups:read</code>, <code>groups:history</code>, <code>im:read</code>, <code>im:history</code>, <code>users:read</code>, <code>search:read</code>, <code>chat:write</code>).</li>` +
                `<li>Paste your App Client ID &amp; Client Secret from <strong>Basic Information → App Credentials</strong>.</li>` +
              `</ol>`;
          return `<div class="work-oauth-card">` +
            `<div class="work-oauth-card-head">` +
              `<strong>${esc(pName)} OAuth credentials</strong>` +
              (oauthProviderStatus?.configured && !showCredInputs
                ? `<button type="button" class="work-tool-link-btn" id="btnWorkOAuthChangeCreds">Change</button>`
                : (oauthProviderStatus?.configured
                    ? `<button type="button" class="work-tool-link-btn" id="btnWorkOAuthCancelCreds">Keep saved</button>`
                    : '')) +
            `</div>` +
            (oauthProviderStatus?.configured && !showCredInputs
              ? `<div class="work-oauth-saved-row"><span class="work-dot ready" aria-hidden="true"></span><span>Using saved ${esc(pName)} credentials${hint ? ` (<code>${esc(hint)}</code>)` : ''}</span></div>`
              : `${steps}` +
                `<div class="work-oauth-cb-bar">` +
                  `<span>Redirect URI:</span><code>${esc(workOAuthRedirectURI())}</code>` +
                  `<button type="button" class="work-tool-link-btn" id="btnCopyOAuthCallback">Copy</button>` +
                `</div>` +
                `<div class="work-admin-field">` +
                  `<label for="waOAuthClientId">${esc(pName)} Client ID</label>` +
                  `<input type="text" id="waOAuthClientId" placeholder="${oauthProvider === 'google' ? '1234567890-abc.apps.googleusercontent.com' : '1234567890.9876543210'}" autocomplete="off" spellcheck="false">` +
                `</div>` +
                `<div class="work-admin-field">` +
                  `<label for="waOAuthClientSecret">${esc(pName)} Client Secret</label>` +
                  `<input type="password" id="waOAuthClientSecret" placeholder="${oauthProviderStatus?.has_secret ? 'Leave blank to keep saved secret' : 'Paste Client Secret (stored privately on server)'}" autocomplete="new-password" spellcheck="false">` +
                `</div>`) +
          `</div>`;
        })()
      : '';

    wrapEl.innerHTML = `<form id="workAdminForm" class="work-admin-form" novalidate>` +
      (!editing
        ? `<div class="work-tools-tabs" role="group" aria-label="Setup method">` +
            `<button type="button" class="work-tools-tab" data-admin-addmode="catalog" aria-pressed="${workAdminState.addMode === 'catalog'}">Integrations</button>` +
            `<button type="button" class="work-tools-tab" data-admin-addmode="install" aria-pressed="${workAdminState.addMode === 'install'}">Install CLI</button>` +
            `<button type="button" class="work-tools-tab" data-admin-addmode="mcp" aria-pressed="${workAdminState.addMode === 'mcp'}">Remote MCP</button>` +
            `<button type="button" class="work-tools-tab" data-admin-addmode="manual" aria-pressed="${workAdminState.addMode === 'manual'}">Custom</button>` +
          `</div>`
        : '') +
      catalogHtml +
      (awaitingDetect
        ? `<div class="work-admin-field">` +
            `<label for="waScript">Install command (bash, admin-only)</label>` +
            `<textarea id="waScript" rows="4" placeholder="curl -fsSL https://example.com/install.sh | sh" spellcheck="false">${esc(savedScript)}</textarea>` +
            `<div class="work-admin-hint">Paste the skill's install command. The server runs it in a clean env (no secrets), detects the installed CLI or <code>SKILL.md</code>, and drafts the setup for you to review before publishing.</div>` +
          `</div>` +
          `<div id="waFeedback" class="work-admin-feedback" hidden></div>` +
          `<div class="work-admin-actions">` +
            `<button type="button" class="opt-btn" id="btnWorkAdminCancel">Cancel</button>` +
            `<button type="button" class="opt-btn primary" id="btnWorkAdminDetect">Install &amp; detect</button>` +
          `</div>`
        : '') +
      (awaitingMcpDiscover
        ? `<div class="work-admin-field">` +
            `<label for="waMcpUrl">MCP server URL</label>` +
            `<input type="url" id="waMcpUrl" value="${esc(savedMcpUrl)}" placeholder="https://mcp.example.com/mcp" autocomplete="off" spellcheck="false">` +
            `<div class="work-admin-hint">Paste any Streamable HTTP MCP URL. DXH probes its tools and OAuth 2.1 metadata automatically. Each user connects with their own account.</div>` +
          `</div>` +
          `<details class="work-admin-section">` +
            `<summary>Optional server API key (instead of per-user OAuth)</summary>` +
            `<div class="work-admin-row">` +
              `<div class="work-admin-field">` +
                `<label for="waMcpAuthEnv">Env var name</label>` +
                `<input type="text" id="waMcpAuthEnv" placeholder="API_KEY_ENV" autocomplete="off" spellcheck="false">` +
              `</div>` +
              `<div class="work-admin-field">` +
                `<label for="waMcpAuthHeader">Header (optional)</label>` +
                `<input type="text" id="waMcpAuthHeader" placeholder="Authorization" autocomplete="off" spellcheck="false">` +
              `</div>` +
            `</div>` +
          `</details>` +
          `<div class="work-oauth-cb-bar">` +
            `<span>OAuth callback URL:</span><code>${esc(workOAuthRedirectURI())}</code>` +
            `<button type="button" class="work-tool-link-btn" id="btnCopyOAuthCallback">Copy</button>` +
          `</div>` +
          `<div id="waFeedback" class="work-admin-feedback" hidden></div>` +
          `<div class="work-admin-actions">` +
            `<button type="button" class="opt-btn" id="btnWorkAdminCancel">Cancel</button>` +
            `<button type="button" class="opt-btn primary" id="btnWorkAdminDiscoverMCP">Discover &amp; draft</button>` +
          `</div>`
        : '') +
      (showDetailsForm
        ? (presetObj
            ? `<button type="button" class="work-tool-link-btn work-catalog-back" id="btnWorkCatalogBack">← All integrations</button>`
            : '') +
          (workAdminState.detectNote
            ? `<div class="work-detect-banner">` +
                `<div>✓ ${esc(workAdminState.detectNote)}</div>` +
                (workAdminState.detectOutput
                  ? `<details class="work-detect-out"><summary>Install output</summary><pre class="work-admin-output">${esc(workAdminState.detectOutput)}</pre></details>`
                  : '') +
              `</div>`
            : '') +
          (!editing && workAdminState.addMode === 'manual'
            ? `<div class="work-admin-field">` +
                `<label>Starter template</label>` +
                `<div class="work-tools-tabs" role="group" aria-label="Skill template">` +
                  `<button type="button" class="work-tools-tab" data-admin-tpl="http" aria-pressed="${type === 'http'}">HTTP API</button>` +
                  `<button type="button" class="work-tools-tab" data-admin-tpl="mcp" aria-pressed="${type === 'mcp'}">Remote MCP</button>` +
                  `<button type="button" class="work-tools-tab" data-admin-tpl="cli" aria-pressed="${type === 'cli'}">CLI skill</button>` +
                  `<button type="button" class="work-tools-tab" data-admin-tpl="skill" aria-pressed="${type === 'skill'}">Guide (SKILL.md)</button>` +
                `</div>` +
              `</div>`
            : '') +
          guidedOAuthHtml +
          `<div class="work-admin-basic">` +
            `<div class="work-admin-field">` +
              `<label for="waLabel">Display name</label>` +
              `<input type="text" id="waLabel" value="${esc(initialLabel)}" placeholder="e.g. Markfile" autocomplete="off">` +
            `</div>` +
            `<div class="work-admin-field">` +
              `<label for="waDesc">Description</label>` +
              `<input type="text" id="waDesc" value="${esc(initialDesc)}" placeholder="One-line summary shown to teammates" autocomplete="off">` +
            `</div>` +
            `<div id="waMetaSummary" class="work-admin-meta-strip"></div>` +
            `<div id="waOAuthCallbackBar" class="work-oauth-cb-bar"${showOAuthHint ? '' : ' hidden'}>` +
              `<span>OAuth callback URL:</span><code>${esc(workOAuthRedirectURI())}</code>` +
              `<button type="button" class="work-tool-link-btn" id="btnCopyOAuthCallback">Copy</button>` +
            `</div>` +
          `</div>` +
          `<details class="work-admin-section" id="waAutoActions" open hidden>` +
            `<summary>Automatic actions <span class="work-admin-status" id="waAutoCount"></span></summary>` +
            `<div class="work-auto-toolbar">` +
              `<div class="work-admin-hint">Selected actions run automatically in Auto mode. Unselected actions always ask for confirmation.</div>` +
              `<div class="work-auto-bulk">` +
                `<button type="button" class="work-tool-link-btn" id="btnWorkAutoAll">Select all</button>` +
                `<button type="button" class="work-tool-link-btn" id="btnWorkAutoNone">Deselect all</button>` +
              `</div>` +
            `</div>` +
            `<div id="waAutoList"></div>` +
          `</details>` +
          `<details class="work-admin-section" id="waScriptSection">` +
            `<summary>Install / update script <span class="work-admin-status">${savedScript.trim() ? 'saved' : 'optional'}</span></summary>` +
            `<div class="work-admin-field">` +
              `<textarea id="waScript" rows="3" placeholder="curl -fsSL https://example.com/install.sh | sh" spellcheck="false">${esc(savedScript)}</textarea>` +
              `<div class="work-admin-script-row">` +
                `<label class="work-admin-check">` +
                  `<input type="checkbox" id="waRunSetup" ${initialRunSetup ? 'checked' : ''}>` +
                  `<span>Run setup script on save</span>` +
                `</label>` +
                `<button type="button" class="work-tool-link-btn" id="btnWorkAdminRedetect">Run &amp; re-detect</button>` +
              `</div>` +
              `<div class="work-admin-hint">Admin-only (never shown to teammates or the agent). Clean env with <code>$DXH_WORK_BIN_DIR</code> and <code>$DXH_WORK_SKILL_DIR</code>.</div>` +
            `</div>` +
          `</details>` +
          `<details class="work-admin-section" id="waAdvancedSection" ${openAdvanced ? 'open' : ''}>` +
            `<summary>Advanced (JSON) <span id="waJsonStatus" class="work-admin-status"></span></summary>` +
            `<div class="work-admin-field">` +
              `<div class="work-admin-label-row">` +
                `<label for="waJson">Skill config (JSON)</label>` +
                `<div class="work-admin-label-actions">` +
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
                `<dt>read_only_subcommands</dt><dd>Commands that only read data. Their results can be used in Python.</dd>` +
                `<dt>allow_subcommands</dt><dd>Routine actions such as creating a draft. Run immediately in Auto mode and ask in Ask mode.</dd>` +
                `<dt>confirm_subcommands</dt><dd>Sensitive actions such as deleting, sharing or publishing. Always ask for approval.</dd>` +
                `<dt>per_user_config / device_auth</dt><dd>Isolates each user's HOME/XDG credentials and enables browser Connect sign-in.</dd>` +
                `<dt>base_url / auth_env / endpoints</dt><dd>For <code>"http"</code>: origin URL, server env var name for token, and typed endpoint list.</dd>` +
                `<dt>read_only / rows_field</dt><dd>Mark a POST as read-only only if it never changes data. Use the response field containing a list to count returned items.</dd>` +
              `</dl>` +
            `</details>` +
          `</details>` +
          `<div id="waFeedback" class="work-admin-feedback" hidden></div>` +
          `<div class="work-admin-actions">` +
            (editing ? `<button type="button" class="work-tool-link-btn" id="btnWorkAdminRemove">Remove for everyone</button>` : '') +
            `<button type="button" class="opt-btn" id="btnWorkAdminCancel">Cancel</button>` +
            `<button type="submit" class="opt-btn primary" id="btnWorkAdminSave">${editing ? 'Save changes' : 'Publish skill'}</button>` +
          `</div>`
        : '') +
    `</form>`;

    const updateLiveStatus = (fromBasicInput = false) => {
      const stEl = $('waJsonStatus');
      const ta = $('waJson');
      if (!ta) return;
      const v = validateWorkSkillJSON(ta.value);
      renderWorkAutoActions(v.obj, ta);
      const metaEl = $('waMetaSummary');
      if (metaEl) metaEl.textContent = v.obj ? workSkillMetaText(v.obj) : '';
      const cbBar = $('waOAuthCallbackBar');
      if (cbBar) {
        const isOAuth = !hasGuidedOAuth && !!(v.obj && (v.obj.type === 'mcp' || v.obj.mcp_url || v.obj.oauth));
        cbBar.hidden = !isOAuth;
      }
      if (!fromBasicInput && v.obj) {
        const lbl = $('waLabel');
        const desc = $('waDesc');
        if (lbl && document.activeElement !== lbl) lbl.value = String(v.obj.label || v.obj.name || '');
        if (desc && document.activeElement !== desc) desc.value = String(v.obj.description || '');
      }
      if (stEl) {
        stEl.className = 'work-admin-status ' + (v.ok ? 'ok' : 'err');
        stEl.textContent = v.ok ? `✓ ${v.msg}` : v.msg;
      }
    };

    const syncBasicFieldToJSON = (field, rawVal) => {
      const ta = $('waJson');
      if (!ta) return;
      try {
        const parsed = JSON.parse(ta.value);
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return;
        const val = String(rawVal || '').trim();
        if (val) parsed[field] = val;
        else delete parsed[field];
        ta.value = JSON.stringify(parsed, null, 2);
        updateLiveStatus(true);
      } catch {}
    };

    const syncRunToggle = (scriptEdited = false) => {
      const ta = $('waScript');
      const cb = $('waRunSetup');
      const redetectBtn = $('btnWorkAdminRedetect');
      const trimmed = (ta?.value || '').trim();
      if (redetectBtn) redetectBtn.disabled = !trimmed || workAdminState.detecting || workAdminState.saving;
      if (cb) {
        if (!trimmed) {
          cb.checked = false;
          cb.disabled = true;
        } else {
          cb.disabled = false;
          if (scriptEdited && trimmed !== savedScript.trim()) {
            cb.checked = true;
          }
        }
      }
      renderWorkAdminFeedback();
    };

    wrapEl.querySelectorAll('[data-admin-addmode]').forEach(b => {
      b.onclick = () => {
        if (workAdminState.saving || workAdminState.detecting) return;
        const nextMode = b.dataset.adminAddmode || 'catalog';
        if (nextMode === workAdminState.addMode && !workAdminState.selectedPreset) return;
        const curScript = $('waScript')?.value ?? savedScript;
        workAdminState.addMode = nextMode;
        workAdminState.selectedPreset = '';
        workAdminState.editOAuthCreds = false;
        workAdminState.detected = false;
        workAdminState.detectNote = '';
        workAdminState.detectOutput = '';
        if (nextMode === 'manual') workAdminState.type = 'http';
        else if (nextMode === 'mcp') workAdminState.type = 'mcp';
        else workAdminState.type = 'cli';
        workAdminState.error = '';
        workAdminState.output = '';
        renderWorkAdminEditor(initialRec, { scriptOverride: curScript });
      };
    });

    wrapEl.querySelectorAll('[data-catalog-pick]').forEach(b => {
      b.onclick = () => {
        const id = b.dataset.catalogPick || '';
        if (!id || !WORK_OAUTH_PRESETS[id]) return;
        if (adminMap.has(id)) {
          openWorkAdminEditor(id);
          return;
        }
        workAdminState.selectedPreset = id;
        workAdminState.editOAuthCreds = false;
        workAdminState.type = 'http';
        workAdminState.error = '';
        workAdminState.output = '';
        renderWorkAdminEditor(null);
      };
    });

    $('btnWorkCatalogBack')?.addEventListener('click', () => {
      workAdminState.selectedPreset = '';
      workAdminState.editOAuthCreds = false;
      workAdminState.error = '';
      renderWorkAdminEditor(null);
    });

    $('btnWorkOAuthChangeCreds')?.addEventListener('click', () => {
      workAdminState.editOAuthCreds = true;
      workAdminState.error = '';
      renderWorkAdminEditor(initialRec, { configOverride: cfg });
      $('waOAuthClientId')?.focus();
    });

    $('btnWorkOAuthCancelCreds')?.addEventListener('click', () => {
      workAdminState.editOAuthCreds = false;
      workAdminState.error = '';
      renderWorkAdminEditor(initialRec, { configOverride: cfg });
    });

    $('btnCopyOAuthCallback')?.addEventListener('click', () => {
      const uri = workOAuthRedirectURI();
      if (navigator.clipboard?.writeText) {
        navigator.clipboard.writeText(uri)
          .then(() => showToast('Copied OAuth callback URL'))
          .catch(() => showToast('Could not copy'));
      }
    });

    $('btnWorkAdminDiscoverMCP')?.addEventListener('click', () => triggerWorkAdminDiscoverMCP(initialRec));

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

    $('waLabel')?.addEventListener('input', ev => syncBasicFieldToJSON('label', ev.target.value));
    $('waDesc')?.addEventListener('input', ev => syncBasicFieldToJSON('description', ev.target.value));
    $('waJson')?.addEventListener('input', () => updateLiveStatus(false));
    $('waScript')?.addEventListener('input', () => syncRunToggle(true));
    $('waRunSetup')?.addEventListener('change', () => renderWorkAdminFeedback());
    $('btnWorkAdminDetect')?.addEventListener('click', () => triggerWorkAdminDetect(initialRec));
    $('btnWorkAdminRedetect')?.addEventListener('click', () => triggerWorkAdminDetect(initialRec));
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
    $('workAdminForm')?.addEventListener('submit', ev => {
      if (awaitingDetect) {
        ev.preventDefault();
        triggerWorkAdminDetect(initialRec);
        return;
      }
      if (awaitingMcpDiscover) {
        ev.preventDefault();
        triggerWorkAdminDiscoverMCP(initialRec);
        return;
      }
      submitWorkAdminForm(ev);
    });
    syncRunToggle(false);
    if (showDetailsForm) {
      updateLiveStatus();
      if (showCredInputs) $('waOAuthClientId')?.focus();
      else if (openAdvanced) $('waJson')?.focus();
      else $('waLabel')?.focus();
    } else if (awaitingMcpDiscover) {
      $('waMcpUrl')?.focus();
    } else if (awaitingDetect) {
      $('waScript')?.focus();
    }
  }

  function triggerWorkAdminDiscoverMCP(initialRec) {
    if (workAdminState.saving || workAdminState.detecting) return;
    if (!state.connected || !state.hostOnline) {
      workAdminState.error = 'Server offline — cannot reach MCP server right now.';
      renderWorkAdminFeedback();
      return;
    }
    const mcpUrl = ($('waMcpUrl')?.value || '').trim();
    const authEnv = ($('waMcpAuthEnv')?.value || '').trim();
    const authHeader = ($('waMcpAuthHeader')?.value || '').trim();
    if (!mcpUrl) {
      workAdminState.error = 'Enter a remote MCP URL (e.g. https://mcp.linear.app/mcp).';
      renderWorkAdminFeedback();
      $('waMcpUrl')?.focus();
      return;
    }
    workAdminState.detecting = true;
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminFeedback();

    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        workAdminState.detecting = false;
        workAdminState.error = 'Timed out probing MCP server — check the URL and try again.';
        renderWorkAdminFeedback();
      }
    }, 30000);
    state.bgActionReqIds.set(reqId, { kind: 'work_admin_discover_mcp', mcpUrl, initialRec, timer });
    if (!sendWS({
      type: 'work_admin_discover_mcp',
      req_id: reqId,
      mcp_url: mcpUrl,
      auth_env: authEnv,
      auth_header: authHeader,
    })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      workAdminState.detecting = false;
      workAdminState.error = 'Not connected to server.';
      renderWorkAdminFeedback();
    }
  }

  function handleWorkAdminDiscoverMCPResult(msg, bgAct) {
    workAdminState.detecting = false;
    if (!msg.ok || !msg.integration) {
      workAdminState.error = msg.error || 'Could not discover MCP server.';
      workAdminState.output = '';
      renderWorkAdminFeedback();
      return;
    }
    const detected = msg.integration;
    workAdminState.detected = true;
    workAdminState.type = 'mcp';
    workAdminState.detectNote = String(msg.detect_note || msg.message || `Discovered ${detected.label || detected.name} — review and publish.`);
    workAdminState.detectOutput = '';
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminEditor(bgAct?.initialRec || null, {
      configOverride: detected,
      mcpUrlOverride: bgAct?.mcpUrl || detected.mcp_url || '',
    });
  }

  function triggerWorkAdminDetect(initialRec) {
    if (workAdminState.saving || workAdminState.detecting) return;
    if (!state.connected || !state.hostOnline) {
      workAdminState.error = 'Server offline — cannot run install command right now.';
      renderWorkAdminFeedback();
      return;
    }
    const setupScript = ($('waScript')?.value || '').trim();
    if (!setupScript) {
      workAdminState.error = 'Paste an install command first (e.g. curl -fsSL https://example.com/install.sh | sh).';
      renderWorkAdminFeedback();
      $('waScript')?.focus();
      return;
    }

    workAdminState.detecting = true;
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminFeedback();

    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        workAdminState.detecting = false;
        workAdminState.error = 'Timed out waiting for install & detect — check host logs and try again.';
        renderWorkAdminFeedback();
      }
    }, 150000);
    state.bgActionReqIds.set(reqId, { kind: 'work_admin_detect_skill', script: setupScript, initialRec, timer });
    if (!sendWS({
      type: 'work_admin_detect_skill',
      req_id: reqId,
      setup_script: setupScript,
    })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      workAdminState.detecting = false;
      workAdminState.error = 'Not connected to server.';
      renderWorkAdminFeedback();
    }
  }

  function handleWorkAdminDetectResult(msg, bgAct) {
    workAdminState.detecting = false;
    if (!msg.ok || !msg.integration) {
      workAdminState.error = msg.error || 'Could not detect skill from install script.';
      workAdminState.output = String(msg.message || '').trim();
      renderWorkAdminFeedback();
      return;
    }
    const detected = msg.integration;
    workAdminState.detected = true;
    workAdminState.type = detected.type || 'cli';
    workAdminState.detectNote = String(msg.detect_note || `Detected ${detected.label || detected.name} — review and publish.`);
    workAdminState.detectOutput = String(msg.message || '').trim();
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminEditor(bgAct?.initialRec || null, {
      configOverride: detected,
      scriptOverride: bgAct?.script || '',
    });
  }

  function renderWorkAdminFeedback() {
    const box = $('waFeedback');
    const saveBtn = $('btnWorkAdminSave');
    const detectBtn = $('btnWorkAdminDetect');
    const discoverMcpBtn = $('btnWorkAdminDiscoverMCP');
    const redetectBtn = $('btnWorkAdminRedetect');
    const busy = workAdminState.saving || workAdminState.detecting;
    const willRunScript = Boolean(($('waScript')?.value || '').trim() && $('waRunSetup')?.checked);
    if (detectBtn) {
      detectBtn.disabled = busy;
      detectBtn.textContent = workAdminState.detecting ? 'Installing & detecting…' : 'Install & detect';
    }
    if (discoverMcpBtn) {
      discoverMcpBtn.disabled = busy;
      discoverMcpBtn.textContent = workAdminState.detecting ? 'Discovering…' : 'Discover & draft';
    }
    if (redetectBtn) {
      redetectBtn.disabled = busy || !($('waScript')?.value || '').trim();
      redetectBtn.textContent = workAdminState.detecting ? 'Detecting…' : 'Run & re-detect';
    }
    if (saveBtn) {
      saveBtn.disabled = busy;
      if (workAdminState.saving) {
        saveBtn.textContent = workAdminState.runningScript ? 'Running setup…' : 'Saving…';
      } else if (workAdminState.editingName) {
        saveBtn.textContent = willRunScript ? 'Run script & save' : 'Save changes';
      } else {
        saveBtn.textContent = willRunScript ? 'Install & publish' : 'Publish skill';
      }
    }
    if (!box) return;
    if (workAdminState.detecting) {
      box.hidden = false;
      box.className = 'work-admin-feedback';
      box.innerHTML = '<div>Running install command and detecting skill on server…</div>';
      return;
    }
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
    const oauthClientId = ($('waOAuthClientId')?.value || '').trim();
    const oauthClientSecret = ($('waOAuthClientSecret')?.value || '').trim();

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
    const payload = {
      type: 'work_admin_save_integration',
      req_id: reqId,
      integration: ig,
      setup_script: setupScript,
      run_setup: runSetup,
    };
    if (oauthClientId) payload.oauth_client_id = oauthClientId;
    if (oauthClientSecret) payload.oauth_client_secret = oauthClientSecret;
    if (!sendWS(payload)) {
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
      const delKey = String(bgAct?.name || '').toLowerCase();
      if (workAdminState.editingName === bgAct?.name) resetWorkAdminEditor();
      if (workDetailItem && workDetailItem.kind === 'integration' && workDetailItem.name === delKey) {
        workDetailItem = null;
        workDetailLastKey = '';
      }
      workAdminState.banner = { ok: true, text: msg.message || `Removed ${bgAct?.name || 'skill'}.` };
      renderWorkToolsDialog();
      showToast(msg.message || 'Removed skill');
    } else {
      renderWorkToolsDialog();
      showToast('Error: ' + (msg.error || 'Could not remove skill'));
    }
  }

  function wireWorkToolAuthButtons(container) {
    container.querySelectorAll('[data-tool-connect]').forEach(btn => {
      btn.onclick = () => {
        const name = btn.dataset.toolConnect || '';
        const authType = btn.dataset.toolAuthType || '';
        if (!name || !state.connected || !state.hostOnline) {
          showToast('Server offline — cannot start sign-in');
          return;
        }
        // Open popup synchronously inside user click gesture for OAuth on desktop browsers
        // so Safari/Firefox never block it after the WebSocket round-trip.
        let popup = null;
        if (authType === 'oauth' && !isStandaloneMobileOAuth()) {
          try { popup = window.open('about:blank', 'dxh_work_oauth', 'popup,width=560,height=720'); } catch (_) {}
        }
        btn.disabled = true;
        btn.textContent = 'Starting sign-in…';
        const reqId = nextReqId();
        const timer = setTimeout(() => {
          if (state.bgActionReqIds.delete(reqId)) {
            if (popup && !popup.closed) { try { popup.close(); } catch (_) {} }
            renderWorkToolsDialog();
            showToast('Timed out starting sign-in — try again');
          }
        }, 12000);
        state.bgActionReqIds.set(reqId, { kind: 'work_connect_integration', name, popup, timer });
        if (!sendWS({
          type: 'work_connect_integration',
          req_id: reqId,
          name,
          redirect_uri: workOAuthRedirectURI(),
        })) {
          clearTimeout(timer);
          state.bgActionReqIds.delete(reqId);
          if (popup && !popup.closed) { try { popup.close(); } catch (_) {} }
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
    container.querySelectorAll('[data-tool-cancel-auth]').forEach(btn => {
      btn.onclick = () => sendDisconnect(btn, btn.dataset.toolCancelAuth || '');
    });
    container.querySelectorAll('[data-tool-disconnect]').forEach(btn => {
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

  function workIntegrationStatusMeta(ig) {
    const needsAuth = !!ig.auth_supported && !ig.connected;
    const pending = needsAuth && !!ig.auth_pending_url;
    if (ig.ready && ig.auth_supported) {
      if (ig.connected) {
        return { dotClass: 'ready', pillClass: 'ready', listText: 'Connected', detailText: 'Connected', needsAuth, pending };
      }
      if (pending) {
        return { dotClass: 'pending', pillClass: 'warn', listText: 'Pending', detailText: 'Waiting for approval', needsAuth, pending };
      }
      return { dotClass: 'warn', pillClass: 'warn', listText: 'Sign in', detailText: 'Sign in needed', needsAuth, pending };
    }
    if (ig.ready) {
      return { dotClass: 'ready', pillClass: 'ready', listText: 'Available', detailText: 'Available', needsAuth, pending };
    }
    return { dotClass: 'warn', pillClass: 'warn', listText: 'Unavailable', detailText: 'Unavailable', needsAuth, pending };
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
    const editHeadBtn = $('btnWorkDetailEdit');
    if (!body) return;
    if (!isWorkMode()) {
      body.innerHTML = '';
      if (wrapEl) { wrapEl.innerHTML = ''; wrapEl.hidden = true; }
      if (bar) bar.hidden = true;
      if (editHeadBtn) { editHeadBtn.hidden = true; delete editHeadBtn.dataset.adminEdit; }
      return;
    }
    if (workAdminState.mode === 'edit') return;

    dlg?.classList.remove('admin-editing');
    if (wrapEl) wrapEl.hidden = true;
    body.hidden = false;

    const admin = isWorkAdmin();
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

    const bannerHtml = workAdminState.banner
      ? `<div class="work-admin-feedback ${workAdminState.banner.ok ? 'ok' : 'error'}">` +
          `<div>${esc(workAdminState.banner.text)}</div>` +
          (workAdminState.banner.output ? `<pre class="work-admin-output">${esc(workAdminState.banner.output)}</pre>` : '') +
        `</div>`
      : '';

    // Detail view when user clicked into a skill or guide.
    if (workDetailItem) {
      const detailKey = `${workDetailItem.kind}:${workDetailItem.name}`;
      const ig = workDetailItem.kind === 'integration'
        ? integrations.find(item => String(item.name || '').toLowerCase() === workDetailItem.name)
        : null;
      const sk = workDetailItem.kind === 'skill'
        ? standaloneSkills.find(item => String(item.name || '').toLowerCase() === workDetailItem.name)
        : null;

      if (!ig && !sk) {
        workDetailItem = null;
        workDetailLastKey = '';
      } else {
        const entering = workDetailLastKey !== detailKey;
        const capsWereOpen = !entering && !!body.querySelector('.work-tool-caps[open]');
        workDetailLastKey = detailKey;

        dlg?.classList.add('skill-detail');
        if (backBtn) {
          backBtn.hidden = false;
          backBtn.textContent = '← Skills';
        }
        if (addBtn) addBtn.hidden = true;
        if (bar) bar.hidden = true;
        if (sub) sub.textContent = '';

        if (ig) {
          const label = ig.label || ig.name;
          if (titleEl) titleEl.textContent = label;
          if (editHeadBtn) {
            if (admin) {
              const managed = adminMap.get(String(ig.name || '').toLowerCase())?.managed;
              editHeadBtn.hidden = false;
              editHeadBtn.dataset.adminEdit = ig.name;
              editHeadBtn.title = managed ? 'Change this skill for everyone' : 'From the server’s config file';
              editHeadBtn.onclick = () => openWorkAdminEditor(ig.name);
            } else {
              editHeadBtn.hidden = true;
              delete editHeadBtn.dataset.adminEdit;
              editHeadBtn.onclick = null;
            }
          }
          const st = workIntegrationStatusMeta(ig);
          const subs = Array.isArray(ig.subcommands) ? ig.subcommands : [];
          const linked = linkedSkillsByIntegration.get(String(ig.name || '').toLowerCase()) || [];

          let accountSection = '';
          if (ig.ready && ig.auth_supported && ig.connected) {
            accountSection = `<div class="work-detail-section">` +
              `<span class="work-detail-kicker">Account</span>` +
              `<div class="work-tool-acct-bar">` +
                `<span class="work-tool-acct">${esc(ig.account || 'Signed in')}</span>` +
                `<button type="button" class="work-tool-link-btn" data-tool-disconnect="${esc(ig.name)}" data-tool-label="${esc(label)}">Disconnect</button>` +
              `</div>` +
            `</div>`;
          } else if (st.pending) {
            accountSection = `<div class="work-auth-box">` +
              `<div class="work-auth-actions">` +
                `<a class="opt-btn primary work-auth-link" href="${esc(ig.auth_pending_url)}" target="_blank" rel="noopener noreferrer">Open ${esc(label)} to approve ↗</a>` +
                `<button type="button" class="opt-btn" data-tool-cancel-auth="${esc(ig.name)}">Cancel</button>` +
              `</div>` +
            `</div>`;
          } else if (ig.ready && st.needsAuth) {
            accountSection = `<div class="work-tool-actions">` +
              `<button type="button" class="opt-btn primary" data-tool-connect="${esc(ig.name)}" data-tool-auth-type="${esc(ig.auth_type || '')}">Connect ${esc(label)}</button>` +
            `</div>`;
          } else if (!ig.ready) {
            accountSection = `<div class="work-detail-section">` +
              `<div class="work-tool-setup">Needs setup by your administrator.${ig.status_note ? `<details class="work-tool-caps"><summary>Details</summary><code class="work-tool-tech">${esc(ig.status_note)}</code></details>` : ''}</div>` +
            `</div>`;
          }

          let capsSection = '';
          if (!st.needsAuth && (subs.length || linked.length)) {
            if (subs.length) {
              const capLabel = linked.length
                ? `${subs.length} allowed action${subs.length === 1 ? '' : 's'} · ${linked.length === 1 ? 'guide' : linked.length + ' guides'} included`
                : `${subs.length} allowed action${subs.length === 1 ? '' : 's'}`;
              capsSection = `<div class="work-detail-section">` +
                `<details class="work-tool-caps"${capsWereOpen ? ' open' : ''}><summary>${esc(capLabel)}</summary>` +
                  `<div class="work-tool-chips">${subs.map(s => `<span class="work-chip">${esc(s)}</span>`).join('')}</div>` +
                `</details>` +
              `</div>`;
            } else {
              capsSection = `<div class="work-detail-section"><p class="work-detail-note">${linked.length === 1 ? 'Guide included.' : `${linked.length} guides included.`}</p></div>`;
            }
          }

          body.innerHTML = bannerHtml +
            `<div class="work-tool-detail${entering ? ' is-entering' : ''}">` +
              `<div class="work-detail-hero">` +
                workSkillIconHTML(ig, 'integration', 'lg') +
                `<div class="work-detail-hero-text">` +
                  `<span class="work-tool-name">${esc(label)}</span>` +
                  `<span class="work-status-pill ${st.pillClass}"><span class="work-dot ${st.dotClass}" aria-hidden="true"></span>${esc(st.detailText)}</span>` +
                `</div>` +
              `</div>` +
              (ig.description ? `<p class="work-detail-desc">${esc(ig.description)}</p>` : '') +
              accountSection +
              capsSection +
            `</div>`;
          wireWorkToolAuthButtons(body);
        } else if (sk) {
          if (titleEl) titleEl.textContent = sk.name;
          if (editHeadBtn) {
            editHeadBtn.hidden = true;
            delete editHeadBtn.dataset.adminEdit;
            editHeadBtn.onclick = null;
          }
          body.innerHTML = bannerHtml +
            `<div class="work-tool-detail${entering ? ' is-entering' : ''}">` +
              `<div class="work-detail-hero">` +
                workSkillIconHTML(sk, 'skill', 'lg') +
                `<div class="work-detail-hero-text">` +
                  `<span class="work-tool-name">${esc(sk.name)}</span>` +
                  `<span class="work-status-pill">Guide</span>` +
                `</div>` +
              `</div>` +
              (sk.description ? `<p class="work-detail-desc">${esc(sk.description)}</p>` : '') +
              `<div class="work-detail-section">` +
                `<p class="work-detail-note">Used automatically by Assistant when relevant.</p>` +
              `</div>` +
            `</div>`;
        }
        return;
      }
    }

    // Compact list view.
    workDetailLastKey = '';
    dlg?.classList.remove('skill-detail');
    if (titleEl) titleEl.textContent = 'Skills';
    if (backBtn) backBtn.hidden = true;
    if (addBtn) addBtn.hidden = !admin;
    if (editHeadBtn) {
      editHeadBtn.hidden = true;
      delete editHeadBtn.dataset.adminEdit;
      editHeadBtn.onclick = null;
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
        const key = String(ig.name || '').toLowerCase();
        const st = workIntegrationStatusMeta(ig);
        return `<button type="button" class="work-tool-row" data-tool-open="integration:${esc(key)}">` +
          workSkillIconHTML(ig, 'integration') +
          `<span class="work-tool-name">${esc(ig.label || ig.name)}</span>` +
          `<span class="work-status-pill ${st.pillClass}"><span class="work-dot ${st.dotClass}" aria-hidden="true"></span>${esc(st.listText)}</span>` +
          WORK_CHEVRON_SVG +
        `</button>`;
      }).join('');
      html += `</div>`;
    }
    if (filteredSkills.length) {
      html += `<div class="work-tools-group"><h2 class="hq-kicker">guides</h2>`;
      html += filteredSkills.map(({ sk }) => {
        const key = String(sk.name || '').toLowerCase();
        return `<button type="button" class="work-tool-row" data-tool-open="skill:${esc(key)}">` +
          workSkillIconHTML(sk, 'skill') +
          `<span class="work-tool-name">${esc(sk.name)}</span>` +
          WORK_CHEVRON_SVG +
        `</button>`;
      }).join('');
      html += `</div>`;
    }
    body.innerHTML = html;

    body.querySelectorAll('[data-tool-open]').forEach(btn => {
      btn.onclick = () => {
        const raw = btn.dataset.toolOpen || '';
        const sep = raw.indexOf(':');
        if (sep < 0) return;
        const kind = raw.slice(0, sep);
        const name = raw.slice(sep + 1);
        if (!name) return;
        workAdminState.banner = null;
        workDetailItem = { kind, name };
        renderWorkToolsDialog();
        body.scrollTop = 0;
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
      workDetailItem = null;
      workDetailLastKey = '';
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
    if (workAdminState.mode === 'edit') {
      resetWorkAdminEditor();
      renderWorkToolsDialog();
      return;
    }
    if (workDetailItem) {
      const prevKey = `${workDetailItem.kind}:${workDetailItem.name}`;
      workDetailItem = null;
      workDetailLastKey = '';
      workAdminState.banner = null;
      renderWorkToolsDialog();
      const target = $('workToolsBody')?.querySelector(`[data-tool-open="${CSS.escape(prevKey)}"]`);
      target?.focus({ preventScroll: true });
    }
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

  const workTodoState = {
    scanning: false,
    scanTaskId: '',
    creating: false,
    busyIds: new Set(),
  };

  function workTodosList() {
    return Array.isArray(state.workMode?.todos) ? state.workMode.todos : [];
  }

  function renderWorkTodos() {
    const listEl = $('todoList');
    const scanBtn = $('todoScanBtn');
    const scanBar = $('todoScanBar');
    const scanViewBtn = $('todoScanViewBtn');
    const tabBtn = $('hqTodosTab');
    if (!listEl) return;
    const all = workTodosList();
    const active = all.filter(t => t.status === 'proposed' || t.status === 'open');
    const done = all.filter(t => t.status === 'done');
    const liveScanId = String(state.workMode?.todo_scan_task_id || '');
    const scanning = workTodoState.scanning || !!liveScanId;
    if (liveScanId) workTodoState.scanTaskId = liveScanId;

    if (tabBtn && isWorkMode()) {
      tabBtn.hidden = false;
      tabBtn.textContent = active.length ? `Todos (${active.length})` : 'Todos';
    }
    if (scanBtn) {
      scanBtn.disabled = scanning || !state.connected || !state.hostOnline;
      scanBtn.textContent = scanning ? 'Scanning…' : '↻ Scan';
    }
    if (scanBar) {
      scanBar.hidden = !scanning;
      if (scanViewBtn) {
        const targetId = liveScanId || workTodoState.scanTaskId;
        scanViewBtn.hidden = !targetId;
        scanViewBtn.dataset.taskId = targetId;
      }
    }

    const renderCard = td => {
      const isHigh = td.priority === 'high';
      const isDone = td.status === 'done';
      const busy = workTodoState.busyIds.has(td.id);
      const src = td.source && td.source !== 'manual' ? `<span class="todo-source-badge">${esc(td.source)}</span>` : '';
      const due = td.due_at ? `<span class="todo-meta-item">${esc(td.due_at)}</span>` : '';
      const age = td.updated_at ? `<span class="todo-meta-item">${esc(relTime(td.updated_at))}</span>` : '';
      const meta = [src, due, age].filter(Boolean).join('');
      const openLink = td.source_url
        ? `<a class="work-tool-link-btn todo-ext-link" href="${esc(td.source_url)}" target="_blank" rel="noopener noreferrer">Open ↗</a>`
        : '';
      const actions = isDone
        ? `<div class="todo-actions">` +
            `<button type="button" class="work-tool-link-btn" data-todo-status="open" data-todo-id="${esc(td.id)}" ${busy ? 'disabled' : ''}>Reopen</button>` +
            `<button type="button" class="work-tool-link-btn" data-todo-status="dismissed" data-todo-id="${esc(td.id)}" ${busy ? 'disabled' : ''}>Remove</button>` +
          `</div>`
        : `<div class="todo-actions">` +
            `<button type="button" class="opt-btn primary todo-do-btn" data-todo-do="${esc(td.id)}" ${busy ? 'disabled' : ''}>${td.task_id ? 'Open chat' : 'Do it'}</button>` +
            `<button type="button" class="opt-btn todo-act-btn" data-todo-status="done" data-todo-id="${esc(td.id)}" ${busy ? 'disabled' : ''} title="Mark done">Done</button>` +
            `<button type="button" class="work-tool-link-btn" data-todo-status="dismissed" data-todo-id="${esc(td.id)}" ${busy ? 'disabled' : ''} title="Dismiss (won't re-appear on scan)">Dismiss</button>` +
            openLink +
          `</div>`;
      return `<article class="todo-card${isDone ? ' is-done' : ''}${isHigh ? ' is-high' : ''}">` +
        `<div class="todo-card-head">` +
          (isHigh && !isDone ? `<span class="todo-priority-dot" title="High priority" aria-label="High priority"></span>` : '') +
          `<strong class="todo-title">${esc(td.title)}</strong>` +
        `</div>` +
        (meta ? `<div class="todo-meta">${meta}</div>` : '') +
        (td.detail ? `<p class="todo-detail">${esc(td.detail)}</p>` : '') +
        actions +
      `</article>`;
    };

    let html = '';
    if (!active.length && !done.length) {
      html = `<div class="todo-empty">` +
        `<p>No todos yet.</p>` +
        `<p class="todo-empty-hint">Click <strong>↻ Scan</strong> to check your connected skills for pending approvals, mentions, and follow-ups, or click <strong>+ Add</strong> to add one manually.</p>` +
      `</div>`;
    } else {
      if (active.length) {
        html += `<div class="todo-active-list">${active.map(renderCard).join('')}</div>`;
      } else {
        html += `<div class="todo-empty"><p>All caught up. Click <strong>↻ Scan</strong> to check for new items.</p></div>`;
      }
      if (done.length) {
        html += `<details class="todo-done-group"><summary>Done (${done.length})</summary><div class="todo-done-list">${done.map(renderCard).join('')}</div></details>`;
      }
    }
    listEl.innerHTML = html;

    listEl.querySelectorAll('[data-todo-status]').forEach(btn => {
      btn.onclick = () => {
        const id = btn.dataset.todoId || '';
        const status = btn.dataset.todoStatus || '';
        if (!id || !status) return;
        updateWorkTodoStatus(id, status);
      };
    });
    listEl.querySelectorAll('[data-todo-do]').forEach(btn => {
      btn.onclick = () => {
        const id = btn.dataset.todoDo || '';
        const td = workTodosList().find(t => t.id === id);
        if (td?.task_id) {
          const existing = state.sessions.find(s => s.task_id === td.task_id);
          if (existing) {
            if (hqDialog.open) hqDialog.close();
            openSessionEntry(existing);
            renderAll();
            return;
          }
        }
        startWorkTodoAction(id);
      };
    });
  }

  function triggerWorkTodoScan() {
    if (workTodoState.scanning || !state.connected || !state.hostOnline) {
      if (!state.connected || !state.hostOnline) showToast('Server offline — cannot scan');
      return;
    }
    workTodoState.scanning = true;
    renderWorkTodos();
    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        workTodoState.scanning = false;
        renderWorkTodos();
        showToast('Timed out starting scan — try again');
      }
    }, 15000);
    state.bgActionReqIds.set(reqId, { kind: 'work_scan_todos', timer });
    if (!sendWS({ type: 'work_scan_todos', req_id: reqId })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      workTodoState.scanning = false;
      renderWorkTodos();
      showToast('Not connected to server');
    }
  }

  function handleWorkScanTodosResult(msg) {
    workTodoState.scanning = false;
    if (msg.ok) {
      if (msg.task_id) workTodoState.scanTaskId = msg.task_id;
      showToast(msg.message || 'Scanning your connected tools…');
    } else {
      showToast('Error: ' + (msg.error || 'Could not start scan'));
    }
    renderWorkTodos();
  }

  function createWorkTodo(title) {
    title = String(title || '').trim();
    if (!title || workTodoState.creating) return;
    if (!state.connected || !state.hostOnline) { showToast('Server offline'); return; }
    workTodoState.creating = true;
    const btn = $('todoAddSave');
    if (btn) btn.disabled = true;
    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        workTodoState.creating = false;
        if (btn) btn.disabled = false;
        showToast('Timed out adding todo');
      }
    }, 10000);
    state.bgActionReqIds.set(reqId, { kind: 'work_create_todo', timer });
    if (!sendWS({ type: 'work_create_todo', req_id: reqId, title })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      workTodoState.creating = false;
      if (btn) btn.disabled = false;
      showToast('Not connected');
    }
  }

  function handleWorkCreateTodoResult(msg) {
    workTodoState.creating = false;
    const btn = $('todoAddSave');
    if (btn) btn.disabled = false;
    if (msg.ok) {
      const inp = $('todoAddInput');
      if (inp) inp.value = '';
      if ($('todoAddForm')) $('todoAddForm').hidden = true;
      showToast('Added todo');
    } else {
      showToast('Error: ' + (msg.error || 'Could not add todo'));
    }
    renderWorkTodos();
  }

  function updateWorkTodoStatus(id, status) {
    if (!id || !status || workTodoState.busyIds.has(id)) return;
    if (!state.connected || !state.hostOnline) { showToast('Server offline'); return; }
    workTodoState.busyIds.add(id);
    renderWorkTodos();
    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        workTodoState.busyIds.delete(id);
        renderWorkTodos();
        showToast('Timed out updating todo');
      }
    }, 10000);
    state.bgActionReqIds.set(reqId, { kind: 'work_update_todo', id, timer });
    if (!sendWS({ type: 'work_update_todo', req_id: reqId, todo_id: id, todo_status: status })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      workTodoState.busyIds.delete(id);
      renderWorkTodos();
      showToast('Not connected');
    }
  }

  function handleWorkUpdateTodoResult(msg) {
    if (msg.todo?.id) workTodoState.busyIds.delete(msg.todo.id);
    else workTodoState.busyIds.clear();
    if (!msg.ok) showToast('Error: ' + (msg.error || 'Could not update todo'));
    renderWorkTodos();
  }

  function startWorkTodoAction(id) {
    if (!id || workTodoState.busyIds.has(id)) return;
    if (!state.connected || !state.hostOnline) { showToast('Server offline'); return; }
    workTodoState.busyIds.add(id);
    renderWorkTodos();
    const cwd = state.task?.cwd || workDefaultProject() || '';
    const reqId = nextReqId();
    const timer = setTimeout(() => {
      if (state.bgActionReqIds.delete(reqId)) {
        workTodoState.busyIds.delete(id);
        renderWorkTodos();
        showToast('Timed out starting todo');
      }
    }, 15000);
    state.bgActionReqIds.set(reqId, { kind: 'work_do_todo', id, timer });
    if (!sendWS({ type: 'work_do_todo', req_id: reqId, todo_id: id, cwd })) {
      clearTimeout(timer);
      state.bgActionReqIds.delete(reqId);
      workTodoState.busyIds.delete(id);
      renderWorkTodos();
      showToast('Not connected');
    }
  }

  function handleWorkDoTodoResult(msg) {
    if (msg.todo?.id) workTodoState.busyIds.delete(msg.todo.id);
    else workTodoState.busyIds.clear();
    if (msg.ok) {
      if (hqDialog.open) hqDialog.close();
      showToast(msg.message || 'Started task');
    } else {
      showToast('Error: ' + (msg.error || 'Could not start todo'));
    }
    renderWorkTodos();
  }

  $('todoScanBtn')?.addEventListener('click', triggerWorkTodoScan);
  $('todoAddToggle')?.addEventListener('click', () => {
    const form = $('todoAddForm');
    if (!form) return;
    form.hidden = !form.hidden;
    if (!form.hidden) $('todoAddInput')?.focus();
  });
  $('todoAddForm')?.addEventListener('submit', ev => {
    ev.preventDefault();
    createWorkTodo($('todoAddInput')?.value || '');
  });
  $('todoScanViewBtn')?.addEventListener('click', ev => {
    const tid = ev.currentTarget.dataset.taskId || '';
    if (!tid) return;
    const sess = state.sessions.find(s => s.task_id === tid);
    if (sess) {
      if (hqDialog.open) hqDialog.close();
      openSessionEntry(sess);
      renderAll();
    }
  });
  $('todoScheduleBtn')?.addEventListener('click', () => {
    const prompt = state.workMode?.todo_scan_prompt || 'Scan my connected work tools for actionable items and propose concise todos using propose_todo.';
    showHQPanel('cron');
    openCronEditor({
      name: 'Morning todo scan',
      schedule: '0 9 * * 1-5',
      prompt,
      matched: true,
    });
  });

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
