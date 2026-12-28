if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register(appBase + 'sw.js').catch(() => {});
}

async function gatewayRequest(path, body, origin = '', token = '') {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(new DOMException('Gateway timed out', 'TimeoutError')), 12000);
  try {
    const response = await fetch(origin + '/api/gateway/' + path, {
      credentials: origin ? 'omit' : 'same-origin', redirect: 'error', cache: 'no-store', signal: controller.signal,
      headers: {
        ...(body ? {'Content-Type':'application/json'} : {}),
        ...(token ? {Authorization:'Bearer ' + token} : {}),
      },
      ...(body ? {method:'POST', body:JSON.stringify(body)} : {}),
    });
    if (!response.ok) throw Object.assign(new Error('Gateway request failed'), {status: response.status});
    return await response.json();
  } finally { clearTimeout(timeout); }
}

let googleGSIPromise = null;
function loadGoogleGSI() {
  if (window.google?.accounts?.id) return Promise.resolve(window.google.accounts.id);
  if (googleGSIPromise) return googleGSIPromise;
  googleGSIPromise = new Promise((resolve, reject) => {
    const s = document.createElement('script');
    s.src = 'https://accounts.google.com/gsi/client';
    s.async = true;
    s.defer = true;
    s.onload = () => window.google?.accounts?.id ? resolve(window.google.accounts.id) : reject(new Error('Google sign-in unavailable'));
    s.onerror = () => { googleGSIPromise = null; reject(new Error('Could not load Google sign-in')); };
    document.head.appendChild(s);
  });
  return googleGSIPromise;
}

function gatewayCard(api, getProviders, verified, destination, getGoogleConfig, getTitle) {
  const $ = id => document.getElementById(id);
  function banner(text = '', error = true) {
    $('gwBanner').hidden = !text;
    $('gwBanner').textContent = text;
    $('gwBanner').classList.toggle('error', error);
  }
  function screen(title, description = '', section = '') {
    const brand = getTitle?.() || 'DXH';
    document.title = title + ' · ' + brand;
    $('gwTitle').textContent = title;
    $('gwDescription').textContent = description;
    $('gwStatus').hidden = section !== 'waiting';
    $('gwWaiting').hidden = section !== 'waiting';
    $('gwSignin').hidden = section !== 'signin';
    $('gwRetry').hidden = true;
    $('gwServerForm').hidden = section !== 'server';
    banner();
  }
  let gsiMountSeq = 0;
  async function mountGoogleGSI(clientId) {
    const slot = $('gwGoogleGSI');
    if (!slot || !clientId) return;
    const seq = ++gsiMountSeq;
    slot.innerHTML = '';
    try {
      const [gid, nonceRes] = await Promise.all([
        loadGoogleGSI(),
        api('auth/google/nonce', {}),
      ]);
      if (seq !== gsiMountSeq) return;
      const nonce = nonceRes?.nonce || '';
      if (!nonce) throw new Error('missing nonce');
      gid.initialize({
        client_id: clientId,
        nonce,
        callback: async resp => {
          if (seq !== gsiMountSeq || !resp?.credential) return;
          banner();
          try {
            const result = await api('auth/google/token', { credential: resp.credential });
            if (seq !== gsiMountSeq) return;
            await verified(result);
          } catch (e) {
            if (e.name === 'AbortError' || seq !== gsiMountSeq) return;
            banner(e.status === 403 ? 'This account is not authorized. Contact your administrator.'
              : e.status === 429 ? 'Too many attempts. Please wait a few minutes and try again.'
              : 'Google sign-in failed. Please try again.');
            // Refresh single-use nonce so a retry works cleanly.
            mountGoogleGSI(clientId);
          }
        },
      });
      const dark = document.documentElement.dataset.theme !== 'light';
      gid.renderButton(slot, {
        theme: dark ? 'filled_black' : 'outline',
        size: 'large',
        shape: 'pill',
        text: 'continue_with',
        width: 280,
      });
    } catch (e) {
      if (e?.name === 'AbortError' || seq !== gsiMountSeq) return;
      banner('Could not load Google sign-in. Check your connection and try again.');
    }
  }
  function signIn(message = '', code = false) {
    const providers = getProviders();
    const gcfg = getGoogleConfig?.() || {};
    const useGSI = !!(providers.google && gcfg.mode === 'gsi' && gcfg.clientId);
    const enabled = providers.google || providers.email;
    const brand = getTitle?.() || 'DXH';
    screen(code ? 'Check your email' : 'Sign in to ' + brand, code
      ? 'Enter the code sent to ' + $('gwEmail').value.trim() + '. It expires in 10 minutes.'
      : enabled ? (destination?.() || 'Access your sessions from this device.') : 'Sign-in is unavailable. Ask your administrator to enable a sign-in method.', 'signin');
    $('gwGoogle').hidden = code || !providers.google || useGSI;
    if ($('gwGoogleGSI')) {
      $('gwGoogleGSI').hidden = code || !useGSI;
      if (!code && useGSI) mountGoogleGSI(gcfg.clientId);
    }
    $('gwDivider').hidden = code || !providers.google || !providers.email;
    $('gwEmailForm').hidden = code || !providers.email;
    $('gwCodeForm').hidden = !code;
    $('gwCode').value = '';
    if (code) $('gwCode').focus();
    banner(message);
  }
  async function submit(action) {
    const controls = $('gwSignin').querySelectorAll('input, button');
    if ($('gwEmail').disabled) return;
    controls.forEach(el => el.disabled = true);
    banner();
    try {
      const email = $('gwEmail').value.trim();
      if (action === 'verify') {
        const result = await api('auth/email/verify', {email, code: $('gwCode').value});
        $('gwEmailForm').reset();
        $('gwCodeForm').reset();
        await verified(result);
      } else {
        await api('auth/email/start', {email});
        signIn('', true);
        if (action === 'resend') banner('A new code is on its way.', false);
      }
    } catch (e) {
      if (e.name === 'AbortError') return;
      banner(e.status === 429 ? 'Too many attempts. Please wait a few minutes and try again.'
        : e.status === 401 ? 'That code is incorrect or expired. Try again or request a new code.'
        : e.status === 403 ? 'This account is not authorized. Contact your administrator.'
        : 'Could not reach DXH. Please try again.');
    } finally {
      controls.forEach(el => el.disabled = false);
      if (!$('gwCodeForm').hidden && !$('gwSignin').hidden) { $('gwCode').focus(); $('gwCode').select(); }
    }
  }
  $('gwEmailForm').onsubmit = e => { e.preventDefault(); submit('start'); };
  $('gwCodeForm').onsubmit = e => { e.preventDefault(); submit('verify'); };
  $('gwChange').onclick = () => { signIn(); $('gwEmail').focus(); };
  $('gwResend').onclick = () => submit('resend');
  const digits = text => text.replace(/\D/g, '').slice(0, 6);
  $('gwCode').oninput = e => { e.target.value = digits(e.target.value); };
  // Sanitize before maxlength can truncate a pasted "123-456".
  $('gwCode').onpaste = e => {
    e.preventDefault();
    e.target.value = digits(e.clipboardData.getData('text'));
  };

  return {screen, banner, signIn};
}

