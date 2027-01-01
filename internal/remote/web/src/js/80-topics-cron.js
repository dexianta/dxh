  // Topics and agents follow the selected thread. Clear cutoffs are local to this window.
  const hqWide = matchMedia('(min-width: 980px)');
  const hqDialog = $('hqDialog');
  const hqHidden = new Map();
  const hqStatuses = {
    blocked: ['▲', 'Blocked', 'wait'],
    active: ['●', 'Active', 'live'],
    parked: ['◐', 'Paused', 'idle'],
    done: ['✓', 'Done', 'idle'],
  };
  let hqRoot = '', hqHistoryOpen = false, hqTimer, hqSignature = '', hqMetaSig = '';
  let hqTopicsRoot = '', hqExplicit = false;
  let hqTab = 'hq';
  const hqTabs = {hq: $('hqTab'), notes: $('hqNotesTab'), cron: $('hqCronTab'), todos: $('hqTodosTab')};
  const hqRequests = new Map();

  function hqSession(id) {
    if (id) return state.sessions.find(s => s.task_id === id);
  }

  function threadRoot(id) {
    return hqSession(id)?.hq_root || id || '';
  }

  function hqError(action, message) {
    if (action === 'history' && hqHistoryOpen) $('hqResults').textContent = message;
    else showToast(message);
  }

  function receiveHQState(msg, root = msg.hq_root || threadRoot(msg.task_id || msg.task?.id)) {
    state.hqTopics = msg.hq_topics || [];
    hqTopicsRoot = root;
  }

  function deleteHQRequest(action) {
    const req = hqRequests.get(action);
    if (req?.timer) clearTimeout(req.timer);
    hqRequests.delete(action);
  }

  function clearHQRequests() {
    clearTimeout(hqTimer);
    hqTimer = null;
    for (const req of hqRequests.values()) {
      if (req?.timer) clearTimeout(req.timer);
    }
    hqRequests.clear();
    if (hqHistoryOpen) {
      hqHistoryOpen = false;
      $('hqHistoryHeading').hidden = $('hqQuery').hidden = $('hqResults').hidden = true;
      $('hqList').hidden = false;
      $('hqHistory').textContent = 'History';
      $('hqResults').replaceChildren();
    }
    hqRoot = '';
    hqTopicsRoot = '';
    hqSignature = '';
    hqMetaSig = '';
  }

  function hqRequest(action, extra = {}) {
    const task = state.task?.id;
    if (!task) return;
    if (action !== 'history' && hqRequests.has(action)) return;
    if (action === 'history') deleteHQRequest('history');
    const req = nextReqId();
    if (!state.connected || !state.hostOnline || !sendWS({type: 'hq', action, task_id: task, req_id: req, ...extra})) {
      return hqError(action, 'Host offline');
    }
    const request = {req, root: hqRoot, task, timer: null};
    hqRequests.set(action, request);
    const timeoutMs = action === 'topic_auto' ? 65000 : 12000;
    request.timer = setTimeout(() => {
      if (hqRequests.get(action) !== request) return;
      hqRequests.delete(action);
      hqError(action, 'Host did not respond. Try again.');
    }, timeoutMs);
  }

  function selectHQ(id) {
    const row = hqSession(id);
    if (!row) { showToast('Session archived · summary retained'); return; }
    if (!state.connected || !state.hostOnline) { showToast('Host offline'); return; }
    if (hqHistoryOpen) {
      hqHidden.get(hqRoot)?.delete(id);
      showHQHistory(false);
    }
    openSessionEntry(row);
    renderAll();
  }

  function receiveHQ(msg) {
    const request = hqRequests.get(msg.action);
    if (!request || request.req !== msg.req_id) return;
    deleteHQRequest(msg.action);
    if (!msg.ok) return hqError(msg.action, msg.error || 'Topics and sub-agents are unavailable');
    if (msg.action === 'clear_fresh') {
      hqHidden.delete(request.root);
      if (state.selectedTaskId !== request.task) return;
      let row = hqSession(msg.task_id);
      if (!row) {
        const folder = folderBaseLabel(msg.cwd);
        row = {kind: 'task', task_id: msg.task_id, cwd: msg.cwd, folder, name: state.task.name};
        state.sessions = [...state.sessions, row];
      }
      receiveHQState(msg);
      openSessionEntry(row);
      showToast(msg.message || 'Fresh thread ready');
      return;
    }
    if (msg.action === 'clear') {
      const hidden = hqHidden.get(request.root) || new Map();
      for (const [id, at] of Object.entries(msg.hq_cleared || {})) hidden.set(id, at);
      if (hidden.size) hqHidden.set(request.root, hidden);
      if (state.selectedTaskId !== request.task) return;
      closeChatFind(false);
      renderAll();
      showToast(msg.message || 'View cleared · Saved in history');
    } else if (msg.task_id !== hqRoot) {
      return;
    } else if (msg.action === 'topic_status' || msg.action === 'topic_add' || msg.action === 'topic_auto') {
      receiveHQState(msg);
      renderHQ();
      if (msg.action === 'topic_add' || msg.action === 'topic_auto') showToast(msg.message);
    } else if (msg.action === 'history' && hqHistoryOpen) {
      renderHQHistory(msg);
    }
  }

  function hqCommand(args) {
    if (!state.task?.id) { openDrawer(); return; }
    const [action, ...rest] = args.trim().split(/\s+/);
    if (!action) {
      if (hqHistoryOpen) showHQHistory(false);
      showHQPanel();
    } else if (action === 'history') {
      showHQHistory(true, rest.join(' '));
    } else if (action === 'add' && rest.length) {
      const [topic_slug, ...title] = rest;
      hqRequest('topic_add', {topic_slug, title: title.join(' ')});
    } else if (action === 'auto') {
      const sub = (rest[0] || 'status').toLowerCase();
      if (sub === 'now' || sub === 'run' || sub === 'refresh') showToast('Summarizing project topics…');
      hqRequest('topic_auto', {text: sub});
    } else if (action === 'refresh') {
      showToast('Summarizing project topics…');
      hqRequest('topic_auto', {text: 'now'});
    } else if (action === 'clear' && (!rest.length || rest.join(' ') === '--fresh')) {
      changeHQView(rest.length ? 'clear_fresh' : 'clear');
    } else if (action === 'restore' && !rest.length) {
      changeHQView('restore');
    } else {
      showToast('Use /topics, /topics add <slug> [title], /topics auto [on|off|now], /topics history [query], /clear [--fresh], or /restore');
    }
  }

  function changeHQView(action) {
    if (state.task?.id !== hqRoot) {
      showToast('Return to Main to clear or restore the view');
      return;
    }
    if (hqDialog.open) hqDialog.close();
    if (action !== 'restore') {
      hqRequest(action, {hq_cleared: Object.fromEntries(hqHidden.get(hqRoot) || [])});
      return;
    }
    deleteHQRequest('clear');
    hqHidden.delete(hqRoot);
    renderAll();
    showToast('View restored');
  }

  const cronDialog = $('cronDialog');
  const cronRequests = new Map();
  let cronSelected = '', cronHistory = '', cronHistoryReq = 0, cronSaveReq = 0;
  let cronRendered, cronEditing, cronEditValues;

  function resetCron() {
    cronSelected = cronHistory = '';
    cronHistoryReq++;
    cronRendered = cronEditing = cronEditValues = null;
    $('cronList').replaceChildren();
    if (cronDialog.open) cronDialog.close();
    $('cronForm').reset();
  }

  function clearCronRequests() {
    for (const fn of cronRequests.values()) {
      if (fn?.timer) clearTimeout(fn.timer);
    }
    cronRequests.clear();
  }

  function cronRequest(type, fields, done) {
    const req_id = nextReqId();
    const timer = setTimeout(() => {
      cronRequests.get(req_id)?.({error: 'Host did not respond. Check the job before retrying.'});
    }, type === 'cron_draft' ? 3000 : 12000);
    const finish = msg => {
      clearTimeout(timer);
      cronRequests.delete(req_id);
      done(msg);
    };
    finish.timer = timer;
    cronRequests.set(req_id, finish);
    if (state.netOffline || !state.connected || !state.hostOnline || !sendWS({type, req_id, ...fields})) {
      finish({error: 'Host offline'});
    }
  }

  const cronCommandActions = new Map([
    ['run', {type: 'cron_run_now', message: 'Run requested for'}],
    ['pause', {type: 'cron_set_enabled', enabled: false, message: 'Paused'}],
    ['enable', {type: 'cron_set_enabled', enabled: true, message: 'Enabled'}],
    ['rm', {type: 'cron_delete', message: 'Deleted'}],
  ]);

  // Returns true when handled locally; returns false to forward `/cron <sentence>` to the
  // active agent so it can inspect the project and propose a standalone job for confirmation.
  function cronCommand(cmd, arg) {
    if (!state.task) { openDrawer(); return true; }
    const [, first = '', rest = ''] = arg.match(/^(\S+)(?:\s+([\s\S]*))?$/) || [];
    const subcommand = first.toLowerCase();
    if (!arg || (subcommand === 'add' && !rest)) {
      showHQPanel('cron');
      if (arg) openCronEditor();
      clearComposerInput();
      return true;
    }

    const input = elInput.value;
    const taskID = state.task.id;
    const isCurrentInput = () => state.task?.id === taskID && elInput.value === input && !state.pendingAttachments.length;
    if (subcommand === 'add') {
      cronRequest('cron_draft', {text: rest}, msg => {
        // Keep the command in the composer until its draft is ready to review.
        if (!isCurrentInput() || cronDialog.open) return;
        const draft = msg.ok && msg.cron_draft;
        showHQPanel('cron');
        openCronEditor(draft || {prompt: rest, matched: false});
        clearComposerInput();
      });
      return true;
    }

    const action = cronCommandActions.get(subcommand);
    if (action) {
      if (!rest) { showToast('Usage: /cron ' + subcommand + ' <name or id>'); return true; }
      const ref = rest.toLowerCase();
      const jobs = state.cronJobs;
      const byID = jobs.find(job => job.id === rest);
      const byName = jobs.filter(job => job.name.toLowerCase() === ref);
      const project = sessionProjectRoot(state.task);
      const here = byName.filter(job => sessionProjectRoot(job) === project);
      const matches = here.length ? here : byName;
      if (!byID && matches.length > 1) {
        showToast('Multiple cron jobs named “' + rest + '”. Use the job ID.');
        return true;
      }
      const job = byID || matches[0];
      if (!job) {
        if (/\s/.test(rest)) {
          cronRequest('cron_draft', {text: arg}, msg => {
            if (!isCurrentInput() || cronDialog.open) return;
            if (msg.ok && msg.cron_draft?.matched) {
              clearComposerInput();
              queueMessage('/' + cmd + ' ' + arg, []);
              scrollTimelineToBottom(true);
              showToast('Asking agent to inspect & propose cron job…');
              return;
            }
            showToast('Cron job “' + rest + '” not found');
          });
          return true;
        }
        showToast('Cron job “' + rest + '” not found');
        return true;
      }
      cronRequest(action.type, {job_id: job.id, enabled: action.enabled}, msg => {
        const error = msg.error || msg.cron_run?.error;
        if (error || !msg.ok) { showToast(error || 'Cron action failed'); return; }
        if (isCurrentInput()) clearComposerInput();
        showToast(action.message + ' “' + job.name + '”');
      });
      return true;
    }

    showToast('Asking agent to inspect & propose cron job…');
    return false;
  }

  function receiveCron(msg) {
    // A long timeline and the jobs can exceed a single sync frame.
    if (msg.type === 'state_sync' && msg.error && !msg.cron_jobs) {
      cronRequest('cron_list', {}, result => {
        receiveCron(result);
        renderHQ();
      });
      return;
    }
    if (hqTab === 'cron' && (state.cronJobs.length || msg.cron_jobs?.length)) hqExplicit = false;
    state.cronJobs = msg.cron_jobs || [];
    cronNotice(msg.error || '');
    if (!state.cronJobs.some(j => j.id === cronSelected)) cronSelected = '';
    if (!state.cronJobs.length) $('cronList').replaceChildren();
  }

  function cronNext(iso) {
    const ms = tsMs(iso);
    if (!ms) return 'paused';
    const minutes = Math.ceil((ms - Date.now()) / 60000);
    if (minutes <= 0) return 'due';
    if (minutes < 60) return 'in ' + minutes + 'm';
    const date = new Date(ms);
    if (minutes >= 1440) return date.toLocaleDateString([], {month:'short', day:'numeric'});
    return date.toLocaleTimeString([], {hour:'2-digit', minute:'2-digit', hourCycle:'h23'});
  }

  function cronJobCard(job, other) {
    const open = job.id === cronSelected;
    const status = job.last_run_status === 'running' ? 'running' : !job.enabled ? 'paused'
      : job.last_run_status === 'error' ? 'error' : 'enabled';
    const last = job.last_run_at
      ? `${esc(job.last_run_status)} · <span data-rel-ts="${esc(job.last_run_at)}">${relTime(job.last_run_at)}</span>`
      : 'No runs yet';
    const task = job.last_task_id || job.reuse_task_id;
    const next = job.enabled ? job.next_run_at : '';
    const schedule = esc(job.schedule_desc) + (job.timezone ? ' · ' + esc(job.timezone) : '');
    return `<section class="cron-job" data-job="${esc(job.id)}">
      <button type="button" class="cron-toggle" data-cron="expand" aria-expanded="${open}">
        ${other ? `<small title="${esc(job.project_root)}">${esc(folderBaseLabel(job.project_root))}</small>` : ''}
        <span class="cron-line"><span class="cron-dot ${status}" role="img" aria-label="${status}"></span>
          <strong>${esc(job.name)}</strong>
          <time data-cron-next="${esc(next)}" title="${esc(clockTime(tsMs(next)))}">${cronNext(next)}</time></span>
        ${open ? '' : `<span>${schedule}</span>`}
        <span class="cron-line">${hqPill(job.harness)}<small>${last}</small></span>
      </button>
      ${open ? `<div class="cron-details">
        <p>${schedule}</p>
        <p>${esc(job.prompt)}</p>
        <small>Session · ${esc(job.session_mode)} &nbsp; Overlap · ${esc(job.overlap_policy)}</small>
        ${job.topic_slug ? `<div><button class="cron-link" data-cron="topic">#${esc(job.topic_slug)}</button></div>` : ''}
        <div class="cron-actions">
          <button class="opt-btn primary" data-cron="run">Run now</button>
          <button class="opt-btn" data-cron="toggle">${job.enabled ? 'Pause' : 'Resume'}</button>
          <button class="opt-btn" data-cron="edit">Edit</button>
          <button class="opt-btn danger" data-cron="delete">Delete</button>
        </div>
        ${task ? '<button class="cron-link" data-cron="session">Open last session →</button>' : ''}
        <h3 class="hq-kicker">Recent runs</h3>
        <div id="cronRuns" aria-live="polite">${cronHistory}</div>
      </div>` : ''}
    </section>`;
  }

  function loadCronRuns() {
    const id = cronSelected;
    const request = ++cronHistoryReq;
    cronRequest('cron_runs', {job_id: id, limit: 10}, msg => {
      if (cronHistoryReq !== request || cronSelected !== id) return;
      cronHistory = esc(msg.error) || (msg.cron_runs || []).map(run => `<div class="cron-run">
        <span class="${run.status === 'error' ? 'hq-error' : ''}">${esc(run.status)}</span> · ${esc(run.trigger)} · ${esc(clockTime(tsMs(run.started_at)))}
        <small>${esc(run.error || run.summary)}</small></div>`).join('') || '<small>No runs yet</small>';
      if ($('cronRuns')) $('cronRuns').innerHTML = cronHistory;
    });
  }

  function renderCron() {
    const project = sessionProjectRoot(state.task);
    const jobs = state.cronJobs;
    if (cronRendered?.jobs === jobs && cronRendered.project === project && cronRendered.selected === cronSelected) return;
    cronRendered = {jobs, project, selected: cronSelected};
    $('cronProject').textContent = folderBaseLabel(project);
    $('cronProject').title = project;
    const here = [], other = [];
    for (const job of jobs) (sessionProjectRoot(job) === project ? here : other).push(job);
    const list = $('cronList');
    const expanded = !!list.querySelector('details[open]');
    const focus = document.activeElement;
    const jobID = focus?.closest('[data-job]')?.dataset.job;
    list.innerHTML = (here.map(job => cronJobCard(job, false)).join('') || '<p>No scheduled jobs in this project.</p>') +
      (other.length ? `<details class="hq-other" ${expanded ? 'open' : ''}><summary>Other projects (${other.length})</summary>
        ${other.map(job => cronJobCard(job, true)).join('')}</details>` : '');
    if (cronSelected) loadCronRuns();
    if (jobID) list.querySelector(`[data-job="${CSS.escape(jobID)}"] [data-cron="${focus.dataset.cron}"]`)?.focus({preventScroll:true});
  }

  function cronNotice(message) {
    $('cronNotice').textContent = message;
    $('cronNotice').hidden = !message;
    if (message) $('cronNotice').scrollIntoView({block:'nearest'});
  }

  $('cronList').onclick = ev => {
    const button = ev.target.closest('[data-cron]');
    if (!button) return;
    const job = state.cronJobs.find(j => j.id === button.closest('[data-job]').dataset.job);
    if (!job) return;
    cronNotice('');
    const fields = {job_id: job.id};
    let type;
    switch (button.dataset.cron) {
      case 'expand':
        cronSelected = cronSelected === job.id ? '' : job.id;
        cronHistory = '<small>Loading…</small>';
        renderCron();
        return;
      case 'session': {
        const id = job.last_task_id || job.reuse_task_id;
        if (hqSession(id)) selectHQ(id);
        else cronNotice('The run session is unavailable.');
        return;
      }
      case 'topic': {
        const topic = $('hqList').querySelector(`[data-topic="${CSS.escape(job.topic_slug)}"]`);
        if (sessionProjectRoot(job) !== sessionProjectRoot(hqSession(hqRoot) || state.task)) {
          const session = hqSession(job.last_task_id || job.reuse_task_id);
          if (session && sessionProjectRoot(session) === sessionProjectRoot(job)) selectHQ(session.task_id);
          else cronNotice('Open a session in ' + job.project_root + ' to view this topic.');
          return;
        }
        if (!topic) {
          if (state.hqTopics.some(t => t.slug === job.topic_slug)) showHQHistory(true, job.topic_slug);
          else cronNotice('Topic #' + job.topic_slug + ' will be linked when the job runs.');
          return;
        }
        if (hqHistoryOpen) showHQHistory(false);
        setHQTab('hq');
        const other = topic.closest('details');
        if (other) other.open = true;
        topic.focus();
        return;
      }
      case 'edit': openCronEditor(job); return;
      case 'delete':
        if (!confirm('Delete “' + job.name + '” and its run history?')) return;
        type = 'cron_delete';
        break;
      case 'toggle':
        type = 'cron_set_enabled';
        fields.enabled = !job.enabled;
        break;
      case 'run': type = 'cron_run_now'; break;
    }
    button.disabled = true;
    cronRequest(type, fields, msg => {
      button.disabled = false;
      if (msg.error || msg.cron_run?.error) cronNotice(msg.error || msg.cron_run.error);
    });
  };

  function splitCronSchedules(raw) {
    return String(raw || '')
      .split(/[;\r\n]+/)
      .map(s => s.trim())
      .filter(Boolean);
  }

  function combinedCronSchedule() {
    const parts = [];
    const first = ($('cronSchedule')?.value || '').trim();
    if (first) parts.push(...splitCronSchedules(first));
    for (const inp of document.querySelectorAll('#cronExtraSchedules .cron-sched-extra')) {
      const v = (inp.value || '').trim();
      if (v) parts.push(...splitCronSchedules(v));
    }
    return parts.join('; ');
  }

  function addCronScheduleRow(val = '', focus = false) {
    const wrap = $('cronExtraSchedules');
    if (!wrap) return;
    if (wrap.children.length >= 23) {
      showToast('Up to 24 schedules per job');
      return;
    }
    const row = document.createElement('div');
    row.className = 'cron-sched-row';
    const inp = document.createElement('input');
    inp.type = 'text';
    inp.className = 'cron-sched-extra';
    inp.placeholder = '30 14 * * 1-5';
    inp.spellcheck = false;
    inp.autocomplete = 'off';
    inp.setAttribute('aria-label', 'Additional schedule');
    inp.value = val;
    inp.oninput = markCronPreset;
    const rm = document.createElement('button');
    rm.type = 'button';
    rm.className = 'cron-sched-rm';
    rm.title = 'Remove schedule';
    rm.setAttribute('aria-label', 'Remove schedule');
    rm.textContent = '×';
    rm.onclick = () => {
      row.remove();
      markCronPreset();
    };
    row.append(inp, rm);
    wrap.append(row);
    if (focus) inp.focus();
  }

  function setCronSchedules(raw) {
    const wrap = $('cronExtraSchedules');
    if (wrap) wrap.innerHTML = '';
    const parts = splitCronSchedules(raw);
    $('cronSchedule').value = parts[0] || '';
    for (let i = 1; i < parts.length; i++) {
      addCronScheduleRow(parts[i], false);
    }
    markCronPreset();
  }

  function markCronPreset() {
    const combined = combinedCronSchedule();
    for (const chip of document.querySelectorAll('[data-schedule]')) {
      chip.setAttribute('aria-pressed', String(chip.dataset.schedule === combined));
    }
  }

  $('cronSchedule').oninput = markCronPreset;
  $('cronAddSched')?.addEventListener('click', () => addCronScheduleRow('', true));
  for (const chip of document.querySelectorAll('[data-schedule]')) {
    chip.onclick = () => {
      setCronSchedules(chip.dataset.schedule);
    };
  }

  function updateCronAdvSummary() {
    const el = $('cronAdvSummary');
    if (!el) return;
    const parts = [];
    const tz = ($('cronTimezone')?.value || '').trim();
    parts.push(tz || 'host local');
    const mode = $('cronMode')?.value || 'reuse';
    if (mode !== 'reuse') parts.push(mode);
    const ov = $('cronOverlap')?.value || 'skip';
    if (ov !== 'skip') parts.push(ov);
    const topic = ($('cronTopic')?.value || '').trim();
    if (topic) parts.push('#' + topic);
    el.textContent = parts.join(' · ');
  }

  function populateCronWorkProjects(selectedPath) {
    const field = $('cronProjectField');
    const cwdField = $('cronCwdField');
    const sel = $('cronWorkProject');
    const cwdInp = $('cronCwd');
    const workOn = isWorkMode();
    if (cwdField) cwdField.hidden = workOn;
    if (!workOn || !sel) {
      if (field) field.hidden = true;
      return;
    }
    const dirs = Array.isArray(state.folders) ? state.folders.slice() : [];
    const defDir = typeof workDefaultProject === 'function' ? workDefaultProject() : '';
    if (selectedPath && !dirs.includes(selectedPath)) dirs.unshift(selectedPath);
    if (!dirs.length && defDir) dirs.push(defDir);
    sel.innerHTML = dirs.map(p => {
      const label = folderBaseLabel(p) || p;
      return `<option value="${esc(p)}">${esc(label)}</option>`;
    }).join('');
    const chosen = (selectedPath && dirs.includes(selectedPath)) ? selectedPath : (defDir && dirs.includes(defDir) ? defDir : (dirs[0] || ''));
    sel.value = chosen;
    if (cwdInp && chosen) cwdInp.value = chosen;
    if (field) field.hidden = dirs.length <= 1;
  }

  $('cronWorkProject')?.addEventListener('change', () => {
    const v = $('cronWorkProject')?.value || '';
    if (v && $('cronCwd')) $('cronCwd').value = v;
  });
  for (const id of ['cronTimezone', 'cronMode', 'cronOverlap', 'cronTopic']) {
    $(id)?.addEventListener('input', updateCronAdvSummary);
    $(id)?.addEventListener('change', updateCronAdvSummary);
  }

  function openCronEditor(jobOrDraft) {
    cronEditing = jobOrDraft?.id || null;
    cronSaveReq++;
    const form = $('cronForm');
    form.reset();
    if ($('cronExtraSchedules')) $('cronExtraSchedules').innerHTML = '';
    $('cronHeading').textContent = cronEditing ? 'Edit cron' : 'Add cron';
    const initialCwd = jobOrDraft?.cwd || state.task?.cwd || (isWorkMode() ? (state.selectedFolder || (typeof workDefaultProject === 'function' ? workDefaultProject() : '') || state.folders[0] || '') : '');
    $('cronCwd').value = initialCwd;
    if (isWorkMode()) {
      const hSel = $('cronHarness');
      if (!Array.from(hSel.options).some(o => o.value === 'work')) {
        hSel.add(new Option('work', 'work'));
      }
      hSel.value = 'work';
    } else if (state.task?.harness) {
      $('cronHarness').value = state.task.harness;
    }
    for (const field of form.elements) {
      if (field.name && jobOrDraft?.[field.name] != null) field.value = jobOrDraft[field.name];
    }
    populateCronWorkProjects($('cronCwd').value);
    setCronSchedules(jobOrDraft?.schedule || '');
    const adv = $('cronAdvanced');
    if (adv) {
      const hasCustomAdv = Boolean(
        ($('cronTimezone')?.value || '').trim() ||
        ($('cronTopic')?.value || '').trim() ||
        ($('cronMode')?.value && $('cronMode').value !== 'reuse') ||
        ($('cronOverlap')?.value && $('cronOverlap').value !== 'skip')
      );
      adv.open = hasCustomAdv;
    }
    updateCronAdvSummary();
    cronEditValues = cronEditing ? Object.assign(Object.fromEntries(new FormData(form)), { schedule: combinedCronSchedule() }) : null;
    const isDraft = !!jobOrDraft && !cronEditing;
    $('cronDraftHint').textContent = jobOrDraft?.matched ? 'Schedule detected. Review it before saving.' : 'Enter a schedule for this prompt.';
    $('cronDraftHint').hidden = !isDraft;
    markCronPreset();
    $('cronError').hidden = true;
    $('cronSave').disabled = false;
    cronDialog.showModal();
    if (isDraft && !jobOrDraft.matched) $('cronSchedule').focus();
    cronDialog.scrollTop = 0;
  }

  $('cronAdd').onclick = () => openCronEditor();
  $('cronCancel').onclick = () => cronDialog.close();
  $('cronForm').onsubmit = ev => {
    ev.preventDefault();
    if ($('cronSave').disabled) return;
    const fields = Object.fromEntries(new FormData(ev.target));
    fields.schedule = combinedCronSchedule();
    fields.timezone = fields.timezone.trim();
    if (cronEditing) {
      // Send only intentional edits, keeping a custom project root and
      // changes made from another client while this dialog was open.
      for (const key of Object.keys(fields)) {
        if (fields[key] === cronEditValues[key]) delete fields[key];
      }
      fields.job_id = cronEditing;
    }
    $('cronSave').disabled = true;
    $('cronError').hidden = true;
    const request = ++cronSaveReq;
    cronRequest(cronEditing ? 'cron_update' : 'cron_create', fields, msg => {
      if (!cronDialog.open || cronSaveReq !== request) return;
      $('cronSave').disabled = false;
      if (msg.ok) {
        cronDialog.close();
      } else {
        $('cronError').textContent = msg.error || 'Could not save this job.';
        $('cronError').hidden = false;
        $('cronError').scrollIntoView({block:'nearest'});
      }
    });
  };

  function setHQTab(tab) {
    if (tab === 'todos' && !isWorkMode()) tab = 'hq';
    hqTab = tab;
    for (const [key, button] of Object.entries(hqTabs)) {
      if (!button) continue;
      button.setAttribute('aria-selected', String(key === tab));
      button.tabIndex = key === tab ? 0 : -1;
      const panel = $(button.getAttribute('aria-controls'));
      if (panel) panel.hidden = key !== tab;
    }
    if (tab === 'cron') renderCron();
    if (tab === 'todos' && typeof renderWorkTodos === 'function') renderWorkTodos();
    if (tab === 'notes') {
      const content = $('notesContent');
      if (content.parentNode !== $('hq-notes')) $('hq-notes').append(content);
      renderNotesSheet();
    }
  }

  function showHQPanel(tab = 'hq') {
    hqExplicit = true;
    closeWorkPane();
    renderHQ();
    setHQTab(tab);
    if (!hqWide.matches && !hqDialog.open) hqDialog.showModal();
    hqTabs[tab].focus({preventScroll:true});
  }

  function showHQHistory(open, query = '') {
    clearTimeout(hqTimer);
    deleteHQRequest('history');
    hqHistoryOpen = open;
    $('hqHistoryHeading').hidden = $('hqQuery').hidden = $('hqResults').hidden = !open;
    $('hqList').hidden = open;
    $('hqHistory').textContent = open ? '← Topics' : 'History';
    if (open) {
      showHQPanel();
      $('hqQuery').value = query;
      $('hqResults').textContent = 'Loading history…';
      $('hqQuery').focus();
      hqRequest('history', {text: query});
    } else $('hqResults').replaceChildren();
    renderHQ();
  }

  function hqRow(s, agentTopics = null) {
    const isMain = s.task_id === hqRoot;
    const [status, style] = isYourTurnSession(s) ? ['Needs you', 'wait']
      : s.state === 'error' ? ['Error', 'error']
      : isWorkingSession(s) ? ['Working', 'live'] : s.unread ? ['Unread', 'unread'] : ['Idle', 'idle'];
    const cutoff = isMain && hqHidden.get(hqRoot)?.get(hqRoot);
    const cleared = cutoff && tsMs(s.hq_message_at || s.updated_at) <= tsMs(cutoff) && s.state === 'idle';
    const detail = cleared ? '' : isYourTurnSession(s) ? s.attention_note || s.last_message
      : (isWorkingSession(s) && s.last_activity) || s.last_message || s.summary;
    const statusHtml = style === 'live'
      ? `<span class="hq-live">${statusIcon('running')}<span class="hq-shimmer">${status}</span></span>`
      : style === 'unread'
      ? `<span class="hq-unread"><span class="hq-unread-dot" aria-hidden="true"></span>${status}</span>`
      : `<span class="hq-${style}">${status}</span>`;
    let topicBadge = '';
    if (!isMain && Array.isArray(agentTopics)) {
      if (agentTopics.length > 0) {
        const extra = agentTopics.length > 1
          ? `<span class="hq-multi-topics">+${agentTopics.length - 1} ${agentTopics.length === 2 ? 'topic' : 'topics'}</span>`
          : '';
        topicBadge = `<span class="hq-agent-topic" title="${esc(agentTopics.join(' · '))}"><span class="hq-agent-topic-name">${esc(agentTopics[0])}</span>${extra}</span>`;
      } else {
        topicBadge = `<span class="hq-agent-topic is-orphan">no topic</span>`;
      }
    }
    const metaLine = `<span class="hq-sub-meta"><small class="hq-status-line">${statusHtml}${s.harness ? ` · <span class="ag ${esc(s.harness)}">${esc(s.harness)}</span>` : ''}</small>${topicBadge}</span>`;
    return `<button type="button" class="hq-row hq-row-${style}" aria-current="${s.task_id === state.task.id}"${isMain ? ` aria-label="Back to ${esc(s.name || 'main')}"` : ''} data-hq="${esc(s.task_id)}">
      <span class="hq-title">${isMain ? '<span class="back-mark" aria-hidden="true"></span>' : ''}<strong>${esc(s.name || (isMain ? 'Main' : 'Sub-agent'))}</strong><small>${esc(relTime(s.hq_message_at || s.updated_at))}</small></span>
      ${metaLine}
      ${detail ? '<span class="hq-summary">' + esc(detail) + '</span>' : ''}</button>`;
  }

  function hqPill(text, style = '', icon = '') {
    return `<span class="hq-meta-pill ${style}" title="${esc(text)}">${icon}${esc(text)}</span>`;
  }

  function hqLiveCount(agents, native) {
    return agents.filter(s => !isYourTurnSession(s) && s.state !== 'error' && isWorkingSession(s)).length +
      native.filter(isSubagentActive).length;
  }

  function renderHQMeta(topics, agents, native) {
    const metaEl = $('hqMeta');
    if (hqHistoryOpen) {
      metaEl.hidden = true;
      return;
    }
    const blockedAgents = new Set(agents.filter(s => isYourTurnSession(s) || s.state === 'error').map(s => s.task_id));
    const blockedTopics = topics.filter(t => t.status === 'blocked' && !t.task_ids?.some(id => blockedAgents.has(id))).length;
    const blocked = blockedAgents.size + blockedTopics;
    const live = hqLiveCount(agents, native);
    const done = topics.filter(t => t.status === 'done').length;
    const rollup = [
      topics.length > done ? hqPill(`${topics.length - done} open`) : '',
      live ? hqPill(`${live} live`, 'hq-live', statusIcon('running')) : '',
      blocked ? hqPill(`▲${blocked} blocked`, 'hq-wait') : '',
      done ? hqPill(`✓${done} done`) : '',
    ].filter(Boolean);

    // One open count on its own only repeats the list below it.
    const html = rollup.length > 1 || live || blocked || done ? `<div class="hq-meta-pills">${rollup.join('')}</div>` : '';
    metaEl.hidden = !html;
    if (html !== hqMetaSig) {
      hqMetaSig = html;
      metaEl.innerHTML = html;
    }
  }

  function hqNativeRow(s) {
    const [status, style] = isSubagentActive(s) ? ['Working', 'live']
      : ['error', 'failed'].includes(s.status) ? ['Error', 'error']
      : ['done', 'completed'].includes(s.status) ? ['Done', 'idle'] : [s.status || 'Idle', 'idle'];
    const statusHtml = style === 'live'
      ? `<span class="hq-live">${statusIcon('running')}<span class="hq-shimmer">${esc(status)}</span></span>`
      : `<span class="hq-${style}">${esc(status)}</span>`;
    return `<div class="hq-row hq-native hq-row-${style}">
      <span class="hq-title"><strong>${esc(subagentTitle(s))}</strong><small>${esc(relTime(s.updated_at))}</small></span>
      <small class="hq-status-line">${statusHtml}${hqPill('native')}</small>
      ${s.activity ? '<span class="hq-summary">' + esc(s.activity) + '</span>' : ''}</div>`;
  }

  function hqTopicCard(topic, agents, sharedAgents = [], agentTopicTitles = null) {
    const [glyph, status, style] = hqStatuses[topic.status] || hqStatuses.active;
    const allAgents = sharedAgents.length ? [...agents, ...sharedAgents] : agents;
    const waiting = allAgents.filter(s => isYourTurnSession(s) || s.state === 'error');
    const working = allAgents.filter(isWorkingSession);
    const unread = allAgents.filter(s => s.unread).length;
    const blocker = waiting[0];
    const blocked = topic.status === 'blocked' || !!blocker;
    const quickStatus = (blocked && (topic.open_questions?.[0] || blocker?.attention_note || blocker?.last_message)) ||
      working[0]?.last_activity || topic.summary || (topic.next_step && 'Next · ' + topic.next_step) ||
      topic.decisions?.at(-1) || topic.refs?.[0];
    const metadata = [
      topic.decisions?.length && 'Decision · ' + topic.decisions.at(-1),
      topic.refs?.length && 'Refs · ' + topic.refs.slice(0, 2).join(', '),
    ].filter(Boolean).join('  ·  ');
    const pills = [
      blocked ? hqPill(`▲${waiting.length || 1} blocked`, 'hq-wait') : '',
      working.length ? `<span class="hq-meta-pill hq-live hq-live-pill" title="${working.length} working">${statusIcon('running')}<span class="hq-shimmer">${working.length} working</span></span>` : '',
      unread ? hqPill(`●${unread} unread`, 'hq-unread') : '',
      allAgents.length ? hqPill(`${allAgents.length} ${allAgents.length === 1 ? 'sub-agent' : 'sub-agents'}`) : '',
      hqPill(relTime(topic.updated_at)),
    ].join('');
    const sharedHTML = sharedAgents.length ? `<div class="hq-shared-agents">${sharedAgents.map(s => {
      const st = isYourTurnSession(s) ? 'wait' : s.state === 'error' ? 'error' : isWorkingSession(s) ? 'live' : s.unread ? 'unread' : 'idle';
      const dot = st === 'live' ? statusIcon('running') : `<span class="hq-chip-dot hq-${st}" aria-hidden="true"></span>`;
      const cls = st === 'live' ? 'hq-shared-chip hq-live' : `hq-shared-chip hq-chip-${st}`;
      return `<button type="button" class="${cls}" data-hq-ref="${esc(s.task_id)}" title="Open ${esc(s.name || 'sub-agent')}">${dot}<span>${esc(s.name || 'Sub-agent')}</span></button>`;
    }).join('')}</div>` : '';
    const topicCls = `hq-topic${working.length ? ' is-working' : ''}${unread ? ' has-unread' : ''}`;
    return `<section class="${topicCls}" data-topic="${esc(topic.slug)}" tabindex="-1"><div class="hq-topic-card">
      <div class="hq-topic-head"><strong>${esc(topic.title || topic.slug)}</strong>
        <span class="hq-topic-status hq-${style}"><span class="hq-status-glyph" aria-hidden="true">${glyph}</span> ${status}</span></div>
      <div class="hq-meta-pills">${pills}</div>
      ${quickStatus ? `<span class="hq-summary">${esc(quickStatus)}</span>` : ''}
      ${metadata ? `<small class="hq-summary">${esc(metadata)}</small>` : ''}
      </div>${agents.length ? `<div class="hq-topic-agents">${agents.map(s => hqRow(s, agentTopicTitles?.get(s.task_id))).join('')}</div>` : ''}${sharedHTML}</section>`;
  }

  function renderHQHistory(msg) {
    const outcomes = new Set();
    const outcomeKey = (id, at, result, request) => JSON.stringify([id, tsMs(at), result, request]);
    const groups = (msg.hq_hits || []).map(({topic, entries, match_note}) => {
      const [glyph, status, style] = hqStatuses[topic.status] || [];
      const details = [
        topic.summary && esc(topic.summary),
        topic.next_step && 'Next · ' + esc(topic.next_step),
        topic.decisions?.length && 'Decisions · ' + esc(topic.decisions.join(' · ')),
        topic.refs?.length && 'Refs · ' + esc(topic.refs.join(' · ')),
      ].filter(Boolean).map(s => `<p>${s}</p>`).join('');
      const ledger = (entries || []).map(e => {
        if (e.kind === 'clear' || e.kind === 'worker') {
          outcomes.add(outcomeKey(e.task_id, e.created_at, e.summary, e.details || ''));
        }
        const session = hqSession(e.task_id);
        const owner = session?.hq_root !== hqRoot && hqSession(session?.hq_root);
        const label = [e.actor || session?.name, owner && owner.task_id !== session.task_id ? owner.name : ''].filter(Boolean).join(' · ');
        const open = session && label
          ? `<button type="button" class="hq-row" data-hq="${esc(e.task_id)}">${esc(label)}</button>` : '';
        const kind = e.kind === 'worker' ? 'Sub-agent' : e.kind;
        return `<div class="hq-history-entry">
          <small>${esc([open ? '' : label, kind, relTime(e.created_at)].filter(Boolean).join(' · '))}</small>
          ${open}<p>${esc(e.summary)}</p>${e.details ? `<p>${esc(e.details)}</p>` : ''}
        </div>`;
      }).join('');
      return `<section class="hq-history-group"><h3>${esc(topic.title || 'General')}</h3>
        ${status ? hqPill(`${glyph} ${status}`, 'hq-' + style) : ''}
        ${match_note ? `<small> ${esc(match_note)}</small>` : ''}${details}${ledger}</section>`;
    });
    const legacy = (msg.hq_history || []).filter(r => !outcomes.has(outcomeKey(r.ID, r.At, r.Result || r.Request, r.Result ? r.Request : '')));
    const earlier = legacy.map(r => {
      const available = !!hqSession(r.ID);
      const contents = `<span class="hq-title"><strong>${esc(r.Name)}</strong><small>${available ? '' : 'Archived · '}${esc(relTime(r.At))}</small></span>
        <div>${esc(r.Request)}</div><small>${esc(r.Result)}</small>`;
      return available ? `<button type="button" class="hq-row" data-hq="${esc(r.ID)}">${contents}</button>`
        : `<div class="hq-history-entry hq-row">${contents}</div>`;
    }).join('');
    if (earlier) groups.push(`<section class="hq-history-group"><h3>Earlier sessions</h3>${earlier}</section>`);
    $('hqResults').innerHTML = (msg.message ? '<p>' + esc(msg.message) + '</p>' : '') +
      (groups.join('') || '<p>No matching work in history.</p>');
    $('hqResults').scrollTop = 0;
  }

  function renderHQ() {
    const task = state.task;
    const id = threadRoot(task?.id);
    const container = hqWide.matches ? $('hqRail') : hqDialog;
    if ($('hqPanel').parentNode !== container) {
      if (hqDialog.open) hqDialog.close();
      container.append($('hqPanel'));
    }
    const changedThread = id !== hqRoot;
    if (changedThread) {
      hqRoot = id;
      resetCron();
      hqExplicit = false;
      hqSignature = hqMetaSig = '';
      if (hqDialog.open) hqDialog.close();
      setHQTab('hq');
      $('hqList').replaceChildren();
      if (hqHistoryOpen) return showHQHistory(false);
    }
    const hidden = hqHidden.get(id);
    const main = id !== task?.id ? hqSession(id) : null;
    const owned = id ? state.sessions.filter(s => s.task_id !== id && s.hq_root === id) : [];
    const members = new Set([id, ...owned.map(s => s.task_id)]);
    const agents = owned.filter(s => s.task_id === task?.id || hqAgentNeedsAttention(s) ||
      !s.hq_clearable || !hidden?.has(s.task_id) || tsMs(s.hq_message_at) > tsMs(hidden.get(s.task_id)))
      .sort((a,b) => tsMs(b.hq_message_at) - tsMs(a.hq_message_at) || compareSessionRecency(a,b));
    const agentsByID = new Map(agents.map(s => [s.task_id, s]));
    const topicLinkedAgents = t => (t.task_ids || []).map(tid => agentsByID.get(tid)).filter(Boolean);
    const isUrgentTopic = t => {
      if (t.status === 'blocked') return true;
      return topicLinkedAgents(t).some(s => isYourTurnSession(s) || s.state === 'error' || isWorkingSession(s) || s.unread);
    };
    const topicRank = t => isUrgentTopic(t) ? 0 : t.status === 'parked' ? 2 : 1;
    const compareTopics = (a, b) => topicRank(a) - topicRank(b) ||
      tsMs(b.updated_at) - tsMs(a.updated_at) ||
      topicLinkedAgents(b).length - topicLinkedAgents(a).length ||
      String(a.slug || '').localeCompare(String(b.slug || ''));
    const allThreadTopics = [], openTopics = [], doneTopics = [], otherProject = [];
    for (const topic of hqTopicsRoot === id ? state.hqTopics : []) {
      if (topic.task_ids?.some(taskID => members.has(taskID))) {
        allThreadTopics.push(topic);
        if (topic.status === 'done') doneTopics.push(topic);
        else openTopics.push(topic);
      } else if (topic.status !== 'done') {
        otherProject.push(topic);
      }
    }
    openTopics.sort(compareTopics);
    doneTopics.sort((a, b) => tsMs(b.updated_at) - tsMs(a.updated_at) || String(a.slug || '').localeCompare(String(b.slug || '')));
    otherProject.sort(compareTopics);

    const cutoff = hidden?.get(task?.id);
    const native = (task?.subagents || []).filter(s => s.origin === 'native' &&
      (!cutoff || isSubagentActive(s) || tsMs(s.updated_at) > tsMs(cutoff)));
    const totalAgents = agents.length + native.length;
    const maxInlineOpen = totalAgents > 0 ? 3 : 4;
    const staleMs = 24 * 60 * 60 * 1000;
    const nowMs = Date.now();
    const hasRecentOpen = openTopics.some(t => isUrgentTopic(t) || (tsMs(t.updated_at) > 0 && nowMs - tsMs(t.updated_at) <= staleMs));
    const visibleOpen = [], overflowOpen = [];
    for (const t of openTopics) {
      if (isUrgentTopic(t)) {
        visibleOpen.push(t);
        continue;
      }
      const stale = hasRecentOpen && tsMs(t.updated_at) > 0 && nowMs - tsMs(t.updated_at) > staleMs;
      if (!stale && visibleOpen.length < maxInlineOpen) visibleOpen.push(t);
      else overflowOpen.push(t);
    }
    const other = [...overflowOpen, ...otherProject];
    const doneLimit = visibleOpen.length === 0 ? 2 : (visibleOpen.length < maxInlineOpen ? 1 : 0);
    const visibleDone = [];
    for (const t of doneTopics) {
      if (visibleDone.length >= doneLimit) break;
      if (visibleOpen.length > 0 && tsMs(t.updated_at) > 0 && nowMs - tsMs(t.updated_at) > staleMs) continue;
      visibleDone.push(t);
    }
    const topics = [...visibleOpen, ...visibleDone];
    const notes = notesForCurrentView().length;
    const work = main || topics.length || agents.length || native.length || notes;
    const workOn = isWorkMode();
    const contextual = !!(work || state.cronJobs.length || workOn);
    const cronOnly = !work && state.cronJobs.length > 0 && !workOn;
    if (cronOnly && !hqExplicit && (changedThread || ($('hqRail').hidden && $('hqStrip').hidden))) setHQTab('cron');
    const visible = !!id && (contextual || hqExplicit);
    $('hqRail').hidden = !visible || !hqWide.matches;
    $('hqStrip').hidden = !visible || hqWide.matches;
    placeAttnPill();
    $('hqClose').hidden = hqWide.matches && contextual;
    $('hqBack').hidden = !main;
    // Right where you type: this goes to a sub-agent, not to the chat that started it.
    $('subAgentLine').hidden = !main;
    if (main) $('subAgentOf').textContent = main.name || 'Main';
    $('subAgentLine').firstElementChild.textContent = state.task?.supervises ? '↳ supervisor' : '↳ sub-agent';
    const mainHTML = main ? '<h2 class="hq-kicker">Main</h2>' + hqRow(main) : '';
    const mainEl = $('hqMain');
    mainEl.hidden = !main;
    if (mainHTML !== mainEl._html) {
      mainEl._html = mainHTML;
      mainEl.innerHTML = mainHTML;
    }
    if (!visible) {
      if (hqDialog.open) hqDialog.close();
      return;
    }
    $('hqClear').hidden = $('hqFresh').hidden = !!main || hqHistoryOpen || workOn;
    $('hqRestore').hidden = !!main || hqHistoryOpen || workOn || !hidden?.size;
    $('hqNotesTab').textContent = (workOn && !notes) ? 'Notes' : `Notes (${notes})`;
    if ($('hqTodosTab')) {
      $('hqTodosTab').hidden = !workOn;
      if (workOn) {
        const activeTodos = (Array.isArray(state.workMode?.todos) ? state.workMode.todos : []).filter(t => t.status === 'proposed' || t.status === 'open').length;
        $('hqTodosTab').textContent = activeTodos ? `Todos (${activeTodos})` : 'Todos';
      } else if (hqTab === 'todos') {
        setHQTab('hq');
      }
    }
    if (hqTab === 'cron') renderCron();
    if (hqTab === 'todos' && typeof renderWorkTodos === 'function') renderWorkTodos();
    renderHQMeta(allThreadTopics, agents, native);
    const waiting = agents.filter(isYourTurnSession).length;
    const live = cronOnly ? state.cronJobs.filter(job => job.last_run_status === 'running').length : hqLiveCount(agents, native);
    const unread = agents.filter(s => !isYourTurnSession(s) && !isWorkingSession(s) && s.unread).length;
    const count = agents.length + native.length;
    const countLabel = count ? `${count} ${count === 1 ? 'agent' : 'agents'}` : '';
    const waitingLabel = waiting ? `${waiting} waiting` : '';
    const stripState = waiting ? 'wait' : live ? 'live' : unread ? 'unread' : 'idle';
    const stripEl = $('hqStrip');
    if (stripEl) stripEl.dataset.state = stripState;
    // While anything in there works, the walking light and a count take the icon's place.
    const mark = live ? statusIcon('running') : '';
    if ($('hqMark')._html !== mark) $('hqMark').innerHTML = $('hqMark')._html = mark;
    $('hqAgents').classList.toggle('live', !!live);
    $('hqAgents').classList.toggle('cron', cronOnly);
    $('hqCount').textContent = cronOnly ? (workOn ? 'schedules' : 'cron') : 'topics';
    $('hqLive').textContent = live || '';
    $('hqLive').hidden = !live;
    $('hqAgents').setAttribute('aria-label', [workOn ? 'Open Topics, Notes and Cron' : 'Open Topics and Agents', countLabel, live ? `${live} working` : '', waitingLabel, state.cronJobs.length ? 'Cron' : ''].filter(Boolean).join(', '));
    // Attribute each sub-agent prioritizing open topics (visible open first, then overflow/other
    // open topics) before falling back to done topics so an open topic always beats a done one.
    const agentTopicTitles = new Map();
    const recordLinks = (list, onlyIfEmpty = false) => {
      for (const topic of list) {
        const title = topic.title || topic.slug;
        for (const s of agents) {
          if (!topic.task_ids?.includes(s.task_id)) continue;
          const prev = agentTopicTitles.get(s.task_id) || [];
          if (onlyIfEmpty && prev.length > 0) continue;
          if (!prev.includes(title)) {
            prev.push(title);
            agentTopicTitles.set(s.task_id, prev);
          }
        }
      }
    };
    recordLinks(visibleOpen);
    recordLinks(other);
    recordLinks(visibleDone, true);
    recordLinks(doneTopics, true);

    const cards = topics.map(topic => {
      const linked = topicLinkedAgents(topic);
      return hqTopicCard(topic, [], linked, agentTopicTitles);
    }).join('');
    const otherTopics = other.length ? `<details class="hq-other"><summary>Other topics (${other.length})</summary>${other.map(t => hqTopicCard(t, [], topicLinkedAgents(t), agentTopicTitles)).join('')}</details>` : '';
    const subagentRows = agents.map(s => hqRow(s, agentTopicTitles.get(s.task_id) || [])).join('') + native.map(hqNativeRow).join('');
    const emptyMsg = workOn
      ? '<p>Topics will appear here as you work.</p>'
      : '<p>No topics or sub-agents here. Add a topic with <code>/topics add &lt;slug&gt;</code>.</p>';
    const html = (cards ? `<h2 class="hq-kicker">Topics</h2>${cards}` : '') +
      otherTopics +
      (subagentRows ? `<h2 class="hq-kicker hq-kicker-agents">Sub-agents (${totalAgents})</h2>${subagentRows}` : '') +
      (!cards && !subagentRows && !otherTopics ? emptyMsg : '');
    if (html !== hqSignature) {
      const focus = document.activeElement?.dataset;
      const otherOpen = !!$('hqList').querySelector('.hq-other[open]');
      hqSignature = html;
      $('hqList').innerHTML = html;
      if (otherOpen && otherTopics) $('hqList').querySelector('.hq-other').open = true;
      if (focus?.hq || focus?.topic) {
        const selector = focus.hq ? `[data-hq="${CSS.escape(focus.hq)}"]` : `[data-topic="${CSS.escape(focus.topic)}"]`;
        $('hqList').querySelector(selector)?.focus({preventScroll:true});
      }
    }
  }

  function visibleHQTask(t) {
    const at = t && hqHidden.get(hqRoot)?.get(t.id);
    if (!at || t.id !== hqRoot || !$('chatFindBar').hidden) return t;
    return {...t, timeline: (t.timeline || []).filter(it => tsMs(it.timestamp) > tsMs(at))};
  }

  hqWide.addEventListener('change', renderHQ);
  $('hqAgents').onclick = () => showHQPanel(hqTab);
  $('hqBack').onclick = () => selectHQ(hqRoot);
  for (const [key, button] of Object.entries(hqTabs)) button.onclick = () => setHQTab(key);
  $('hqTab').parentElement.addEventListener('keydown', ev => {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(ev.key)) return;
    ev.preventDefault();
    const keys = Object.keys(hqTabs).filter(k => hqTabs[k] && !hqTabs[k].hidden);
    const step = ev.key === 'ArrowLeft' ? -1 : 1;
    const tab = ev.key === 'Home' ? keys[0] : ev.key === 'End' ? keys.at(-1)
      : keys[(keys.indexOf(hqTab) + step + keys.length) % keys.length];
    setHQTab(tab);
    hqTabs[tab].focus();
  });
  $('hqClear').onclick = () => changeHQView('clear');
  $('hqFresh').onclick = () => changeHQView('clear_fresh');
  $('hqRestore').onclick = () => changeHQView('restore');
  $('hqHistory').onclick = () => showHQHistory(!hqHistoryOpen);
  $('hqQuery').oninput = () => {
    clearTimeout(hqTimer);
    deleteHQRequest('history');
    hqTimer = setTimeout(() => hqRequest('history', {text: $('hqQuery').value}), 200);
  };
  $('hqClose').onclick = () => {
    if (hqDialog.open) hqDialog.close();
    else {
      hqExplicit = false;
      showHQHistory(false);
    }
  };
  hqDialog.onclick = ev => { if (ev.target === hqDialog) hqDialog.close(); };
  hqDialog.onclose = () => {
    if (hqWide.matches || hqDialog.open) return;
    hqExplicit = false;
    showHQHistory(false);
  };
  $('hqPanel').onclick = ev => {
    const row = ev.target.closest('[data-hq], [data-hq-ref]');
    if (row) selectHQ(row.dataset.hq || row.dataset.hqRef);
  };

