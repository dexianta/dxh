  function isYourTurnSession(s) {
    return !!(s && !s.hostOffline && (s.state === 'needs_input' || s.needs_input));
  }

  function hqAgentNeedsAttention(s) {
    return isYourTurnSession(s) || s.state === 'error';
  }

  let markSeenTimer = null;
  function clearMarkSeenTimer() {
    if (markSeenTimer) { clearTimeout(markSeenTimer); markSeenTimer = null; }
  }

  function scheduleMarkSeen() {
    clearMarkSeenTimer();
    const t = state.task;
    if (!t || !state.connected || !state.hostOnline) return;
    if (document.visibilityState !== 'visible') return;
    if (drawerCovers() || elControls.classList.contains('open')) return;
    if (state.manualUnreadTaskId && state.manualUnreadTaskId === t.id) return;
    if (t.state === 'running' || t.state === 'needs_input' || t.pending_input) return;
    const curSummary = state.sessions.find(s => s.task_id && s.task_id === t.id);
    const hasUnseen = !!(curSummary && curSummary.unread);
    if (!hasUnseen) return;
    const stamp = (curSummary && curSummary.updated_at) || t.updated_at || '';
    const seenKey = `${t.id}:${stamp}`;
    if (state.lastSentSeenKey === seenKey) return;
    markSeenTimer = setTimeout(() => {
      markSeenTimer = null;
      if (!state.task || state.task.id !== t.id || !state.connected || !state.hostOnline) return;
      if (document.visibilityState !== 'visible') return;
      if (drawerCovers() || elControls.classList.contains('open')) return;
      if (state.manualUnreadTaskId === t.id) return;
      state.lastSentSeenKey = seenKey;
      sendWS({ type: 'mark_seen', task_id: t.id });
    }, 500);
  }

  function markCurrentTaskUnread() {
    const t = state.task;
    if (!t) return;
    clearMarkSeenTimer();
    state.manualUnreadTaskId = t.id;
    state.lastSentSeenKey = '';
    sendWS({ type: 'mark_unread', req_id: nextReqId(), task_id: t.id });
  }

  function openSessionEntry(s) {
    if (!s) return;
    if (s.hostOffline) { retryCatalogSession(s); return; }
    if (s.machine && s.machine === tunnelId && !state.connected) {
      workspaceTarget = {id: tunnelId, session: s};
      connectionNotice = 'Waiting for ' + s.machineName + '…';
      showToast(connectionNotice);
      return;
    }
    if (s.task_id !== state.task?.id || (s.machine && s.machine !== tunnelId)) closeVoice();
    if (s.machine && s.machine !== tunnelId) { visitMachine(s.machine, {session:s}); return; }
    state.manualUnreadTaskId = '';
    state.lastSentSeenKey = '';
    closeOverlays();
    if (s.task_id) {
      state.selectedTaskId = s.task_id;
      state.pendingSelectTaskId = s.task_id;
      saveCurrentViewState();
      sendWS({ type: 'select_task', task_id: s.task_id });
      if (state.task?.id !== s.task_id) {
        // Show it at once: as last seen, or its name until the host sends the conversation.
        const seen = taskViews.get(JSON.stringify([tunnelId, s.task_id]));
        setCurrentTask({
          ...(seen || { id: s.task_id, name: s.name, cwd: s.cwd, folder: s.folder, harness: s.harness, timeline: [], loading: true }),
          state: s.state, pending_input: null, cached: true,
        });
        renderAll();
      }
      renderSessions();
    } else if (s.native_id) {
      showToast('Opening session…');
      sendWS({
        type: 'open_discovered',
        req_id: nextReqId(),
        harness: s.harness || '',
        native_id: s.native_id,
        cwd: s.cwd || '',
        title: s.name || '',
      });
    }
  }

  let catalogOpenAttempt = 0;
  async function retryCatalogSession(session) {
    const h = loadSavedHosts().find(host => host.tunnelId === session.machine);
    if (!h || h.tunnelId === tunnelId) { showToast((session.machineName || 'Host') + ' is offline'); return; }
    const attempt = ++catalogOpenAttempt;
    const active = tunnelId;
    const stillOpen = () => attempt === catalogOpenAttempt && active === tunnelId &&
      elDrawer.classList.contains('open') && savedLinkIsCurrent(h);
    showToast('Checking ' + machineName(h) + '…');
    // An enrollment can briefly disconnect a host as it registers its membership.
    for (let i = 0; i < 3 && stillOpen(); i++) {
      try {
        await withHostState(h, null, msg => cacheHostState(h, msg));
        if (stillOpen()) visitMachine(h.tunnelId, {session});
        return;
      } catch (error) {
        if (error.message !== 'Host offline') break;
        if (i < 2) await new Promise(resolve => setTimeout(resolve, 300));
      }
    }
    if (stillOpen()) showToast(machineName(h) + ' is unavailable');
  }

  function activeMachineName() {
    const h = availableHosts().find(host => host.tunnelId === tunnelId);
    return h ? machineName(h) : (state.hostName || '');
  }

  function sameVisit(a, b) {
    return !!a && !!b && a.taskId === b.taskId && a.machine === b.machine;
  }

  // Back and forward, as in a browser: every session shown is a visit, however it was opened.
  const visits = [];
  let visitAt = -1;
  let visitGoal = -1; // where an arrow is heading, until that session is on screen

  // Note which visited sessions have closed since. What isn't known stays as it was.
  function checkVisits() {
    const hosts = availableHosts();
    // Until the host has sent its list, an empty one says nothing.
    const listed = state.connected && state.hostOnline && !workspaceTarget;
    for (const v of visits) {
      const shown = s => s.task_id === v.taskId;
      if (v.machine === (tunnelId || '')) {
        if (listed) v.closed = !state.sessions.some(shown);
        continue;
      }
      const h = hosts.find(host => host.tunnelId === v.machine);
      const rows = h && (machines.has(h.tunnelId) ? h.sessions : savedCatalog.get(hostCatalogKey(h))?.sessions);
      if (!rows) continue;
      // Another computer's list runs late and may be cut short, so a session missing from it
      // has only closed if it was listed before and the list is whole.
      if (rows.some(shown)) { v.listed = true; v.closed = false; }
      else if (v.listed && rows.length >= (h.sessionCount || 0)) v.closed = true;
    }
  }

  function recordVisit(t) {
    // The session an arrow was heading for closed meanwhile: whatever opened instead takes its place.
    if (visitGoal >= 0) checkVisits();
    const goal = visits[visitGoal];
    const goalClosed = !!goal?.closed && goal.machine === (tunnelId || '') && !workspaceTarget;
    if (goalClosed && !t?.id && !state.selectedTaskId) { visitAt = visitGoal; visitGoal = -1; }
    // While a session is closing or a host is connecting, what's on screen isn't a choice.
    if (!t?.id || (state.selectedTaskId && state.selectedTaskId !== t.id)) return;
    const here = { taskId: t.id, machine: tunnelId || '', machineName: activeMachineName(), name: t.name || t.id };
    if (!goalClosed && sameVisit(visits[visitAt], here)) { visits[visitAt] = here; return; }
    if (goalClosed || sameVisit(goal, here)) {
      visitAt = visitGoal;
      visits[visitAt] = here;
    } else {
      visits.splice(visitAt + 1, Infinity, here);
      if (visits.length > 50) visits.shift();
      visitAt = visits.length - 1;
    }
    visitGoal = -1;
  }

  // The nearest visit in that direction that can still be opened: skips closed sessions and offline hosts.
  function findVisit(step) {
    for (let i = visitAt + step; i >= 0 && i < visits.length; i += step) {
      const v = visits[i];
      if (v.closed || sameVisit(v, visits[visitAt])) continue;
      if (v.machine !== (tunnelId || '')) {
        const host = availableHosts().find(h => h.tunnelId === v.machine);
        if (host && getHostEffectiveStatus(host).status === 'online') return i;
      } else if (state.connected && state.hostOnline && state.sessions.some(s => s.task_id === v.taskId)) {
        return i;
      }
    }
    return -1;
  }

  function goVisit(step) {
    const i = findVisit(step);
    if (i < 0) return;
    const v = visits[i];
    visitGoal = i;
    openSessionEntry(v.machine === (tunnelId || '')
      ? state.sessions.find(s => s.task_id === v.taskId)
      : { task_id: v.taskId, name: v.name, machine: v.machine, machineName: v.machineName });
    // Nothing opened and nothing on its way, such as while a message is still sending.
    if (visitGoal === i && !workspaceTarget) visitGoal = -1;
    renderHeader();
  }

  function renderVisitArrows() {
    checkVisits();
    for (const [id, step, word] of [['btnNavBack', -1, 'Back'], ['btnNavForward', 1, 'Forward']]) {
      const v = visits[findVisit(step)];
      const button = $(id);
      const name = v && (state.sessions.find(s => v.machine === (tunnelId || '') && s.task_id === v.taskId)?.name || v.name);
      const label = v ? `${word} to ${v.machine !== (tunnelId || '') && v.machineName ? v.machineName + ' · ' : ''}${name}` : word;
      button.disabled = !v;
      if (button.title !== label) { button.title = label; button.setAttribute('aria-label', label); }
    }
  }

  $('btnNavBack').onclick = () => goVisit(-1);
  $('btnNavForward').onclick = () => goVisit(1);
  document.addEventListener('keydown', ev => {
    if (!ev.metaKey || ev.ctrlKey || ev.altKey || ev.shiftKey || (ev.key !== '[' && ev.key !== ']')) return;
    ev.preventDefault();
    if (!document.querySelector('dialog[open], .sheet.open')) goVisit(ev.key === '[' ? -1 : 1);
  });

  // The pill hangs below the search bar and the pinned question, whichever are there. Called where
  // those change: watching their size instead makes Safari report a layout loop.
  let pillFrame = 0;
  function placeAttnPill() {
    const corner = $('chatFloatCorner');
    if (pillFrame || !corner || (elAttnPill.hidden && $('hqStrip').hidden)) return;
    pillFrame = requestAnimationFrame(() => {
      pillFrame = 0;
      const bottom = Math.max(...[$('chatFindBar'), elStickyQ].map(el => el?.offsetHeight ? el.offsetTop + el.offsetHeight : 0));
      if (corner.style.getPropertyValue('--attn-top') !== bottom + 'px') corner.style.setProperty('--attn-top', bottom + 'px');
    });
  }

  function renderHeader() {
    const t = state.task;
    const allSessions = workspaceSessions();
    const waitingSessions = allSessions.filter(isYourTurnSession).sort(compareSessionRecency);
    const attnCount = waitingSessions.length;
    const badge = $('attnBadge');
    if (attnCount > 0) {
      badge.textContent = String(attnCount);
      badge.style.display = 'inline-flex';
    } else {
      badge.style.display = 'none';
    }
    recordVisit(t);
    renderVisitArrows();

    const otherWaiting = waitingSessions.filter(s => !(t && s.task_id && (!s.machine || s.machine === tunnelId) && s.task_id === t.id));
    const first = state.connected && state.hostOnline ? otherWaiting[0] : null;
    if (first) {
      const machine = availableHosts().length > 1 && first.machineName ? first.machineName + ' · ' : '';
      const more = otherWaiting.length - 1;
      if (!elAttnPill.firstChild) elAttnPill.innerHTML = statusIcon('needs_input') + '<span>Needs you</span>';
      const label = `Needs you: open ${machine}${first.name}` + (more ? `, ${more} more waiting` : '');
      if (elAttnPill.getAttribute('aria-label') !== label) elAttnPill.setAttribute('aria-label', label);
      elAttnPill.onclick = () => openSessionEntry(first);
    }
    if (elAttnPill.hidden === !!first) {
      // The room above the first message comes and goes with it: keep what is being read in place.
      const atBottom = isTimelineAtBottom();
      const top = elTimeline.scrollTop;
      const height = elTimeline.scrollHeight;
      elAttnPill.hidden = !first;
      placeAttnPill();
      if (atBottom) elTimeline.scrollTop = elTimeline.scrollHeight;
      else if (top > 0) elTimeline.scrollTop = top + elTimeline.scrollHeight - height;
    }
    const notesBadge = $('notesBadge');
    const totalNotes = state.parked.length;
    notesBadge.textContent = totalNotes > 99 ? '99+' : String(totalNotes);
    notesBadge.hidden = totalNotes === 0;

    if (!t) {
      if (!tunnelId || (!gateway && !secret)) {
        $('sessTitle').textContent = 'DXH remote';
        $('sessSub').textContent = workspaceKey ? 'Workspace' : 'Scan or paste a dxh link';
      } else if (isWorkMode()) {
        $('sessTitle').textContent = state.connected ? (state.workMode.title || 'DXH Work') : (state.revoked ? 'Disconnected' : 'Connecting…');
        $('sessSub').textContent = state.connected ? `${state.sessions.length} ${state.sessions.length === 1 ? 'session' : 'sessions'}` : 'Connecting…';
      } else {
        $('sessTitle').textContent = state.connected ? 'Select a session' : (state.revoked ? 'Disconnected' : 'Connecting…');
        $('sessSub').textContent = state.connected ? `${state.sessions.length} sessions` : 'DXH remote control';
      }
      $('sessHarness').style.display = 'none';
      $('sessHarness').parentElement?.classList.remove('has-model', 'has-harness');
      $('sessState').style.display = 'none';
      $('sessFolder').style.display = 'none';
      return;
    }

    const curSessSummary = state.sessions.find(s => s.task_id && s.task_id === t.id);
    const isYourTurn = t.state === 'needs_input' || !!t.needs_reply || !!(curSessSummary && curSessSummary.needs_input);

    $('sessTitle').textContent = curSessSummary?.hq_root === t.id ? curSessSummary.name : t.name;

    // Row 1: [folder chip] session name. The folder is the "where am I" anchor.
    const rawFolderName = t.folder || String(t.cwd || '').replace(/\/+$/, '').split('/').pop() || '';
    const isQuickSession = isWorkMode() && workDefaultProject() && projectRootForCwd(t.cwd) === workDefaultProject();
    const folderName = isQuickSession ? 'Quick session' : rawFolderName;
    const fChip = $('sessFolder');
    $('sessFolderName').textContent = folderName;
    fChip.title = isWorkMode() ? folderName : (t.cwd || folderName);
    fChip.style.display = folderName ? 'inline-flex' : 'none';

    // Row 2: [live/blocked/error state] · harness · model (effort) [· ask].
    const sEl = $('sessState');
    const effState = (isYourTurn && t.state !== 'running' && t.state !== 'error') ? 'needs_input' : t.state;
    if (sEl.dataset.state !== effState) {
      sEl.dataset.state = effState;
      if (effState === 'running') {
        sEl.innerHTML = statusIcon('running');
        sEl.title = 'Running';
      } else if (effState === 'needs_input') {
        sEl.textContent = '● Needs you';
        sEl.title = '';
      } else if (effState === 'error') {
        sEl.textContent = '✕ error';
        sEl.title = '';
      } else {
        sEl.innerHTML = '';
        sEl.title = '';
      }
      sEl.setAttribute('aria-label', effState === 'needs_input' ? 'Needs you' : effState);
      sEl.className = 'sess-state ' + effState;
    }
    sEl.style.display = effState === 'idle' ? 'none' : 'inline-flex';

    const hEl = $('sessHarness');
    const workOn = isWorkMode();
    hEl.textContent = t.harness;
    hEl.className = 'sub-harness ' + t.harness;
    hEl.style.display = workOn ? 'none' : 'inline';

    const subRow = hEl.parentElement;
    const subParts = [];
    const effModel = t.model || (workOn && state.workMode?.default_model) || '';
    if (effModel) {
      // The harness is already shown (or carried via color on phone), so drop a redundant "claude-" prefix.
      const model = t.harness && effModel.startsWith(t.harness + '-') ? effModel.slice(t.harness.length + 1) : effModel;
      subParts.push(`<span class="sub-model ${esc(t.harness || '')}">${esc(model + (t.effort ? ' (' + t.effort + ')' : ''))}</span>`);
    }
    if (t.permission_mode === 'ask') subParts.push('<span class="perm-ask">ask</span>');
    if (subRow) {
      subRow.classList.toggle('has-harness', !workOn && !!t.harness);
      subRow.classList.toggle('has-model', !!effModel);
    }
    const sup = t.supervision?.harness;
    $('sessSub').innerHTML = subParts.join(' · ') +
      (sup ? `<span class="sup-by">${subParts.length ? ' · ' : ''}supervised by <strong class="ag ${esc(sup)}">${esc(sup)}</strong></span>` : '');
  }

  function isSubagentActive(s) {
    return !!(s && (s.status === 'running' || s.status === 'in_progress'));
  }

  function subagentTitle(s) {
    return String((s && (s.role || s.type || s.id)) || 'Subagent').trim() || 'Subagent';
  }

  function bgTaskTitle(bt) {
    return String((bt && (bt.summary || bt.command || bt.full_command || bt.id)) || 'Background task').trim() || 'Background task';
  }

  function renderStrips() {
    const t = state.task;
    const steps = (t && Array.isArray(t.steps)) ? t.steps : [];
    const bgTasks = (t && Array.isArray(t.bg_tasks)) ? t.bg_tasks : [];

    const stripParts = [];
    if (steps.length > 0) {
      const done = steps.filter(s => s.status === 'completed' || s.status === 'done').length;
      const cur = steps.find(s => s.status === 'in_progress') || steps[steps.length - 1];
      stripParts.push(`<strong style="color:var(--accent)">Steps ${done}/${steps.length}</strong>${cur && cur.title ? ` <span class="strip-preview">${esc(cur.title)}</span>` : ''}`);
    }
    if (bgTasks.length > 0) {
      let part = `<strong style="color:var(--green)">${bgTasks.length} bg task${bgTasks.length > 1 ? 's' : ''}</strong>`;
      if (bgTasks.length === 1 && steps.length === 0) {
        part += ` <span class="strip-preview">${esc(bgTaskTitle(bgTasks[0]))}</span>`;
      }
      stripParts.push(part);
    }

    if (stripParts.length > 0) {
      if (state.stripExpandedTaskId !== t.id) {
        state.stripExpanded = false;
        state.stripExpandedTaskId = t.id;
      }
      const expanded = !!state.stripExpanded;
      const stripSig = JSON.stringify([t.id, expanded, steps, bgTasks]);
      if (elSteps.dataset.sig !== stripSig) {
        const prevPanel = elSteps.querySelector('.strip-panel');
        const prevScroll = prevPanel ? prevPanel.scrollTop : 0;
        elSteps.dataset.sig = stripSig;
        elSteps.classList.toggle('expanded', expanded);

        let panelHtml = '';
        if (expanded) {
          const sections = [];
          if (bgTasks.length > 0) {
            const bgRows = bgTasks.map(bt => {
              const title = bgTaskTitle(bt);
              const cmd = String(bt.full_command || bt.command || '').trim();
              const showCmd = cmd && cmd !== title;
              const age = relTime(bt.updated_at);
              return `<div class="strip-row">` +
                `<span class="strip-dot bg" aria-hidden="true">${statusIcon('running')}</span>` +
                `<div class="strip-row-body">` +
                  `<div class="strip-row-head"><span class="strip-row-title">${esc(title)}</span>${age ? `<span class="strip-row-age">${esc(age)}</span>` : ''}</div>` +
                  (showCmd ? `<div class="strip-row-sub mono">${esc(cmd)}</div>` : '') +
                `</div></div>`;
            }).join('');
            sections.push(`<div class="strip-sec"><div class="strip-sec-title">Background tasks (${bgTasks.length})</div>${bgRows}</div>`);
          }
          if (steps.length > 0) {
            const stepRows = steps.map(sp => {
              let dotCls = 'muted', dotGlyph = '○', rowCls = 'strip-row';
              if (sp.status === 'done' || sp.status === 'completed') {
                dotCls = 'ok'; dotGlyph = '✓'; rowCls = 'strip-row done';
              } else if (sp.status === 'in_progress') {
                dotCls = 'step-run'; dotGlyph = statusIcon('running');
              } else if (sp.status === 'failed' || sp.status === 'error') {
                dotCls = 'err'; dotGlyph = '✕';
              } else if (sp.status === 'skipped') {
                dotCls = 'muted'; dotGlyph = '–'; rowCls = 'strip-row done';
              }
              return `<div class="${rowCls}">` +
                `<span class="strip-dot ${dotCls}" aria-hidden="true">${dotGlyph}</span>` +
                `<div class="strip-row-body"><div class="strip-row-title">${esc(sp.title || '')}</div></div>` +
              `</div>`;
            }).join('');
            sections.push(`<div class="strip-sec"><div class="strip-sec-title">Steps (${steps.length})</div>${stepRows}</div>`);
          }
          panelHtml = `<div class="strip-panel">${sections.join('')}</div>`;
        }

        elSteps.innerHTML =
          `<button class="strip-toggle" type="button" aria-expanded="${expanded ? 'true' : 'false'}" aria-label="Toggle background tasks and steps details">` +
            `<span class="strip-summary">${stripParts.join(' <span style="color:var(--dim)">·</span> ')}</span>` +
            `<span class="strip-chev" aria-hidden="true"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="m6 15 6-6 6 6"/></svg></span>` +
          `</button>` +
          panelHtml;

        const toggleBtn = elSteps.querySelector('.strip-toggle');
        if (toggleBtn) {
          toggleBtn.onclick = () => {
            if (!state.task) return;
            state.stripExpandedTaskId = state.task.id;
            state.stripExpanded = !state.stripExpanded;
            renderStrips();
          };
        }
        const nextPanel = elSteps.querySelector('.strip-panel');
        if (nextPanel && prevScroll > 0) nextPanel.scrollTop = prevScroll;
      }
      elSteps.style.display = 'flex';
    } else {
      elSteps.dataset.sig = '';
      elSteps.classList.remove('expanded');
      elSteps.style.display = 'none';
      if (!t || state.stripExpandedTaskId === t.id) {
        state.stripExpanded = false;
      }
    }

    if (t && Array.isArray(t.queued_prompts) && t.queued_prompts.length > 0) {
      const qSig = JSON.stringify([t.id, t.queued_prompts]);
      if (elQueue.dataset.qsig !== qSig) {
        elQueue.dataset.qsig = qSig;
        const rows = t.queued_prompts.map((q, idx) => {
          const num = t.queued_prompts.length > 1 ? `<span style="color:var(--dim)">${idx + 1}.</span> ` : '';
          return `<div class="queue-row">${num}${esc(q)}</div>`;
        }).join('');
        elQueue.innerHTML =
          `<div class="queue-head">` +
            `<strong style="color:var(--amber)">Queued (${t.queued_prompts.length})</strong>` +
            `<div class="queue-actions">` +
              `<button class="queue-btn primary" id="btnSendQueuedNow" type="button">Send now</button>` +
              `<button class="queue-btn" id="btnCancelQueued" type="button" title="Remove last queued">✕</button>` +
            `</div>` +
          `</div>` +
          `<div class="queue-items">${rows}</div>`;
        const btnNow = $('btnSendQueuedNow');
        if (btnNow) btnNow.onclick = () => {
          if (!state.task) return;
          if (sendWS({ type: 'send_queued_now', req_id: nextReqId(), task_id: state.task.id })) holdButton(btnNow);
        };
        const btnCancel = $('btnCancelQueued');
        if (btnCancel) btnCancel.onclick = () => {
          if (!state.task) return;
          if (sendWS({ type: 'cancel_queued', req_id: nextReqId(), task_id: state.task.id })) holdButton(btnCancel);
        };
      }
      elQueue.style.display = 'flex';
    } else {
      elQueue.dataset.qsig = '';
      elQueue.style.display = 'none';
    }

  }

  function renderInputCard(force) {
    const t = state.task;
    const req = t && t.pending_input;
    if (!req) {
      elInputCard.style.display = 'none';
      state.lastInputId = '';
      state.renderedInputKey = '';
      state.multiAnswers = {};
      return;
    }
    const inputKey = `${t.id}:${req.id}`;
    if (req.id !== state.lastInputId) {
      state.lastInputId = req.id;
      state.multiAnswers = {};
    }
    if (!force && state.renderedInputKey === inputKey) {
      return;
    }
    state.renderedInputKey = inputKey;
    elInputCard.style.display = 'block';
    elToast?.classList.remove('show');
    queueMicrotask(markDecisionBusy); // once the card below is in place

    // Multi-question prompt (ask_question / AskUserQuestion).
    if (Array.isArray(req.questions) && req.questions.length > 0) {
      const qHtml = req.questions.map((q, qi) => {
        const opts = (q.options || []).map(o => {
          const sel = isOptionSelected(q.id, o.label);
          return `<button class="opt-btn${sel ? ' selected' : ''}" data-qid="${esc(q.id)}" data-multi="${q.multi_select ? '1' : '0'}" data-val="${esc(o.label)}">${esc(o.label)}${o.description ? `<span class="opt-desc">${esc(o.description)}</span>` : ''}</button>`;
        }).join('');
        const curText = state.multiAnswers[q.id + '__custom'] || '';
        return `<div class="q-block"><div class="q-text">${qi + 1}. ${esc(q.question)}</div><div class="opt-grid">${opts}</div><input class="q-custom" data-qid="${esc(q.id)}" placeholder="Or type a custom answer…" value="${esc(curText)}"></div>`;
      }).join('');
      elInputCard.innerHTML = `<div class="input-card-inner"><div class="input-card-title">▲ ${esc(req.title || 'Agent Question')}</div>${qHtml}<div style="display:flex;gap:8px;justify-content:flex-end"><button class="opt-btn danger" id="btnCancelInput">Cancel</button><button class="opt-btn primary" id="btnSubmitAnswers">Submit Answers</button></div></div>`;

      elInputCard.querySelectorAll('.opt-btn[data-qid]').forEach(btn => {
        btn.onclick = () => {
          const qid = btn.dataset.qid;
          const val = btn.dataset.val;
          const multi = btn.dataset.multi === '1';
          if (multi) {
            const set = new Set(Array.isArray(state.multiAnswers[qid]) ? state.multiAnswers[qid] : []);
            if (set.has(val)) set.delete(val); else set.add(val);
            state.multiAnswers[qid] = Array.from(set);
          } else {
            state.multiAnswers[qid] = val;
          }
          renderInputCard(true);
        };
      });
      elInputCard.querySelectorAll('.q-custom').forEach(inp => {
        inp.oninput = () => { state.multiAnswers[inp.dataset.qid + '__custom'] = inp.value; };
      });
      $('btnCancelInput').onclick = () => sendDecision(req.id, { request_id: req.id, action: 'cancel' });
      $('btnSubmitAnswers').onclick = () => {
        const answers = {};
        for (const q of req.questions) {
          const custom = (state.multiAnswers[q.id + '__custom'] || '').trim();
          if (custom) {
            answers[q.id] = custom;
          } else if (Array.isArray(state.multiAnswers[q.id])) {
            answers[q.id] = state.multiAnswers[q.id].join(', ');
          } else if (state.multiAnswers[q.id]) {
            answers[q.id] = state.multiAnswers[q.id];
          } else if (q.options && q.options.length > 0) {
            answers[q.id] = q.options[0].label;
          }
        }
        sendDecision(req.id, { request_id: req.id, action: 'answer', answers });
      };
      return;
    }

    // Standard permission / single-prompt options.
    const opts = (req.options && req.options.length > 0) ? req.options : [
      { id: 'allow_once', label: 'Allow once', kind: 'allow_once' },
      { id: 'allow_always', label: 'Allow always', kind: 'allow_always' },
      { id: 'deny', label: 'Deny', kind: 'deny' },
    ];
    const btns = opts.map((o, idx) => {
      const cls = o.kind === 'deny' || o.id === 'cancel' ? 'danger' : (idx === 0 ? 'primary' : '');
      return `<button class="opt-btn ${cls}" data-oid="${esc(o.id)}" data-kind="${esc(o.kind || '')}" data-label="${esc(o.label)}">${esc(o.label)}${o.description ? `<span class="opt-desc">${esc(o.description)}</span>` : ''}</button>`;
    }).join('');
    const textBox = req.allow_text
      ? `<div style="display:flex;gap:8px"><input id="inputCardFreeText" placeholder="Type response…" style="flex:1;padding:8px 10px;border-radius:10px;border:1px solid var(--border);background:var(--bg)"><button class="opt-btn primary" id="btnSendFreeText">Reply</button></div>`
      : '';
    elInputCard.innerHTML = `<div class="input-card-inner"><div class="input-card-title">▲ ${esc(req.title || 'Action Required')}</div>${req.details ? `<div class="input-card-details">${esc(req.details)}</div>` : ''}<div class="opt-grid">${btns}</div>${textBox}</div>`;

    elInputCard.querySelectorAll('.opt-btn[data-oid]').forEach(btn => {
      btn.onclick = () => {
        const oid = btn.dataset.oid;
        const kind = btn.dataset.kind;
        let action = kind || 'answer';
        if (oid === 'allow_once' || oid === 'allow_always' || oid === 'deny' || oid === 'cancel') action = oid;
        if (req.kind === 'question' && action === 'choice') action = 'answer';
        sendDecision(req.id, { request_id: req.id, action, option_id: oid, text: btn.dataset.label });
      };
    });
    const freeBtn = $('btnSendFreeText');
    if (freeBtn) {
      freeBtn.onclick = () => {
        const txt = ($('inputCardFreeText').value || '').trim();
        if (!txt) return;
        sendDecision(req.id, { request_id: req.id, action: 'answer', text: txt });
      };
    }
  }

  function isOptionSelected(qid, val) {
    const cur = state.multiAnswers[qid];
    if (Array.isArray(cur)) return cur.includes(val);
    return cur === val;
  }

  function sendDecision(inputId, decision) {
    if (!state.task || state.pendingDecision) return;
    const reqId = nextReqId();
    if (!sendWS({ type: 'respond_input', req_id: reqId, task_id: state.task.id, decision })) return;
    // Answered on screen at once; the card goes away when the host confirms.
    state.pendingDecision = { reqId, inputId, taskId: state.task.id, timer: setTimeout(() => releaseDecision('No answer from the host — try again'), 10000) };
    markDecisionBusy();
  }
  function markDecisionBusy() {
    const card = elInputCard.firstElementChild;
    if (!card) return;
    const busy = !!state.pendingDecision && state.pendingDecision.inputId === state.lastInputId;
    card.classList.toggle('busy', busy);
    const title = card.querySelector('.input-card-title');
    if (title && busy) title.textContent = 'Sending your answer…';
  }
  function releaseDecision(why) {
    if (!state.pendingDecision) return;
    clearTimeout(state.pendingDecision.timer);
    state.pendingDecision = null;
    renderInputCard(true);
    if (why) showToast(why);
  }
  function decisionAnswered(msg) {
    const d = state.pendingDecision;
    if (!d || msg.req_id !== d.reqId) return false;
    if (!msg.ok) { releaseDecision('Error: ' + (msg.error || 'answer not accepted')); return true; }
    clearTimeout(d.timer);
    state.pendingDecision = null;
    state.answered = { taskId: d.taskId, inputId: d.inputId, at: Date.now() };
    if (state.task?.id === d.taskId && state.task.pending_input?.id === d.inputId) {
      state.task = { ...state.task, pending_input: null };
      renderInputCard(false);
    }
    return true;
  }

  function stopTurn() {
    if (!state.task) return;
    if (!sendWS({ type: 'cancel_turn', req_id: nextReqId(), task_id: state.task.id })) return;
    const mine = state.stopping = { taskId: state.task.id };
    setTimeout(() => {
      if (state.stopping !== mine) return;
      state.stopping = null; // still going: let the user press it again
      renderWorkingBar();
      updateComposerState();
    }, 6000);
    renderWorkingBar();
    updateComposerState();
  }

  // Shows a tap was taken: the button comes back when the host redraws it, or after a while.
  function holdButton(btn) {
    btn.disabled = true;
    setTimeout(() => { btn.disabled = false; }, 5000);
  }

  // A session is working while its turn runs or its background agents/shells do (the host
  // sends working:true; state alone reads "idle" once the turn ends).
  function isWorkingSession(s) {
    return !s.hostOffline && (s.state === 'running' || !!s.working);
  }

