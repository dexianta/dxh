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

  let workToolsTab = 'all';
  let workToolsQuery = '';

  function renderWorkToolsDialog() {
    const body = $('workToolsBody');
    const sub = $('workToolsSub');
    const bar = $('workToolsBar');
    const tabsEl = $('workToolsTabs');
    const filterEl = $('workToolsFilter');
    if (!body) return;
    if (!isWorkMode()) {
      body.innerHTML = '';
      if (bar) bar.hidden = true;
      return;
    }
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
    if (!integrations.length && !standaloneSkills.length) {
      if (bar) bar.hidden = true;
      body.innerHTML = '<div class="work-tools-empty">No integrations or skills are configured on this server yet.</div>';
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
      body.innerHTML = `<div class="work-tools-empty">No matching tools or skills${q ? ` for “${esc(workToolsQuery.trim())}”` : ''}.</div>`;
      return;
    }

    const hasTask = !!state.task;
    let html = '';
    if (filteredIntegrations.length) {
      html += `<div class="work-tools-group"><div class="work-tools-kicker"><span>Connections</span><span>${filteredIntegrations.length}</span></div>`;
      html += filteredIntegrations.map(({ ig, idx }) => {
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
              `<div class="work-auth-row">` +
                `<span class="work-auth-label">Approval code</span>` +
                `<div class="work-auth-code-wrap"><code class="work-auth-code">${esc(ig.auth_pending_code || '')}</code><button type="button" class="work-auth-copy" data-copy-code="${esc(ig.auth_pending_code || '')}">Copy</button></div>` +
              `</div>` +
              `<div class="work-auth-actions">` +
                `<a class="opt-btn primary work-auth-link" href="${esc(ig.auth_pending_url)}" target="_blank" rel="noopener noreferrer">Open ${esc(ig.label || ig.name)} to approve ↗</a>` +
                `<button type="button" class="opt-btn" data-tool-cancel-auth="${esc(ig.name)}">Cancel</button>` +
              `</div>` +
            `</div>`
          : '';
        let actionsHtml = '';
        if (ig.ready && needsAuth) {
          if (!pending) {
            actionsHtml = `<div class="work-tool-actions"><button type="button" class="opt-btn primary" data-tool-connect="${esc(ig.name)}">Connect ${esc(ig.label || ig.name)}</button></div>`;
          }
        } else if (ig.ready) {
          actionsHtml = `<div class="work-tool-actions">` +
            (hasTask ? `<button type="button" class="opt-btn primary" data-tool-ask="ig:${idx}">Use in this chat</button>` : '') +
            `<button type="button" class="opt-btn${hasTask ? '' : ' primary'}" data-tool-new="ig:${idx}">New session</button>` +
          `</div>`;
        }
        const capLabel = linked.length
          ? `Allowed actions (${subs.length}) · Includes ${linked.length === 1 ? linked[0].name + ' skill' : linked.length + ' skills'}`
          : `Allowed actions (${subs.length})`;
        const capsHtml = (!needsAuth && subs.length)
          ? `<details class="work-tool-caps"><summary>${esc(capLabel)}</summary>` +
              `<div class="work-tool-chips">${subs.map(s => `<span class="work-chip">${esc(s)}</span>`).join('')}</div>` +
            `</details>`
          : '';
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
        `</div>`;
      }).join('');
      html += `</div>`;
    }
    if (filteredSkills.length) {
      html += `<div class="work-tools-group"><div class="work-tools-kicker"><span>Skills</span><span>${filteredSkills.length}</span></div>`;
      html += filteredSkills.map(({ sk, idx }) =>
        `<div class="work-tool-card">` +
          `<div class="work-tool-top">` +
            `<span class="work-tool-icon skill" aria-hidden="true">✦</span>` +
            `<div class="work-tool-head-meta"><span class="work-tool-name">${esc(sk.name)}</span></div>` +
          `</div>` +
          (sk.description ? `<p class="work-tool-desc">${esc(sk.description)}</p>` : '') +
          `<div class="work-tool-actions">` +
            (hasTask ? `<button type="button" class="opt-btn primary" data-tool-ask="sk:${idx}">Use in this chat</button>` : '') +
            `<button type="button" class="opt-btn${hasTask ? '' : ' primary'}" data-tool-new="sk:${idx}">New session</button>` +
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
    body.querySelectorAll('[data-copy-code]').forEach(btn => {
      btn.onclick = async () => {
        const code = btn.dataset.copyCode || '';
        try {
          await navigator.clipboard.writeText(code);
          btn.textContent = 'Copied';
          setTimeout(() => { if (btn.isConnected) btn.textContent = 'Copy'; }, 1600);
        } catch (_) {
          showToast('Select the code to copy');
        }
      };
    });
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
    workToolsTab = 'all';
    workToolsQuery = '';
    renderWorkToolsDialog();
    dlg.showModal();
  }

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