function startGateway() {
  const $ = id => document.getElementById(id);
  const root = document.documentElement;
  document.body.append($('gatewayTemplate').content.cloneNode(true));
  $('headerActions').append($('gwAccount'));
  const selectionKey = 'dxh_gateway_host';
  const noticeKey = 'dxh_gateway_notice';
  const personalModeKey = 'dxh_server_personal_v1';
  const personalSelKey = 'dxh_server_personal_sel_v1';
  const modeKey = 'dxh_mode_v1';
  let providers, googleCfg = {}, portalTitle = '', user, selected, poll, checking = false, leaving = false;
  let openRelay = false, canEnroll = false;
  let activeEnroll = null; // preserved across host list refreshes: { command, email, expiresAt }
  let hosts = [];
  let stopWorkspace;
  let notice = '';
  try { notice = sessionStorage.getItem(noticeKey) || ''; sessionStorage.removeItem(noticeKey); } catch (_) {}

  const api = gatewayRequest;
  const {screen, banner, signIn} = gatewayCard(api, () => providers, boot, null, () => googleCfg, () => portalTitle);

  function isWorkHost(h) {
    return !!(h && (h.shared || (Array.isArray(h.harnesses) && h.harnesses.includes('work'))));
  }
  function readPersonalHosts() {
    const names = new Map();
    try {
      const ws = JSON.parse(localStorage.getItem(storagePrefix + 'dxh_workspace_v1') || 'null');
      if (Array.isArray(ws?.labels)) {
        for (const pair of ws.labels) {
          if (Array.isArray(pair) && pair[0]) names.set(pair[0], pair[1] || pair[0]);
        }
      }
      const paired = JSON.parse(localStorage.getItem(storagePrefix + 'dxh_remote_hosts_v1') || 'null');
      if (Array.isArray(paired)) {
        for (const h of paired) {
          if (h?.tunnelId) names.set(h.tunnelId, h.hostName || h.tunnelId);
        }
      }
    } catch (_) {}
    return [...names.entries()];
  }
  function confirmSwitchWithDraft() {
    const inp = $('promptInput');
    if (inp && inp.value && inp.value.trim()) {
      return window.confirm('You have an unsent message. Switch anyway?');
    }
    return true;
  }
  function clearRememberedMode() {
    try {
      localStorage.removeItem(personalModeKey);
      sessionStorage.removeItem(personalSelKey);
      localStorage.removeItem(modeKey);
    } catch (_) {}
  }
  function enterPersonalMode(sel = {}) {
    if (leaving || !openRelay) return;
    if (!confirmSwitchWithDraft()) return;
    leaving = true;
    clearTimeout(poll);
    stopWorkspace?.();
    document.querySelectorAll('dialog[open]').forEach(dialog => dialog.close());
    try {
      localStorage.setItem(modeKey, 'code');
      localStorage.setItem(personalModeKey, '1');
      sessionStorage.setItem(personalSelKey, JSON.stringify(sel));
    } catch (_) {}
    location.replace('/');
  }
  function enterAccountMode(hostId = '', targetMode = '') {
    if (leaving) return;
    if (!confirmSwitchWithDraft()) return;
    leaving = true;
    clearTimeout(poll);
    stopWorkspace?.();
    document.querySelectorAll('dialog[open]').forEach(dialog => dialog.close());
    try {
      localStorage.removeItem(personalModeKey);
      sessionStorage.removeItem(personalSelKey);
      if (targetMode === 'work' || targetMode === 'code') localStorage.setItem(modeKey, targetMode);
      if (hostId) sessionStorage.setItem(selectionKey, hostId);
      else sessionStorage.removeItem(selectionKey);
    } catch (_) {}
    location.replace('/');
  }

  function remember(id, hostObj = null) {
    try {
      if (id) {
        sessionStorage.setItem(selectionKey, id);
        const h = hostObj || hosts.find(x => x.host_id === id);
        if (h && (openRelay || hosts.some(isWorkHost))) {
          localStorage.setItem(modeKey, isWorkHost(h) ? 'work' : 'code');
        }
      } else {
        sessionStorage.removeItem(selectionKey);
      }
    } catch (_) {}
  }
  // A new document is the boundary between accounts and between machines.
  // This also discards pending actions, modal DOM, drafts and async callbacks.
  async function leave({logout = false, reason = '', host = '', label = ''} = {}) {
    if (leaving) return;
    leaving = true;
    clearTimeout(poll);
    stopWorkspace?.();
    document.querySelectorAll('dialog[open]').forEach(dialog => dialog.close());
    root.dataset.gateway = 'portal';
    screen(logout ? 'Signing out…' : (label || 'Opening DXH…'));
    if (host) remember(host);
    else {
      try {
        sessionStorage.clear();
        if (reason) sessionStorage.setItem(noticeKey, reason);
      } catch (_) {}
    }
    if (logout) {
      activeEnroll = null;
      clearRememberedMode();
      try { await api('auth/logout', {}); }
      catch (_) {
        screen('Could not sign out', 'Check your connection and try again to end this session.');
        $('gwRetry').hidden = false;
        $('gwRetry').onclick = () => { leaving = false; leave({logout:true}); };
        return;
      }
    }
    location.replace('/');
  }
  $('gwLogout').onclick = $('gwMenuLogout').onclick = () => leave({logout:true});
  window.addEventListener('pagehide', () => {
    clearTimeout(poll);
    root.dataset.gateway = 'portal';
    stopWorkspace?.();
  });
  window.addEventListener('pageshow', event => { if (event.persisted) location.reload(); });

  function makeHostOption(h, onPick, showWorkBadge = false) {
    const option = document.createElement('button');
    option.type = 'button';
    option.className = 'gw-option' + (h.online ? ' online' : '');
    option.setAttribute('aria-current', String(h.host_id === selected?.host_id));
    const label = document.createElement('span');
    label.textContent = h.name;
    option.append(label);
    if (showWorkBadge && isWorkHost(h)) {
      const badge = document.createElement('em');
      badge.className = 'gw-option-badge';
      badge.textContent = 'Work';
      option.append(badge);
    }
    const status = document.createElement('small');
    status.textContent = h.online ? 'Online' : 'Offline';
    option.append(status);
    option.onclick = onPick;
    return option;
  }
  function makeGroup(title, subtitle = '') {
    const el = document.createElement('section');
    el.className = 'gw-group';
    const head = document.createElement('div');
    head.className = 'gw-group-head';
    const heading = document.createElement('strong');
    heading.textContent = title;
    if (subtitle) {
      const sub = document.createElement('small');
      sub.textContent = subtitle;
      heading.append(sub);
    }
    head.append(heading);
    el.append(head);
    return el;
  }
  function mountEnrollBox(container, info) {
    container.querySelector('.gw-enroll-box')?.remove();
    const box = document.createElement('div');
    box.className = 'gw-enroll-box';
    const lbl = document.createElement('div');
    lbl.className = 'gw-enroll-label';
    const minsLeft = Math.max(1, Math.ceil((info.expiresAt - Date.now()) / 60000));
    lbl.textContent = `Connect to ${info.email || user?.email || 'your account'} (expires in ${minsLeft} min):`;
    const cmd = document.createElement('code');
    cmd.className = 'gw-enroll-cmd';
    cmd.textContent = info.command || '';
    const actions = document.createElement('div');
    actions.className = 'gw-enroll-actions';
    const copyBtn = document.createElement('button');
    copyBtn.type = 'button';
    copyBtn.className = 'gw-btn primary';
    copyBtn.textContent = 'Copy command';
    copyBtn.onclick = async () => {
      try {
        await navigator.clipboard.writeText(info.command || '');
        copyBtn.textContent = 'Copied';
        setTimeout(() => { if (copyBtn.isConnected) copyBtn.textContent = 'Copy command'; }, 1800);
      } catch (_) {
        copyBtn.textContent = 'Select text above';
      }
    };
    const refreshBtn = document.createElement('button');
    refreshBtn.type = 'button';
    refreshBtn.className = 'gw-btn';
    refreshBtn.textContent = 'Refresh';
    refreshBtn.onclick = () => refreshHosts().catch(() => {});
    actions.append(copyBtn, refreshBtn);
    box.append(lbl, cmd, actions);
    container.append(box);
  }
  function renderEnrollPanel(container) {
    const existing = container.querySelector('.gw-enroll-box');
    if (existing) {
      existing.remove();
      activeEnroll = null;
      return;
    }
    if (activeEnroll && activeEnroll.expiresAt > Date.now() + 15000 && activeEnroll.userId === user?.id) {
      mountEnrollBox(container, activeEnroll);
      return;
    }
    const box = document.createElement('div');
    box.className = 'gw-enroll-box';
    box.innerHTML = '<div class="gw-enroll-label">Generating one-time command…</div>';
    container.append(box);
    api('hosts/enroll', { expected_user_id: user?.id || '' }).then(res => {
      if (!box.isConnected) return;
      activeEnroll = {
        userId: user?.id || '',
        email: res.email || user?.email || '',
        command: res.command || '',
        expiresAt: Date.now() + ((res.expires_in || 900) * 1000),
      };
      mountEnrollBox(container, activeEnroll);
    }).catch(e => {
      if (!box.isConnected) return;
      if (e.status === 409) {
        leave({ reason: 'Your account changed in another tab. Sign in again to continue.' });
        return;
      }
      box.replaceChildren();
      const err = document.createElement('div');
      err.className = 'gw-enroll-err';
      err.textContent = e.status === 429 ? 'Too many requests. Please wait a minute.' : 'Could not create join command. Try again.';
      box.append(err);
    });
  }
  function showHosts() {
    const dialog = $('gwHosts');
    const wrap = $('gwOptions');
    wrap.replaceChildren();
    const workHosts = hosts.filter(isWorkHost);
    const codingHosts = hosts.filter(h => !isWorkHost(h));
    const grouped = workHosts.length > 0 || openRelay;
    const pickAccountHost = h => {
      if (h.host_id === selected?.host_id) { dialog.close(); return; }
      if (!confirmSwitchWithDraft()) return;
      dialog.close();
      leave({host:h.host_id});
    };

    let enrollHostContainer = wrap;
    if (!grouped) {
      wrap.append(...codingHosts.map(h => makeHostOption(h, () => pickAccountHost(h), false)));
    } else {
      if (workHosts.length) {
        const wg = makeGroup('Work');
        wg.append(...workHosts.map(h => makeHostOption(h, () => pickAccountHost(h), true)));
        wrap.append(wg);
      }
      const cg = makeGroup('Code');
      enrollHostContainer = cg;
      if (codingHosts.length) {
        cg.append(...codingHosts.map(h => makeHostOption(h, () => pickAccountHost(h), false)));
      }
      if (canEnroll) {
        const enrollBtn = document.createElement('button');
        enrollBtn.type = 'button';
        enrollBtn.id = 'gwEnrollHost';
        enrollBtn.className = 'gw-btn';
        enrollBtn.textContent = '+ Connect a computer';
        enrollBtn.onclick = () => renderEnrollPanel(cg);
        cg.append(enrollBtn);
      }
      if (codingHosts.length || canEnroll) wrap.append(cg);
    }

    if (!grouped && canEnroll) {
      const enrollBtn = document.createElement('button');
      enrollBtn.type = 'button';
      enrollBtn.id = 'gwEnrollHost';
      enrollBtn.className = 'gw-btn';
      enrollBtn.style.marginTop = '10px';
      enrollBtn.textContent = '+ Connect a computer';
      enrollBtn.onclick = () => renderEnrollPanel(wrap);
      wrap.append(enrollBtn);
    }
    if (canEnroll && activeEnroll && activeEnroll.expiresAt > Date.now() + 15000 && activeEnroll.userId === user?.id) {
      mountEnrollBox(enrollHostContainer, activeEnroll);
    }

    if (openRelay) {
      const pg = makeGroup('Personal computers');
      const personal = readPersonalHosts();
      for (const [id, name] of personal) {
        const opt = document.createElement('button');
        opt.type = 'button';
        opt.className = 'gw-option';
        const lbl = document.createElement('span');
        lbl.textContent = name || id;
        const tag = document.createElement('small');
        tag.textContent = 'Code';
        opt.append(lbl, tag);
        opt.onclick = () => { dialog.close(); enterPersonalMode({personal: id}); };
        pg.append(opt);
      }
      const scanBtn = document.createElement('button');
      scanBtn.type = 'button';
      scanBtn.id = 'gwPersonal';
      scanBtn.className = 'gw-btn';
      scanBtn.textContent = personal.length ? 'Scan QR or open Code' : 'Open Code (Scan QR)';
      scanBtn.onclick = () => { dialog.close(); enterPersonalMode({pair: !personal.length}); };
      pg.append(scanBtn);
      wrap.append(pg);
    }

    if (!dialog.open) dialog.showModal();
  }
  $('gwCancel').onclick = () => $('gwHosts').close();
  $('gwSwitch').onclick = showHosts;
  $('gwUsePersonal').onclick = () => enterPersonalMode({pair: readPersonalHosts().length === 0});
  $('gwWaitingPersonal').onclick = () => enterPersonalMode({pair: readPersonalHosts().length === 0});
  async function refreshHosts(verifySession = true) {
    // Another tab may have replaced the session since the last request.
    if (verifySession && !await checkSession()) return;
    const list = await api('hosts');
    if (leaving) return;
    hosts = list;
    if (selected) bindAccountModeSwitch();
    if ($('gwHosts').open) showHosts();
  }
  function syncModeSwitch(activeMode, available) {
    const sw = $('modeSwitch');
    const head = document.querySelector('#drawerCatalog .drawer-head');
    if (!sw) return;
    sw.hidden = !available;
    if (head) head.classList.toggle('has-mode-switch', !!available);
    if (!available) return;
    $('btnModeCode')?.setAttribute('aria-pressed', String(activeMode === 'code'));
    $('btnModeWork')?.setAttribute('aria-pressed', String(activeMode === 'work'));
  }
  function bindAccountModeSwitch() {
    const workHosts = hosts.filter(isWorkHost);
    const codingHosts = hosts.filter(h => !isWorkHost(h));
    const hasWork = workHosts.length > 0;
    const hasCode = codingHosts.length > 0 || openRelay || canEnroll;
    const available = hasWork && hasCode;
    const activeMode = isWorkHost(selected) ? 'work' : 'code';
    syncModeSwitch(activeMode, available);
    if (!available) return;
    $('btnModeWork').onclick = () => {
      if (isWorkHost(selected)) return;
      if (!confirmSwitchWithDraft()) return;
      const target = workHosts.find(h => h.online) || workHosts[0];
      if (target) leave({host: target.host_id, label: 'Switching to Work…'});
    };
    $('btnModeCode').onclick = () => {
      if (!isWorkHost(selected)) return;
      const target = codingHosts.find(h => h.online) || codingHosts[0];
      if (target) {
        if (!confirmSwitchWithDraft()) return;
        leave({host: target.host_id, label: 'Switching to Code…'});
        return;
      }
      if (openRelay) {
        enterPersonalMode({pair: readPersonalHosts().length === 0});
        return;
      }
      showHosts();
      $('gwEnrollHost')?.click();
    };
  }
  function connected() {
    if (leaving) return;
    $('gwWaiting').hidden = true;
    document.title = selected.name + ' · DXH';
    root.dataset.gateway = 'workspace';
    $('gwMenuEmail').textContent = user.email;
    for (const id of ['hostBar','drawerHostCard']) {
      $(id).setAttribute('aria-controls', 'gwHosts');
      $(id).setAttribute('aria-haspopup', 'dialog');
    }
    bindAccountModeSwitch();
  }
  async function checkSession() {
    const me = await api('auth/me');
    if (leaving) return false;
    if (!me.authenticated || me.user.id !== user.id) {
      leave({reason:'Your session ended. Sign in again to continue.'});
      return false;
    }
    return true;
  }
  async function reconnect() {
    await refreshHosts();
    if (leaving) return false;
    if (hosts.some(h => h.host_id === selected.host_id && h.online)) return true;
    leave({host:selected.host_id});
    return false;
  }
  function account() {
    $('gwAvatar').textContent = (user.name || user.email).slice(0,1).toUpperCase();
    $('gwName').textContent = user.name || 'Signed in';
    $('gwEmailLabel').textContent = user.email;
    $('gwSwitch').hidden = hosts.length < 2 && !canEnroll && !openRelay;
    $('gwWaitingPersonal').hidden = !openRelay;
  }
  function waiting() {
    const seen = selected?.last_seen_at;
    const offline = selected && !selected.online;
    screen(!selected ? 'Waiting for a server' : offline ? selected.name + ' is offline' : 'Connect to ' + selected.name,
      !selected ? 'Your account is active. An administrator can connect a machine using the email address below.'
        : offline ? (seen ? 'Last seen ' + new Date(seen * 1000).toLocaleString() + '.' : 'This server has not connected yet.')
        : 'Check again to open your workspace.', 'waiting');
    $('gwStatus').textContent = !selected ? 'Account registered · No server connected yet' : offline ? 'Server offline' : 'Session ended';
    account();
    banner(notice);
  }
  function schedulePoll() {
    clearTimeout(poll);
    if (!leaving && !stopWorkspace && !document.hidden && !$('gwWaiting').hidden && !notice) poll = setTimeout(() => checkHosts(), 10000);
  }
  document.addEventListener('visibilitychange', schedulePoll);
  async function checkHosts(manual = false) {
    if (checking || leaving || stopWorkspace) return;
    checking = true;
    clearTimeout(poll);
    $('gwCheck').disabled = true;
    if (manual) notice = '';
    try {
      await refreshHosts(!$('gwWaiting').hidden);
      if (leaving) return;
      let savedSession = '', savedMode = '';
      try {
        savedSession = sessionStorage.getItem(selectionKey) || '';
        savedMode = localStorage.getItem(modeKey) || '';
      } catch (_) {}
      selected = hosts.find(h => h.host_id === savedSession)
        || (savedMode === 'code' ? (hosts.find(h => !isWorkHost(h) && h.online) || hosts.find(h => !isWorkHost(h))) : null)
        || (savedMode === 'work' ? (hosts.find(h => isWorkHost(h) && h.online) || hosts.find(isWorkHost)) : null)
        || hosts.find(h => h.online)
        || hosts[0];
      remember(selected?.host_id, selected);
      if (selected?.online && !notice) {
        $('gwHosts').close();
        // Keep account actions available even if a proxy stalls the WS upgrade.
        screen('Connecting to ' + selected.name + '…', '', 'waiting');
        $('gwStatus').hidden = $('gwCheck').hidden = true;
        account();
        startRemote({
          host: selected, connected, reconnect,
          onStop(fn) { stopWorkspace = fn; },
          revoked(reason) { leave({reason:reason || 'Your session ended.'}); },
          choose() {
            showHosts();
            refreshHosts().catch(e => { if (e.status === 401) leave(); });
          },
        });
      } else {
        waiting();
        if (manual) banner(selected ? 'Still offline. We’ll keep checking.' : 'No server yet. We’ll keep checking.', false);
      }
    } catch (e) {
      if (e.status === 401) return leave({reason:'Your session expired. Sign in again.'});
      waiting();
      banner('Could not load servers. Check your connection and try again.');
    } finally {
      checking = false;
      $('gwCheck').disabled = false;
      schedulePoll();
    }
  }
  $('gwCheck').onclick = () => checkHosts(true);

  async function boot() {
    screen('Opening DXH…');
    const callback = gatewayCallback;
    gatewayCallback = null;
    if (callback?.has('magic')) {
      try { await api('auth/magic', {token:callback.get('magic')}); }
      catch (_) { notice = 'This sign-in link has expired or was already used. Request a new code below.'; }
    } else if (callback?.has('auth_error')) {
      const code = callback.get('auth_error');
      notice = code === 'access_denied' ? 'Google sign-in was cancelled. You can try again.'
        : code === 'not_authorized' ? 'This account is not authorized. Contact your administrator.'
        : 'Sign-in failed. Please try again.';
    }
    try {
      const [config, me] = await Promise.all([api('config'), api('auth/me')]);
      providers = config.providers;
      googleCfg = { mode: config.google_mode || '', clientId: config.google_client_id || '' };
      portalTitle = config.title || '';
      openRelay = !!config.open_relay;
      canEnroll = !!config.self_enroll;
      $('gwUsePersonal').hidden = !openRelay;

      // On dual-mode servers (`--open-relay`), allow switching seamlessly into full Normal mode
      // (QR-paired / local LAN / Tailscale coding machines) inside the same installed PWA.
      let wantPersonal = false;
      try { wantPersonal = localStorage.getItem(personalModeKey) === '1'; } catch (_) {}
      const personalLink = location.pathname.startsWith('/r/') || location.hash.startsWith('#workspace=');
      if (openRelay && !callback && (wantPersonal || personalLink)) {
        if (personalLink) {
          try { localStorage.setItem(personalModeKey, '1'); } catch (_) {}
        }
        let personalSel = {};
        try {
          personalSel = JSON.parse(sessionStorage.getItem(personalSelKey) || '{}') || {};
          sessionStorage.removeItem(personalSelKey);
        } catch (_) {}
        delete root.dataset.gateway;
        $('gwPortal')?.remove();
        $('gwAccount')?.remove();
        const acctBtn = $('btnConnectGateway');
        if (acctBtn) {
          acctBtn.textContent = me.authenticated
            ? ('Work & Account · ' + location.host)
            : ('Sign in to Work & Account · ' + location.host);
          acctBtn.onclick = () => enterAccountMode();
        }
        let preferredWorkHostId = '';
        syncModeSwitch('code', true);
        $('btnModeCode').onclick = () => {};
        $('btnModeWork').onclick = () => enterAccountMode(preferredWorkHostId, 'work');
        const renderAccountGroups = async () => {
          const box = $('gwGroups');
          if (!box) return;
          if (!me.authenticated) {
            box.replaceChildren();
            return;
          }
          try {
            const list = await api('hosts');
            const wh = Array.isArray(list)
              ? (list.find(h => isWorkHost(h) && h.online) || list.find(isWorkHost))
              : null;
            preferredWorkHostId = wh ? wh.host_id : '';
            const g = makeGroup('Work & Account · ' + location.host, me.user?.email || '');
            if (Array.isArray(list) && list.length) {
              for (const h of list) {
                g.append(makeHostOption(h, () => enterAccountMode(h.host_id, isWorkHost(h) ? 'work' : 'code'), true));
              }
            } else {
              const btn = document.createElement('button');
              btn.type = 'button';
              btn.className = 'gw-option';
              btn.textContent = 'Open account portal';
              btn.onclick = () => enterAccountMode('', 'work');
              g.append(btn);
            }
            box.replaceChildren(g);
          } catch (_) {
            box.replaceChildren();
          }
        };
        startRemote(null, {
          openLogin: () => enterAccountMode(),
          refreshGroups: () => { renderAccountGroups(); },
          selection: personalSel,
        });
        renderAccountGroups();
        return;
      }

      if (!me.authenticated || callback && notice) {
        remember('');
        signIn(notice);
        $('gwUsePersonal').hidden = !openRelay;
        notice = '';
        return;
      }
      user = me.user;
      await checkHosts();
    } catch (_) {
      screen('Unable to open DXH', 'Check your connection and try again.');
      $('gwRetry').hidden = false;
      $('gwRetry').onclick = boot;
    }
  }
  boot();
}

