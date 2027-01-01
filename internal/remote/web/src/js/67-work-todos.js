  // DXH Work todos: on-demand scan, manual add, status transitions, and task launch.
  const workTodoState = {
    scanning: false,
    scanTaskId: '',
    creating: false,
    busyIds: new Set(),
  };

  function resetWorkTodoState() {
    workTodoState.scanning = false;
    workTodoState.scanTaskId = '';
    workTodoState.creating = false;
    workTodoState.busyIds.clear();
    if ($('todoAddSave')) $('todoAddSave').disabled = false;
    if ($('todoAddInput')) $('todoAddInput').value = '';
    if ($('todoAddForm')) $('todoAddForm').hidden = true;
  }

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
      const openLink = isSafeHttpURL(td.source_url)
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
    workTodoState.scanTaskId = '';
    renderWorkTodos();
    sendBgAction({ type: 'work_scan_todos' }, {
      kind: 'work_scan_todos',
      timeoutMs: 15000,
      onTimeout: () => { workTodoState.scanning = false; renderWorkTodos(); showToast('Timed out starting scan — try again'); },
      onSendFail: () => { workTodoState.scanning = false; renderWorkTodos(); showToast('Not connected to server'); },
    });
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
    sendBgAction({ type: 'work_create_todo', title }, {
      kind: 'work_create_todo',
      timeoutMs: 10000,
      onTimeout: () => { workTodoState.creating = false; if (btn) btn.disabled = false; showToast('Timed out adding todo'); },
      onSendFail: () => { workTodoState.creating = false; if (btn) btn.disabled = false; showToast('Not connected'); },
    });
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
    sendBgAction({ type: 'work_update_todo', todo_id: id, todo_status: status }, {
      kind: 'work_update_todo',
      timeoutMs: 10000,
      meta: { id },
      onTimeout: () => { workTodoState.busyIds.delete(id); renderWorkTodos(); showToast('Timed out updating todo'); },
      onSendFail: () => { workTodoState.busyIds.delete(id); renderWorkTodos(); showToast('Not connected'); },
    });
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
    sendBgAction({ type: 'work_do_todo', todo_id: id, cwd }, {
      kind: 'work_do_todo',
      timeoutMs: 15000,
      meta: { id },
      onTimeout: () => { workTodoState.busyIds.delete(id); renderWorkTodos(); showToast('Timed out starting todo'); },
      onSendFail: () => { workTodoState.busyIds.delete(id); renderWorkTodos(); showToast('Not connected'); },
    });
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
