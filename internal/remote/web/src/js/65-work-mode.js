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
    sendBgAction(
      { type: 'set_model', task_id: state.task.id, ...resolveModelEffort(opt, opt.default_effort) },
      { kind: 'pick_model' },
    );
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
      workAdminState.banner = null;
      resetWorkTodoState();
      workDetailItem = null;
      workDetailLastKey = '';
      if ($('btnWorkQuickTask')) $('btnWorkQuickTask').disabled = false;
      if ($('btnWorkNewProjSave')) $('btnWorkNewProjSave').disabled = false;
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
  let activeWorkOAuthHost = '';
  let activeWorkOAuthState = '';
  let activeWorkOAuthPopup = null;

  function workOAuthRedirectURI() {
    return location.origin + '/oauth/callback';
  }

  function extractOAuthStateParam(authURL) {
    try {
      return new URL(String(authURL || '')).searchParams.get('state') || '';
    } catch (_) {
      return '';
    }
  }

  function resetWorkOAuthState(dropPending = false) {
    if (activeWorkOAuthPopup && !activeWorkOAuthPopup.closed) {
      try { activeWorkOAuthPopup.close(); } catch (_) {}
    }
    if (dropPending && activeWorkOAuthState) {
      handledWorkOAuthStates.add(activeWorkOAuthState);
    }
    activeWorkOAuthPopup = null;
    activeWorkOAuthName = '';
    activeWorkOAuthHost = '';
    activeWorkOAuthState = '';
    if (dropPending) {
      pendingWorkOAuthCallback = null;
    }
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
      const authURL = String(msg.message).trim();
      if (!isSafeHttpURL(authURL)) {
        if (popup && !popup.closed) { try { popup.close(); } catch (_) {} }
        renderWorkToolsDialog();
        showToast('Error: Invalid sign-in URL');
        return;
      }
      activeWorkOAuthName = msg.name || bgAct?.name || '';
      activeWorkOAuthHost = tunnelId || '';
      activeWorkOAuthState = extractOAuthStateParam(authURL);
      activeWorkOAuthPopup = popup;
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

  function receiveWorkOAuthCallback(payload, opts) {
    if (!payload || typeof payload !== 'object') return;
    const code = String(payload.code || '').trim();
    const oauthState = String(payload.state || '').trim();
    const err = String(payload.error || '').trim();
    const errDesc = String(payload.error_description || '').trim();
    const fromFragment = Boolean(opts?.fromFragment || payload._fromFragment);
    const dedupeKey = oauthState || (err + ':' + code);
    if (dedupeKey && handledWorkOAuthStates.has(dedupeKey)) return;

    if (fromFragment) {
      if (payload.host && tunnelId && payload.host !== tunnelId) return;
    } else {
      if (!activeWorkOAuthHost || activeWorkOAuthHost !== (tunnelId || '')) return;
      if (activeWorkOAuthState && oauthState && oauthState !== activeWorkOAuthState) return;
    }

    if (activeWorkOAuthPopup && !activeWorkOAuthPopup.closed) {
      try { activeWorkOAuthPopup.close(); } catch (_) {}
    }
    activeWorkOAuthPopup = null;

    if (err) {
      if (dedupeKey) handledWorkOAuthStates.add(dedupeKey);
      activeWorkOAuthName = '';
      activeWorkOAuthHost = '';
      activeWorkOAuthState = '';
      renderWorkToolsDialog();
      showToast('Sign-in cancelled: ' + (errDesc || err));
      return;
    }
    if (!code || !oauthState) return;
    const targetName = String(payload.name || activeWorkOAuthName || '');
    const targetHost = String(payload.host || activeWorkOAuthHost || tunnelId || '');
    if (!isWorkMode() || !state.connected || !state.hostOnline) {
      pendingWorkOAuthCallback = {
        code,
        state: oauthState,
        name: targetName,
        host: targetHost,
        _fromFragment: fromFragment,
        error: '',
        error_description: '',
      };
      return;
    }
    submitWorkOAuthComplete(targetName, code, oauthState, dedupeKey, targetHost, fromFragment);
  }

  function flushPendingWorkOAuthCallback() {
    const cb = pendingWorkOAuthCallback;
    if (!cb) return;
    if (cb.host && tunnelId && cb.host !== tunnelId) {
      pendingWorkOAuthCallback = null;
      return;
    }
    pendingWorkOAuthCallback = null;
    receiveWorkOAuthCallback(cb, { fromFragment: !cb.host || Boolean(cb._fromFragment) });
  }

  function submitWorkOAuthComplete(name, code, oauthState, dedupeKey, targetHost, fromFragment) {
    const sent = sendBgAction(
      { type: 'work_oauth_complete', name: name || '', oauth_code: code, oauth_state: oauthState },
      {
        kind: 'work_oauth_complete',
        timeoutMs: 25000,
        meta: { name },
        onTimeout: () => {
          renderWorkToolsDialog();
          showToast('Timed out completing sign-in — try again');
        },
        onSendFail: () => {
          pendingWorkOAuthCallback = {
            code,
            state: oauthState,
            name: name || '',
            host: targetHost || '',
            _fromFragment: Boolean(fromFragment),
            error: '',
            error_description: '',
          };
          showToast('Reconnecting to finish sign-in…');
        },
      },
    );
    if (sent) {
      if (dedupeKey) handledWorkOAuthStates.add(dedupeKey);
      showToast('Completing sign-in…');
    }
  }

  function handleWorkOAuthCompleteResult(msg) {
    activeWorkOAuthName = '';
    activeWorkOAuthHost = '';
    activeWorkOAuthState = '';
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
    'google-calendar': { tone: 'gcal', svg: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="18" rx="3"/><path d="M16 2v4M8 2v4M3 10h18M8 14h.01M12 14h.01M16 14h.01M8 18h.01M12 18h.01"/></svg>' },
    gmail: { tone: 'gmail', svg: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="5" width="18" height="14" rx="2.5"/><path d="m3 7 9 6 9-6"/></svg>' },
    'google-drive': { tone: 'gdrive', svg: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3 4 17l3 4h10l3-4L12 3Z"/><path d="M7.5 11h9M10 17h4"/></svg>' },
    slack: { tone: 'slack', svg: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 3v18M16 3v18M3 8h18M3 16h18"/></svg>' },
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
        const failConnect = msg => {
          if (popup && !popup.closed) { try { popup.close(); } catch (_) {} }
          renderWorkToolsDialog();
          showToast(msg);
        };
        sendBgAction(
          { type: 'work_connect_integration', name, redirect_uri: workOAuthRedirectURI() },
          {
            kind: 'work_connect_integration',
            timeoutMs: 12000,
            meta: { name, popup },
            onTimeout: () => failConnect('Timed out starting sign-in — try again'),
            onSendFail: () => failConnect('Not connected to server'),
          },
        );
      };
    });
    const sendDisconnect = (btn, name) => {
      if (!name || !state.connected || !state.hostOnline) {
        showToast('Server offline');
        return;
      }
      btn.disabled = true;
      sendBgAction(
        { type: 'work_disconnect_integration', name },
        {
          kind: 'work_disconnect_integration',
          timeoutMs: 12000,
          meta: { name },
          onTimeout: () => { renderWorkToolsDialog(); showToast('Timed out disconnecting — try again'); },
          onSendFail: () => { renderWorkToolsDialog(); showToast('Not connected to server'); },
        },
      );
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
            const authLink = isSafeHttpURL(ig.auth_pending_url)
              ? `<a class="opt-btn primary work-auth-link" href="${esc(ig.auth_pending_url)}" target="_blank" rel="noopener noreferrer">Open ${esc(label)} to approve ↗</a>`
              : '';
            accountSection = `<div class="work-auth-box">` +
              `<div class="work-auth-actions">` +
                authLink +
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
    if (btn) btn.disabled = true;
    sendBgAction(
      { type: 'create_task', harness: 'work', cwd, name: '', prompt: '' },
      {
        kind: 'quick_work_task',
        timeoutMs: 10000,
        onTimeout: () => { if (btn) btn.disabled = false; showToast('Server did not reply — try again'); },
        onSendFail: () => { if (btn) btn.disabled = false; showToast('Not connected to server'); },
      },
    );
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
    if (saveBtn) saveBtn.disabled = true;
    sendBgAction(
      { type: 'create_project', name },
      {
        kind: 'create_project',
        timeoutMs: 10000,
        meta: { name },
        onTimeout: () => { if (saveBtn) saveBtn.disabled = false; showToast('Timed out creating project — try again'); },
        onSendFail: () => { if (saveBtn) saveBtn.disabled = false; showToast('Not connected to server'); },
      },
    );
  });