// Distributed accounts are scoped to this installation. Never accept a path,
// credentials or a replacement API origin supplied by a discovery response.
function gatewayOrigin(value) {
  const raw = String(value || '').trim();
  if (!raw || /[?#@\\\s]/.test(raw)) return '';
  try {
    const input = /^[a-z]+:\/\//i.test(raw) ? raw : 'https://' + raw;
    if (!/^https?:\/\/[^/]+\/?$/i.test(input)) return '';
    const u = new URL(input);
    if (u.origin === location.origin) return '';
    if (u.protocol === 'https:' || u.protocol === 'http:' && ['localhost','127.0.0.1'].includes(u.hostname)) return u.origin;
  } catch (_) {}
  return '';
}

function startDistributed() {
  const $ = id => document.getElementById(id);
  const root = document.documentElement;
  const key = storagePrefix + 'dxh_gateway_accounts';
  const selectionKey = storagePrefix + 'dxh_gateway_selection';
  function read(name, session = false) {
    try { return JSON.parse((session ? sessionStorage : localStorage).getItem(name)); } catch (_) { return null; }
  }
  function accounts() {
    const list = read(key);
    return Array.isArray(list) ? list.filter(a => a?.url && a.url === gatewayOrigin(a.url) && typeof a.token === 'string') : [];
  }
  function save(account, remove = false) {
    const list = accounts().filter(a => a.url !== account.url);
    if (!remove) list.unshift(account);
    if (list.length) localStorage.setItem(key, JSON.stringify(list));
    else localStorage.removeItem(key);
  }
  const callback = gatewayCallback;
  gatewayCallback = null;
  const selection = read(selectionKey, true) || read(selectionKey) || {};
  const personalLink = location.hash.startsWith('#workspace=') || location.pathname.startsWith('/r/');
  const active = !callback && !personalLink && accounts().find(a => a.url === selection.url && a.token);
  let stopWorkspace, poll, leaving = false, checking = false, selected;
  let target = '', providers, googleCfg = {}, portalTitle = '', revision = 0;
  const hostLists = new Map();
  const template = $('gatewayTemplate').content.cloneNode(true);
  const dialog = document.createElement('dialog');
  dialog.id = 'gwDynamic';
  dialog.setAttribute('aria-labelledby', 'gwTitle');
  dialog.append(template.querySelector('.gw-card'));
  const chooser = template.querySelector('#gwHosts');
  document.body.append(dialog, chooser);
  const {screen, banner, signIn} = gatewayCard(loginRequest, () => providers, authenticated, () => new URL(target).host, () => googleCfg, () => portalTitle);

  // Reload across trust boundaries. No drafts, pending requests, callbacks or
  // account-specific session data from the old workspace survive a switch.
  function restart(next = {}) {
    if (leaving) return;
    sessionStorage.setItem(selectionKey, JSON.stringify(next));
    if (next.url) localStorage.setItem(selectionKey, JSON.stringify(next));
    else localStorage.removeItem(selectionKey);
    leaving = true;
    clearTimeout(poll);
    stopWorkspace?.();
    document.querySelectorAll('dialog[open]').forEach(d => d.close());
    root.dataset.gateway = 'portal';
    location.replace(appBase);
  }
  function activate(url, host = '') {
    if (active && url === active.url && host === selected?.host_id) {
      chooser.close();
      return;
    }
    restart({url, host});
  }
  function authenticated(result) {
    if (!result?.ok || !result.token || typeof result.token !== 'string' ||
        typeof result.user?.email !== 'string' || !result.user.email) {
      banner('The gateway returned an invalid sign-in response.');
      return;
    }
    const {email, name} = result.user;
    try {
      save({url:target, token:result.token, email, name:typeof name === 'string' ? name : ''});
      restart({url:target});
    } catch (_) { banner('Allow site storage to save this gateway on your device.'); }
  }
  async function loginRequest(path, body) {
    const attempt = revision;
    try { return await gatewayRequest(path, body, target); }
    finally {
      if (attempt !== revision || leaving) throw new DOMException('Sign-in closed', 'AbortError');
    }
  }
  function openLogin(url = '', message = '') {
    revision++;
    clearTimeout(poll);
    chooser.close();
    screen('Sign in to gateway', 'Enter the server address from your administrator.', 'server');
    $('gwURL').value = url;
    $('gwEmail').value = '';
    $('gwCode').value = '';
    $('gwDismiss').hidden = false;
    $('gwChangeServer').hidden = false;
    banner(message);
    if (!dialog.open) dialog.showModal();
    $('gwURL').focus();
  }
  function dismiss() {
    revision++;
    if (active && root.dataset.gateway === 'portal') {
      waiting();
      schedulePoll();
    } else {
      dialog.close();
      document.title = selected ? selected.name + ' · DXH' : 'DXH remote';
    }
  }
  dialog.oncancel = e => { e.preventDefault(); if (!$('gwDismiss').hidden) dismiss(); };
  dialog.onkeydown = e => e.stopPropagation();
  $('gwDismiss').onclick = dismiss;
  $('gwChangeServer').onclick = () => openLogin(target);
  $('btnConnectGateway').onclick = () => openLogin();
  $('gwServerForm').onsubmit = async e => {
    e.preventDefault();
    target = gatewayOrigin($('gwURL').value);
    if (!target) return banner('Enter an HTTPS gateway address without a path. Localhost also supports HTTP.');
    const button = $('gwServerForm').querySelector('button');
    button.disabled = true;
    button.textContent = 'Checking…';
    banner();
    try {
      const config = await loginRequest('config');
      if (!config?.gateway || !config.providers) return banner('This server is not a DXH gateway.');
      if (!config.public_pwa_enabled) return banner('This gateway does not allow sign-in from the public app.');
      providers = config.providers;
      googleCfg = { mode: config.google_mode || '', clientId: config.google_client_id || '' };
      portalTitle = config.title || '';
      const google = new URL('/api/gateway/auth/google/start', target);
      google.searchParams.set('return_to', location.origin + appBase);
      $('gwGoogle').href = google.href;
      signIn();
      if (providers.email) $('gwEmail').focus();
    } catch (e) {
      if (e.name !== 'AbortError') banner(e.status === 404 || e instanceof SyntaxError
        ? 'This server is not a DXH gateway.' : 'Cannot reach this gateway. Check the URL and whether this app is allowed.');
    } finally { button.disabled = false; button.textContent = 'Continue'; }
  };
  async function handleLink(params) {
    if (params.has('gateway')) return openLogin(params.get('gateway'));
    target = gatewayOrigin(params.get('gw_gateway'));
    const code = params.get('gw_code');
    const error = params.get('gw_error');
    if (!target || error || !/^gwcode_[\w-]+$/.test(code || '')) {
      openLogin(target, error === 'access_denied' ? 'Google sign-in was cancelled.'
        : error === 'not_authorized' ? 'This account is not authorized.' : 'Google sign-in failed. Please try again.');
      return;
    }
    openLogin(target);
    screen('Completing sign-in…', new URL(target).host);
    try { authenticated(await loginRequest('auth/exchange', {code})); }
    catch (e) {
      if (e.name !== 'AbortError') openLogin(target, 'This sign-in link expired or could not be verified. Please try again.');
    }
  }

  function expire(account, reason) {
    if (leaving) return;
    if (accounts().some(a => a.url === account.url && a.token === account.token)) save({...account, token:''});
    hostLists.delete(account.url);
    if (active?.url === account.url) restart({signin:account.url, reason:reason || 'Session expired. Sign in again.'});
  }
  async function logout(account) {
    if (active?.url === account.url) {
      clearTimeout(poll);
      stopWorkspace?.();
      chooser.close();
      root.dataset.gateway = 'portal';
      $('gwDismiss').hidden = true;
      screen('Signing out…');
      if (!dialog.open) dialog.showModal();
    }
    save(account, true);
    hostLists.delete(account.url);
    try { await gatewayRequest('auth/logout', {}, account.url, account.token); } catch (_) {}
    if (active?.url === account.url) restart({url:accounts().find(a => a.token)?.url});
    else refreshGroups();
  }
  async function load(account) {
    try {
      const hosts = await gatewayRequest('hosts', null, account.url, account.token);
      if (!Array.isArray(hosts)) throw new Error('Invalid host list');
      hostLists.set(account.url, hosts);
      return hosts;
    } catch (e) {
      if (e.status === 401) expire(account);
      throw e;
    }
  }
  function button(label, className, action) {
    const b = document.createElement('button');
    b.type = 'button';
    b.textContent = label;
    b.className = className;
    b.onclick = action;
    return b;
  }
  function group(title, email) {
    const el = document.createElement('section');
    el.className = 'gw-group';
    el.innerHTML = '<div class="gw-group-head"><strong></strong></div>';
    const heading = el.querySelector('strong');
    heading.textContent = title;
    if (email) {
      const sub = document.createElement('small');
      sub.textContent = email;
      heading.append(sub);
    }
    return el;
  }
  function renderGroups() {
    const list = active ? $('gwOptions') : $('gwGroups');
    list.replaceChildren();
    for (const account of accounts()) {
      const {url, email, token} = account;
      const section = group(new URL(url).host, email);
      list.append(section);
      section.firstChild.append(token ? button('Sign out', 'gw-link', () => logout(account))
        : button('Sign in', 'gw-link', () => openLogin(url, 'Session expired. Sign in again.')));
      if (!token) continue;
      const hosts = hostLists.get(url);
      if (!hosts?.length) {
        const label = hosts === null ? 'Unable to reach server · Retry' : hosts ? 'Waiting for a server' : 'Checking servers…';
        section.append(button(label, 'gw-option', () => activate(url)));
      }
      for (const host of hosts || []) {
        const item = button('', 'gw-option' + (host.online ? ' online' : ''), () => activate(url, host.host_id));
        item.innerHTML = '<span></span><small></small>';
        item.firstChild.textContent = host.name;
        item.lastChild.textContent = host.online ? 'Online' : 'Offline';
        item.setAttribute('aria-current', String(url === active?.url && host.host_id === selected?.host_id));
        section.append(item);
      }
    }
    if (!active) return;
    const personal = group('Personal computers');
    const paired = read(storagePrefix + 'dxh_remote_hosts_v1');
    const workspace = read(storagePrefix + 'dxh_workspace_v1');
    const names = new Map(Array.isArray(workspace?.labels) ? workspace.labels.filter(Array.isArray) : []);
    for (const h of Array.isArray(paired) ? paired : []) {
      if (h?.tunnelId) names.set(h.tunnelId, h.hostName);
    }
    for (const [id, name] of names) {
      personal.append(button(name || id, 'gw-option', () => restart({personal:id})));
    }
    if (names.size) list.append(personal);
    const add = button('Sign in to gateway', 'gw-btn', () => openLogin());
    add.id = 'gwAdd';
    const pair = names.size ? button('Scan QR or paste link', 'gw-btn', () => restart({pair:true}))
      : button('Back to welcome', 'gw-btn', () => restart());
    pair.id = 'gwPersonal';
    list.append(add, pair);
  }
  function refreshGroups() {
    renderGroups();
    for (const a of accounts()) {
      if (!a.token) continue;
      load(a).catch(() => hostLists.set(a.url, null)).finally(renderGroups);
    }
  }
  function choose() {
    refreshGroups();
    chooser.showModal();
  }
  $('gwCancel').onclick = () => chooser.close();
  $('gwSwitch').onclick = choose;
  $('gwCheck').onclick = () => check(true);

  function waiting() {
    const offline = selected && !selected.online;
    screen(offline ? selected.name + ' is offline' : selected ? 'Connecting to ' + selected.name + '…' : 'Waiting for a server',
      selected ? '' : 'Ask your administrator to connect a computer to this account.', 'waiting');
    $('gwStatus').textContent = offline ? 'Server offline' : selected ? 'Connecting' : 'Account registered';
    $('gwDestination').hidden = false;
    $('gwDismiss').hidden = true;
    $('gwDestination').textContent = active.url;
    $('gwAvatar').textContent = (active.name || active.email).slice(0,1).toUpperCase();
    $('gwName').textContent = active.name || 'Signed in';
    $('gwEmailLabel').textContent = active.email;
    $('gwSwitch').hidden = false;
    $('gwCheck').hidden = !!stopWorkspace;
    if (!dialog.open) dialog.showModal();
  }
  function schedulePoll() {
    clearTimeout(poll);
    if (!leaving && !stopWorkspace && !document.hidden && !$('gwWaiting').hidden) poll = setTimeout(check, 10000);
  }
  async function reconnect() {
    const hosts = await load(active);
    if (hosts.some(h => h.host_id === selected.host_id && h.online)) return true;
    restart({url:active.url, host:selected.host_id});
    return false;
  }
  async function check(manual = false) {
    if (leaving || checking || stopWorkspace) return;
    checking = true;
    clearTimeout(poll);
    $('gwCheck').disabled = true;
    const attempt = revision;
    try {
      const hosts = await load(active);
      if (leaving || attempt !== revision) return;
      selected = hosts.find(h => h.host_id === selection.host) || hosts.find(h => h.online) || hosts[0];
      waiting();
      if (selected && selection.host !== selected.host_id) {
        selection.host = selected.host_id;
        sessionStorage.setItem(selectionKey, JSON.stringify(selection));
        localStorage.setItem(selectionKey, JSON.stringify(selection));
      }
      if (!selected?.online) {
        if (manual) banner(selected ? 'Still offline. We’ll keep checking.' : 'No server yet. We’ll keep checking.', false);
        return;
      }
      $('gwCheck').hidden = true;
      startRemote({
        host:selected, url:active.url, token:active.token, choose, reconnect,
        onStop(fn) { stopWorkspace = fn; },
        revoked(reason) { expire(active, reason); },
        connected() {
          if (leaving) return;
          if (!$('gwWaiting').hidden) dialog.close();
          root.dataset.gateway = 'workspace';
          document.title = selected.name + ' · DXH';
        },
      });
    } catch (_) {
      if (!leaving && attempt === revision) {
        waiting();
        banner('Could not load servers. Check your connection and try again.');
      }
    } finally {
      checking = false;
      $('gwCheck').disabled = false;
      schedulePoll();
    }
  }

  window.addEventListener('hashchange', () => {
    const params = takeGatewayFragment();
    if (params) handleLink(params);
  });
  if (active) {
    root.dataset.gateway = 'portal';
    screen('Opening gateway…', new URL(active.url).host);
    dialog.showModal();
    $('headerActions').append(template.querySelector('#gwAccount'));
    $('gwMenuEmail').textContent = active.email;
    $('gwMenuLogout').onclick = $('gwLogout').onclick = () => logout(active);
    for (const id of ['hostBar','drawerHostCard']) {
      $(id).setAttribute('aria-controls', 'gwHosts');
      $(id).setAttribute('aria-haspopup', 'dialog');
    }
    window.addEventListener('pagehide', () => { clearTimeout(poll); stopWorkspace?.(); });
    window.addEventListener('pageshow', event => { if (event.persisted) location.reload(); });
    window.addEventListener('storage', e => {
      if (e.key === key && !accounts().some(a => a.url === active.url && a.token === active.token)) restart();
    });
    document.addEventListener('visibilitychange', schedulePoll);
    check();
  } else {
    try {
      sessionStorage.removeItem(selectionKey);
      if (personalLink) localStorage.removeItem(selectionKey);
    } catch (_) {}
    startRemote(null, {openLogin, refreshGroups, selection});
    if (callback) handleLink(callback);
    else if (selection.signin) openLogin(selection.signin, selection.reason);
  }
}

