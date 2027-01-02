  function normFolderCwd(cwd) {
    const s = String(cwd || '').trim();
    if (s.length > 1) return s.replace(/\/+$/, '');
    return s;
  }

  const REMOTE_FORKS_TAB = '__remote_forks__';
  const OTHER_FOLDER = '__other__'; // sessions without a folder

  // Mirror desktop Catalog's projectRootForTab so ephemeral git worktrees & Codex scratch dirs
  // roll into their logical project root pill (matching desktop's pinned folders 1:1).
  function projectRootForCwd(cwd) {
    const dir = normFolderCwd(cwd);
    if (!dir) return '';
    if (dir === REMOTE_FORKS_TAB || dir === OTHER_FOLDER) return dir;
    const claudeIdx = dir.indexOf('/.claude/worktrees');
    if (claudeIdx > 0) return normFolderCwd(dir.slice(0, claudeIdx));
    const dxhIdx = dir.indexOf('/.dxh/worktrees');
    if (dxhIdx > 0) {
      const prefix = normFolderCwd(dir.slice(0, dxhIdx));
      // Outside worktrees live at ~/.dxh/worktrees/<repo>-<root8>/<name>: never collapse
      // them into $HOME (/Users/<user> or /home/<user> or ~). Hosts send s.project_root.
      if (prefix !== '~' && !/^\/(Users|home)\/[^/]+$/.test(prefix)) {
        return prefix;
      }
      return dir;
    }
    const codexIdx = dir.indexOf('/Documents/Codex/');
    if (codexIdx > 0) return normFolderCwd(dir.slice(0, codexIdx + '/Documents/Codex'.length));
    return dir;
  }

  function sessionProjectRoot(s) {
    if (s && s.project_root) return normFolderCwd(s.project_root);
    return projectRootForCwd((s && s.cwd) || '');
  }

  function folderBaseLabel(cwd) {
    const norm = projectRootForCwd(cwd);
    if (!norm || norm === OTHER_FOLDER) return '(other)';
    if (norm === REMOTE_FORKS_TAB) return '⑂ Remote';
    if (norm === '/' || norm === '~') return norm;
    const idx = norm.lastIndexOf('/');
    return idx >= 0 ? norm.slice(idx + 1) : norm;
  }

  function compactFolderPath(cwd) {
    const norm = projectRootForCwd(cwd);
    if (!norm) return '';
    if (norm === REMOTE_FORKS_TAB) return 'Remote worktrees';
    return norm.replace(/^\/(?:Users|home)\/[^/]+(?=\/|$)/, '~');
  }

  function fuzzySubsequenceMatch(hay, needle) {
    if (!needle || !hay) return false;
    let i = 0;
    for (let j = 0; j < hay.length && i < needle.length; j++) {
      if (hay[j] === needle[i]) i++;
    }
    return i === needle.length;
  }

  function rankFolderSearchMatch(f, q) {
    const name = (f.name || '').toLowerCase();
    const cleanName = name.replace(/^[^a-z0-9]+/i, '') || name;
    const cwd = (f.cwd || '').toLowerCase();
    const compact = compactFolderPath(f.cwd).toLowerCase();
    if (name === q || cleanName === q) return 0;
    if (name.startsWith(q) || cleanName.startsWith(q)) return 1;
    const words = cleanName.split(/[^a-z0-9]+/).filter(Boolean);
    if (words.some(w => w.startsWith(q))) return 2;
    if (name.includes(q)) return 3;
    if (cwd.includes(q) || compact.includes(q)) return 4;
    if (q.length >= 2 && !/[\s/]/.test(q) && fuzzySubsequenceMatch(cleanName, q)) return 5;
    return -1;
  }

  function matchFoldersForSearch(sessions, q, canPin) {
    if (!q) return [];
    const folders = folderSummaryStats(sessions, canPin);
    const seen = new Set(folders.map(f => f.cwd));
    const pinMap = canPin ? pinnedIndexMap() : new Map();
    if (canPin) {
      for (const raw of (state.folders || [])) {
        const cwd = projectRootForCwd(raw);
        if (!cwd || seen.has(cwd)) continue;
        seen.add(cwd);
        folders.push({
          cwd,
          name: folderBaseLabel(cwd),
          count: 0,
          attn: 0,
          unread: 0,
          running: 0,
          latest: 0,
          pinned: pinMap.has(cwd),
          pinIdx: pinMap.has(cwd) ? pinMap.get(cwd) : -1,
        });
      }
    }
    const selFolder = projectRootForCwd(state.selectedFolder);
    if (selFolder && !seen.has(selFolder)) {
      seen.add(selFolder);
      folders.push({
        cwd: selFolder,
        name: folderBaseLabel(selFolder),
        count: 0,
        attn: 0,
        unread: 0,
        running: 0,
        latest: 0,
        pinned: pinMap.has(selFolder),
        pinIdx: pinMap.has(selFolder) ? pinMap.get(selFolder) : -1,
      });
    }
    const scored = [];
    for (const f of folders) {
      if (!f.cwd) continue;
      const rank = rankFolderSearchMatch(f, q);
      if (rank >= 0) scored.push({ f, rank });
    }
    scored.sort((a, b) => {
      if (a.rank !== b.rank) return a.rank - b.rank;
      if (a.f.pinned !== b.f.pinned) return a.f.pinned ? -1 : 1;
      if ((b.f.attn > 0) !== (a.f.attn > 0)) return b.f.attn - a.f.attn;
      if ((b.f.running > 0) !== (a.f.running > 0)) return b.f.running - a.f.running;
      if ((b.f.unread > 0) !== (a.f.unread > 0)) return b.f.unread - a.f.unread;
      if (b.f.latest !== a.f.latest) return b.f.latest - a.f.latest;
      return a.f.name.localeCompare(b.f.name);
    });
    return scored.map(x => x.f);
  }

  function pinnedIndexMap() {
    const map = new Map();
    (state.pinnedFolders || []).forEach((cwd, idx) => {
      const norm = projectRootForCwd(cwd);
      if (norm && !map.has(norm)) map.set(norm, idx);
    });
    return map;
  }

  function toggleFolderPin(cwd) {
    const norm = projectRootForCwd(cwd);
    if (!norm) return;
    if (!sendWS({ type: 'toggle_folder_pin', req_id: nextReqId(), cwd: norm })) {
      showToast('Host offline — cannot update pin');
      return;
    }
    const cur = Array.isArray(state.pinnedFolders) ? state.pinnedFolders.slice() : [];
    const idx = cur.findIndex(f => projectRootForCwd(f) === norm);
    if (idx >= 0) cur.splice(idx, 1);
    else cur.push(norm);
    state.pinnedFolders = cur;
    populateFolderSelect();
    renderSessions();
  }

  function folderSummaryStats(sessions, includeEmptyPinned) {
    const pinMap = includeEmptyPinned ? pinnedIndexMap() : new Map();
    const map = new Map();
    for (const s of sessions) {
      const cwd = sessionProjectRoot(s);
      const name = folderBaseLabel(cwd);
      let entry = map.get(cwd);
      if (!entry) {
        entry = { cwd, name, count: 0, attn: 0, unread: 0, running: 0, latest: 0, pinned: false, pinIdx: -1 };
        map.set(cwd, entry);
      }
      entry.count++;
      if (s.state === 'needs_input' || s.needs_input) entry.attn++;
      else if (s.unread) entry.unread++;
      if (isWorkingSession(s)) entry.running++;
      const ts = s.updated_at ? new Date(s.updated_at).getTime() : 0;
      if (ts > entry.latest) entry.latest = ts;
    }
    if (includeEmptyPinned) {
      for (const [cwd] of pinMap) {
        if (!map.has(cwd)) {
          map.set(cwd, { cwd, name: folderBaseLabel(cwd), count: 0, attn: 0, unread: 0, running: 0, latest: 0, pinned: true, pinIdx: pinMap.get(cwd) });
        }
      }
    }
    for (const entry of map.values()) {
      if (pinMap.has(entry.cwd)) {
        entry.pinned = true;
        entry.pinIdx = pinMap.get(entry.cwd);
      }
    }
    return Array.from(map.values()).sort((a, b) => {
      if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
      if (a.pinned) return a.pinIdx - b.pinIdx;
      if ((b.attn > 0) !== (a.attn > 0)) return b.attn - a.attn;
      if ((b.running > 0) !== (a.running > 0)) return b.running - a.running;
      if ((b.unread > 0) !== (a.unread > 0)) return b.unread - a.unread;
      return b.latest - a.latest;
    });
  }

  function sessionItemKey(s) {
    return `${s.machine || ''}:${s.kind || ''}:${s.harness || ''}:${s.task_id || ''}:${s.native_id || ''}`;
  }

  function applyIncomingSessions(list) {
    if (!Array.isArray(list)) return [];
    if (!state.pendingKillIds.size) return list;
    const now = Date.now();
    for (const [kid, entry] of state.pendingKillIds) {
      if (now > entry.until || (entry.acked && !list.some(s => s.task_id === kid))) {
        state.pendingKillIds.delete(kid);
      }
    }
    if (!state.pendingKillIds.size) return list;
    return list.filter(s => !s.task_id || !state.pendingKillIds.has(s.task_id));
  }

  function performKillTask(id, opts = {}) {
    if (!id) return;
    if (!state.connected) { showToast('Not connected — try again in a moment'); return; }
    const selFolder = projectRootForCwd(state.selectedFolder);
    if (selFolder) state.keepEmptyFolder = selFolder;
    const reqId = nextReqId();
    state.pendingKillIds.set(id, { reqId, acked: false, until: Date.now() + 10000 });
    state.bgActionReqIds.set(reqId, { kind: 'kill_task', taskId: id });
    state.sessions = state.sessions.filter(x => x.task_id !== id);
    state.outbox = state.outbox.filter(e => e.tid !== tunnelId || e.taskId !== id);
    saveOutbox();

    let nextSelectId = '';
    if (id === state.selectedTaskId) {
      clearComposerInput();
      const sameFolderNext = selFolder
        ? state.sessions.find(x => x.task_id && sessionProjectRoot(x) === selFolder)
        : null;
      if (sameFolderNext) {
        nextSelectId = sameFolderNext.task_id;
        state.selectedTaskId = nextSelectId;
        state.pendingSelectTaskId = nextSelectId;
        saveCurrentViewState();
      } else {
        state.task = null;
        state.selectedTaskId = '';
        state.pendingSelectTaskId = '';
        saveCurrentViewState();
      }
    } else if (state.selectedTaskId) {
      state.pendingSelectTaskId = state.selectedTaskId;
    }

    state.renderedSessionsSig = '';
    if (opts.openDrawerAfter) {
      closeOverlays();
      openDrawer();
    } else {
      renderSessions();
      renderHeader();
    }
    sendWS({ type: 'kill_task', req_id: reqId, task_id: id });
    if (nextSelectId) {
      sendWS({ type: 'select_task', task_id: nextSelectId });
    }
  }

  function resetSessMenuKillArm() {
    const btn = $('btnSessMenuKill');
    if (!btn) return;
    btn.dataset.armed = '0';
    btn.classList.remove('armed');
    const lbl = btn.querySelector('span');
    if (lbl) lbl.textContent = 'Kill & archive';
  }

  function findLocalSessionRow(s) {
    if (!s) return null;
    return state.sessions.find(x =>
      s.task_id ? x.task_id === s.task_id
        : (s.native_id && x.native_id === s.native_id && x.harness === s.harness)
    ) || null;
  }

  function openSessionItemMenu(s, anchorEl) {
    if (!s || !elSessionItemActions) return;
    if (elSessionItemActions.open) return;
    resetSessMenuKillArm();
    state.sessionMenuTarget = s;
    if (state.sessionMenuAnchor) state.sessionMenuAnchor.classList.remove('menu-target');
    state.sessionMenuAnchor = anchorEl || null;
    if (anchorEl) anchorEl.classList.add('menu-target');

    const onCurrentHost = !s.machine || s.machine === tunnelId;
    const needsTurn = isYourTurnSession(s);
    const isUnread = !s.hostOffline && !needsTurn && !isWorkingSession(s) && !!s.unread;
    const canDismissIdleQuestion = needsTurn && s.state !== 'needs_input';
    const statusLabel = needsTurn ? 'Needs you' : isUnread ? 'Unread' : isWorkingSession(s) ? 'Running' : '';
    $('sessMenuTitle').textContent = s.name || 'Untitled session';
    $('sessMenuSub').textContent = [s.machineName, s.folder || s.cwd, s.harness, statusLabel].filter(Boolean).join(' · ');

    $('btnSessMenuSeen').hidden = !(onCurrentHost && (isUnread || canDismissIdleQuestion));
    $('btnSessMenuUnread').hidden = !(onCurrentHost && !isUnread && !needsTurn);
    $('btnSessMenuKill').hidden = !(onCurrentHost && !!s.task_id);

    const showOpen = !onCurrentHost || (needsTurn && s.state === 'needs_input');
    $('btnSessMenuOpen').hidden = !showOpen;
    if (showOpen) {
      $('lblSessMenuOpen').textContent = !onCurrentHost
        ? `Open on ${s.machineName || 'host'}`
        : 'Open to reply';
    }

    const noteEl = $('sessMenuNote');
    if (!onCurrentHost) {
      noteEl.textContent = `Switch to ${s.machineName || 'this host'} to mark seen or kill & archive.`;
      noteEl.hidden = false;
    } else if (!s.task_id) {
      noteEl.textContent = 'External session — open it first to kill & archive.';
      noteEl.hidden = false;
    } else {
      noteEl.hidden = true;
    }

    elSessionItemActions.showModal();
    const vv = window.visualViewport;
    const vTop = vv ? vv.offsetTop : 0;
    const vLeft = vv ? vv.offsetLeft : 0;
    const vW = vv ? vv.width : window.innerWidth;
    const vH = vv ? vv.height : window.innerHeight;
    const m = elSessionItemActions.getBoundingClientRect();
    const pad = 10;
    let left = vLeft + (vW - m.width) / 2;
    let top = vTop + (vH - m.height) / 2;
    if (anchorEl) {
      const r = anchorEl.getBoundingClientRect();
      left = r.left + (r.width - m.width) / 2;
      if (r.bottom + 6 + m.height <= vTop + vH - pad) {
        top = r.bottom + 6;
      } else if (r.top - 6 - m.height >= vTop + pad) {
        top = r.top - 6 - m.height;
      } else {
        top = Math.min(r.bottom + 6, vTop + vH - m.height - pad);
      }
    }
    left = Math.round(Math.max(vLeft + pad, Math.min(left, vLeft + vW - m.width - pad)));
    top = Math.round(Math.max(vTop + pad, Math.min(top, vTop + vH - m.height - pad)));
    elSessionItemActions.style.setProperty('--menu-left', `${left}px`);
    elSessionItemActions.style.setProperty('--menu-top', `${top}px`);
  }

  function bindSessionItemGestures(el) {
    let pressTimer = null;
    let hintTimer = null;
    let startX = 0;
    let startY = 0;
    let longPressed = false;
    const clearTimers = () => {
      if (hintTimer) { clearTimeout(hintTimer); hintTimer = null; }
      if (pressTimer) { clearTimeout(pressTimer); pressTimer = null; }
      el.classList.remove('pressing');
    };
    const triggerMenu = () => {
      clearTimers();
      longPressed = true;
      el._suppressClickUntil = Date.now() + 550;
      if (navigator.vibrate) { try { navigator.vibrate(12); } catch (_) {} }
      openSessionItemMenu(el._sess, el);
    };
    el.addEventListener('pointerdown', e => {
      if (e.pointerType === 'mouse' && e.button !== 0) return;
      clearTimers();
      longPressed = false;
      startX = e.clientX;
      startY = e.clientY;
      hintTimer = setTimeout(() => { el.classList.add('pressing'); }, 120);
      pressTimer = setTimeout(triggerMenu, 450);
    });
    el.addEventListener('pointermove', e => {
      if (!pressTimer && !hintTimer) return;
      if (Math.hypot(e.clientX - startX, e.clientY - startY) > 10) clearTimers();
    });
    el.addEventListener('pointerup', clearTimers);
    el.addEventListener('pointercancel', clearTimers);
    el.addEventListener('pointerleave', clearTimers);
    el.addEventListener('contextmenu', e => {
      e.preventDefault();
      if (!longPressed) triggerMenu();
    });
    el.addEventListener('click', e => {
      if (Date.now() < (el._suppressClickUntil || 0)) {
        e.preventDefault();
        e.stopPropagation();
        return;
      }
      openSessionEntry(el._sess);
    });
  }

  const sessionHostColors = ['--accent', '--cmd', '--agy', '--green', '--amber'];

  function sessionHostColor(id) {
    let hash = 2166136261;
    for (let i = 0; i < id.length; i++) {
      hash = Math.imul(hash ^ id.charCodeAt(i), 16777619);
    }
    return 'var(' + sessionHostColors[(hash >>> 0) % sessionHostColors.length] + ')';
  }

  function syncSessionButton(el, s, hideFolder) {
    if (!el) {
      el = document.createElement('button');
      el.type = 'button';
      el.className = 'sess-item';
      el.innerHTML =
        '<div class="sess-top"><span class="sess-host" hidden></span><span class="sess-status" aria-hidden="true"></span><span class="sess-name"><span class="sess-thread-name"></span></span><span class="pill"></span><span class="sess-time"></span></div>' +
        '<div class="sess-meta"><span class="project"></span><span class="sess-sup" hidden></span></div>' +
        '<div class="sess-hq-rollup" hidden><span class="sess-hq-wait" hidden></span><span class="sess-hq-working" hidden></span><span class="sess-hq-owner" hidden></span></div>' +
        '<div class="sess-snip" style="display:none"></div>';
      bindSessionItemGestures(el);
    }
    el._sess = s;
    el.dataset.skey = sessionItemKey(s);
    const needsTurn = isYourTurnSession(s);
    const isUnread = !s.hostOffline && !needsTurn && !isWorkingSession(s) && !!s.unread;
    el.classList.toggle('active', !!((!s.machine || s.machine === tunnelId) && s.task_id && s.task_id === state.selectedTaskId));

    const stEl = el.querySelector('.sess-status');
    const stKey = needsTurn ? 'needs_input' : (isUnread ? 'unread' : (isWorkingSession(s) ? 'running' : (s.state || 'idle')));
    if (stEl.dataset.state !== stKey) {
      stEl.dataset.state = stKey;
      stEl.innerHTML = statusIcon(stKey);
    }
    const selected = el.classList.contains('active');
    el.setAttribute('aria-current', selected ? 'true' : 'false');
    const status = s.hostOffline ? 'Offline' : needsTurn ? 'Needs you' : isUnread ? 'Unread' : stKey === 'running' ? 'Running' : '';
    const clock = el.querySelector('.sess-time');
    clock.textContent = listAge(s.updated_at);
    if (s.updated_at) clock.dataset.relTs = s.updated_at;
    else delete clock.dataset.relTs;
    const root = !!s.hq_root && s.hq_root === s.task_id;
    const waiting = s.hqWaiting ? `▲ ${s.hqWaiting} waiting` : '';
    const working = s.hqWorking ? `● ${s.hqWorking} working` : '';
    const owner = s.hqOwner ? 'Sub-agent · ' + s.hqOwner : '';
    el.querySelector('.sess-thread-name').textContent = s.name || 'Untitled session';
    el.querySelector('.sess-hq-rollup').hidden = !waiting && !working && !owner;
    for (const [kind, label] of [['wait', waiting], ['working', working], ['owner', owner]]) {
      const badge = el.querySelector('.sess-hq-' + kind);
      badge.hidden = !label;
      badge.textContent = label;
    }
    el.setAttribute('aria-label', [s.name, root ? 'Main thread' : owner, status, waiting, working, s.machineName, s.folder, s.harness, s.supervised_by ? 'supervised by ' + s.supervised_by : '', clock.textContent].filter(Boolean).join(', '));
    const pillEl = el.querySelector('.pill');
    const h = s.harness || '';
    if (pillEl.textContent !== h) pillEl.textContent = h;
    const pillCls = 'pill ' + h;
    if (pillEl.className !== pillCls) pillEl.className = pillCls;

    const host = el.querySelector('.sess-host');
    host.hidden = !s.machineName || ((!!machineFilter || availableHosts().length < 2) && !s.hostOffline);
    host.parentElement.classList.toggle('with-host', !host.hidden);
    host.textContent = [s.machineName, s.hostOffline ? 'Offline' : ''].filter(Boolean).join(' · ');
    host.style.setProperty('--host-color', sessionHostColor(s.machine || ''));
    const project = el.querySelector('.project');
    const folder = hideFolder ? '' : (s.folder || s.cwd || '');
    project.textContent = folder;
    const sup = el.querySelector('.sess-sup');
    const by = s.supervised_by || '';
    if (sup.dataset.by !== by) {
      sup.dataset.by = by;
      sup.className = 'sess-sup ag ' + by;
      sup.innerHTML = by ? SUPERVISE_EYE + ' supervised by ' + esc(by) : '';
    }
    sup.hidden = !by;
    project.parentElement.hidden = !folder && !by;
    const snipEl = el.querySelector('.sess-snip');
    const isGenericAct = a => {
      const low = String(a || '').trim().toLowerCase();
      return !low || low === 'idle' || low === 'running' || low === 'ready' || low === 'turn complete';
    };
    let snipText = '';
    let snipRole = '';
    let snipCls = 'sess-snip';
    if (s.state === 'needs_input' || s.needs_input) {
      snipText = s.attention_note || s.last_message || s.summary || 'Waiting for your input';
      snipRole = '';
      snipCls = 'sess-snip attn';
    } else if (isWorkingSession(s)) {
      const act = !isGenericAct(s.last_activity) ? s.last_activity.trim() : '';
      const msg = (s.last_message || s.summary || '').trim();
      if (act && msg && act !== msg) {
        snipText = act + ' · ' + msg;
        snipCls = 'sess-snip working';
      } else if (act) {
        snipText = act;
        snipCls = 'sess-snip working';
      } else if (msg) {
        snipText = msg;
        snipRole = s.last_role === 'user' ? 'You:' : '';
      } else {
        snipText = 'Working…';
        snipCls = 'sess-snip working';
      }
    } else {
      const msg = (s.last_message || s.summary || (!isGenericAct(s.last_activity) ? s.last_activity : '') || '').trim();
      snipText = msg;
      if (msg && s.last_role === 'user') snipRole = 'You:';
    }
    const snipSig = snipCls + '|' + snipRole + '|' + snipText;
    if (snipEl.dataset.ssig !== snipSig) {
      snipEl.dataset.ssig = snipSig;
      snipEl.className = snipCls;
      if (snipText) {
        snipEl.innerHTML = (snipRole ? `<span class="sess-snip-role">${esc(snipRole)}</span>` : '') + esc(snipText);
        snipEl.style.display = '';
      } else {
        snipEl.textContent = '';
        snipEl.style.display = 'none';
      }
    }
    return el;
  }

  function patchSessionList(container, items, hideFolder) {
    const existing = new Map();
    Array.from(container.children).forEach(ch => {
      if (ch.dataset && ch.dataset.skey) existing.set(ch.dataset.skey, ch);
    });
    const wanted = new Set(items.map(sessionItemKey));
    Array.from(container.children).forEach(ch => {
      if (!ch.dataset || !wanted.has(ch.dataset.skey)) ch.remove();
    });
    items.forEach((s, idx) => {
      const key = sessionItemKey(s);
      const node = syncSessionButton(existing.get(key), s, hideFolder);
      const cur = container.children[idx];
      if (cur !== node) container.insertBefore(node, cur || null);
    });
  }

  const PIN_ICON_FILLED = '<svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/></svg>';
  const PIN_ICON_OUTLINE = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/></svg>';
  const FOLDER_NEW_ICON = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg>';
  const FOLDER_RESULT_ICON = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 6.5A2.5 2.5 0 0 1 5.5 4h4l2 2.5h7A2.5 2.5 0 0 1 21 9v8.5a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 17.5z"/></svg>';

  const FOLDER_HOLD_DELAY = 90;
  const FOLDER_HOLD_MS = 420;
  const FOLDER_HOLD_MOVE = 10;
  let cancelActiveFolderHold = null;
  $('sessList').addEventListener('scroll', () => { cancelActiveFolderHold?.(); }, { passive: true });

  // Press and hold any real folder row to jump straight into New Session for that folder
  // without opening an existing session or toggling the folder open/closed.
  function bindFolderLongPress(el, getCwd) {
    let visualTimer = 0, holdTimer = 0, activeId = null, startX = 0, startY = 0, suppressClickUntil = 0;
    const cancel = () => {
      clearTimeout(visualTimer);
      clearTimeout(holdTimer);
      visualTimer = holdTimer = 0;
      activeId = null;
      el.classList.remove('holding');
      if (cancelActiveFolderHold === cancel) cancelActiveFolderHold = null;
    };
    el.addEventListener('pointerdown', ev => {
      if (!ev.isPrimary || (ev.pointerType === 'mouse' && ev.button !== 0)) return;
      const cwd = getCwd();
      if (!cwd || cwd === OTHER_FOLDER || cwd === REMOTE_FORKS_TAB) return;
      cancelActiveFolderHold?.();
      cancel();
      activeId = ev.pointerId;
      startX = ev.clientX;
      startY = ev.clientY;
      cancelActiveFolderHold = cancel;
      visualTimer = setTimeout(() => {
        if (activeId === ev.pointerId) el.classList.add('holding');
      }, FOLDER_HOLD_DELAY);
      holdTimer = setTimeout(() => {
        if (activeId !== ev.pointerId) return;
        cancel();
        suppressClickUntil = Date.now() + 650;
        try { navigator.vibrate?.(12); } catch (_) {}
        openNewSheet(cwd);
      }, FOLDER_HOLD_MS);
    });
    el.addEventListener('pointermove', ev => {
      if (activeId !== ev.pointerId) return;
      if (Math.hypot(ev.clientX - startX, ev.clientY - startY) > FOLDER_HOLD_MOVE) cancel();
    });
    el.addEventListener('pointerup', cancel);
    el.addEventListener('pointercancel', cancel);
    el.addEventListener('pointerleave', ev => { if (ev.pointerType === 'mouse') cancel(); });
    el.addEventListener('contextmenu', ev => {
      if (activeId !== null || Date.now() < suppressClickUntil) ev.preventDefault();
    });
    el.addEventListener('click', ev => {
      if (Date.now() < suppressClickUntil) {
        ev.preventDefault();
        ev.stopImmediatePropagation();
      }
    }, true);
  }

  function selectSearchFolder(cwd) {
    openFolder(cwd);
    const filter = $('sessFilter');
    if (filter.value) filter.value = '';
    if (document.activeElement === filter) filter.blur();
    elDrawer.classList.remove('searching');
    renderSessions();
    revealFolder(state.selectedFolder);
  }

  function syncFolderResultButton(el, f, isActive) {
    if (!el) {
      el = document.createElement('button');
      el.type = 'button';
      el.className = 'folder-result';
      el.innerHTML =
        '<span class="folder-result-icon" aria-hidden="true">' + FOLDER_RESULT_ICON + '</span>' +
        '<span class="folder-result-main"><span class="folder-result-title"><span class="folder-result-name"></span><span class="folder-result-pin" aria-hidden="true" hidden>' + PIN_ICON_FILLED + '</span></span><span class="folder-result-path"></span></span>' +
        '<span class="folder-result-meta"><span class="folder-badges"></span><span class="folder-count"></span><span class="folder-result-go" aria-hidden="true">›</span></span>';
      el.onclick = () => selectSearchFolder(el.dataset.folderRes || '');
      bindFolderLongPress(el, () => el.dataset.folderRes || '');
    }
    el.dataset.folderRes = f.cwd;
    el.classList.toggle('active', !!isActive);
    const pathText = compactFolderPath(f.cwd);
    el.title = f.cwd === REMOTE_FORKS_TAB ? 'Remote worktrees' : f.cwd;
    el.setAttribute('aria-label', folderAriaLabel(f));
    const nameEl = el.querySelector('.folder-result-name');
    if (nameEl.textContent !== f.name) nameEl.textContent = f.name;
    const pinEl = el.querySelector('.folder-result-pin');
    pinEl.hidden = !f.pinned;
    const pathEl = el.querySelector('.folder-result-path');
    const showPath = !!pathText && pathText !== f.name;
    pathEl.hidden = !showPath;
    if (showPath && pathEl.textContent !== pathText) pathEl.textContent = pathText;
    syncFolderBadges(el, f);
    return el;
  }

  function patchFolderResultList(container, folders, activeFolder) {
    const existing = new Map();
    Array.from(container.children).forEach(ch => {
      if (ch.dataset && ch.dataset.folderRes) existing.set(ch.dataset.folderRes, ch);
    });
    const wanted = new Set(folders.map(f => f.cwd));
    Array.from(container.children).forEach(ch => {
      if (!ch.dataset || !wanted.has(ch.dataset.folderRes)) ch.remove();
    });
    folders.forEach((f, idx) => {
      const node = syncFolderResultButton(existing.get(f.cwd), f, f.cwd === activeFolder);
      const cur = container.children[idx];
      if (cur !== node) container.insertBefore(node, cur || null);
    });
  }

  // The folders to list, with the open one checked: pinned first, then the most active.
  function listFolders(sessions) {
    // Pins are the connected host's: none on another host's folders.
    const canPin = machineFilter ? machineFilter === tunnelId : !workspaceKey;
    const folders = folderSummaryStats(sessions, canPin);
    for (const f of folders) f.cwd = f.cwd || OTHER_FOLDER;
    if (isWorkMode()) {
      const pinMap = canPin ? pinnedIndexMap() : new Map();
      const seen = new Set(folders.map(f => f.cwd));
      for (const raw of (state.folders || [])) {
        const cwd = projectRootForCwd(raw);
        if (!cwd || seen.has(cwd)) continue;
        seen.add(cwd);
        folders.push({
          cwd,
          name: folderBaseLabel(cwd),
          count: 0,
          attn: 0,
          unread: 0,
          running: 0,
          latest: 0,
          pinned: pinMap.has(cwd),
          pinIdx: pinMap.has(cwd) ? pinMap.get(cwd) : -1,
        });
      }
    }
    if (!state.selectedFolder && !state.foldersClosed) {
      // Start with the folder of the session on screen open.
      const cur = sessions.find(x => x.task_id && x.task_id === state.selectedTaskId && (!x.machine || x.machine === tunnelId));
      if (cur) state.selectedFolder = folderKey(cur);
      else if (folders.length === 1) state.selectedFolder = folders[0].cwd;
    }
    const selFolder = projectRootForCwd(state.selectedFolder);
    if (selFolder && !folders.some(f => f.cwd === selFolder)) {
      const keepActive = elDrawer.classList.contains('open') || (state.keepEmptyFolder && state.keepEmptyFolder === selFolder);
      if (keepActive) {
        const pinMap = pinnedIndexMap();
        folders.push({
          cwd: selFolder,
          name: folderBaseLabel(selFolder),
          count: 0,
          attn: 0,
          unread: 0,
          running: 0,
          latest: 0,
          pinned: pinMap.has(selFolder),
          pinIdx: pinMap.has(selFolder) ? pinMap.get(selFolder) : -1,
        });
      } else if (sessions.length > 0) {
        state.selectedFolder = '';
        state.keepEmptyFolder = '';
        saveCurrentViewState();
      }
    } else if (selFolder !== state.selectedFolder) {
      state.selectedFolder = selFolder;
    }

    // Keep unpinned folder order steady while the drawer stays open so killing or
    // marking sessions seen never makes a folder jump away under the finger.
    if (elDrawer.classList.contains('open')) {
      if (!state.drawerFolderOrder) {
        state.drawerFolderOrder = new Map(folders.map((f, i) => [f.cwd, i]));
      } else {
        let nextIdx = state.drawerFolderOrder.size;
        for (const f of folders) {
          if (!state.drawerFolderOrder.has(f.cwd)) {
            state.drawerFolderOrder.set(f.cwd, nextIdx++);
          }
        }
        folders.sort((a, b) => {
          if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
          if (a.pinned) return a.pinIdx - b.pinIdx;
          const ia = state.drawerFolderOrder.get(a.cwd) ?? 1e9;
          const ib = state.drawerFolderOrder.get(b.cwd) ?? 1e9;
          return ia - ib;
        });
      }
    }

    return { folders, canPin };
  }

  function folderKey(s) { return sessionProjectRoot(s) || OTHER_FOLDER; }

  // What is going on in a folder, in words, the most pressing two.
  function folderNews(f) {
    const news = [];
    if (f.attn) news.push(['attention', f.attn === 1 ? '1 needs you' : f.attn + ' need you']);
    if (f.unread) news.push(['unread', f.unread + ' new']);
    if (f.running) news.push(['running', f.running + ' running']);
    return news.slice(0, 2);
  }
  function folderAriaLabel(f) {
    return [f.name + ' folder', f.count + (f.count === 1 ? ' session' : ' sessions'), ...folderNews(f).map(n => n[1])].join(', ');
  }
  function syncFolderBadges(el, f) {
    const news = folderNews(f);
    const badges = el.querySelector('.folder-badges');
    const sig = JSON.stringify(news);
    if (badges.dataset.sig !== sig) {
      badges.dataset.sig = sig;
      badges.innerHTML = news.map(([kind, text]) =>
        `<span class="folder-badge ${kind}">${kind === 'running' ? statusIcon('running') : ''}${text}</span>`).join('');
    }
    const cntEl = el.querySelector('.folder-count');
    cntEl.textContent = (isWorkMode() && f.count === 0) ? '' : f.count;
  }

  const FOLDER_ROWS = 5;
  const FOLDER_CHEVRON = '<svg width="13" height="13" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m4 2 4 4-4 4"/></svg>';

  function openFolder(cwd) {
    state.selectedFolder = projectRootForCwd(cwd || '');
    state.keepEmptyFolder = state.selectedFolder;
    state.foldersClosed = !state.selectedFolder;
    state.folderShowAll = '';
    saveCurrentViewState();
  }

  // Opening a folder closes the one before, which may be above it: keep the tapped row under
  // the finger, then bring in as many of its sessions as fit.
  function toggleFolder(section) {
    const listEl = $('sessList');
    const top = section.getBoundingClientRect().top;
    openFolder(state.selectedFolder === section.dataset.sec ? '' : section.dataset.sec);
    renderSessions();
    listEl.scrollTop += section.getBoundingClientRect().top - top;
    revealFolder(state.selectedFolder);
  }
  function revealFolder(cwd) {
    const listEl = $('sessList');
    const section = cwd && Array.from(listEl.children).find(el => el.dataset.sec === cwd);
    if (!section) return;
    const list = listEl.getBoundingClientRect();
    const box = section.getBoundingClientRect();
    if (box.top < list.top) listEl.scrollTop += box.top - list.top;
    else if (box.bottom > list.bottom) listEl.scrollTop += Math.min(box.bottom - list.bottom, box.top - list.top);
  }

  function syncFolderSection(section, f, rows, canPin) {
    if (!section) {
      section = document.createElement('section');
      section.dataset.sec = f.cwd;
      section.innerHTML = '<button type="button" class="folder-row">' + FOLDER_CHEVRON +
        '<span class="folder-row-icon" aria-hidden="true">' + FOLDER_RESULT_ICON + '</span><span class="folder-row-name"></span>' +
        '<span class="folder-row-pin" aria-hidden="true">' + PIN_ICON_FILLED + '</span><span class="folder-badges"></span><span class="folder-count"></span></button>' +
        '<div class="folder-kids"><div class="sess-sec-body"></div><div class="folder-empty">No sessions here yet</div>' +
        '<div class="folder-foot"><button type="button" class="folder-more"></button><button type="button" class="folder-new">' + FOLDER_NEW_ICON + 'New session</button><button type="button" class="folder-pin"></button></div></div>';
      const rowBtn = section.querySelector('.folder-row');
      rowBtn.onclick = () => toggleFolder(section);
      bindFolderLongPress(rowBtn, () => section.dataset.sec || '');
      section.querySelector('.folder-more').onclick = () => {
        state.folderShowAll = state.folderShowAll === section.dataset.sec ? '' : section.dataset.sec;
        renderSessions();
      };
      section.querySelector('.folder-new').onclick = () => openNewSheet(section.dataset.sec);
      section.querySelector('.folder-pin').onclick = () => toggleFolderPin(section.dataset.sec);
    }
    const workOn = isWorkMode();
    const special = f.cwd === REMOTE_FORKS_TAB || f.cwd === OTHER_FOLDER;
    const open = f.cwd === state.selectedFolder;
    const head = section.querySelector('.folder-row');
    head.setAttribute('aria-expanded', String(open));
    head.setAttribute('aria-label', folderAriaLabel(f) + (f.pinned ? ', pinned' : '') + (special ? '' : ', hold for new session'));
    head.title = special ? '' : (workOn ? f.name : (f.cwd + ' (hold for new session)'));
    section.querySelector('.folder-row-name').textContent = f.name;
    section.querySelector('.folder-row-pin').hidden = !f.pinned;
    syncFolderBadges(head, f);
    const kids = section.querySelector('.folder-kids');
    const all = state.folderShowAll === f.cwd;
    let shown = rows.filter(s => s.hqOwner && hqAgentNeedsAttention(s));
    if (open) {
      shown = all ? rows : rows.filter((s, i) => i < FOLDER_ROWS || isYourTurnSession(s) ||
        isWorkingSession(s) || s.hqWaiting || s.hqWorking || (s.hqOwner && hqAgentNeedsAttention(s)) ||
        (s.task_id && s.task_id === state.selectedTaskId));
      if (rows.length - shown.length === 1) shown = rows;
    }
    kids.hidden = !open && !shown.length;
    section.querySelector('.folder-foot').hidden = !open;
    const emptyEl = section.querySelector('.folder-empty');
    emptyEl.textContent = 'No sessions here yet';
    emptyEl.hidden = !open || rows.length > 0;
    patchSessionList(section.querySelector('.sess-sec-body'), shown, true);
    if (!open) return section;
    const more = section.querySelector('.folder-more');
    more.hidden = rows.length === shown.length && !all;
    more.textContent = all ? 'Show fewer' : `Show ${rows.length - shown.length} more`;
    const newBtn = section.querySelector('.folder-new');
    newBtn.hidden = special;
    newBtn.innerHTML = FOLDER_NEW_ICON + 'New session';
    const pin = section.querySelector('.folder-pin');
    pin.hidden = !canPin || special;
    pin.className = 'folder-pin' + (f.pinned ? ' pinned' : '');
    const pinLabel = f.pinned ? 'Unpin' : (workOn ? 'Pin project' : 'Pin folder');
    pin.innerHTML = (f.pinned ? PIN_ICON_FILLED : PIN_ICON_OUTLINE) + `<span>${pinLabel}</span>`;
    pin.title = pinLabel;
    pin.setAttribute('aria-label', pinLabel);
    return section;
  }

  function renderSessions() {
    const choosingHost = renderMachines();
    if (choosingHost) return;
    const sessions = workspaceSessions(machineFilter);
    const search = $('sessFilter');
    const hqKey = (s, id) => JSON.stringify([s.machine, id]);
    const roots = new Map(sessions.filter(s => s.hq_root && s.hq_root === s.task_id)
      .map(s => [hqKey(s, s.task_id), s]));
    for (const s of sessions) {
      if (!s.hq_root || s.hq_root === s.task_id) continue;
      const owner = roots.get(hqKey(s, s.hq_root));
      if (!owner) continue;
      s.hqOwner = owner.name || 'Main';
      s.project_root = sessionProjectRoot(owner);
      if (hqAgentNeedsAttention(s)) owner.hqWaiting = (owner.hqWaiting || 0) + 1;
      if (isWorkingSession(s)) owner.hqWorking = (owner.hqWorking || 0) + 1;
    }
    const rawQ = search.value.trim();
    const q = rawQ.toLowerCase();
    const filteredList = !!q;
    const { folders, canPin } = listFolders(sessions);
    const selFolder = projectRootForCwd(state.selectedFolder);
    const matchedFolders = q ? matchFoldersForSearch(sessions, q, canPin) : [];
    const list = sessions.filter(s => {
      if (!q) return !s.hqOwner || hqAgentNeedsAttention(s) ||
        (s.machine === tunnelId && s.task_id === state.selectedTaskId);
      return (s.machineName || '').toLowerCase().includes(q)
        || (s.name || '').toLowerCase().includes(q)
        || (s.folder || '').toLowerCase().includes(q)
        || (s.cwd || '').toLowerCase().includes(q)
        || folderBaseLabel(sessionProjectRoot(s)).toLowerCase().includes(q)
        || (s.harness || '').toLowerCase().includes(q);
    });
    const waiting = list.filter(isYourTurnSession).sort(compareSessionRecency);
    const rest = list.filter(s => !isYourTurnSession(s));
    const working = rest.filter(isWorkingSession).sort(compareSessionNames);
    const recent = rest.filter(s => !isWorkingSession(s)).sort(compareSessionRecency);
    const ordered = [...waiting, ...working, ...recent];
    const sessSig = JSON.stringify([
      isWorkMode(), workDefaultProject(),
      selFolder, state.folderShowAll, canPin, availableHosts().length > 1,
      folders.map(f => [f.cwd, f.count, f.attn, f.unread, f.running, f.pinned]),
      rawQ,
      state.selectedTaskId,
      machineFilter, directoryError, state.netOffline, getHostEffectiveStatus(availableHosts().find(h => h.tunnelId === machineFilter)).status, tunnelId,
      matchedFolders.map(f => [f.cwd, f.name, f.count, f.attn, f.unread, f.running, f.pinned]),
      ordered.map(s => [s.machine, s.machineName, s.hostOffline, s.folder, s.cwd, s.project_root, s.hq_root, s.hqOwner, s.hqWaiting, s.hqWorking, s.kind, s.task_id, s.native_id, s.name, s.state, !!s.working, !!s.needs_input, !!s.unread, s.harness, s.attention_note, s.last_activity, s.summary, s.last_message, s.last_role, s.updated_at]),
    ]);
    if (sessSig === state.renderedSessionsSig) {
      return;
    }
    state.renderedSessionsSig = sessSig;

    const listEl = $('sessList');
    const filtered = availableHosts().find(host => host.tunnelId === machineFilter);
    const filteredStatus = filtered && getHostEffectiveStatus(filtered).status;
    const unreachable = !!filtered && filteredStatus !== 'online';
    if (!list.length && (filteredList ? !matchedFolders.length : !folders.length || unreachable)) {
      state.renderedDrawerMode = 'empty';
      let label = 'No sessions yet';
      let action = 'New session';
      let run = () => openNewSheet(selFolder);
      if (unreachable) {
        label = machineName(filtered) + (filteredStatus === 'offline' ? ' is offline.' : ' status unavailable.');
        action = 'Choose a host';
        run = availableHosts().length > 1 ? browseDrawerHosts : openConnectSheet;
      } else if (q) {
        label = 'No matching folders or sessions';
        if (rawQ.includes('/')) {
          action = 'New session in ' + rawQ;
          run = () => openNewSheet(rawQ);
        } else {
          action = 'Clear search';
          run = () => { $('sessFilter').value = ''; renderSessions(); };
        }
      } else if (workspaceKey && !Array.from(machines.values()).some(h => workspaceStatus(h) === 'online')) {
        label = directoryError || state.netOffline ? 'Host status unavailable' : 'No hosts online';
        action = 'View hosts';
        run = openConnectSheet;
      }
      listEl.innerHTML = '<div class="drawer-empty"><span></span><button type="button" class="opt-btn"></button></div>';
      listEl.querySelector('span').textContent = label;
      const button = listEl.querySelector('button');
      button.textContent = action;
      button.onclick = run;

      return;
    }

    if (filteredList) {
      if (state.renderedDrawerMode !== 'search') {
        listEl.replaceChildren();
        state.renderedDrawerMode = 'search';
        listEl.scrollTop = 0;
      }
      const sections = new Map(Array.from(listEl.children, el => [el.dataset.sec, el]));
      let position = 0;
      const searchGroups = [
        ['folders', isWorkMode() ? 'Projects' : 'Folders', matchedFolders, (body, rows) => patchFolderResultList(body, rows, selFolder)],
        ['sessions', 'Sessions', ordered, (body, rows) => patchSessionList(body, rows, false)],
      ];
      for (const [id, label, rows, renderRows] of searchGroups) {
        let section = sections.get(id);
        sections.delete(id);
        if (!rows.length) { section?.remove(); continue; }
        if (!section) {
          section = document.createElement('section');
          section.dataset.sec = id;
          section.innerHTML = '<div class="sess-sec-head"></div><div class="sess-sec-body"></div>';
        }
        if (listEl.children[position] !== section) listEl.insertBefore(section, listEl.children[position] || null);
        const heading = section.firstElementChild;
        heading.classList.remove('attn');
        heading.textContent = label + ' · ' + rows.length;
        renderRows(section.lastElementChild, rows);
        position++;
      }
      for (const section of sections.values()) section.remove();
      return;
    }

    if (isWorkMode()) {
      if (state.renderedDrawerMode !== 'work-hybrid') {
        listEl.replaceChildren();
        state.renderedDrawerMode = 'work-hybrid';
      }
      const defProj = workDefaultProject();
      const namedProjects = folders.filter(f => f.cwd !== defProj && f.cwd !== OTHER_FOLDER);
      const recentTasks = defProj
        ? ordered.filter(x => folderKey(x) === defProj || folderKey(x) === OTHER_FOLDER)
        : [];
      const sections = new Map(Array.from(listEl.children, el => [el.dataset.sec, el]));
      let pos = 0;
      if (namedProjects.length > 0) {
        for (const f of namedProjects) {
          const section = syncFolderSection(sections.get(f.cwd), f, ordered.filter(x => folderKey(x) === f.cwd), canPin);
          sections.delete(f.cwd);
          if (listEl.children[pos] !== section) listEl.insertBefore(section, listEl.children[pos] || null);
          pos++;
        }
      } else {
        let hint = sections.get('__work_proj_hint__');
        sections.delete('__work_proj_hint__');
        if (!hint) {
          hint = document.createElement('div');
          hint.dataset.sec = '__work_proj_hint__';
          hint.className = 'work-projects-hint';
          hint.textContent = 'Group ongoing work & shared files into projects.';
        }
        if (listEl.children[pos] !== hint) listEl.insertBefore(hint, listEl.children[pos] || null);
        pos++;
      }

      if (defProj) {
        let recSec = sections.get('__work_recent__');
        sections.delete('__work_recent__');
        if (!recSec) {
          recSec = document.createElement('section');
          recSec.dataset.sec = '__work_recent__';
          recSec.className = 'work-recent-sec';
          recSec.innerHTML = '<div class="work-recent-head"><span>Recent</span><span class="work-recent-count"></span></div><div class="sess-sec-body"></div><div class="work-projects-hint work-recent-empty" hidden>No recent sessions yet — tap + New session above.</div>';
        }
        if (listEl.children[pos] !== recSec) listEl.insertBefore(recSec, listEl.children[pos] || null);
        recSec.querySelector('.work-recent-count').textContent = recentTasks.length ? String(recentTasks.length) : '';
        recSec.querySelector('.work-recent-empty').hidden = recentTasks.length > 0;
        patchSessionList(recSec.querySelector('.sess-sec-body'), recentTasks, true);
        pos++;
      }
      for (const section of sections.values()) section.remove();
      return;
    }

    if (state.renderedDrawerMode !== 'folders') {
      listEl.replaceChildren();
      state.renderedDrawerMode = 'folders';
    }
    const sections = new Map(Array.from(listEl.children, el => [el.dataset.sec, el]));
    folders.forEach((f, i) => {
      const section = syncFolderSection(sections.get(f.cwd), f, ordered.filter(x => folderKey(x) === f.cwd), canPin);
      sections.delete(f.cwd);
      if (listEl.children[i] !== section) listEl.insertBefore(section, listEl.children[i] || null);
    });
    for (const section of sections.values()) section.remove();
  }

  function populateFolderSelect(preferred) {
    const sel = $('newFolderSelect');
    const prev = sel.value;
    const pinMap = pinnedIndexMap();
    const seen = new Set();
    const opts = [];
    const addOpt = raw => {
      if (!raw || raw === OTHER_FOLDER || raw === REMOTE_FORKS_TAB) return;
      const norm = normFolderCwd(raw);
      if (norm && !seen.has(norm)) {
        seen.add(norm);
        opts.push(norm);
      }
    };
    const defProj = workDefaultProject();
    if (defProj) addOpt(defProj);
    for (const pf of (state.pinnedFolders || [])) addOpt(pf);
    for (const f of (state.folders || [])) addOpt(f);
    for (const s of (state.sessions || [])) addOpt(sessionProjectRoot(s));
    if (state.task) addOpt(sessionProjectRoot(state.task) || state.task.cwd);
    const prefNorm = preferred && preferred !== OTHER_FOLDER && preferred !== REMOTE_FORKS_TAB ? normFolderCwd(preferred) : '';
    const workOn = isWorkMode();
    if (opts.length === 0) opts.push('');
    sel.innerHTML = opts.map(f => {
      const disp = f ? (workOn ? (f === defProj ? 'Quick sessions (Recent)' : folderBaseLabel(f)) : f) : '(current working directory)';
      const label = f ? (pinMap.has(f) && f !== defProj ? `📌 ${disp}` : disp) : disp;
      return `<option value="${esc(f)}">${esc(label)}</option>`;
    }).join('');
    if (prefNorm && opts.includes(prefNorm)) {
      sel.value = prefNorm;
    } else if (elNew && elNew.classList.contains('open') && prev && opts.includes(prev)) {
      // Preserve an explicit user selection while the New Task/Session dialog is open.
      sel.value = prev;
    } else if (state.task) {
      const tr = normFolderCwd(sessionProjectRoot(state.task) || state.task.cwd || '');
      if (tr && opts.includes(tr)) sel.value = tr;
      else if (prev && opts.includes(prev)) sel.value = prev;
    } else if (prev && opts.includes(prev)) {
      sel.value = prev;
    }
  }

  function parseLeadingSlash(raw) {
    const trimmed = String(raw || '').trimStart();
    if (!trimmed.startsWith('/')) return null;
    const m = trimmed.match(/^\/([a-zA-Z0-9_-]*)(?:\s+([\s\S]*))?$/);
    if (!m) return null;
    return { name: m[1].toLowerCase(), arg: (m[2] || '').trim(), hasSpace: /\s/.test(trimmed) };
  }

  function matchingSlashCommands(prefix) {
    const p = String(prefix || '').toLowerCase();
    const pool = isWorkMode() ? MOBILE_COMMANDS.filter(c => !WORK_HIDDEN_COMMANDS.has(c.name)) : MOBILE_COMMANDS;
    if (!p) return pool.filter(c => !c.hiddenWhenEmpty);
    const pref = [];
    const sub = [];
    for (const c of pool) {
      if (c.name.startsWith(p)) pref.push(c);
      else if (c.name.includes(p)) sub.push(c);
    }
    return pref.concat(sub);
  }

  function updateSlashUI() {
    const raw = elInput.value;
    const parsed = parseLeadingSlash(raw);
    const isCmd = !!(parsed && (parsed.name.length > 0 || raw.trimStart() === '/'));
    if (elComposerBox) elComposerBox.classList.toggle('is-cmd', isCmd);

    if (isCmd && parsed.name) {
      const name = parsed.name === 'hq' ? 'topics' : parsed.name;
      const exact = MOBILE_COMMANDS.find(c => c.name === name);
      if (exact) {
        elCmdHintPill.textContent = '/' + parsed.name + (exact.args ? ' ' + exact.args : '');
        elCmdHintDesc.textContent = exact.desc;
      } else {
        elCmdHintPill.textContent = '/' + parsed.name;
        elCmdHintDesc.textContent = 'Forward command to agent';
      }
      elCmdHintRow.style.display = 'flex';
    } else {
      elCmdHintRow.style.display = 'none';
    }

    const showDropdown = !state.voice && ((state.slashForced && (!raw.trim() || (parsed && !parsed.hasSpace)))
      || (parsed && !parsed.hasSpace && !raw.includes('\n') && !recalling()));
    if (!showDropdown) {
      state.slashOpen = false;
      state.slashForced = false;
      elSlashMenu.style.display = 'none';
      if (elBtnSlash) elBtnSlash.classList.remove('active');
      return;
    }

    const matches = matchingSlashCommands(parsed ? parsed.name : '');
    if (matches.length === 0) {
      state.slashOpen = false;
      elSlashMenu.style.display = 'none';
      if (elBtnSlash) elBtnSlash.classList.toggle('active', !!state.slashForced);
      return;
    }
    state.slashOpen = true;
    if (state.slashCursor >= matches.length) state.slashCursor = 0;
    if (elBtnSlash) elBtnSlash.classList.add('active');
    elSlashMenu.innerHTML = matches.map((c, idx) =>
      `<button class="slash-row${idx === state.slashCursor ? ' active' : ''}" type="button" data-scmd="${esc(c.name)}">` +
        `<span class="slash-name">/${esc(c.name)}</span>` +
        (c.args ? `<span class="slash-args">${esc(c.args)}</span>` : '') +
        `<span class="slash-desc">${esc(c.desc)}</span>` +
      `</button>`
    ).join('');
    elSlashMenu.style.display = 'flex';
    elSlashMenu.querySelectorAll('.slash-row').forEach(btn => {
      btn.onclick = () => pickSlashCommand(btn.dataset.scmd || '');
    });
  }

  function pickSlashCommand(name) {
    const cmd = MOBILE_COMMANDS.find(c => c.name === name);
    state.slashForced = false;
    state.slashOpen = false;
    elSlashMenu.style.display = 'none';
    if (elBtnSlash) elBtnSlash.classList.remove('active');
    if (!cmd) return;
    if (cmd.needsArgs || (cmd.args && (cmd.name === 'note' || cmd.name === 'park' || cmd.name === 'model' || cmd.name === 'compact' || cmd.name === 'review' || cmd.name === 'supervise'))) {
      elInput.value = '/' + cmd.name + ' ';
      resizeComposerInput();
      updateComposerState();
      elInput.focus();
      return;
    }
    elInput.value = '/' + cmd.name;
    sendPrompt();
  }

  function formatCompactTokens(n) {
    if (!n || n <= 0) return '0';
    if (n >= 1e9) return (n / 1e9).toFixed(1) + 'B';
    if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M';
    if (n >= 1e3) return Math.round(n / 1e3) + 'k';
    return String(n);
  }
  function formatLocalBucket(b) {
    if (!b) return '';
    const tok = (b.input_tokens || 0) + (b.output_tokens || 0) + (b.cache_tokens || 0);
    const sess = b.sessions || 0;
    const cost = b.cost_usd || 0;
    if (tok === 0 && sess === 0 && cost < 0.01) return '';
    let s = `${formatCompactTokens(tok)} tok · ${sess} sess`;
    if (cost >= 0.01) s += ` · $${cost.toFixed(2)}`;
    return s;
  }
  function formatUsageReset(iso) {
    const ms = tsMs(iso);
    if (!ms) return '';
    const diff = ms - Date.now();
    if (diff <= 0) return 'resets soon';
    const mins = Math.max(1, Math.floor(diff / 60000));
    if (mins < 60) return `resets in ${mins}m`;
    const hours = Math.floor(mins / 60);
    const remM = mins % 60;
    if (hours < 24) return remM > 0 ? `resets in ${hours}h ${remM}m` : `resets in ${hours}h`;
    const days = Math.floor(hours / 24);
    const remH = hours % 24;
    const dStr = new Date(ms).toLocaleDateString([], { weekday: 'short', month: 'short', day: '2-digit' });
    return `resets in ${days}d ${remH}h (${dStr})`;
  }
  function isFiveHourWin(w) {
    const low = String(w.label || '').trim().toLowerCase();
    return low === '5h' || (w.window_mins > 0 && w.window_mins <= 360 && !low.includes(' '));
  }
  function isWeeklyWin(w) {
    const low = String(w.label || '').trim().toLowerCase();
    return low === 'weekly' || low === '7d' || (w.window_mins >= 9000 && w.window_mins <= 11520 && !low.includes(' '));
  }
  function renderUsageWindowHTML(label, w, fallback, localBrief) {
    if (w) {
      const rejected = w.status === 'rejected';
      const rem = rejected ? 0 : Math.max(0, Math.min(100, 100 - (Number(w.used_percent) || 0)));
      const remInt = Math.round(rem);
      const cls = (rejected || rem <= 10) ? 'err' : (rem <= 35 ? 'warn' : 'ok');
      const rst = formatUsageReset(w.resets_at);
      let right = '';
      let barHtml = '';
      if (w.has_percent) {
        right = `<span class="usage-pct ${cls}">${rejected ? '0% left (LIMIT)' : `${remInt}% left`}</span>`;
        barHtml = `<div class="usage-bar"><div class="usage-bar-fill ${cls}" style="width:${remInt}%"></div></div>`;
      } else if (w.status) {
        const stCls = rejected ? 'err' : (w.status === 'allowed_warning' ? 'warn' : '');
        right = `<span class="usage-pct ${stCls}">${esc(w.status)}</span>`;
      }
      const footParts = [];
      if (rst) footParts.push(`<span>${esc(rst)}</span>`);
      if (localBrief) footParts.push(`<span>${esc(localBrief)}</span>`);
      const foot = footParts.length ? `<div class="usage-row-foot">${footParts.join('')}</div>` : '';
      return `<div class="usage-row"><div class="usage-row-top"><span class="usage-win-lbl">${esc(label)}</span>${right}</div>${barHtml}${foot}</div>`;
    }
    const parts = [];
    if (fallback) parts.push(fallback);
    if (localBrief) parts.push(localBrief);
    return `<div class="usage-row"><div class="usage-row-top"><span class="usage-win-lbl">${esc(label)}</span><span class="usage-meta">${esc(parts.join(' · ') || '—')}</span></div></div>`;
  }
  function formatCompactKPI(n) {
    if (!n || n <= 0) return '0';
    if (n >= 1e10) return Math.round(n / 1e9) + 'B';
    if (n >= 1e9) return (n / 1e9).toFixed(1) + 'B';
    if (n >= 1e8) return Math.round(n / 1e6) + 'M';
    if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M';
    if (n >= 1e3) return Math.round(n / 1e3) + 'k';
    return String(n);
  }
  function localDateKey(d) {
    const y = d.getFullYear();
    const m = String(d.getMonth() + 1).padStart(2, '0');
    const day = String(d.getDate()).padStart(2, '0');
    return `${y}-${m}-${day}`;
  }
  function formatDayLabel(isoDate, isToday) {
    const parts = String(isoDate || '').split('-').map(Number);
    if (parts.length !== 3) return isoDate || '';
    const dt = new Date(parts[0], parts[1] - 1, parts[2]);
    const short = dt.toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric' });
    return isToday ? `Today · ${short}` : short;
  }
  function aggregatePersonalUsage(raw, filter, directOnly) {
    const DAYS = 14;
    const today = new Date();
    today.setHours(0, 0, 0, 0);
    const days = [];
    const idxByDate = Object.create(null);
    for (let i = DAYS - 1; i >= 0; i--) {
      const dt = new Date(today);
      dt.setDate(today.getDate() - i);
      const date = localDateKey(dt);
      idxByDate[date] = days.length;
      days.push({
        date,
        total: 0, codex: 0, claude: 0, agy: 0,
        inTok: 0, outTok: 0, cacheTok: 0,
        sessions: 0, messages: 0, costUSD: 0,
      });
    }
    const byHarness = { codex: 0, claude: 0, agy: 0 };
    let allHarnessesTotal = 0;
    for (const u of raw) {
      const h = String(u.harness || '');
      if (h !== 'codex' && h !== 'claude' && h !== 'agy') continue;
      const list = Array.isArray(u.daily) ? u.daily : [];
      for (const d of list) {
        const idx = idxByDate[d.date];
        if (idx === undefined) continue;
        const inTok = Number(d.input_tokens) || 0;
        const outTok = Number(d.output_tokens) || 0;
        const cacheTok = Number(d.cache_tokens) || 0;
        const val = directOnly ? (inTok + outTok) : (inTok + outTok + cacheTok);
        byHarness[h] += val;
        allHarnessesTotal += val;
        if (filter && filter !== h) continue;
        const slot = days[idx];
        slot.total += val;
        slot[h] += val;
        slot.inTok += inTok;
        slot.outTok += outTok;
        slot.cacheTok += cacheTok;
        slot.sessions += Number(d.sessions) || 0;
        slot.messages += Number(d.messages) || 0;
        slot.costUSD += Number(d.cost_usd) || 0;
      }
    }
    let sum14 = 0, sum7 = 0, maxDay = 0, peakDate = '', totalIn = 0, totalOut = 0, totalCache = 0, totalCost = 0;
    for (let i = 0; i < days.length; i++) {
      const d = days[i];
      sum14 += d.total;
      totalIn += d.inTok;
      totalOut += d.outTok;
      totalCache += d.cacheTok;
      totalCost += d.costUSD;
      if (i >= days.length - 7) sum7 += d.total;
      if (d.total > maxDay) { maxDay = d.total; peakDate = d.date; }
    }
    let streak = 0;
    let end = days.length - 1;
    if (end > 0 && days[end].total === 0 && days[end - 1].total > 0) end--;
    for (let i = end; i >= 0 && days[i].total > 0; i--) streak++;
    return {
      days,
      today: days[days.length - 1]?.total || 0,
      todayDate: days[days.length - 1]?.date || '',
      sum7, sum14,
      avg14: Math.round(sum14 / DAYS),
      maxDay, peakDate, streak,
      totalIn, totalOut, totalCache, totalCost,
      byHarness, allHarnessesTotal,
    };
  }
  function renderPersonalTokenUsageHTML(raw) {
    const filter = state.usageChartFilter || '';
    const directOnly = !!state.usageChartDirect;
    const st = aggregatePersonalUsage(raw, filter, directOnly);
    const hasAny = st.allHarnessesTotal > 0;
    if (!hasAny) {
      return '';
    }
    let selDate = state.usageChartDay;
    if (!selDate || !st.days.some(d => d.date === selDate)) {
      selDate = st.todayDate;
    }
    const selDay = st.days.find(d => d.date === selDate) || st.days[st.days.length - 1];
    const isSelToday = selDay && selDay.date === st.todayDate;
    const explicitSelect = !!(state.usageChartDay && state.usageChartDay !== st.todayDate);

    const pills = [
      { id: '', label: 'All' },
      { id: 'codex', label: 'codex' },
      { id: 'claude', label: 'claude' },
      { id: 'agy', label: 'agy' },
    ].map(p => {
      const dot = p.id ? `<span class="dot ${p.id}"></span>` : '';
      const active = filter === p.id ? ' active' : '';
      return `<button class="usage-pill${active}" type="button" data-usage-filter="${p.id}">${dot}${esc(p.label)}</button>`;
    }).join('');

    const barsHtml = st.days.map(d => {
      const isToday = d.date === st.todayDate;
      const isSel = d.date === selDay.date;
      const pct = st.maxDay > 0 && d.total > 0 ? Math.max(4, Math.round((d.total / st.maxDay) * 100)) : 0;
      const cls = ['usage-bar-col'];
      if (isToday) cls.push('today');
      if (isSel) cls.push('selected');
      else if (explicitSelect) cls.push('dimmed');
      let stack = '<div class="usage-bar-stack empty"></div>';
      if (pct > 0) {
        const segs = ['codex', 'claude', 'agy'].filter(h => d[h] > 0).map(h => {
          const share = (d[h] / d.total) * 100;
          return `<div class="usage-bar-seg ${h}" style="height:${share.toFixed(2)}%"></div>`;
        }).join('');
        stack = `<div class="usage-bar-stack" style="height:${pct}%">${segs}</div>`;
      }
      const aria = `${d.date}: ${formatCompactTokens(d.total)} tokens`;
      return `<button class="${cls.join(' ')}" type="button" data-usage-day="${esc(d.date)}" aria-label="${esc(aria)}" aria-pressed="${isSel ? 'true' : 'false'}">${stack}</button>`;
    }).join('');

    const firstD = st.days[0]?.date.slice(5) || '';
    const midD = st.days[Math.floor(st.days.length / 2)]?.date.slice(5) || '';

    const detailParts = [];
    for (const h of ['codex', 'claude', 'agy']) {
      if (selDay[h] > 0 && (!filter || filter === h)) {
        detailParts.push(`<span><strong class="usage-harness ${h}" style="font-size:11px">${h}</strong> ${formatCompactTokens(selDay[h])}</span>`);
      }
    }
    let mixHtml = '';
    if (selDay.total > 0) {
      const mixParts = [`in ${formatCompactTokens(selDay.inTok)}`, `out ${formatCompactTokens(selDay.outTok)}`];
      if (!directOnly && selDay.cacheTok > 0) mixParts.push(`cache ${formatCompactTokens(selDay.cacheTok)}`);
      if (selDay.sessions > 0) mixParts.push(`${selDay.sessions} sess`);
      if (selDay.costUSD >= 0.01 && (!filter || filter === 'claude')) mixParts.push(`$${selDay.costUSD.toFixed(2)}`);
      mixHtml = mixParts.map(p => `<span>${esc(p)}</span>`).join('');
    } else {
      mixHtml = `<span>${esc(filter ? `No ${filter} token activity recorded` : 'No local token activity recorded')}</span>`;
    }

    const shareSegs = ['codex', 'claude', 'agy'].filter(h => st.byHarness[h] > 0).map(h => {
      const w = (st.byHarness[h] / st.allHarnessesTotal) * 100;
      return `<div class="usage-share-seg ${h}" style="width:${w.toFixed(2)}%"></div>`;
    }).join('');
    const legendItems = ['codex', 'claude', 'agy'].filter(h => st.byHarness[h] > 0).map(h => {
      const pct = Math.round((st.byHarness[h] / st.allHarnessesTotal) * 100);
      return `<span class="usage-legend-item"><span class="usage-legend-dot ${h}"></span>${h} ${formatCompactTokens(st.byHarness[h])} (${pct}%)</span>`;
    }).join('');

    const peakShort = st.peakDate ? st.peakDate.slice(5) : '';
    const axisLeft = st.maxDay > 0 ? `peak ${formatCompactTokens(st.maxDay)} (${peakShort})` : '';
    const axisRight = st.streak > 1 ? `${st.streak}d streak` : '';

    return `<div class="usage-card usage-personal-card">` +
      `<div class="usage-personal-head">` +
        `<span class="usage-personal-title">Personal tokens <span class="usage-meta">14d</span></span>` +
        `<div class="usage-mode-seg" role="group" aria-label="Token scope">` +
          `<button class="usage-mode-btn${!directOnly ? ' active' : ''}" type="button" data-usage-direct="0">All</button>` +
          `<button class="usage-mode-btn${directOnly ? ' active' : ''}" type="button" data-usage-direct="1">In+Out</button>` +
        `</div>` +
      `</div>` +
      `<div class="usage-filter-pills">${pills}</div>` +
      `<div class="usage-kpi-grid">` +
        `<div class="usage-kpi"><span class="usage-kpi-lbl">Today</span><span class="usage-kpi-val">${esc(formatCompactKPI(st.today))}</span></div>` +
        `<div class="usage-kpi"><span class="usage-kpi-lbl">7d</span><span class="usage-kpi-val">${esc(formatCompactKPI(st.sum7))}</span></div>` +
        `<div class="usage-kpi"><span class="usage-kpi-lbl">14d</span><span class="usage-kpi-val">${esc(formatCompactKPI(st.sum14))}</span></div>` +
        `<div class="usage-kpi"><span class="usage-kpi-lbl">Avg/d</span><span class="usage-kpi-val">${esc(formatCompactKPI(st.avg14))}</span></div>` +
      `</div>` +
      `<div class="usage-chart-wrap">` +
        `<div class="usage-chart-axis-top"><span>${esc(axisLeft)}</span><span>${esc(axisRight)}</span></div>` +
        `<div class="usage-chart-bars">${barsHtml}</div>` +
        `<div class="usage-chart-dates"><span>${esc(firstD)}</span><span>${esc(midD)}</span><span style="color:var(--bright);font-weight:600">Today</span></div>` +
      `</div>` +
      `<div class="usage-day-detail">` +
        `<div class="usage-day-detail-top">` +
          `<span class="usage-day-detail-date">${esc(formatDayLabel(selDay.date, isSelToday))}</span>` +
          `<span class="usage-day-detail-tot">${esc(formatCompactTokens(selDay.total))} tok</span>` +
        `</div>` +
        (detailParts.length ? `<div class="usage-day-detail-sub">${detailParts.join('')}</div>` : '') +
        `<div class="usage-day-detail-mix">${mixHtml}</div>` +
      `</div>` +
      `<div class="usage-share-bar">${shareSegs}</div>` +
      `<div class="usage-legend">${legendItems}</div>` +
    `</div>`;
  }
  function renderUsageSheet() {
    const sub = $('usageSub');
    const list = $('usageList');
    if (!sub || !list) return;
    if (state.usageLoading) {
      sub.textContent = 'Refreshing usage & limits…';
    } else if (state.usageUpdatedAt) {
      sub.textContent = 'Remaining quota & personal token stats · updated ' + relTime(new Date(state.usageUpdatedAt).toISOString());
    } else {
      sub.textContent = 'Remaining quota & personal token stats';
    }
    const raw = Array.isArray(state.usage) ? state.usage.slice() : [];
    if (raw.length === 0) {
      list.innerHTML = `<div class="usage-card"><div class="usage-meta">${state.usageLoading ? 'Loading usage from host…' : 'No usage data yet. Tap ↻ to refresh.'}</div></div>`;
      return;
    }
    const activeH = state.task && state.task.harness;
    if (activeH) {
      raw.sort((a, b) => (a.harness === activeH ? -1 : (b.harness === activeH ? 1 : 0)));
    }
    const harnessCards = raw.map(u => {
      const h = String(u.harness || '');
      const wins = Array.isArray(u.windows) ? u.windows : [];
      let win5h = null, winWeekly = null;
      const extras = [];
      for (const w of wins) {
        if (!win5h && isFiveHourWin(w)) win5h = w;
        else if (!winWeekly && isWeeklyWin(w)) winWeekly = w;
        else extras.push(w);
      }
      const meta = [];
      if (u.plan) meta.push(u.plan);
      if (u.reset_credits > 0) meta.push(`${u.reset_credits} ${u.reset_credits === 1 ? 'reset credit' : 'reset credits'}`);
      if (u.extra_credits) meta.push('credits: ' + u.extra_credits);
      if (wins.length === 0) {
        if (u.note) meta.push(u.note);
        else if (h === 'agy') meta.push('5h/weekly % in native agy /usage');
        else if (h === 'claude') meta.push('5h/weekly % updates on turns');
      }
      let fb5h = '—';
      if (h === 'codex' && winWeekly && !win5h) {
        fb5h = u.plan ? `no 5h cap on ${u.plan}` : 'no 5h cap';
      }
      const rows = [
        renderUsageWindowHTML('5h', win5h, fb5h, formatLocalBucket(u.local_5h)),
        renderUsageWindowHTML('Weekly', winWeekly, '—', formatLocalBucket(u.local_7d)),
        ...extras.map(ew => renderUsageWindowHTML(ew.label || 'Limit', ew, '', '')),
      ].join('');
      return `<div class="usage-card"><div class="usage-card-head"><span class="usage-harness ${esc(h)}">${esc(h)}</span>${meta.length ? `<span class="usage-meta">${esc(meta.join(' · '))}</span>` : ''}</div>${rows}</div>`;
    }).join('');
    const personalCard = renderPersonalTokenUsageHTML(raw);
    list.innerHTML = harnessCards + personalCard;
    list.querySelectorAll('[data-usage-filter]').forEach(btn => {
      btn.onclick = () => {
        state.usageChartFilter = btn.dataset.usageFilter || '';
        renderUsageSheet();
      };
    });
    list.querySelectorAll('[data-usage-direct]').forEach(btn => {
      btn.onclick = () => {
        state.usageChartDirect = btn.dataset.usageDirect === '1';
        renderUsageSheet();
      };
    });
    list.querySelectorAll('[data-usage-day]').forEach(btn => {
      btn.onclick = () => {
        const d = btn.dataset.usageDay || '';
        state.usageChartDay = (state.usageChartDay === d) ? '' : d;
        renderUsageSheet();
      };
    });
  }
  function openUsageSheet(forceRefresh) {
    if (!elUsage) return;
    showTool(elUsage);
    if (state.connected && state.hostOnline) {
      state.usageLoading = true;
      sendWS({ type: 'get_usage', req_id: nextReqId(), refresh: !!forceRefresh });
    }
    renderUsageSheet();
  }

  function openHelpSheet() {
    closeOverlays();
    const listEl = $('helpCmdList');
    if (listEl && !listEl.dataset.built) {
      listEl.dataset.built = '1';
      const cmds = isWorkMode() ? MOBILE_COMMANDS.filter(c => !WORK_HIDDEN_COMMANDS.has(c.name)) : MOBILE_COMMANDS;
      listEl.innerHTML = cmds.map(c =>
        `<button class="help-cmd-row" type="button" data-hcmd="${esc(c.name)}">` +
          `<span class="slash-name">/${esc(c.name)}</span>` +
          (c.args ? `<span class="slash-args">${esc(c.args)}</span>` : '') +
          `<span class="slash-desc">${esc(c.desc)}</span>` +
        `</button>`
      ).join('');
      listEl.querySelectorAll('.help-cmd-row').forEach(btn => {
        btn.onclick = () => {
          closeOverlays();
          pickSlashCommand(btn.dataset.hcmd || '');
        };
      });
    }
    elHelp.classList.add('open');
    elBackdrop.classList.add('open');
  }

  // --- Ctrl+/ Centered Quick Session Switcher ---
  const qsState = {
    results: [],
    selectedIdx: 0,
    usedFallback: false,
    prevFocus: null,
  };

  function qsScoreText(primary, secondary, needle) {
    if (!needle) return 0;
    const p = String(primary || '').trim().toLowerCase();
    const clean = p.replace(/^[^a-z0-9]+/i, '') || p;
    if (p === needle || clean === needle) return 0;
    if (p.startsWith(needle) || clean.startsWith(needle)) return 1;
    const words = clean.split(/[^a-z0-9]+/).filter(Boolean);
    if (words.some(w => w.startsWith(needle))) return 2;
    if (p.includes(needle)) return 3;
    if (secondary && String(secondary).toLowerCase().includes(needle)) return 4;
    if (needle.length >= 2 && fuzzySubsequenceMatch(clean, needle)) return 5;
    return -1;
  }

  function qsFolderInfo(s) {
    const root = sessionProjectRoot(s);
    if (isWorkMode() && workDefaultProject() && root === workDefaultProject()) {
      return { label: 'Quick session', compact: compactFolderPath(root) };
    }
    return {
      label: folderBaseLabel(root),
      compact: compactFolderPath(root),
    };
  }

  function filterQuickSwitchSessions(sessions, rawQuery) {
    const tokens = String(rawQuery || '').trim().toLowerCase().split(/\s+/).filter(Boolean);
    const list = Array.isArray(sessions) ? sessions : [];

    if (!tokens.length) {
      const recent = list
        .filter(s => {
          const isSub = !!(s.hq_root && s.hq_root !== s.task_id);
          if (!isSub) return true;
          return isYourTurnSession(s) || (s.machine === tunnelId && s.task_id === state.selectedTaskId);
        })
        .sort(compareSessionRecency)
        .slice(0, 10);
      return { results: recent, usedFallback: false };
    }

    const sortScored = arr => {
      arr.sort((a, b) => {
        if (a.primary !== b.primary) return a.primary - b.primary;
        if (a.second !== b.second) return a.second - b.second;
        return compareSessionRecency(a.s, b.s);
      });
      return arr.map(x => x.s);
    };

    if (tokens.length === 1) {
      const tok = tokens[0];
      const matches = [];
      for (const s of list) {
        const f = qsFolderInfo(s);
        const fs = qsScoreText(f.label, f.compact, tok);
        const ts = qsScoreText(s.name || '', '', tok);
        let best = -1;
        if (fs >= 0 && (best < 0 || fs < best)) best = fs;
        if (ts >= 0 && (best < 0 || ts < best)) best = ts;
        if (best < 0) {
          if (String(s.harness || '').toLowerCase().includes(tok) ||
              String(s.machineName || '').toLowerCase().includes(tok)) {
            best = 6;
          }
        }
        if (best >= 0) matches.push({ s, primary: best, second: 0 });
      }
      return { results: sortScored(matches), usedFallback: false };
    }

    // 2+ tokens: first token searches folder, remaining tokens search session name.
    const folderTok = tokens[0];
    const nameToks = tokens.slice(1);
    const primaryMatches = [];
    for (const s of list) {
      const f = qsFolderInfo(s);
      const fs = qsScoreText(f.label, f.compact, folderTok);
      if (fs < 0) continue;
      let nameSum = 0;
      let ok = true;
      for (const nt of nameToks) {
        let ns = qsScoreText(s.name || '', '', nt);
        if (ns < 0) {
          if (String(s.harness || '').toLowerCase().startsWith(nt) ||
              String(s.machineName || '').toLowerCase().startsWith(nt)) {
            ns = 4;
          } else {
            ok = false;
            break;
          }
        }
        nameSum += ns;
      }
      if (ok) primaryMatches.push({ s, primary: fs, second: nameSum });
    }
    if (primaryMatches.length > 0) {
      return { results: sortScored(primaryMatches), usedFallback: false };
    }

    // Smart fallback: match all tokens against folder, session name, harness, or host.
    const fallbackMatches = [];
    for (const s of list) {
      const f = qsFolderInfo(s);
      let total = 0;
      let ok = true;
      for (const tok of tokens) {
        let best = qsScoreText(s.name || '', '', tok);
        const fs = qsScoreText(f.label, f.compact, tok);
        if (fs >= 0 && (best < 0 || fs < best)) best = fs;
        if (best < 0 && (String(s.harness || '').toLowerCase().includes(tok) ||
            String(s.machineName || '').toLowerCase().includes(tok))) {
          best = 6;
        }
        if (best < 0) { ok = false; break; }
        total += best;
      }
      if (ok) fallbackMatches.push({ s, primary: total, second: 0 });
    }
    return { results: sortScored(fallbackMatches), usedFallback: fallbackMatches.length > 0 };
  }

  function renderQuickSwitch() {
    const dlg = $('quickSwitchDialog');
    const inp = $('qsInput');
    const listEl = $('qsList');
    const metaEl = $('qsMeta');
    if (!dlg || !inp || !listEl) return;

    const rawQ = inp.value || '';
    const trimmed = rawQ.trim();
    const { results, usedFallback } = filterQuickSwitchSessions(workspaceSessions(''), rawQ);
    qsState.results = results;
    qsState.usedFallback = usedFallback;
    if (qsState.selectedIdx >= results.length) qsState.selectedIdx = Math.max(0, results.length - 1);
    if (qsState.selectedIdx < 0) qsState.selectedIdx = 0;

    if (metaEl) {
      if (!trimmed) {
        metaEl.textContent = results.length ? `recent ${results.length}` : '';
      } else {
        const countStr = results.length === 1 ? '1 match' : `${results.length} matches`;
        const multi = trimmed.split(/\s+/).length >= 2;
        metaEl.textContent = (multi && !usedFallback && results.length) ? `folder → session · ${countStr}` : countStr;
      }
    }

    if (!results.length) {
      listEl.innerHTML = `<div class="qs-empty">${trimmed ? 'No matching sessions' : 'No recent sessions yet'}</div>`;
      return;
    }

    const multiHost = availableHosts().length > 1;
    listEl.innerHTML = results.map((s, idx) => {
      const f = qsFolderInfo(s);
      const isCurrent = s.task_id && s.task_id === state.selectedTaskId && (!s.machine || s.machine === tunnelId);
      let dotCls = '';
      if (isYourTurnSession(s)) dotCls = 'attn';
      else if (isWorkingSession(s)) dotCls = 'working';
      else if (s.unread) dotCls = 'unread';
      else if (isCurrent) dotCls = 'current';
      const title = (s.name || '').trim() || '(untitled)';
      const age = s.updated_at ? relTime(s.updated_at) : '';
      const hTag = isWorkMode() ? '' : (s.harness || '');
      const hostTag = (multiHost && s.machineName && s.machine !== tunnelId) ? `@${s.machineName}` : '';
      return `<button type="button" class="qs-item" role="option" data-qs-idx="${idx}" aria-selected="${idx === qsState.selectedIdx}">` +
        `<span class="qs-dot ${dotCls}" aria-hidden="true"></span>` +
        `<span class="qs-folder">${esc(f.label)}</span>` +
        `<span class="qs-title">${esc(title)}</span>` +
        `<span class="qs-right">` +
          (hostTag ? `<span class="qs-harness">${esc(hostTag)}</span>` : '') +
          (hTag ? `<span class="qs-harness">${esc(hTag)}</span>` : '') +
          (age ? `<span>${esc(age)}</span>` : '') +
        `</span>` +
      `</button>`;
    }).join('');

    listEl.querySelectorAll('.qs-item').forEach(btn => {
      btn.onclick = () => {
        const idx = Number(btn.dataset.qsIdx);
        const chosen = qsState.results[idx];
        closeQuickSwitch(false);
        if (chosen) openSessionEntry(chosen);
      };
    });
    const activeRow = listEl.querySelector('.qs-item[aria-selected="true"]');
    activeRow?.scrollIntoView({ block: 'nearest' });
  }

  function updateQuickSwitchSelection(nextIdx) {
    if (!qsState.results.length) return;
    const len = qsState.results.length;
    qsState.selectedIdx = ((nextIdx % len) + len) % len;
    const listEl = $('qsList');
    if (!listEl) return;
    listEl.querySelectorAll('.qs-item').forEach((btn, i) => {
      const sel = i === qsState.selectedIdx;
      btn.setAttribute('aria-selected', String(sel));
      if (sel) btn.scrollIntoView({ block: 'nearest' });
    });
  }

  function openQuickSwitch() {
    const dlg = $('quickSwitchDialog');
    const inp = $('qsInput');
    if (!dlg || !inp) return;
    qsState.prevFocus = document.activeElement;
    qsState.selectedIdx = 0;
    inp.value = '';
    inp.placeholder = isWorkMode() ? 'project session  (e.g. finance q4)' : 'folder session  (e.g. micro agent)';
    renderQuickSwitch();
    if (!dlg.open) dlg.showModal();
    inp.focus();
  }

  function closeQuickSwitch(restoreFocus = true) {
    const dlg = $('quickSwitchDialog');
    if (dlg?.open) dlg.close();
    if (restoreFocus && qsState.prevFocus && typeof qsState.prevFocus.focus === 'function' && qsState.prevFocus.isConnected) {
      qsState.prevFocus.focus();
    }
    qsState.prevFocus = null;
  }

  (function bindQuickSwitch() {
    const dlg = $('quickSwitchDialog');
    const inp = $('qsInput');
    if (!dlg || !inp) return;

    dlg.addEventListener('click', ev => {
      if (ev.target === dlg) closeQuickSwitch(true);
    });
    dlg.addEventListener('cancel', ev => {
      ev.preventDefault();
      closeQuickSwitch(true);
    });
    inp.addEventListener('input', () => {
      qsState.selectedIdx = 0;
      renderQuickSwitch();
    });
    inp.addEventListener('keydown', ev => {
      if (ev.key === 'ArrowDown' || (ev.ctrlKey && ev.key.toLowerCase() === 'n')) {
        ev.preventDefault();
        updateQuickSwitchSelection(qsState.selectedIdx + 1);
      } else if (ev.key === 'ArrowUp' || (ev.ctrlKey && ev.key.toLowerCase() === 'p')) {
        ev.preventDefault();
        updateQuickSwitchSelection(qsState.selectedIdx - 1);
      } else if (ev.key === 'Enter') {
        ev.preventDefault();
        const chosen = qsState.results[qsState.selectedIdx];
        if (chosen) {
          closeQuickSwitch(false);
          openSessionEntry(chosen);
        }
      } else if (ev.key === 'Escape') {
        ev.preventDefault();
        closeQuickSwitch(true);
      }
    });
    document.addEventListener('keydown', ev => {
      if (ev.isComposing) return;
      if (ev.ctrlKey && !ev.metaKey && !ev.altKey && (ev.key === '/' || (ev.code === 'Slash' && !ev.shiftKey))) {
        ev.preventDefault();
        ev.stopPropagation();
        if (dlg.open) closeQuickSwitch(true);
        else openQuickSwitch();
      }
    }, true);
  })();

