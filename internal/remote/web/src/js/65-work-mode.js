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
      if ($('workToolsBody')) $('workToolsBody').innerHTML = '';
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
    document.title = on ? (state.workMode.title || 'DXH Work') : 'DXH remote';

    if (prev !== on) {
      state.renderedSessionsSig = '';
      state.renderedDrawerMode = '';
      state.renderedSignature = '';
      const helpList = $('helpCmdList');
      if (helpList) delete helpList.dataset.built;
    }
    if ($('workToolsDialog')?.open) {
      renderWorkToolsDialog();
    }
  }

  function workStarterPrompt(kind, item) {
    const label = item?.label || item?.name || '';
    if (!label) return '';
    return kind === 'integration' ? `Use ${label} to ` : `Follow the ${label} skill to `;
  }

  function insertWorkStarterInChat(starter) {
    if (!starter || !elInput) return;
    const existing = elInput.value;
    if (existing.trim()) {
      const sep = existing.endsWith('\n') || existing.endsWith(' ') ? '' : '\n';
      elInput.value = existing + sep + starter;
    } else {
      elInput.value = starter;
    }
    resizeComposerInput();
    updateComposerState();
    elInput.focus();
    elInput.setSelectionRange(elInput.value.length, elInput.value.length);
  }

  function renderWorkToolsDialog() {
    const body = $('workToolsBody');
    const sub = $('workToolsSub');
    if (!body) return;
    if (!isWorkMode()) {
      body.innerHTML = '';
      return;
    }
    const integrations = Array.isArray(state.workMode.integrations) ? state.workMode.integrations : [];
    const allSkills = Array.isArray(state.workMode.skills) ? state.workMode.skills : [];
    const standaloneSkills = allSkills.filter(sk => !sk.integration);
    if (sub) {
      const parts = [];
      if (integrations.length) {
        const connectedCount = integrations.filter(i => i.ready && (!i.auth_supported || i.connected)).length;
        parts.push(`${connectedCount}/${integrations.length} integrations ready`);
      }
      if (standaloneSkills.length) parts.push(`${standaloneSkills.length} ${standaloneSkills.length === 1 ? 'skill' : 'skills'}`);
      sub.textContent = parts.join(' · ') || 'No server tools configured yet';
    }
    if (!integrations.length && !standaloneSkills.length) {
      body.innerHTML = '<div class="work-tools-empty">No integrations or skills are configured on this server yet.</div>';
      return;
    }
    const hasTask = !!state.task;
    let html = '';
    if (integrations.length) {
      html += `<div class="work-tools-group"><div class="work-tools-kicker"><span>Integrations</span><span>${integrations.length}</span></div>`;
      html += integrations.map((ig, idx) => {
        const subs = Array.isArray(ig.subcommands) ? ig.subcommands : [];
        const needsAuth = !!ig.auth_supported && !ig.connected;
        const pending = needsAuth && !!ig.auth_pending_url;
        let dotClass = ig.ready ? 'ready' : 'warn';
        let statusClass = ig.ready ? '' : ' warn';
        let statusText = ig.ready ? 'Ready' : ('Unavailable' + (ig.status_note ? ' · ' + ig.status_note : ''));
        if (ig.ready && ig.auth_supported) {
          if (ig.connected) {
            dotClass = 'ready';
            statusClass = '';
            statusText = 'Connected as ' + (ig.account || 'your account');
          } else if (pending) {
            dotClass = 'pending';
            statusClass = ' warn';
            statusText = 'Waiting for browser approval…';
          } else {
            dotClass = 'warn';
            statusClass = ' warn';
            statusText = 'Not connected · Sign in with your own account';
          }
        }
        const pendingBox = pending
          ? `<div class="work-auth-box">` +
              `<div class="work-auth-row">` +
                `<span class="work-auth-label">Approval code</span>` +
                `<code class="work-auth-code">${esc(ig.auth_pending_code || '')}</code>` +
              `</div>` +
              `<div class="work-auth-actions">` +
                `<a class="opt-btn primary work-auth-link" href="${esc(ig.auth_pending_url)}" target="_blank" rel="noopener noreferrer">Open ${esc(ig.label || ig.name)} to approve ↗</a>` +
                `<button type="button" class="opt-btn" data-tool-disconnect="${esc(ig.name)}">Cancel</button>` +
              `</div>` +
            `</div>`
          : '';
        let actionsHtml = '';
        if (ig.ready && needsAuth) {
          if (!pending) {
            actionsHtml = `<div class="work-tool-actions"><button type="button" class="opt-btn primary" data-tool-connect="${esc(ig.name)}">Connect ${esc(ig.label || ig.name)}</button></div>`;
          }
        } else {
          actionsHtml = `<div class="work-tool-actions">` +
            (hasTask ? `<button type="button" class="opt-btn" data-tool-ask="ig:${idx}">Ask in chat</button>` : '') +
            `<button type="button" class="opt-btn primary" data-tool-new="ig:${idx}">New session</button>` +
            (ig.auth_supported && ig.connected ? `<button type="button" class="opt-btn work-btn-disconnect" data-tool-disconnect="${esc(ig.name)}">Disconnect</button>` : '') +
          `</div>`;
        }
        const shownSubs = subs.slice(0, 8);
        const moreSubs = subs.length > shownSubs.length ? `<span class="work-chip">+${subs.length - shownSubs.length} more</span>` : '';
        return `<div class="work-tool-card">` +
          `<div class="work-tool-top">` +
            `<span class="work-dot ${dotClass}" aria-hidden="true"></span>` +
            `<span class="work-tool-name">${esc(ig.label || ig.name)}</span>` +
            `<span class="work-type-pill">${esc(workTypeLabel(ig.type))}</span>` +
          `</div>` +
          `<div class="work-tool-status${statusClass}">${esc(statusText)}</div>` +
          (ig.description ? `<p class="work-tool-desc">${esc(ig.description)}</p>` : '') +
          pendingBox +
          (!needsAuth && shownSubs.length ? `<div class="work-tool-chips">${shownSubs.map(s => `<span class="work-chip">${esc(s)}</span>`).join('')}${moreSubs}</div>` : '') +
          actionsHtml +
        `</div>`;
      }).join('');
      html += `</div>`;
    }
    if (standaloneSkills.length) {
      html += `<div class="work-tools-group"><div class="work-tools-kicker"><span>Skills</span><span>${standaloneSkills.length}</span></div>`;
      html += standaloneSkills.map((sk, idx) =>
        `<div class="work-tool-card">` +
          `<div class="work-tool-top">` +
            `<span class="work-dot skill" aria-hidden="true">✦</span>` +
            `<span class="work-tool-name">${esc(sk.name)}</span>` +
            `<span class="work-type-pill">Skill</span>` +
          `</div>` +
          (sk.description ? `<p class="work-tool-desc">${esc(sk.description)}</p>` : '') +
          `<div class="work-tool-actions">` +
            (hasTask ? `<button type="button" class="opt-btn" data-tool-ask="sk:${idx}">Ask in chat</button>` : '') +
            `<button type="button" class="opt-btn primary" data-tool-new="sk:${idx}">New session</button>` +
          `</div></div>`
      ).join('');
      html += `</div>`;
    }
    body.innerHTML = html;

    const resolveEntry = key => {
      const [kind, rawIdx] = String(key || '').split(':');
      const idx = Number(rawIdx);
      if (kind === 'ig') return { kind: 'integration', item: integrations[idx] };
      if (kind === 'sk') return { kind: 'skill', item: standaloneSkills[idx] };
      return null;
    };
    body.querySelectorAll('[data-tool-ask]').forEach(btn => {
      btn.onclick = () => {
        const entry = resolveEntry(btn.dataset.toolAsk);
        $('workToolsDialog')?.close();
        closeOverlays();
        if (entry?.item) insertWorkStarterInChat(workStarterPrompt(entry.kind, entry.item));
      };
    });
    body.querySelectorAll('[data-tool-new]').forEach(btn => {
      btn.onclick = () => {
        const entry = resolveEntry(btn.dataset.toolNew);
        $('workToolsDialog')?.close();
        const pref = state.selectedFolder || (state.task && state.task.cwd) || workDefaultProject();
        openNewSheet(pref, { prompt: entry?.item ? workStarterPrompt(entry.kind, entry.item) : '' });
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
    body.querySelectorAll('[data-tool-disconnect]').forEach(btn => {
      btn.onclick = () => {
        const name = btn.dataset.toolDisconnect || '';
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
    });
  }

  function openWorkToolsDialog() {
    const dlg = $('workToolsDialog');
    if (!dlg || !isWorkMode()) return;
    renderWorkToolsDialog();
    dlg.showModal();
  }

  $('btnHeaderTools')?.addEventListener('click', openWorkToolsDialog);
  $('btnDrawerTools')?.addEventListener('click', openWorkToolsDialog);
  $('btnToolsTop')?.addEventListener('click', () => {
    elHeaderActions?.close();
    openWorkToolsDialog();
  });
  $('btnCloseWorkTools')?.addEventListener('click', () => $('workToolsDialog')?.close());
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

  function toggleWorkNewProjectForm(show) {
    const form = $('workNewProjForm');
    const inp = $('workNewProjInput');
    if (!form || !inp) return;
    form.hidden = !show;
    if (show) {
      inp.value = '';
      inp.focus();
    }
  }

  $('btnWorkNewProj')?.addEventListener('click', () => {
    const form = $('workNewProjForm');
    toggleWorkNewProjectForm(form ? form.hidden : true);
  });
  $('btnWorkNewProjCancel')?.addEventListener('click', () => toggleWorkNewProjectForm(false));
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
