function startRemote(gateway, distributed) {
  const HOSTS_STORAGE_KEY = storagePrefix + 'dxh_remote_hosts_v1';
  const ACTIVE_STORAGE_KEY = storagePrefix + 'dxh_remote_active_v1';
  const STICKY_STORAGE_KEY = storagePrefix + 'dxh_sticky_prompt_v1';
  const VIEW_STORAGE_KEY = storagePrefix + 'dxh_remote_view_v1';

  function readViewState() {
    try {
      const raw = localStorage.getItem(VIEW_STORAGE_KEY);
      const obj = raw ? JSON.parse(raw) : null;
      if (obj && typeof obj === 'object') {
        return {
          hosts: (obj.hosts && typeof obj.hosts === 'object') ? obj.hosts : {},
          workspace: (obj.workspace && typeof obj.workspace === 'object') ? obj.workspace : {},
        };
      }
    } catch (_) {}
    return { hosts: {}, workspace: {} };
  }

  function writeViewState(v) {
    try {
      const entries = Object.entries(v.hosts || {}).slice(-16);
      localStorage.setItem(VIEW_STORAGE_KEY, JSON.stringify({
        hosts: Object.fromEntries(entries),
        workspace: v.workspace || {},
      }));
    } catch (_) {}
  }

  function loadHostView(tid) {
    if (!tid) return { taskId: '', folder: '' };
    const h = readViewState().hosts[tid];
    return {
      taskId: (h && typeof h.taskId === 'string') ? h.taskId : '',
      folder: (h && typeof h.folder === 'string') ? h.folder : '',
    };
  }

  function saveCurrentViewState() {
    if (gateway) return;
    const v = readViewState();
    if (tunnelId) {
      const prev = v.hosts[tunnelId] || {};
      v.hosts[tunnelId] = {
        taskId: state.selectedTaskId || '',
        folder: workspaceKey ? (prev.folder || '') : (state.selectedFolder || ''),
      };
    }
    if (workspaceKey) {
      v.workspace = {
        machineFilter: machineFilter || '',
        folder: state.selectedFolder || '',
      };
    }
    writeViewState(v);
  }

  function clearHostView(tid) {
    if (!tid) return;
    const v = readViewState();
    if (v.hosts && tid in v.hosts) {
      delete v.hosts[tid];
      writeViewState(v);
    }
  }

  function clearWorkspaceView() {
    const v = readViewState();
    v.workspace = {};
    writeViewState(v);
  }

  // A static install has no default relay. Only a full QR/link can select
  // one, and the saved credential must travel with that exact HTTPS origin.
  const defaultRelay = hosted ? '' : location.origin;
  let relayOrigin = defaultRelay;
  let workspaceRelay = defaultRelay;
  if (hosted && location.hash) history.replaceState(null, '', appBase);

  function validRelay(origin) {
    try {
      const u = new URL(origin);
      return u.protocol === 'https:' && u.origin === origin && origin !== location.origin;
    } catch (_) { return false; }
  }

  // Workspace entries never enter the manually paired list. Persist only the
  // pairing key and machine labels, not session previews or per-machine secrets.
  const workspaceStorage = storagePrefix + 'dxh_workspace_v1';
  const machines = new Map();
  const savedCatalog = new Map();
  let workspaceKey = '';
  let machineFilter = '';
  let drawerHostLevel = true;
  let directoryRequest = null;
  let directoryTag = '';
  let directoryError = '';
  let preferredMachine = '';
  let workspaceTarget = null;
  let workspaceCheckedAt = 0;
  let revealWorkspace = false;

  function readWorkspace() {
    try {
      const saved = JSON.parse(localStorage.getItem(workspaceStorage));
      if (saved && /^[\w-]{43}$/.test(saved.key) && (!hosted || validRelay(saved.relay))) return saved;
    } catch (_) {}
    return null;
  }

  function saveWorkspace() {
    if (!workspaceKey) return;
    try {
      const labels = Array.from(machines.values(), h => [h.tunnelId, h.hostName]);
      const value = JSON.stringify({ key: workspaceKey, relay: hosted ? workspaceRelay : undefined, preferredMachine, labels });
      if (localStorage.getItem(workspaceStorage) !== value) localStorage.setItem(workspaceStorage, value);
    } catch (_) { showToast('Workspace could not be saved on this device'); }
  }

  function workspaceStatus(h) {
    if (state.netOffline) return 'unknown';
    if (h.tunnelId === tunnelId && state.connected) return state.hostOnline ? 'online' : 'offline';
    if (directoryError) return 'unknown';
    return h.status;
  }

  function machineName(h) {
    return h.displayName || formatHostName(h.hostName, h.tunnelId);
  }

  function labelMachines() {
    const names = new Map();
    for (const h of machines.values()) {
      const name = formatHostName(h.hostName, h.tunnelId);
      names.set(name, (names.get(name) || 0) + 1);
    }
    for (const h of machines.values()) {
      const name = formatHostName(h.hostName, h.tunnelId);
      h.displayName = names.get(name) > 1 ? name + ' · ' + h.tunnelId.slice(-5) : name;
    }
  }

  async function activateWorkspace(key, origin = defaultRelay) {
    history.replaceState(null, '', location.pathname);
    if (!hasWebCrypto()) { showToast('Open the HTTPS relay to pair a workspace'); return; }
    if (workspaceKey && (workspaceKey !== key || workspaceRelay !== origin) && !confirm('Replace the current workspace on this phone?')) return;
    closeOverlays();
    await refreshDirectory(key, origin);
  }

  async function decodeMachine(key, packet) {
    const snap = await decryptE2EEnvelope(key, packet);
    if (!snap.secret || snap.tunnel_id !== packet.tunnel_id || !/^[\w-]{6,64}$/.test(packet.tunnel_id)
        || typeof snap.name !== 'string' || (snap.sessions && !Array.isArray(snap.sessions))) {
      throw new Error('Bad host');
    }
    return {
      tunnelId: packet.tunnel_id, hostName: snap.name, secret: snap.secret,
      status: packet.online ? 'online' : 'offline', sessions: snap.sessions || [],
      sessionCount: snap.session_count || 0, offlineSince: packet.offline_since,
    };
  }

  function applyDirectory(entries, key, pairing, origin) {
    // Don't drop an existing workspace or interrupt its socket until the new
    // pairing has authenticated and its directory has been decrypted.
    if (key !== workspaceKey || origin !== workspaceRelay) {
      if (machines.has(tunnelId)) switchConnection('', '');
      for (const id of machines.keys()) forgetDrafts(id);
      machines.clear();
      preferredMachine = machineFilter = '';
      drawerHostLevel = true;
      workspaceTarget = null;
      workspaceKey = key;
      workspaceRelay = origin;
    }
    for (const h of machines.values()) {
      h.status = 'offline';
      h.offlineSince ||= new Date().toISOString();
    }
    const savedOverrides = new Map(loadSavedHosts().map(s => [s.tunnelId, s]));
    entries.sort((a,b) => a.hostName.localeCompare(b.hostName) || a.tunnelId.localeCompare(b.tunnelId));
    for (const h of entries) {
      const saved = savedOverrides.get(h.tunnelId);
      if (saved && (!hosted || saved.relay !== origin || saved.secret !== h.secret)) {
        // An explicitly scanned single-host QR on a newer relay/secret takes precedence over a stale workspace entry.
        machines.delete(h.tunnelId);
        continue;
      }
      h.relay = origin;
      const previous = machines.get(h.tunnelId);
      h.directUrl = previous?.secret === h.secret ? previous.directUrl : '';
      machines.set(h.tunnelId, h);
    }
    labelMachines();
    const pick = entries.find(h => h.tunnelId === preferredMachine && h.status === 'online')
      || entries.find(h => h.status === 'online');
    if (pairing) {
      drawerHostLevel = true;
      machineFilter = '';
      state.selectedFolder = '';
      clearWorkspaceView();
      $('sessFilter').value = '';
      revealWorkspace = true;
    }
    if ((!tunnelId || revealWorkspace) && pick) {
      if (pick.tunnelId !== tunnelId || pick.secret !== secret || relayOrigin !== origin || !state.connected) switchConnection(pick.tunnelId, pick.secret);
      if (revealWorkspace && !elDrawer.classList.contains('open')) openDrawer();
      revealWorkspace = false;
    }
    if (pairing && !pick) {
      openDrawer();
      showToast('Workspace paired. Waiting for an online host.');
    }
    saveWorkspace();
  }

  async function refreshDirectory(invite = '', origin = workspaceRelay) {
    const key = invite || workspaceKey;
    if (!key || !origin || (!invite && (directoryRequest || document.hidden))) return;
    directoryRequest?.abort();
    const controller = new AbortController();
    directoryRequest = controller;
    const timeout = setTimeout(() => controller.abort(), 6000);
    const checking = invite && setTimeout(() => showToast('Checking workspace…'), 500);
    try {
      const headers = { Authorization: 'Bearer ' + deriveRelayAuthToken(key) };
      if (directoryTag && !invite) headers['If-None-Match'] = directoryTag;
      const res = await fetch(origin + '/api/workspace', {
        credentials: 'omit', referrerPolicy: 'no-referrer', headers, cache: 'no-store', redirect: 'error', signal: controller.signal,
      });
      if (controller !== directoryRequest) return;
      if (res.status === 401) {
        if (invite) showToast('Invalid workspace link. Scan a new QR code.');
        else directoryError = 'Workspace access expired. Scan a new QR code.';
        return;
      }
      if (invite || res.status !== 304) {
        if (!res.ok) throw new Error('Directory unavailable');
        const packets = await res.json();
        const entries = await Promise.all(packets.map(p => decodeMachine(key, p)));
        if (controller !== directoryRequest) return;
        directoryError = '';
        directoryTag = res.headers.get('etag') || '';
        applyDirectory(entries, key, !!invite, origin);
      }
      directoryError = '';
      workspaceCheckedAt = Date.now();
      // Rotation may close the old socket after its replacement credential
      // arrived, so also try this on an unchanged directory (304).
      const active = machines.get(tunnelId);
      if (active?.status === 'online' && active.secret !== secret && !state.connected) {
        switchConnection(active.tunnelId, active.secret);
      }
    } catch (_) {
      if (controller !== directoryRequest) return;
      if (invite) showToast('Could not pair this workspace. Check the link and try again.');
      else directoryError = 'Cannot reach the relay. Retrying…';
    } finally {
      clearTimeout(timeout);
      clearTimeout(checking);
      if (controller === directoryRequest) {
        if (invite && elToast.textContent === 'Checking workspace…') elToast.classList.remove('show');
        directoryRequest = null;
        if (!tunnelId) {
          setBanner(directoryError, !!directoryError, true);
          renderTimeline();
        }
        updateHostUI();
        if (elDrawer.classList.contains('open')) renderSessions();
        renderHeader();
      }
    }
  }

  function machineSessions(h) {
    if (workspaceStatus(h) !== 'online') return [];
    return h.tunnelId === tunnelId && state.connected && state.hostOnline ? state.sessions : (h.sessions || []);
  }

  // Keep Running sessions steady by name while streaming; order Needs you and Recent by time.
  function compareSessionNames(a, b) {
    const left = (a.name || 'Untitled session').trim().toLowerCase();
    const right = (b.name || 'Untitled session').trim().toLowerCase();
    if (left !== right) return left < right ? -1 : 1;
    const ka = sessionItemKey(a), kb = sessionItemKey(b);
    return ka < kb ? -1 : ka > kb ? 1 : 0;
  }

  function compareSessionRecency(a, b) {
    const ta = tsMs(a.updated_at);
    const tb = tsMs(b.updated_at);
    if (ta !== tb) return tb - ta;
    return compareSessionNames(a, b);
  }

  function workspaceSessions(filter = '') {
    const rows = [];
    for (const h of availableHosts()) {
      if (filter && h.tunnelId !== filter) continue;
      const isWorkspace = machines.has(h.tunnelId);
      const status = isWorkspace ? workspaceStatus(h) : getHostEffectiveStatus(h).status;
      if (status === 'revoked' || (isWorkspace && status !== 'online')) continue;
      const current = h.tunnelId === tunnelId && state.connected && state.hostOnline;
      const sessions = current ? state.sessions :
        isWorkspace ? (h.sessions || []) : (savedCatalog.get(hostCatalogKey(h))?.sessions || []);
      for (const row of sessions) {
        rows.push({ ...row, machine: h.tunnelId, machineName: machineName(h), hostOffline: !current && status !== 'online' });
      }
    }
    return rows;
  }

  function renderMachines() {
    const bar = $('machineFilters');
    const allHosts = availableHosts();
    const multi = allHosts.length > 1;
    const selected = allHosts.find(h => h.tunnelId === machineFilter);
    if (machineFilter && !selected && allHosts.length) {
      machineFilter = '';
      drawerHostLevel = true;
      state.selectedFolder = '';
    }
    const choosing = multi && drawerHostLevel;
    bar.hidden = !choosing;
    elDrawer.classList.toggle('choosing-host', choosing);
    $('switchHostLabel').textContent = choosing ? 'Manage hosts' : 'Hosts'; // that page is titled Hosts already
    elDrawer.classList.toggle('catalog-host-sessions', multi && !choosing);
    // One host's sessions: its folder tabs, as with a single host; the foot keeps only New
    // session (the rest act on the connected host, not the one browsed).
    elDrawer.classList.toggle('one-host', multi && !!machineFilter && !choosing);
    $('btnBrowseCatalogHosts').hidden = !multi || choosing;
    const workHere = isWorkMode() && !choosing && (!machineFilter || machineFilter === tunnelId);
    const searching = !!($('sessFilter')?.value || '').trim();
    $('sessFilter').placeholder = workHere ? 'Search projects & sessions' : (selected ? 'Search sessions' : 'Search all sessions');
    $('catalogScope').hidden = !multi;
    $('catalogScope').textContent = choosing ? 'Hosts' : selected ? machineName(selected) : 'All hosts';
    $('catalogDrawerTitle').textContent = multi ? 'dxh' : (workHere ? (state.workMode.title || 'DXH Work') : 'Sessions');
    if ($('workQuickWrap')) $('workQuickWrap').hidden = !workHere || searching;
    if ($('workProjectsBar')) $('workProjectsBar').hidden = !workHere || searching;
    if ((!workHere || searching) && $('workNewProjForm')) $('workNewProjForm').hidden = true;
    $('drawerHostCard').classList.toggle('pills-shown', multi);
    const notice = $('workspaceNotice');
    const warning = state.netOffline ? 'Phone offline' : directoryError;
    notice.hidden = !workspaceKey || !warning;
    notice.textContent = warning;
    if (!choosing) return false;

    const statusFor = h => {
      if (machines.has(h.tunnelId)) return workspaceStatus(h);
      return getHostEffectiveStatus(h).status || 'unknown';
    };
    const items = [];
    for (const h of allHosts) {
      const isWS = machines.has(h.tunnelId);
      const status = statusFor(h);
      const detail = status === 'online' ? 'Online' : status === 'offline' ? 'Offline' : status === 'checking' ? 'Checking…' : status === 'connecting' ? 'Connecting…' : 'Unknown';
      const health = state.hostHealth[h.tunnelId] || {};
      let count = null;
      let attn = 0;
      if (h.tunnelId === tunnelId && state.connected && state.hostOnline) {
        count = state.sessions.length;
        attn = state.sessions.filter(s => s.needs_input).length;
      } else if (isWS) {
        if (status === 'online') {
          count = sessionCount(h);
          attn = machineSessions(h).filter(s => s.needs_input).length;
        }
      } else if (status === 'online') {
        count = savedCatalog.get(hostCatalogKey(h))?.sessions?.length ?? health.sessionCount ?? null;
        attn = Number(health.needsInputCount) || 0;
      }
      const eff = isWS ? null : getHostEffectiveStatus(h);
      const name = isWS ? machineName(h) : formatHostName(h.hostName || (eff && eff.hostName), h.tunnelId);
      items.push({ id: h.tunnelId, name, detail, count, attn, status });
    }
    items.sort((a, b) => Number(b.id === tunnelId) - Number(a.id === tunnelId) || a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
    const online = items.filter(h => h.status === 'online').length;
    items.push({ id: '', name: 'All hosts', detail: directoryError || state.netOffline ? 'Unknown' : online + '/' + items.length + ' online' });
    const sig = JSON.stringify(items.map(x => [x.id, x.name, x.detail, x.count, x.attn, x.status]));
    if (bar.dataset.sig === sig) return true;
    bar.dataset.sig = sig;
    // Keep focus and scroll position while counts and connection status change.
    const existing = new Map(Array.from(bar.children, b => [b.dataset.machine, b]));
    items.forEach(({ id, name, detail, count, attn, status }, index) => {
      let b = existing.get(id);
      if (!b) {
        b = document.createElement('button');
        b.type = 'button';
        b.dataset.machine = id;
        b.onclick = () => selectDrawerHost(id);
        b.innerHTML = '<span class="machine-name"><strong></strong><span class="machine-attn" hidden></span></span><span class="machine-info"><span class="host-dot" aria-hidden="true"></span><span></span><small></small></span><span class="machine-next" aria-hidden="true">›</span>';
      }
      existing.delete(id);
      const info = b.querySelector('.machine-info');
      info.className = 'machine-info ' + (status || '');
      info.firstElementChild.hidden = !id;
      info.firstElementChild.className = 'host-dot ' + (status === 'online' ? 'up' : status === 'offline' ? 'down' : status === 'checking' || status === 'connecting' ? 'connecting' : '');
      info.children[1].textContent = detail;
      b.querySelector('strong').textContent = name;
      const attnEl = b.querySelector('.machine-attn');
      if (attnEl) {
        attnEl.hidden = !(attn > 0);
        attnEl.textContent = attn > 0 ? ('▲' + attn) : '';
      }
      info.lastElementChild.textContent = count == null ? '' : count + (count === 1 ? ' session' : ' sessions');
      b.title = name + ' · ' + detail + (count != null ? ' · ' + count + (count === 1 ? ' session' : ' sessions') : '') + (attn > 0 ? ' · ' + attn + ' needs you' : '');
      b.setAttribute('aria-label', b.title);
      if (bar.children[index] !== b) bar.insertBefore(b, bar.children[index] || null);
    });
    for (const old of existing.values()) old.remove();
    return true;
  }

  function browseDrawerHosts() {
    listScrollRestore('save');
    drawerHostLevel = true;
    elDrawer.classList.remove('searching');
    renderSessions();
    const previous = Array.from($('machineFilters').children).find(b => b.dataset.machine === machineFilter);
    previous?.focus();
  }

  function selectDrawerHost(id) {
    if (id !== machineFilter) {
      state.selectedFolder = '';
      state.keepEmptyFolder = '';
      state.drawerFolderOrder = null;
      state.foldersClosed = false;
      state.folderShowAll = '';
      $('sessFilter').value = '';
      catalogScroll = 0;
    }
    machineFilter = id;
    drawerHostLevel = false;
    saveCurrentViewState();
    renderSessions();
    listScrollRestore('restore');
    $('btnBrowseCatalogHosts').focus();
  }

  function sessionCount(h) {
    return h.tunnelId === tunnelId && state.connected && state.hostOnline
      ? state.sessions.length : h.sessionCount || h.sessions?.length || 0;
  }

  let connectionNotice = '';
  function visitMachine(id, target) {
    const h = availableHosts().find(host => host.tunnelId === id);
    if (!h || getHostEffectiveStatus(h).status !== 'online') { showToast('This host is unavailable'); return; }
    if (outboxBusy()) { showToast('Wait for your message to finish sending'); return; }
    const hasExplicitTarget = !!(target && (target.session || target.create));
    const fromDrawer = !!target?.create && elDrawer.classList.contains('open');
    switchConnection(id, h.secret, h.relay || '', {
      skipRestoreTask: hasExplicitTarget, keepCatalogFilters: hasExplicitTarget, keepDrawerOpen: fromDrawer,
    });
    if (hasExplicitTarget) workspaceTarget = { id, ...target, fromDrawer };
    connectionNotice = 'Connecting to ' + machineName(h) + '…';
    showToast(connectionNotice);
  }

  function startDirectory() {
    const scanned = location.pathname === '/' && location.hash.match(/^#workspace=([\w-]{43})$/);
    const saved = readWorkspace();
    if (saved) {
      workspaceKey = saved.key;
      workspaceRelay = hosted ? saved.relay : defaultRelay;
      preferredMachine = distributed?.selection.personal || saved.preferredMachine || '';
      const wsView = readViewState().workspace;
      if (typeof wsView.machineFilter === 'string') machineFilter = wsView.machineFilter;
      if (typeof wsView.folder === 'string') state.selectedFolder = wsView.folder;
      for (const item of Array.isArray(saved.labels) ? saved.labels : []) {
        if (!Array.isArray(item) || !/^[\w-]{6,64}$/.test(item[0]) || typeof item[1] !== 'string') continue;
        machines.set(item[0], {tunnelId:item[0], hostName:item[1], relay:workspaceRelay, status:'unknown'});
      }
      labelMachines();
    }
    if (scanned) {
      activateWorkspace(scanned[1]).then(() => {
        if (workspaceKey && !workspaceCheckedAt) refreshDirectory();
      });
    }
    else if (workspaceKey) refreshDirectory();
    let sideReadAt = 0;
    function refreshVisibleHosts() {
      if (document.hidden || state.netOffline) return;
      refreshDirectory();
      // A list that is always in view reads the other computers once a minute, not every tick.
      const listDue = sideDocked() && Date.now() - sideReadAt >= 60000;
      if (listDue) sideReadAt = Date.now();
      if (listDue || drawerCovers() || elConnect.classList.contains('open') || queuedEnrollments.size) refreshSavedCatalog();
      const interval = elConnect.classList.contains('open') ? 8000 : 30000;
      if (!state.hostProbeInFlight && Date.now() - state.hostProbeAt >= interval && hasOtherSavedHosts()) {
        probeSavedHosts();
      }
    }
    setInterval(refreshVisibleHosts, 10000);
    document.addEventListener('visibilitychange', refreshVisibleHosts);
  }

  function loadStickyPref() {
    try { return localStorage.getItem(STICKY_STORAGE_KEY) !== 'off'; } catch (_) { return true; }
  }
  function saveStickyPref(on) {
    try { localStorage.setItem(STICKY_STORAGE_KEY, on ? 'on' : 'off'); } catch (_) {}
  }

  function availableHosts() {
    // The catalog only contains sessions from the active, authorized machine.
    if (gateway) return [{tunnelId, hostName: gateway.host.name}];
    return [...machines.values(), ...loadSavedHosts().filter(h => !machines.has(h.tunnelId))];
  }

  function loadSavedHosts() {
    if (gateway) return [];
    try {
      const raw = localStorage.getItem(HOSTS_STORAGE_KEY);
      const arr = raw ? JSON.parse(raw) : [];
      if (!Array.isArray(arr)) return [];
      return arr.filter(h => h && typeof h.tunnelId === 'string' && h.tunnelId && typeof h.secret === 'string' && h.secret && (!hosted || validRelay(h.relay)));
    } catch (_) {
      return [];
    }
  }

  function writeSavedHosts(hosts) {
    try {
      localStorage.setItem(HOSTS_STORAGE_KEY, JSON.stringify(hosts.slice(0, 8)));
    } catch (_) {}
  }

  function upsertSavedHost(tid, sec, hostName, directUrl) {
    if (!tid || !sec) return;
    const machine = machines.get(tid);
    if (machine && (machine.secret === sec || workspaceKey && location.pathname === appBase)) {
      machine.directUrl = directUrl || machine.directUrl;
      if (preferredMachine !== tid) { preferredMachine = tid; saveWorkspace(); }
      return;
    }
    const all = loadSavedHosts();
    const prev = all.find(h => h.tunnelId === tid && h.secret === sec && (!hosted || h.relay === relayOrigin));
    const hosts = all.filter(h => h.tunnelId !== tid);
    hosts.unshift({
      tunnelId: tid,
      secret: sec,
      relay: hosted ? relayOrigin : undefined,
      hostName: hostName || (prev && prev.hostName) || '',
      directUrl: directUrl !== undefined ? directUrl : ((prev && prev.directUrl) || ''),
      updatedAt: Date.now(),
    });
    writeSavedHosts(hosts);
    try {
      localStorage.setItem(ACTIVE_STORAGE_KEY, tid);
      if (!hosted) sessionStorage.setItem('dxh_remote_secret_' + tid, sec);
    } catch (_) {}
  }

  function removeSavedHost(tid) {
    const hosts = loadSavedHosts().filter(h => h.tunnelId !== tid);
    writeSavedHosts(hosts);
    clearHostView(tid);
    try {
      if (!hosted) sessionStorage.removeItem('dxh_remote_secret_' + tid);
      if (localStorage.getItem(ACTIVE_STORAGE_KEY) === tid) {
        if (hosts.length > 0) localStorage.setItem(ACTIVE_STORAGE_KEY, hosts[0].tunnelId);
        else localStorage.removeItem(ACTIVE_STORAGE_KEY);
      }
    } catch (_) {}
  }

  function parseRemoteLink(raw) {
    const trimmed = String(raw || '').trim();
    if (!trimmed) return null;
    try {
      const u = hosted ? new URL(trimmed) : new URL(trimmed, location.origin);
      if (hosted && (!validRelay(u.origin) || u.username || u.password)) return null;
      if (!/^https?:$/.test(u.protocol)) return null;
      const workspace = u.pathname === '/' && u.hash.match(/^#workspace=([\w-]{43})$/);
      if (workspace) return {workspace: workspace[1], origin: u.origin, href: u.href};
      const parts = u.pathname.split('/').filter(Boolean);
      if (hosted && (parts.length !== 2 || !/^[\w-]{6,64}$/.test(parts[1]))) return null;
      if (parts[0] === 'r' && parts[1] && u.hash && u.hash.length > 1) {
        return {
          origin: u.origin,
          tunnelId: parts[1],
          secret: u.hash.slice(1),
          href: u.href,
        };
      }
    } catch (_) {}
    if (hosted) return null;
    const m = trimmed.match(/^([A-Za-z0-9_-]{4,})#([A-Za-z0-9_-]{8,})$/);
    if (m) {
      return {
        origin: location.origin,
        tunnelId: m[1],
        secret: m[2],
        href: `${location.origin}/r/${m[1]}#${m[2]}`,
      };
    }
    return null;
  }

  const pathParts = location.pathname.split('/').filter(Boolean);
  let tunnelId = pathParts[0] === 'r' ? (pathParts[1] || '') : '';
  let secret = '';
  if (gateway) {
    // Gateway admission uses its own credentials. Never restore personal links, even from a URL fragment.
    tunnelId = gateway.host.host_id;
  } else if (tunnelId && location.hash.length > 1) {
    secret = location.hash.slice(1);
    upsertSavedHost(tunnelId, secret, '');
    // Strip the secret from the address bar and browser history once persisted locally.
    try { history.replaceState(null, '', location.pathname); } catch (_) {}
  } else if (tunnelId) {
    try { secret = sessionStorage.getItem('dxh_remote_secret_' + tunnelId) || ''; } catch (_) {}
    if (!secret) {
      const saved = loadSavedHosts().find(h => h.tunnelId === tunnelId);
      if (saved) secret = saved.secret;
    }
  } else if (!location.hash.startsWith('#workspace=') && (!readWorkspace() || distributed?.selection.personal)) {
    // Launched at "/" (e.g. from Home Screen PWA): auto-resume most recent paired host.
    const hosts = loadSavedHosts();
    let activeTid = '';
    try { activeTid = localStorage.getItem(ACTIVE_STORAGE_KEY) || ''; } catch (_) {}
    const pick = distributed?.selection.personal
      ? hosts.find(h => h.tunnelId === distributed.selection.personal)
      : hosts.find(h => h.tunnelId === activeTid) || hosts[0];
    if (pick) {
      tunnelId = pick.tunnelId;
      secret = pick.secret;
      relayOrigin = hosted ? pick.relay : defaultRelay;
    }
  }

  const initialSavedHost = tunnelId ? loadSavedHosts().find(h => h.tunnelId === tunnelId) : null;
  const initialDirectUrl = (initialSavedHost && initialSavedHost.directUrl) || '';
  const initialView = loadHostView(gateway ? '' : tunnelId);

  const MOBILE_COMMANDS = [
    { name: 'sub', args: '[harness] <prompt>', desc: 'Spawn side sub-agent in parallel', needsArgs: true },
    { name: 'diff', args: '', desc: 'Inspect git diff for this session', needsArgs: false },
    { name: 'preview', args: '[port[/path] | stop <port>]', desc: 'Preview a localhost web server on your phone', needsArgs: false },
    { name: 'grep', args: '[query]', desc: 'Search this chat', needsArgs: false },
    { name: 'find', args: '[query]', desc: 'Alias for /grep', needsArgs: false, hiddenWhenEmpty: true },
    { name: 'review', args: '[harness...] [focus]', desc: 'Start read-only multi-harness review', needsArgs: false },
    { name: 'supervise', args: '[instruction] | off | on', desc: 'Have another agent check the work until it is done', needsArgs: false },
    { name: 'compact', args: '[focus]', desc: 'Compact context into a fresh thread', needsArgs: false },
    { name: 'topics', args: '[history <query> | add <slug> [title]]', desc: 'Open, search or add topics', needsArgs: false },
    { name: 'cron', args: '<prompt> · add [prompt] · run|pause|enable|rm <name>', desc: 'Ask agent to draft a cron job, or manage jobs', needsArgs: false },
    { name: 'schedule', args: '<prompt> · add [prompt] · run|pause|enable|rm <name>', desc: 'Alias for /cron', needsArgs: false, hiddenWhenEmpty: true },
    { name: 'agents', args: '', desc: 'Open Topics & Agents', needsArgs: false },
    { name: 'clear', args: '[--fresh]', desc: 'Clear the view or start a fresh thread', needsArgs: false },
    { name: 'restore', args: '', desc: 'Restore the cleared view', needsArgs: false },
    { name: 'note', args: '[text]', desc: 'Save quick note or open Notes', needsArgs: false },
    { name: 'park', args: '[topic]', desc: 'Park a topic or open Parked list', needsArgs: false },
    { name: 'new', args: '[harness] [name]', desc: 'Create a new session', needsArgs: false },
    { name: 'model', args: '[id] [effort]', desc: 'Set model & reasoning effort', needsArgs: false },
    { name: 'permission', args: '[auto|ask]', desc: 'Set tool approval mode', needsArgs: false },
    { name: 'auto', args: '', desc: 'Auto-approve guarded tool calls', needsArgs: false, hiddenWhenEmpty: true },
    { name: 'ask', args: '', desc: 'Ask before every tool call', needsArgs: false, hiddenWhenEmpty: true },
    { name: 'rename', args: '<name>', desc: 'Rename current session', needsArgs: true },
    { name: 'sticky', args: '[on|off]', desc: 'Toggle sticky question header', needsArgs: false },
    { name: 'unread', args: '', desc: 'Keep this session marked unread', needsArgs: false },
    { name: 'sessions', args: '', desc: 'Open Sessions drawer', needsArgs: false },
    { name: 'usage', args: '', desc: 'Show 5h & weekly usage limits', needsArgs: false },
    { name: 'controls', args: '', desc: 'Open Session Controls', needsArgs: false },
    { name: 'theme', args: '[name]', desc: 'Change the theme on this device', needsArgs: false },
    { name: 'refresh', args: '', desc: 'Refresh sessions from host', needsArgs: false },
    { name: 'stop', args: '', desc: 'Cancel the running turn', needsArgs: false },
    { name: 'kill', args: '', desc: 'Kill & archive current session', needsArgs: false },
    { name: 'scan', args: '', desc: 'Open camera & scan /remote QR', needsArgs: false },
    { name: 'update', args: '[check|vX.Y.Z]', desc: 'Update dxh on this host & restart server', needsArgs: false },
    { name: 'reload', args: '', desc: 'Restart host server & reload PWA', needsArgs: false },
    { name: 'host', args: '', desc: 'Switch host or paste link', needsArgs: false },
    { name: 'help', args: '', desc: 'Show commands & quick keys', needsArgs: false },
  ];

  if (gateway) {
    MOBILE_COMMANDS.splice(MOBILE_COMMANDS.findIndex(c => c.name === 'scan'), 1);
    MOBILE_COMMANDS.find(c => c.name === 'host').desc = 'Switch host';
  }

  const state = {
    ws: null,
    connected: false,
    hostOnline: false,
    revoked: false,
    netOffline: typeof navigator !== 'undefined' && navigator.onLine === false,
    wsDialStartedAt: 0,
    lastHiddenAt: 0,
    hostName: gateway ? gateway.host.name : (initialSavedHost && initialSavedHost.hostName) || '',
    directUrl: initialDirectUrl,
    connRoute: '',
    hostHealth: {},
    hostProbeInFlight: false,
    hostProbeAt: 0,
    e2eEnabled: false,
    voiceStatus: '',
    voice: null,
    outbox: [],         // messages not in the conversation yet (see queueMessage)
    heardAt: 0,         // when the connection last brought anything
    bootId: '',         // the host run that remembers which of them it got
    pendingDecision: null,
    answered: null,
    stopping: null,
    directSkipUntil: 0,
    sessions: [],
    folders: [],
    pinnedFolders: [],
    archivedFolders: [],
    supervisors: [], // agents that can supervise on this host
    hqTopics: [],
    cronJobs: [],
    previews: [],
    previewPorts: [],
    previewDomain: '',
    parked: [],
    usage: [],
    usageLoading: false,
    usageUpdatedAt: 0,
    usageChartFilter: '',
    usageChartDirect: false,
    usageChartDay: '',
    models: {},
    modelsLoading: false,
    workMode: null,
    controlsModelOptions: [],
    notesTab: 'note',
    noteEditID: '',
    pendingNoteSave: null,
    pendingCreateTask: null,
    confirmCreateFolder: null,
    selectedTaskId: initialView.taskId,
    pendingSelectTaskId: initialView.taskId,
    selectedFolder: initialView.folder,
    keepEmptyFolder: '',
    foldersClosed: false, // the open folder was closed by hand
    folderShowAll: '',
    drawerFolderOrder: null,
    pendingKillIds: new Map(),
    pendingServerRestart: null,
    task: null,
    newHarness: 'agy',
    reqSeq: 1,
    reconnectAttempt: 0,
    hostGone: false,
    lastInputId: '',
    multiAnswers: {},
    renderedSignature: '',
    renderedTaskId: '',
    renderedTurnSigs: [],
    renderedWindowStart: 0,
    turnLimitByTask: {},
    promptTurnEls: [],
    diffReqId: '',
    findQuery: '',
    findMatches: [],
    findIdx: -1,
    renderedInputKey: '',
    renderedSessionsSig: '',
    renderedDrawerMode: '',
    manualUnreadTaskId: '',
    lastSentSeenKey: '',
    sessionMenuTarget: null,
    bgActionReqIds: new Map(),
    pendingAttachments: [],
    fileLimit: 0,
    uploading: false,
    renderedNotesSig: '',
    userScrolledUp: false,
    hasNewBelow: false,
    scrollByTask: {},
    stickyPromptOn: loadStickyPref(),
    stickyTurnEl: null,
    slashOpen: false,
    slashCursor: 0,
    slashForced: false,
    openDetails: new Set(),
    fileReqId: '',
    fileView: null,
    fileCopyPath: '',
    fileHistory: [],
    fileWrap: false,
    fileScripts: false,
    fileMdPreview: false,
    stripExpanded: false,
    stripExpandedTaskId: '',
    fileDesktopViewport: false,
  };

  const $ = id => document.getElementById(id);
  const pxCell = (c, r, attrs = '') => `<rect x="${c * 4 + 1}" y="${r * 4 + 1}" width="3" height="3"${attrs}/>`;
  const PX_SHAPES = {
    // One light walks around the edge.
    running: pxCell(1, 1, ' class="lo"') + [[0, 0], [1, 0], [2, 0], [2, 1], [2, 2], [1, 2], [0, 2], [0, 1]]
      .map(([c, r], i) => pxCell(c, r, ` class="walk" style="animation-delay:${(i * 0.12 - 0.96).toFixed(2)}s"`)).join(''),
    needs_input: '<path fill-rule="evenodd" d="M1 1h11v11H1zM5 3v4h3V3zM5 8v2h3V8z"/>',
    unread: pxCell(1, 0) + pxCell(0, 1) + pxCell(1, 1) + pxCell(2, 1) + pxCell(1, 2),
    error: pxCell(0, 0) + pxCell(2, 0) + pxCell(1, 1) + pxCell(0, 2) + pxCell(2, 2),
    idle: pxCell(1, 1),
    ok: pxCell(1, 1),
  };
  function statusIcon(status) {
    const kind = PX_SHAPES[status] ? status : 'idle';
    return `<svg class="px-status ${kind}" viewBox="0 0 13 13" shape-rendering="crispEdges" aria-hidden="true">${PX_SHAPES[kind]}</svg>`;
  }
  // Every light walks to the same clock, so redrawing part of the page never makes one jump.
  document.addEventListener('animationstart', ev => {
    if (!/^px-/.test(ev.animationName) || !ev.target.getAnimations) return;
    for (const a of ev.target.getAnimations()) if (a.startTime !== 0) a.startTime = 0;
  });
  const elTimeline = $('timeline');
  const elTimelineInner = $('timelineInner');
  const elLoadEarlierBar = $('loadEarlierBar');
  const elBtnLoadEarlier = $('btnLoadEarlier');
  const INITIAL_VISIBLE_TURNS = 24;
  const LOAD_EARLIER_STEP = 24;
  const elStickyQ = $('stickyQ');
  const elStickyQTag = $('stickyQTag');
  const elStickyQText = $('stickyQText');
  const elJumpBottom = $('jumpBottomBtn');
  const elJumpBottomLabel = $('jumpBottomLabel');
  const elWorkingBar = $('workingBar');
  const elWorkVerb = $('workVerb');
  const elWorkElapsed = $('workElapsed');
  const elWorkDetail = $('workDetail');
  const elBanner = $('connBanner');
  const elAttnPill = $('attnPill');
  const elInput = $('promptInput');
  const elComposerBox = $('composerBox');
  const elCmdHintRow = $('cmdHintRow');
  const elCmdHintPill = $('cmdHintPill');
  const elCmdHintDesc = $('cmdHintDesc');
  const elSlashMenu = $('slashMenu');
  const elBtnSlash = $('btnSlashToggle');
  const elSaveComposerNote = $('btnSaveComposerNote');
  const elSend = $('btnSend');
  const elStop = $('btnStop');
  const elInputCard = $('inputCard');
  const elSteps = $('stepsStrip');
  const elQueue = $('queueStrip');
  const elDrawer = $('drawer');
  // With room for it the session list is a column beside the chat, shown or hidden with ☰.
  // Narrower screens slide it over the chat instead.
  const sideWide = matchMedia('(min-width: 1100px)');
  let sideOpen = true;
  try { sideOpen = localStorage.getItem('dxh_sidebar') !== 'hidden'; } catch (_) {}
  const sideDocked = () => document.documentElement.classList.contains('side-docked');
  const drawerCovers = () => elDrawer.classList.contains('open') && !sideDocked();
  const elBackdrop = $('backdrop');
  const elHeaderActions = $('headerActions');
  const elSessionItemActions = $('sessionItemActions');
  const elAttachmentPreview = $('attachmentPreview');
  const elAttachmentImage = $('attachmentPreviewImage');
  const elControls = $('controlsSheet');
  const elNew = $('newSheet');
  const elConnect = $('connectSheet');
  const elQR = $('qrSheet');
  const elQRVideo = $('qrVideo');
  const elQRStatus = $('qrStatus');
  const elQRFile = $('qrFileInput');
  const elNotes = $('notesSheet');
  const elUsage = $('usageSheet');
  const elHelp = $('helpSheet');
  const elServerRestart = $('serverRestartSheet');
  const elFileSheet = $('fileSheet');
  const elToast = $('toast');
  if ($('pwaVersionMain')) $('pwaVersionMain').textContent = PWA_VERSION;
  if ($('pwaVersionDrawer')) $('pwaVersionDrawer').textContent = PWA_VERSION;
  if ($('pwaVersionMenu')) $('pwaVersionMenu').textContent = PWA_VERSION;
  if (typeof URLSearchParams !== 'undefined' && new URLSearchParams(location.search).has('_r')) {
    try { history.replaceState(null, '', location.pathname + location.hash); } catch (_) {}
    setTimeout(() => showToast('PWA reloaded · ' + PWA_VERSION), 250);
  }

  const isStandalone = () =>
    (window.matchMedia && window.matchMedia('(display-mode: standalone)').matches) ||
    window.navigator.standalone === true;
  const isIOS = () =>
    (/iPad|iPhone|iPod/.test(navigator.userAgent) ||
     (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)) && !window.MSStream;

  if (isIOS() && isStandalone()) {
    document.documentElement.classList.add('ios-standalone');
    if (Math.min(window.screen.width || 0, window.screen.height || 0) >= 700) {
      document.documentElement.classList.add('ipad-standalone');
    }
  }

  // The keyboard, layout and visual viewport can update in separate frames.
  // Use the smaller of layoutH and visualViewport.height (never subtracting
  // offsetTop from layoutH, since iPadOS can shrink layoutH alongside
  // visualViewport.height while still reporting a non-zero offsetTop).
  const keyboard = navigator.virtualKeyboard;
  const isAndroid = /Android/i.test(navigator.userAgent);
  let maxViewportH = 0;
  function syncAppViewport() {
    const vv = window.visualViewport;
    const top = Math.max(0, Math.floor(vv?.offsetTop || 0));
    const layoutH = Math.min(window.innerHeight, document.documentElement.clientHeight);
    const vvH = vv?.height || layoutH;
    const rect = keyboard?.boundingRect;
    const docked = rect?.height > 0 && rect.top > top && rect.width >= window.innerWidth * .9;
    const h = Math.floor(Math.min(layoutH, vvH, docked ? (rect.top - top) : Infinity));
    const bottom = top + h;
    if (h > 100) {
      if (h > maxViewportH) maxViewportH = h;
      document.documentElement.style.setProperty('--view-h', h + 'px');
      document.documentElement.style.setProperty('--view-top', top + 'px');
      const kbOpen = docked || Math.max(maxViewportH, layoutH) - h > 80;
      document.documentElement.classList.toggle('kb-open', kbOpen);
      document.documentElement.classList.toggle('kb-overlay', isAndroid && !docked && layoutH - bottom > 80);
      document.documentElement.classList.toggle('kb-compact', kbOpen && h < 340);
      if (!kbOpen && document.activeElement !== $('sessFilter')) elDrawer.classList.remove('searching');
      if (!kbOpen && window.scrollY !== 0) window.scrollTo(0, 0);
    }
  }
  syncAppViewport();
  keyboard?.addEventListener('geometrychange', syncAppViewport);
  if (window.visualViewport) {
    window.visualViewport.addEventListener('resize', syncAppViewport);
    window.visualViewport.addEventListener('scroll', syncAppViewport);
  }
  window.addEventListener('resize', syncAppViewport);
  window.addEventListener('pageshow', syncAppViewport);
  window.addEventListener('orientationchange', () => {
    maxViewportH = 0;
    setTimeout(syncAppViewport, 120);
    setTimeout(syncAppViewport, 350);
  });
  document.addEventListener('focusin', () => {
    syncAppViewport();
    setTimeout(syncAppViewport, 120);
    setTimeout(syncAppViewport, 320);
  });
  document.addEventListener('focusout', () => {
    setTimeout(syncAppViewport, 80);
    setTimeout(syncAppViewport, 280);
  });

  // Strip cache-buster ?_r=... left over from Reload App so the address bar stays clean.
  try {
    const sp = new URLSearchParams(location.search);
    if (sp.has('_r') && Array.from(sp.keys()).length === 1) {
      history.replaceState(null, '', location.pathname);
    }
  } catch (_) {}

  async function reloadPWAApp() {
    showToast('Checking for updates…');
    try {
      const ctrl = typeof AbortController !== 'undefined' ? new AbortController() : null;
      const timer = ctrl ? setTimeout(() => ctrl.abort(), 3500) : null;
      const probe = await fetch(appBase + '?_r=' + Date.now(), { cache: 'no-store', signal: ctrl ? ctrl.signal : undefined });
      if (timer) clearTimeout(timer);
      if (!probe || !probe.ok) {
        showToast('Update unavailable — keeping cached app');
        return;
      }
    } catch (_) {
      showToast('Update unavailable — keeping cached app');
      return;
    }
    showToast('Reloading app…');
    try {
      if ('caches' in window) {
        const keys = await caches.keys();
        const prefix = hosted ? appBase + 'dxh-pwa-v' : 'dxh-pwa-v';
        await Promise.all(keys.filter(k => k.startsWith(prefix)).map(k => caches.delete(k)));
      }
      if ('serviceWorker' in navigator) {
        const regs = await navigator.serviceWorker.getRegistrations();
        const scope = new URL(appBase, location.origin).href;
        await Promise.all(regs.filter(r => r.scope === scope).map(r => r.unregister().catch(() => {})));
      }
    } catch (_) {}
    const url = location.pathname + '?_r=' + Date.now();
    location.replace(url);
  }

  let deferredInstallPrompt = null;
  let installState = '';
  let reconnectTimer = null;

  function updateInstallButton() {
    const sheet = $('installSheet');
    const visible = !isStandalone() && (isIOS() || isAndroid || deferredInstallPrompt || installState);
    $('btnInstallApp').style.display = visible ? '' : 'none';
    const install = $('btnEmptyInstall');
    if (install) {
      install.hidden = !visible;
      install.textContent = installState === 'accepted' ? 'Find DXH' : isIOS() ? 'Add to Home Screen' : 'Install DXH';
    }
    if (!visible) {
      if (sheet.open) closeInstallSheet();
      return;
    }
    const accepted = installState === 'accepted';
    const ready = !!deferredInstallPrompt;
    $('installLabel').textContent = accepted ? 'App help' : isIOS() ? 'Add' : 'Install';
    $('installTitle').textContent = accepted ? 'Find DXH' : isIOS() ? 'Add DXH' : 'Install DXH';
    $('installNative').hidden = !ready;
    $('installShortcut').hidden = !isAndroid || (!window.isSecureContext && !ready);
    let status;
    if (accepted) {
      // On Android appinstalled can fire before the launcher icon is ready.
      status = 'Installation requested. Look for DXH in your apps. The icon may take a moment to appear.';
    } else if (ready) {
      status = 'Open your sessions from the home screen in a separate app window.';
    } else if (installState === 'prompting') {
      status = 'Confirm the installation in your browser.';
    } else if (isIOS()) {
      status = 'In Safari, tap Share → Add to Home Screen, then Add. If prompted, turn on Open as Web App.';
    } else if (!window.isSecureContext) {
      status = 'Installation requires HTTPS. Open your secure DXH link in your browser.';
    } else {
      const reason = installState === 'dismissed' ? 'Installation canceled. ' :
        installState === 'failed' ? 'The install prompt didn’t open. ' : '';
      status = reason + (isAndroid
        ? 'Open DXH in a regular Chrome tab. Tap ⋮ → Install and create shortcut (or Add to Home screen) → Install.'
        : 'Use the install option in your browser menu to try again.');
    }
    $('installStatus').textContent = status;
  }

  window.addEventListener('beforeinstallprompt', ev => {
    ev.preventDefault();
    deferredInstallPrompt = ev;
    installState = '';
    updateInstallButton();
  });
  window.addEventListener('appinstalled', () => {
    deferredInstallPrompt = null;
    installState = 'accepted';
    updateInstallButton();
  });
  window.matchMedia('(display-mode: standalone)').addEventListener?.('change', updateInstallButton);

  let toastTimer = null;
  function showToast(msg, duration = 2600, action = null) {
    elToast.textContent = msg;
    elToast.classList.toggle('has-action', !!action);
    if (action) {
      const b = document.createElement('button');
      b.type = 'button';
      b.textContent = action.label;
      b.onclick = () => { elToast.classList.remove('show'); action.run(); };
      elToast.append(b);
    }
    elToast.classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => elToast.classList.remove('show'), duration);
  }

  // offerRelayMove: this app was opened from an older relay address than the one the host
  // uses now (it may have reached the host directly over Tailscale). Offer to open the same
  // link on the current address, once per address, so it keeps working when the old one goes.
  function offerRelayMove(relayUrl) {
    if (gateway) return;
    let origin = '';
    try { origin = new URL(relayUrl).origin; } catch (_) { return; }
    if (!origin || origin === relayOrigin || state.relayMoveOffered === origin || !tunnelId || !secret) return;
    state.relayMoveOffered = origin;
    if (hosted) {
      setBanner('Relay address changed. Scan a new DXH code in Hosts.', false, true);
      return;
    }
    const href = `${origin}/r/${tunnelId}#${secret}`;
    elBanner.className = 'conn-banner';
    elBanner.innerHTML = `<span>${esc('dxh now uses a new address. Open this link there so it keeps working.')}</span><button class="banner-btn" id="btnBannerMove" type="button">Open</button>`;
    elBanner.style.display = 'flex';
    const b = $('btnBannerMove');
    if (b) b.onclick = () => { try { location.replace(href); } catch (_) {} };
  }

  function setBanner(msg, isErr, showSwitch, showReconnect) {
    if (!msg) { elBanner.style.display = 'none'; elBanner.innerHTML = ''; return; }
    elBanner.className = 'conn-banner' + (isErr ? ' err' : '');
    let btns = '';
    if (showReconnect && !state.revoked && tunnelId && secret) {
      btns += `<button class="banner-btn" id="btnBannerReconnect" type="button">↻ Reconnect</button>`;
    }
    if (showSwitch && !gateway) {
      btns += `<button class="banner-btn" id="btnBannerSwitch" type="button">⇄ Hosts</button><button class="banner-btn" id="btnBannerScan" type="button">Scan QR</button>`;
    }
    elBanner.innerHTML = `<span>${esc(msg)}</span>` + btns;
    elBanner.style.display = 'flex';
    const br = $('btnBannerReconnect');
    if (br) br.onclick = () => forceReconnectNow('Reconnecting…');
    const bs = $('btnBannerScan');
    if (bs) bs.onclick = () => openQRScanner();
    const b = $('btnBannerSwitch');
    if (b) b.onclick = () => openConnectSheet();
  }

  function nextReqId() { return 'req_' + (state.reqSeq++); }

