  // Pure-JS SHA-256 + HMAC-SHA256 so relay auth tokens work even on plain HTTP LAN
  // (where window.crypto.subtle is unavailable), keeping the raw secret off the wire.
  function utf8Bytes(str) {
    if (typeof TextEncoder !== 'undefined') return new TextEncoder().encode(str);
    const out = [];
    for (let i = 0; i < str.length; i++) {
      let c = str.charCodeAt(i);
      if (c < 0x80) out.push(c);
      else if (c < 0x800) out.push(0xc0 | (c >> 6), 0x80 | (c & 0x3f));
      else out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f));
    }
    return new Uint8Array(out);
  }
  const SHA256_K = new Uint32Array([
    0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,
    0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,
    0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,
    0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,
    0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,
    0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,
    0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,
    0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2,
  ]);
  function sha256Bytes(msg) {
    const bitLen = msg.length * 8;
    const padLen = ((msg.length + 9 + 63) & ~63);
    const buf = new Uint8Array(padLen);
    buf.set(msg);
    buf[msg.length] = 0x80;
    const dv = new DataView(buf.buffer);
    dv.setUint32(padLen - 8, Math.floor(bitLen / 0x100000000), false);
    dv.setUint32(padLen - 4, bitLen >>> 0, false);
    let h0 = 0x6a09e667, h1 = 0xbb67ae85, h2 = 0x3c6ef372, h3 = 0xa54ff53a;
    let h4 = 0x510e527f, h5 = 0x9b05688c, h6 = 0x1f83d9ab, h7 = 0x5be0cd19;
    const w = new Uint32Array(64);
    for (let off = 0; off < padLen; off += 64) {
      for (let i = 0; i < 16; i++) w[i] = dv.getUint32(off + i * 4, false);
      for (let i = 16; i < 64; i++) {
        const s0 = ((w[i-15] >>> 7) | (w[i-15] << 25)) ^ ((w[i-15] >>> 18) | (w[i-15] << 14)) ^ (w[i-15] >>> 3);
        const s1 = ((w[i-2] >>> 17) | (w[i-2] << 15)) ^ ((w[i-2] >>> 19) | (w[i-2] << 13)) ^ (w[i-2] >>> 10);
        w[i] = (w[i-16] + s0 + w[i-7] + s1) >>> 0;
      }
      let a = h0, b = h1, c = h2, d = h3, e = h4, f = h5, g = h6, h = h7;
      for (let i = 0; i < 64; i++) {
        const S1 = ((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7));
        const ch = (e & f) ^ ((~e) & g);
        const t1 = (h + S1 + ch + SHA256_K[i] + w[i]) >>> 0;
        const S0 = ((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10));
        const maj = (a & b) ^ (a & c) ^ (b & c);
        const t2 = (S0 + maj) >>> 0;
        h = g; g = f; f = e; e = (d + t1) >>> 0; d = c; c = b; b = a; a = (t1 + t2) >>> 0;
      }
      h0 = (h0 + a) >>> 0; h1 = (h1 + b) >>> 0; h2 = (h2 + c) >>> 0; h3 = (h3 + d) >>> 0;
      h4 = (h4 + e) >>> 0; h5 = (h5 + f) >>> 0; h6 = (h6 + g) >>> 0; h7 = (h7 + h) >>> 0;
    }
    const out = new Uint8Array(32);
    const ov = new DataView(out.buffer);
    ov.setUint32(0, h0, false); ov.setUint32(4, h1, false); ov.setUint32(8, h2, false); ov.setUint32(12, h3, false);
    ov.setUint32(16, h4, false); ov.setUint32(20, h5, false); ov.setUint32(24, h6, false); ov.setUint32(28, h7, false);
    return out;
  }
  function hmacSha256(keyStr, msgStr) {
    let k = utf8Bytes(keyStr);
    if (k.length > 64) k = sha256Bytes(k);
    const ipad = new Uint8Array(64), opad = new Uint8Array(64);
    for (let i = 0; i < 64; i++) {
      const b = i < k.length ? k[i] : 0;
      ipad[i] = b ^ 0x36;
      opad[i] = b ^ 0x5c;
    }
    const msg = utf8Bytes(msgStr);
    const inner = new Uint8Array(64 + msg.length);
    inner.set(ipad); inner.set(msg, 64);
    const ih = sha256Bytes(inner);
    const outer = new Uint8Array(96);
    outer.set(opad); outer.set(ih, 64);
    return sha256Bytes(outer);
  }
  function bytesToB64(bytes) {
    let bin = '';
    for (let i = 0; i < bytes.length; i += 8192) {
      bin += String.fromCharCode(...bytes.subarray(i, i + 8192));
    }
    return btoa(bin);
  }
  function bytesToB64URL(bytes) {
    return bytesToB64(bytes).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  }
  function b64ToBytes(b64) {
    const bin = atob(b64);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  }
  function deriveRelayAuthToken(sec) {
    return bytesToB64URL(hmacSha256(sec, 'dxh-relay-auth-v1'));
  }
  function hasWebCrypto() {
    return typeof crypto !== 'undefined' && !!crypto.subtle && typeof crypto.getRandomValues === 'function';
  }
  let cachedE2ESecret = '';
  let cachedE2EKeyPromise = null;
  function getE2EKey(sec) {
    if (!hasWebCrypto() || !sec) return null;
    if (cachedE2ESecret === sec && cachedE2EKeyPromise) return cachedE2EKeyPromise;
    cachedE2ESecret = sec;
    const rawKey = hmacSha256(sec, 'dxh-e2e-aes256-v1');
    cachedE2EKeyPromise = crypto.subtle.importKey('raw', rawKey, { name: 'AES-GCM' }, false, ['encrypt', 'decrypt']);
    return cachedE2EKeyPromise;
  }
  async function encryptE2EEnvelope(sec, obj) {
    const key = await getE2EKey(sec);
    const iv = crypto.getRandomValues(new Uint8Array(12));
    const plain = utf8Bytes(JSON.stringify(obj));
    const ctBuf = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, key, plain);
    return { type: 'e2e', iv: bytesToB64(iv), ct: bytesToB64(new Uint8Array(ctBuf)) };
  }
  async function decryptE2EEnvelope(sec, msg) {
    const key = await getE2EKey(sec);
    const iv = b64ToBytes(msg.iv || '');
    const ct = b64ToBytes(msg.ct || '');
    const plainBuf = await crypto.subtle.decrypt({ name: 'AES-GCM', iv }, key, ct);
    return JSON.parse(new TextDecoder().decode(plainBuf));
  }

  let heartbeatTimer = null;
  let pongDeadlineTimer = null;
  let connectSeq = 0;
  let pendingAttempts = [];
  let relayHeadStartTimer = null;
  let relayConnectTimer = null;

  function detachAndCloseWS(ws) {
    if (!ws) return;
    ws.onopen = null;
    ws.onmessage = null;
    ws.onerror = null;
    ws.onclose = null;
    try { ws.close(); } catch (_) {}
  }

  function clearRelayConnectTimer() {
    clearTimeout(relayHeadStartTimer);
    relayHeadStartTimer = null;
    clearTimeout(relayConnectTimer);
    relayConnectTimer = null;
  }

  function cancelPendingConnect() {
    connectSeq++;
    clearTimeout(reconnectTimer);
    reconnectTimer = null;
    clearRelayConnectTimer();
    if (pendingAttempts.length > 0) {
      const old = pendingAttempts;
      pendingAttempts = [];
      for (const a of old) detachAndCloseWS(a.ws);
    }
  }

  function stopHeartbeat() {
    clearInterval(heartbeatTimer);
    heartbeatTimer = null;
    clearTimeout(pongDeadlineTimer);
    pongDeadlineTimer = null;
  }
  function markSocketAlive() {
    state.heardAt = Date.now();
    clearTimeout(pongDeadlineTimer);
    pongDeadlineTimer = null;
  }
  // Immediately detach a dead or hung WebSocket without waiting for mobile browsers'
  // slow TCP FIN / CLOSING onclose callbacks (common after flight mode / network switches).
  function forceDropSocket(ws, opts) {
    const o = opts || {};
    cancelPendingConnect();
    stopHeartbeat();
    clearDirectProbe();
    closeVoice('Connection changed. Dictation stopped.');
    const target = ws || state.ws;
    if (target) {
      if (state.ws === target) {
        state.ws = null;
        interruptFileTransfers();
      }
      detachAndCloseWS(target);
    }
    const wasConnected = state.connected;
    state.connected = false;
    state.connRoute = '';
    state.wsDialStartedAt = 0;
    resetPreviews();
    resetSentImageRequests();
    outboxDisconnected();
    if (wasConnected && !o.quiet) {
      state.pendingNoteSave = null;
      if (state.pendingCreateTask) {
        state.pendingCreateTask = null;
        if (elNew.classList.contains('open')) {
          showNewSheetError('Connection lost — try again when reconnected');
        } else {
          syncNewSheetUI();
        }
      }
    }
    updateHostUI();
    updateComposerState();
  }
  function forceReconnectNow(toastMsg) {
    if (state.revoked || !tunnelId || (!gateway && !secret)) {
      openConnectSheet();
      return;
    }
    state.netOffline = typeof navigator !== 'undefined' && navigator.onLine === false;
    state.reconnectAttempt = 0;
    state.directSkipUntil = 0;
    state.hostGone = false;
    clearTimeout(reconnectTimer);
    reconnectTimer = null;
    forceDropSocket(state.ws, { quiet: true });
    if (toastMsg) showToast(toastMsg);
    connect();
  }
  function sendPingProbe(timeoutMs) {
    const ws = state.ws;
    if (!ws || ws.readyState !== WebSocket.OPEN) {
      if (state.connected && !state.revoked) {
        forceDropSocket(ws);
        state.directSkipUntil = 0;
        connect();
      }
      return;
    }
    try {
      ws.send(JSON.stringify({ type: 'ping' }));
    } catch (_) {
      forceDropSocket(ws);
      state.directSkipUntil = 0;
      connect();
      return;
    }
    clearTimeout(pongDeadlineTimer);
    const unsent = ws.bufferedAmount;
    // A pong can wait behind a file chunk. The transfer has its own deadline.
    if (fileRequests.size) timeoutMs = FILE_CHUNK_TIMEOUT;
    pongDeadlineTimer = setTimeout(() => {
      if (state.ws === ws) {
        if (ws.bufferedAmount !== unsent) { // an image is still going out, so it isn't dead
          sendPingProbe(timeoutMs);
          return;
        }
        forceDropSocket(ws, { quiet: true });
        state.directSkipUntil = 0;
        state.reconnectAttempt = 0;
        connect();
      }
    }, timeoutMs || 6000);
  }
  function startHeartbeat() {
    stopHeartbeat();
    heartbeatTimer = setInterval(() => {
      if (state.connected && state.ws && state.ws.readyState === WebSocket.OPEN) {
        sendPingProbe(6000);
      }
    }, 20000);
  }

  let sendChain = Promise.resolve();
  // What a tap asks for and nothing else would show failing.
  const TAPPED = new Set(['respond_input', 'cancel_turn', 'send_queued_now', 'cancel_queued', 'set_permission', 'set_model',
    'rename_task', 'switch_harness', 'compact', 'clear', 'review', 'supervise', 'sub', 'toggle_folder_pin', 'mark_unread']);
  function sendWS(obj) {
    const ws = state.ws;
    if (!ws || ws.readyState !== WebSocket.OPEN) {
      if (TAPPED.has(obj?.type)) showToast('Not connected — try again in a moment');
      return false;
    }
    if (state.connRoute === 'relay' && state.e2eEnabled && obj && obj.type !== 'ping' && obj.type !== 'auth' && hasWebCrypto()) {
      const sec = secret;
      sendChain = sendChain.then(async () => {
        if (state.ws !== ws || ws.readyState !== WebSocket.OPEN) return;
        const enc = await encryptE2EEnvelope(sec, obj);
        if (state.ws === ws && ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify(enc));
        }
      }).catch(() => {});
      return true;
    }
    ws.send(JSON.stringify(obj));
    return true;
  }

  let directProbeWS = null;
  let directProbeTimer = null;

  function clearDirectProbe() {
    clearTimeout(directProbeTimer);
    directProbeTimer = null;
    if (directProbeWS) {
      const p = directProbeWS;
      directProbeWS = null;
      detachAndCloseWS(p);
    }
  }

  function formatHostName(rawName, tid) {
    const clean = String(rawName || '').trim();
    if (clean) {
      const stripped = clean.replace(/\.local\.?$/i, '');
      return stripped || clean;
    }
    if (tid) return 'Host ' + tid.slice(0, 8);
    return 'No host';
  }

  function getCurrentHostStatus() {
    if (!tunnelId || (!gateway && !secret)) {
      return { status: 'none', dotCls: '', stateText: workspaceKey ? 'Workspace' : 'Not paired', stateCls: '' };
    }
    if (state.netOffline) {
      return { status: 'offline', dotCls: 'down', stateText: 'Phone offline', stateCls: 'down' };
    }
    if (state.revoked) {
      return { status: 'revoked', dotCls: 'down', stateText: 'Link revoked', stateCls: 'down' };
    }
    if (state.connected && state.hostOnline) {
      const isDirect = state.connRoute === 'direct';
      return {
        status: 'online',
        dotCls: 'up',
        stateText: gateway ? 'Gateway' : isDirect ? 'Direct' : 'Relay',
        stateCls: isDirect ? 'direct' : 'relay',
      };
    }
    if (state.connected || state.hostGone) {
      return { status: 'offline', dotCls: 'down', stateText: 'Offline', stateCls: 'down' };
    }
    return {
      status: 'connecting',
      dotCls: 'connecting',
      stateText: state.reconnectAttempt > 0 ? 'Reconnecting…' : 'Connecting…',
      stateCls: 'warn',
    };
  }

  function getHostEffectiveStatus(h) {
    if (state.netOffline || !h || !h.tunnelId) return { status: 'unknown', route: '' };
    if (machines.has(h.tunnelId) && (h.tunnelId !== tunnelId || !state.connected)) return { status: workspaceStatus(h), route: '' };
    if (h.tunnelId === tunnelId) {
      const cur = getCurrentHostStatus();
      return {
        status: cur.status,
        route: state.connected && state.hostOnline ? state.connRoute : '',
        label: cur.stateText,
      };
    }
    const info = state.hostHealth[h.tunnelId];
    if (!info) return { status: state.hostProbeInFlight ? 'checking' : 'unknown', route: '' };
    return info;
  }

  function getSavedHostsSummary() {
    const hosts = availableHosts();
    let up = 0;
    let known = 0;
    for (const h of hosts) {
      const eff = getHostEffectiveStatus(h);
      if (eff.status === 'online') { up++; known++; }
      else if (eff.status === 'offline' || eff.status === 'revoked') { known++; }
    }
    return { total: hosts.length, up, known };
  }

  function updateHostUI() {
    renderMachines();
    renderVisitArrows();
    if (elNew.classList.contains('open')) updateMachinePicker();
    const cur = getCurrentHostStatus();
    const rawName = state.hostName || ((availableHosts().find(h => h.tunnelId === tunnelId) || {}).hostName) || '';
    const displayName = machines.has(tunnelId) ? machineName(machines.get(tunnelId)) : formatHostName(rawName, tunnelId);
    const bar = $('hostBar');
    const status = cur.status === 'online' ? 'Online · ' + cur.stateText : cur.stateText;
    bar.title = displayName + ' · ' + status;
    bar.setAttribute('aria-label', 'Switch host · ' + bar.title);
    $('hostBarDot').className = 'host-dot ' + cur.dotCls;
    $('hostBarName').textContent = displayName;
    const barState = $('hostBarState');
    barState.className = cur.stateCls;
    barState.textContent = cur.stateText;
    // Only show the second-line status text in the header when disconnected/reconnecting;
    // when online, the green dot suffices and tapping opens the Hosts sheet with full details.
    bar.classList.toggle('has-state', cur.status !== 'online');

    const card = $('drawerHostCard');
    card.title = displayName + ' · ' + cur.stateText + ' · Switch host';
    card.setAttribute('aria-label', 'Sessions · ' + card.title);
    $('drawerHostDot').className = 'host-dot ' + cur.dotCls;
    $('hostLabel').textContent = displayName;
    if (elConnect && elConnect.classList.contains('open')) {
      renderSavedHosts();
    }
  }

  function updateRouteUI() {
    updateHostUI();
  }

  let hostProbeSeq = 0;
  async function probeDirectHealth(directUrl, timeoutMs) {
    const clean = String(directUrl || '').trim().replace(/\/+$/, '');
    if (!clean) return false;
    try {
      const u = new URL(clean);
      if (location.protocol === 'https:' && u.protocol === 'http:') return false;
      const ctrl = typeof AbortController !== 'undefined' ? new AbortController() : null;
      const timer = ctrl ? setTimeout(() => ctrl.abort(), timeoutMs || 2200) : null;
      const resp = await fetch(`${u.origin}/healthz`, {
        method: 'GET',
        cache: 'no-store',
        signal: ctrl ? ctrl.signal : undefined,
      });
      if (timer) clearTimeout(timer);
      return !!(resp && resp.ok);
    } catch (_) {
      return false;
    }
  }

  function hasOtherSavedHosts() {
    return loadSavedHosts().some(h => h.tunnelId !== tunnelId && !machines.has(h.tunnelId));
  }

  async function probeSavedHosts() {
    const hosts = loadSavedHosts().filter(h => !machines.has(h.tunnelId));
    if (hosts.length === 0) return;
    if (typeof navigator !== 'undefined' && navigator.onLine === false) {
      state.netOffline = true;
      updateHostUI();
      return;
    }
    const seq = ++hostProbeSeq;
    state.hostProbeInFlight = true;

    // Batch status requests per relay. Never include a different relay's tokens.
    const groups = new Map();
    const relayResults = new Map();
    for (const h of hosts) {
      const origin = hosted ? h.relay : defaultRelay;
      if (!groups.has(origin)) groups.set(origin, []);
      groups.get(origin).push(h);
    }
    await Promise.all(Array.from(groups, async ([origin, group]) => {
      const ctrl = new AbortController();
      const timer = setTimeout(() => ctrl.abort(), 4000);
      try {
        const resp = await fetch(origin + '/api/hosts/status', {
          method: 'POST', credentials: 'omit', referrerPolicy: 'no-referrer',
          cache: 'no-store', redirect: 'error', signal: ctrl.signal,
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ hosts: group.map(h => ({
            tunnel_id: h.tunnelId, token: deriveRelayAuthToken(h.secret),
          })) }),
        });
        if (!resp.ok) return;
        const data = await resp.json();
        const results = Array.isArray(data.results) ? data.results : data.hosts;
        if (!Array.isArray(results)) return;
        for (const item of results) {
          if (item && group.some(h => h.tunnelId === item.tunnel_id)) relayResults.set(item.tunnel_id, item);
        }
      } catch (_) {
        // Fall back to the direct route for this group.
      } finally { clearTimeout(timer); }
    }));

    if (seq !== hostProbeSeq) return;

    const now = Date.now();
    const directCandidates = [];
    let hostsModified = false;
    const savedCopy = loadSavedHosts();
    const knownHarnesses = ['agy', 'codex', 'claude'];
    for (const h of hosts) {
      const curSaved = savedCopy.find(x => x.tunnelId === h.tunnelId);
      // Skip stale responses if this host's credential rotated while the poll was in flight.
      if (!curSaved || curSaved.secret !== h.secret || curSaved.relay !== h.relay) continue;
      const r = relayResults.get(h.tunnelId);
      if (r) {
        const prev = state.hostHealth[h.tunnelId] || {};
        const status = r.status === 'online' ? 'online' : (r.status === 'revoked' ? 'revoked' : 'offline');
        const hostName = r.peer_name || r.host_name || h.hostName || prev.hostName || '';
        const dxhVersion = typeof r.dxh_version === 'string' ? r.dxh_version.replace(/^v/i, '') : (prev.dxhVersion || '');
        const harnesses = Array.isArray(r.harnesses)
          ? r.harnesses.map(x => String(x || '').toLowerCase()).filter(x => knownHarnesses.includes(x))
          : (prev.harnesses || []);
        const offlineSec = Number(r.offline_sec) > 0 ? Number(r.offline_sec) : 0;
        const sessionCount = Number(r.session_count) > 0 ? Number(r.session_count) : 0;
        const runningCount = Number(r.running_count) > 0 ? Number(r.running_count) : 0;
        const needsInputCount = Number(r.needs_input_count) > 0 ? Number(r.needs_input_count) : 0;
        state.hostHealth[h.tunnelId] = {
          status,
          route: status === 'online' ? 'relay' : '',
          hostName,
          dxhVersion,
          harnesses,
          sessionCount,
          runningCount,
          needsInputCount,
          offlineSec,
          checkedAt: now,
        };
        const freshName = r.peer_name || r.host_name || '';
        if (freshName && freshName !== curSaved.hostName) {
          curSaved.hostName = freshName;
          hostsModified = true;
        }
        if (status === 'offline' && h.directUrl) {
          directCandidates.push(h);
        }
      } else if (h.directUrl) {
        directCandidates.push(h);
      } else {
        state.hostHealth[h.tunnelId] = {
          status: 'unknown',
          route: '',
          hostName: h.hostName || '',
          checkedAt: now,
        };
      }
    }
    if (hostsModified) writeSavedHosts(savedCopy);

    if (directCandidates.length > 0) {
      await Promise.all(directCandidates.map(async h => {
        const up = await probeDirectHealth(h.directUrl, 2200);
        if (seq !== hostProbeSeq) return;
        if (up) {
          state.hostHealth[h.tunnelId] = {
            status: 'online',
            route: 'direct',
            hostName: h.hostName || '',
            checkedAt: Date.now(),
          };
        } else if (!relayResults.has(h.tunnelId)) {
          state.hostHealth[h.tunnelId] = {
            status: 'unknown',
            route: '',
            hostName: h.hostName || '',
            checkedAt: Date.now(),
          };
        }
      }));
    }

    if (seq !== hostProbeSeq) return;
    state.hostProbeInFlight = false;
    state.hostProbeAt = Date.now();
    updateHostUI();
    wakeEnrollments();
  }

  function buildDirectWSURL(baseUrl, tid) {
    const raw = String(baseUrl || '').trim();
    if (!raw || !tid) return '';
    try {
      const u = new URL(raw);
      if (location.protocol === 'https:' && u.protocol === 'http:') return '';
      const wsProto = u.protocol === 'https:' ? 'wss:' : 'ws:';
      return `${wsProto}//${u.host}/ws/client?tunnel=${encodeURIComponent(tid)}`;
    } catch (_) {
      return '';
    }
  }

  function switchConnection(newTid, newSec, origin = '', opts = null) {
    if (gateway) return;
    const saved = availableHosts().find(h => h.tunnelId === newTid && h.secret === newSec && (!origin || !hosted || h.relay === origin));
    const nextRelay = hosted && newTid ? (origin || saved?.relay) : defaultRelay;
    if (hosted && newTid && !validRelay(nextRelay)) {
      showToast('Scan the full HTTPS link from DXH');
      return;
    }
    workspaceTarget = null;
    const hostChanged = newTid !== tunnelId || newSec !== secret || nextRelay !== relayOrigin;
    clearTimeout(reconnectTimer);
    reconnectTimer = null;
    if (!opts?.keepCatalogFilters && tunnelId && machineFilter && machineFilter !== newTid) machineFilter = '';
    if (hostChanged) {
      stashDraft();
      state.manualUnreadTaskId = '';
      state.lastSentSeenKey = '';
    }
    forceDropSocket(state.ws, { quiet: true });
    relayOrigin = nextRelay;
    tunnelId = newTid;
    secret = newSec;
    try {
      if (typeof history !== 'undefined' && history.replaceState) {
        history.replaceState(null, '', hosted || !tunnelId || machines.has(tunnelId) ? appBase : '/r/' + encodeURIComponent(tunnelId));
      }
    } catch (_) {}
    upsertSavedHost(tunnelId, secret, '');
    state.connected = false;
    state.hostOnline = false;
    state.revoked = false;
    state.hostGone = false;
    state.hostName = (saved && saved.hostName) || '';
    state.directUrl = (saved && saved.directUrl) || '';
    state.connRoute = '';
    state.directSkipUntil = 0;
    updateHostUI();
    state.bootId = '';
    state.sessions = [];
    state.hqTopics = [];
    hqRequests.clear();
    state.cronJobs = [];
    cronRequests.clear();
    resetCron();
    $('cronNotice').hidden = true;
    fileIndexes.clear();
    hqHidden.clear();
    lastCatalogTaskId = '';
    state.folders = [];
    state.pinnedFolders = [];
    state.archivedFolders = [];
    state.supervisors = [];
    state.parked = [];
    state.usage = [];
    state.usageLoading = false;
    state.usageUpdatedAt = 0;
    state.models = {};
    state.modelsLoading = false;
    state.controlsModelOptions = [];
    applyWorkMode(null);
    state.pendingNoteSave = null;
    state.pendingCreateTask = null;
    state.confirmCreateFolder = null;
    state.noteEditID = '';
    $('noteQuickInput').value = '';
    $('noteEditInput').value = '';
    const restoredView = (opts && opts.skipRestoreTask) ? { taskId: '', folder: '' } : loadHostView(newTid);
    state.selectedTaskId = restoredView.taskId;
    state.pendingSelectTaskId = restoredView.taskId;
    if (!workspaceKey && !opts?.keepCatalogFilters) {
      state.selectedFolder = restoredView.folder;
    }
    state.keepEmptyFolder = '';
    state.drawerFolderOrder = null;
    state.pendingKillIds.clear();
    state.task = null;
    state.reconnectAttempt = 0;
    state.renderedSignature = '';
    state.renderedTaskId = '';
    state.renderedTurnSigs = [];
    clearSentImageCache();
    state.renderedInputKey = '';
    state.renderedSessionsSig = '';
    state.renderedDrawerMode = '';
    state.renderedNotesSig = '';
    state.userScrolledUp = false;
    state.hasNewBelow = false;
    state.scrollByTask = {};
    updateJumpBottomUI();
    if (!(opts && opts.keepDrawerOpen)) closeOverlays();
    renderAll();
    connect();
  }

  function scheduleReconnect(wasConnected, droppedRoute, timeoutMsg) {
    if (state.revoked) return;
    if (typeof navigator !== 'undefined' && navigator.onLine === false) {
      state.netOffline = true;
      updateHostUI();
      setBanner('Phone is offline — will reconnect when back online', false, true, true);
      return;
    }
    state.reconnectAttempt++;
    const cap = state.hostGone ? 12000 : 6000;
    const delay = (state.reconnectAttempt === 1 && (wasConnected || droppedRoute === 'direct'))
      ? 150
      : Math.min(cap, 450 * Math.pow(1.5, Math.min(state.reconnectAttempt - 1, 8)));
    const hName = formatHostName(state.hostName, tunnelId);
    const msg = timeoutMsg || (state.hostGone
      ? `${hName} is down — reconnecting automatically…`
      : `Disconnected from ${hName} — reconnecting…`);
    setBanner(msg, false, state.hostGone || state.reconnectAttempt >= 2, true);
    clearTimeout(reconnectTimer);
    reconnectTimer = setTimeout(connect, delay);
  }

  function attachActiveSocket(ws, route) {
    state.ws = ws;
    state.connRoute = route;
    state.e2eEnabled = false;
    state.voiceStatus = '';
    markSocketAlive();
    let recvChain = Promise.resolve();

    ws.onmessage = ev => {
      if (state.ws !== ws) return;
      markSocketAlive();
      let msg;
      try { msg = JSON.parse(ev.data); } catch (_) { return; }
      if (msg.type === 'pong') return;
      if (msg.type === 'transcription_result' && route !== 'direct') return;
      if (msg.type === 'e2e') {
        const sec = secret;
        recvChain = recvChain.then(async () => {
          if (state.ws !== ws) return;
          const inner = await decryptE2EEnvelope(sec, msg);
          if (state.ws === ws) handleMessage(inner, true);
        }).catch(() => {});
        return;
      }
      recvChain = recvChain.then(() => {
        if (state.ws === ws) handleMessage(msg);
      });
    };

    ws.onclose = () => {
      if (state.ws !== ws) return;
      closeVoice('Connection lost. Dictation stopped.');
      clearRelayConnectTimer();
      stopHeartbeat();
      resetSentImageRequests();
      outboxDisconnected();
      state.pendingNoteSave = null;
      if (state.pendingCreateTask) {
        state.pendingCreateTask = null;
        if (elNew.classList.contains('open')) {
          showNewSheetError('Connection lost — try again when reconnected');
        } else {
          syncNewSheetUI();
        }
      }
      clearDirectProbe();
      const droppedRoute = state.connRoute;
      const wasConnected = state.connected;
      state.ws = null;
      interruptFileTransfers();
      state.connected = false;
      state.connRoute = '';
      state.wsDialStartedAt = 0;
      resetPreviews();
      updateHostUI();
      updateComposerState();
      if (state.revoked) return;
      if (droppedRoute === 'direct') {
        state.directSkipUntil = Date.now() + 8000;
      } else if (droppedRoute === 'relay' && !wasConnected) {
        state.directSkipUntil = 0;
      }
      scheduleReconnect(wasConnected, droppedRoute, '');
    };
  }

  let gatewayDialed = false;
  async function connectGateway(seq) {
    try {
      if (gatewayDialed && !await gateway.reconnect()) return;
      if (seq !== connectSeq || state.revoked) return;
      gatewayDialed = true;
      const url = new URL('/ws/gateway/client', gateway.url || location.origin);
      url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
      url.searchParams.set('host', tunnelId);
      const ws = new WebSocket(url);
      attachActiveSocket(ws, 'gateway');
      if (gateway.token) ws.onopen = () => {
        if (state.ws === ws) ws.send(JSON.stringify({type:'auth', token:gateway.token}));
      };
      relayConnectTimer = setTimeout(() => {
        if (state.ws !== ws || state.connected) return;
        forceDropSocket(ws);
        scheduleReconnect(false, 'gateway', '');
      }, 10000);
    } catch (_) {
      if (seq === connectSeq && !state.revoked) scheduleReconnect(false, 'gateway', '');
    }
  }

  function connect() {
    cancelPendingConnect();
    clearDirectProbe();
    if (state.revoked) return;
    if (!tunnelId || (!gateway && !secret)) {
      setBanner('', false);
      updateHostUI();
      $('sessTitle').textContent = 'DXH remote';
      $('sessSub').textContent = workspaceKey ? 'Workspace' : 'Scan or paste a dxh link';
      renderTimeline();
      return;
    }
    if (typeof navigator !== 'undefined' && navigator.onLine === false) {
      state.netOffline = true;
      updateHostUI();
      setBanner('Phone is offline — will reconnect when back online', false, true, true);
      return;
    }
    state.netOffline = false;
    if (state.ws && state.ws.readyState === WebSocket.OPEN && state.connected) {
      return;
    }
    if (state.ws) {
      const stale = state.ws;
      state.ws = null;
      interruptFileTransfers();
      resetPreviews();
      detachAndCloseWS(stale);
    }
    state.wsDialStartedAt = Date.now();
    updateHostUI();
    const hName = formatHostName(state.hostName, tunnelId);
    setBanner(
      state.reconnectAttempt > 0 ? `Reconnecting to ${hName}…` : `Connecting to ${hName}…`,
      false,
      state.reconnectAttempt >= 2,
      state.reconnectAttempt > 0
    );

    if (gateway) return connectGateway(connectSeq);
    const mySeq = connectSeq;
    let settled = false;
    let relayStarted = false;

    const relay = new URL(relayOrigin);
    const proto = relay.protocol === 'https:' ? 'wss:' : 'ws:';
    const relayWSURL = `${proto}//${relay.host}/ws/client?tunnel=${encodeURIComponent(tunnelId)}`;
    const directWSURL = buildDirectWSURL(state.directUrl, tunnelId);
    const tryDirect = !!(directWSURL && Date.now() >= state.directSkipUntil);

    const finishLose = (attempt) => {
      pendingAttempts = pendingAttempts.filter(a => a !== attempt);
      detachAndCloseWS(attempt.ws);
      if (settled || mySeq !== connectSeq) return;
      if (attempt.route === 'direct') {
        state.directSkipUntil = Date.now() + 12000;
        if (!relayStarted) {
          clearTimeout(relayHeadStartTimer);
          relayHeadStartTimer = null;
          startAttempt(relayWSURL, 'relay');
          return;
        }
      }
      if (relayStarted && pendingAttempts.length === 0) {
        settled = true;
        clearRelayConnectTimer();
        state.wsDialStartedAt = 0;
        updateHostUI();
        if (attempt.route === 'relay') {
          state.directSkipUntil = 0;
        }
        scheduleReconnect(false, attempt.route, '');
      }
    };

    const win = (attempt, firstMsg) => {
      if (settled || mySeq !== connectSeq) {
        detachAndCloseWS(attempt.ws);
        return;
      }
      settled = true;
      clearRelayConnectTimer();
      for (const other of pendingAttempts) {
        if (other !== attempt) detachAndCloseWS(other.ws);
      }
      pendingAttempts = [];
      state.wsDialStartedAt = 0;
      attachActiveSocket(attempt.ws, attempt.route);
      handleMessage(firstMsg);
    };

    const startAttempt = (wsURL, route) => {
      if (settled || mySeq !== connectSeq) return;
      if (route === 'relay') relayStarted = true;
      let ws;
      try {
        ws = new WebSocket(wsURL);
      } catch (_) {
        if (route === 'direct') {
          state.directSkipUntil = Date.now() + 15000;
          if (!relayStarted) startAttempt(relayWSURL, 'relay');
        } else if (pendingAttempts.length === 0) {
          settled = true;
          clearRelayConnectTimer();
          state.wsDialStartedAt = 0;
          updateHostUI();
          scheduleReconnect(false, 'relay', '');
        }
        return;
      }
      const attempt = { ws, route };
      pendingAttempts.push(attempt);

      ws.onopen = () => {
        if (settled || mySeq !== connectSeq) {
          detachAndCloseWS(ws);
          return;
        }
        const auth = {
          type: 'auth',
          token: deriveRelayAuthToken(secret),
          task_id: state.selectedTaskId || '',
        };
        if (route === 'relay') auth.e2e = hasWebCrypto();
        try { ws.send(JSON.stringify(auth)); } catch (_) { finishLose(attempt); }
      };
      ws.onerror = () => finishLose(attempt);
      ws.onclose = () => finishLose(attempt);
      ws.onmessage = ev => {
        if (settled || mySeq !== connectSeq) {
          detachAndCloseWS(ws);
          return;
        }
        let msg;
        try { msg = JSON.parse(ev.data); } catch (_) { return; }
        if (msg.type === 'auth_err' && route === 'direct') {
          // Only the relay's auth refusal is authoritative; direct might be an older/stale instance.
          finishLose(attempt);
          return;
        }
        win(attempt, msg);
      };
    };

    // Happy Eyeballs: give Tailscale Direct a crisp 350ms head start; if it hasn't authed yet,
    // race the relay in parallel without aborting Direct. First route to auth_ok wins!
    if (tryDirect) {
      startAttempt(directWSURL, 'direct');
      relayHeadStartTimer = setTimeout(() => {
        relayHeadStartTimer = null;
        if (!settled && mySeq === connectSeq && !relayStarted) {
          startAttempt(relayWSURL, 'relay');
        }
      }, 350);
    } else {
      startAttempt(relayWSURL, 'relay');
    }

    // Bounded connect watchdog so a blackholed mobile/cellular SYN never stalls forever.
    relayConnectTimer = setTimeout(() => {
      relayConnectTimer = null;
      if (settled || mySeq !== connectSeq) return;
      settled = true;
      cancelPendingConnect();
      state.wsDialStartedAt = 0;
      state.directSkipUntil = 0;
      updateHostUI();
      scheduleReconnect(false, '', `Connection to ${hName} timed out — retrying…`);
    }, 6000);
  }

  function hasInFlightModalRequest() {
    if (state.voice) return true;
    const index = fileIndexes.get(indexKey());
    if (index?.request || index?.pending.size) return true;
    if (outboxBusy()) return true;
    if (cronRequests.size || previewRequests.size) return true;
    if (state.pendingNoteSave) return true;
    if (state.pendingCreateTask) return true;
    if (state.fileReqId && elFileSheet && elFileSheet.classList.contains('open') && !state.fileView) return true;
    return false;
  }

  function maybeUpgradeToDirect(directUrl) {
    if (!directUrl || !state.connected || state.connRoute !== 'relay' || state.revoked) return;
    if (directProbeWS || Date.now() < state.directSkipUntil || hasInFlightModalRequest()) return;
    const directWSURL = buildDirectWSURL(directUrl, tunnelId);
    if (!directWSURL) return;

    let done = false;
    let probe;
    try {
      probe = new WebSocket(directWSURL);
    } catch (_) {
      state.directSkipUntil = Date.now() + 30000;
      return;
    }
    directProbeWS = probe;

    const fail = () => {
      if (done) return;
      done = true;
      state.directSkipUntil = Date.now() + 30000;
      clearDirectProbe();
    };

    directProbeTimer = setTimeout(fail, 1800);
    probe.onopen = () => {
      if (done || directProbeWS !== probe) return;
      probe.send(JSON.stringify({ type: 'auth', token: deriveRelayAuthToken(secret), task_id: state.selectedTaskId || '' }));
    };
    probe.onerror = () => fail();
    probe.onclose = () => fail();
    probe.onmessage = ev => {
      if (done || directProbeWS !== probe) return;
      if (state.revoked || state.connRoute === 'direct' || hasInFlightModalRequest()) {
        fail();
        return;
      }
      let msg;
      try { msg = JSON.parse(ev.data); } catch (_) { return; }
      if (msg.type !== 'auth_ok') {
        fail();
        return;
      }
      done = true;
      clearTimeout(reconnectTimer);
      reconnectTimer = null;
      clearTimeout(directProbeTimer);
      directProbeTimer = null;
      directProbeWS = null;
      // Hot-swap from relay socket to direct Tailscale socket cleanly.
      if (state.ws && state.ws !== probe) {
        const old = state.ws;
        old.onopen = null;
        old.onmessage = null;
        old.onerror = null;
        old.onclose = null;
        try { old.close(); } catch (_) {}
      }
      attachActiveSocket(probe, 'direct');
      handleMessage(msg);
    };
  }

  function learnDirectURL(directUrl) {
    const clean = String(directUrl || '').trim();
    if (!clean) return;
    if (clean !== state.directUrl) {
      state.directUrl = clean;
      state.directSkipUntil = 0;
      upsertSavedHost(tunnelId, secret, state.hostName, clean);
    }
    if (state.connRoute === 'relay') {
      maybeUpgradeToDirect(clean);
    }
  }

  // Only a rotated/revoked link is final; anything else (host offline, tunnel expired while
  // dxh was restarting) is retried with the same link.
  function isLinkGone(reason) {
    return /rotated|revoked|stopped by host|invalid.*token/i.test(reason || '');
  }

  function handleMessage(msg, decrypted = false) {
    if (gateway) {
      if (msg.type === 'revoked') return gateway.revoked(msg.reason);
      if (msg.type === 'authed') {
        if (msg.tunnel_id !== tunnelId) return gateway.revoked('Server selection changed.');
        gateway.connected();
        msg = {...msg, type:'auth_ok', online:msg.host_online};
      } else if (!state.connected || ['auth_ok', 'relay_moved', 'auth_err'].includes(msg.type)) return;
    }
    switch (msg.type) {
      case 'auth_ok':
        clearRelayConnectTimer();
        state.connected = true;
        state.fileLimit = 0;
        state.netOffline = false;
        state.e2eEnabled = !!(msg.e2e && state.connRoute === 'relay' && hasWebCrypto());
        state.reconnectAttempt = 0;
        state.hostGone = false;
        state.hostName = msg.host_name || state.hostName || '';
        state.hostOnline = !!msg.online;
        startHeartbeat();
        upsertSavedHost(tunnelId, secret, state.hostName, state.directUrl);
        state.hostHealth[tunnelId] = {
          status: state.hostOnline ? 'online' : 'offline',
          route: state.hostOnline ? state.connRoute : '',
          hostName: state.hostName,
          checkedAt: Date.now(),
        };
        updateHostUI();
        if (!state.hostOnline) {
          setBanner(`Waiting for ${formatHostName(state.hostName, tunnelId)} to come back online…`, false, true, true);
        } else {
          setBanner('', false);
        }
        if (state.selectedTaskId) {
          state.pendingSelectTaskId = state.selectedTaskId;
          sendWS({ type: 'select_task', task_id: state.selectedTaskId });
        }
        flushOutbox(false);
        if (hasOtherSavedHosts() && (Date.now() - state.hostProbeAt) > 30000) {
          probeSavedHosts();
        }
        updateComposerState();
        break;

      case 'relay_moved': {
        // The host moved to another relay address with the same link: follow it there, so
        // the secret lands in that address's storage and the link keeps working.
        const link = parseRemoteLink(msg.share_url || '');
        if (!link || link.tunnelId !== tunnelId || link.origin === relayOrigin) break;
        if (hosted) { offerRelayMove(link.origin); break; }
        state.moving = true;
        clearDirectProbe();
        setBanner('This dxh moved to a new address — opening it…', false);
        setTimeout(() => { try { location.replace(link.href); } catch (_) {} }, 600);
        break;
      }

      case 'auth_err':
        clearRelayConnectTimer();
        if (state.moving) break;
        if (isLinkGone(msg.error)) {
          state.revoked = true;
          state.hostHealth[tunnelId] = { status: 'revoked', route: '', hostName: state.hostName, checkedAt: Date.now() };
          clearDirectProbe();
          updateHostUI();
          setBanner(msg.error || 'Invalid or expired remote link', true, true, false);
        } else {
          // Unknown tunnel: dxh is offline or restarting — keep retrying this link.
          state.hostGone = true;
          state.hostHealth[tunnelId] = { status: 'offline', route: '', hostName: state.hostName, checkedAt: Date.now() };
          updateHostUI();
          setBanner(`${formatHostName(state.hostName, tunnelId)} is down — reconnecting automatically…`, false, true, true);
        }
        break;

      case 'revoked':
        clearRelayConnectTimer();
        if (state.moving) break;
        clearDirectProbe();
        if (isLinkGone(msg.reason)) {
          state.revoked = true;
          state.hostHealth[tunnelId] = { status: 'revoked', route: '', hostName: state.hostName, checkedAt: Date.now() };
          updateHostUI();
          setBanner(msg.reason || 'Remote session ended by host', true, true, false);
        } else {
          // e.g. "Host disconnected" after dxh was offline for a while: not the end.
          state.hostGone = true;
          state.hostHealth[tunnelId] = { status: 'offline', route: '', hostName: state.hostName, checkedAt: Date.now() };
          updateHostUI();
          setBanner(`${formatHostName(state.hostName, tunnelId)} went down — reconnecting automatically…`, false, true, true);
        }
        if (state.ws) try { state.ws.close(); } catch (_) {}
        break;

      case 'host_status':
        state.hostOnline = !!msg.online;
        if (!state.hostOnline) {
          resetPreviews();
          state.voiceStatus = '';
          closeVoice('Host offline. Dictation stopped.');
        }
        if (!gateway && msg.host_name) {
          state.hostName = msg.host_name;
        }
        state.hostHealth[tunnelId] = {
          status: state.hostOnline ? 'online' : 'offline',
          route: state.hostOnline ? state.connRoute : '',
          hostName: state.hostName,
          checkedAt: Date.now(),
        };
        updateHostUI();
        if (elDrawer.classList.contains('open')) renderSessions();
        renderHeader();
        if (state.hostOnline) {
          setBanner('', false);
          if (!linkBlip()) showToast(`${formatHostName(state.hostName, tunnelId)} is back online`);
          flushOutbox(false);
        } else if (linkBlip()) {
          const wasOn = tunnelId;
          setTimeout(() => {
            if (tunnelId === wasOn && state.connected && !state.hostOnline) setBanner(`${formatHostName(state.hostName, tunnelId)} is offline — waiting for reconnect…`, false, true, true);
          }, 5000);
        } else {
          setBanner(`${formatHostName(state.hostName, tunnelId)} is offline — waiting for reconnect…`, false, true, true);
        }
        updateComposerState();
        break;

      case 'transcription_result':
        receiveVoice(msg);
        break;

      case 'file_result':
        fileRequests.get(msg.req_id)?.(msg);
        break;

      case 'hq_result':
        receiveHQ(msg);
        break;

      case 'cron_update':
        receiveCron(msg);
        renderHQ();
        break;

      case 'preview_update':
        receivePreviewState(msg);
        break;

      case 'state_sync':
        state.fileLimit = msg.file_limit || 0;
        state.voiceStatus = msg.voice || '';
        if (elToast.textContent === connectionNotice) elToast.classList.remove('show');
        state.hostOnline = true;
        receiveCron(msg);
        receivePreviewState(msg);
        if (!gateway && msg.host_name) {
          state.hostName = msg.host_name;
          upsertSavedHost(tunnelId, secret, state.hostName, msg.direct_url || state.directUrl);
        }
        state.hostHealth[tunnelId] = {
          status: 'online',
          route: state.connRoute,
          hostName: state.hostName,
          checkedAt: Date.now(),
        };
        if (decrypted || state.connRoute === 'direct') receiveDeviceState(msg);
        if (!gateway && msg.direct_url) learnDirectURL(msg.direct_url);
        if (Array.isArray(msg.sessions)) state.sessions = applyIncomingSessions(msg.sessions);
        updateHostUI();
        state.pinnedFolders = Array.isArray(msg.pinned_folders) ? msg.pinned_folders : [];
        state.archivedFolders = msg.archived_folders || [];
        state.supervisors = msg.supervisors || [];
        if (Array.isArray(msg.folders)) {
          state.folders = msg.folders;
        }
        applyWorkMode(msg.work_mode || null);
        populateFolderSelect();
        state.parked = Array.isArray(msg.parked) ? msg.parked : [];
        if (Array.isArray(msg.models)) applyIncomingModels(msg.models);
        const target = workspaceTarget;
        if (target && target.id === tunnelId) {
          workspaceTarget = null;
          if (target.create) openNewSheet(target.cwd, target.form, true);
          else if (target.session) {
            const row = state.sessions.find(s => s.task_id ? s.task_id === target.session.task_id :
              s.native_id === target.session.native_id && s.harness === target.session.harness);
            if (row) {
              state.pendingSelectTaskId = row.task_id || '';
              openSessionEntry(row);
            } else showToast('Session no longer available');
          }
        }
        if (!state.selectedTaskId && msg.default_task_id && !state.pendingKillIds.has(msg.default_task_id)) {
          state.selectedTaskId = msg.default_task_id;
        }
        if (msg.task && !state.pendingKillIds.has(msg.task.id)) {
          const wantTid = state.pendingSelectTaskId;
          const wantStillExists = wantTid && state.sessions.some(s => s.task_id === wantTid);
          if (wantTid && msg.task.id !== wantTid && wantStillExists) {
            // Ignore initial default_task_id snapshot while our select_task is in flight.
          } else {
            if (!wantTid || msg.task.id === wantTid || !wantStillExists) {
              state.pendingSelectTaskId = '';
            }
            state.selectedTaskId = msg.task.id;
            receiveHQState(msg);
            saveCurrentViewState();
            setCurrentTask(msg.task);
          }
        } else if (!target && !state.task && state.sessions.length > 0 && state.sessions[0].task_id) {
          state.selectedTaskId = state.sessions[0].task_id;
          state.pendingSelectTaskId = state.selectedTaskId;
          saveCurrentViewState();
          sendWS({ type: 'select_task', task_id: state.selectedTaskId });
        }
        setBanner('', false);
        state.bootId = msg.boot_id || '';
        renderAll();
        flushOutbox(true);
        if (msg.relay_url) offerRelayMove(msg.relay_url);
        break;

      case 'task_update':
        if (!gateway && msg.direct_url) learnDirectURL(msg.direct_url);
        if (Array.isArray(msg.sessions)) {
          state.sessions = applyIncomingSessions(msg.sessions);
          if (decrypted || state.connRoute === 'direct') {
            const h = loadSavedHosts().find(saved => saved.tunnelId === tunnelId && saved.secret === secret && hostOrigin(saved) === relayOrigin);
            if (h) cacheHostState(h, {...msg, sessions:state.sessions});
          }
        }
        if (elConnect.classList.contains('open')) renderSavedHosts();
        if ('work_mode' in msg) applyWorkMode(msg.work_mode || null);
        state.pinnedFolders = Array.isArray(msg.pinned_folders) ? msg.pinned_folders : [];
        state.archivedFolders = msg.archived_folders || [];
        state.supervisors = msg.supervisors || [];
        if (!msg.task_id || msg.task_id === state.selectedTaskId) receiveHQState(msg);
        if (Array.isArray(msg.folders)) {
          state.folders = msg.folders;
        }
        populateFolderSelect();
        state.parked = Array.isArray(msg.parked) ? msg.parked : [];
        if (Array.isArray(msg.models)) applyIncomingModels(msg.models);
        if (msg.task && !state.pendingKillIds.has(msg.task.id) && (!state.selectedTaskId || msg.task.id === state.selectedTaskId)) {
          const changed = state.selectedTaskId !== msg.task.id;
          state.selectedTaskId = msg.task.id;
          if (changed) saveCurrentViewState();
          setCurrentTask(msg.task);
        }
        renderAll();
        break;

      case 'action_result': {
        const previewDone = previewRequests.get(msg.req_id);
        if (previewDone || msg.action?.startsWith('preview_')) {
          previewDone?.(msg);
          break;
        }
        const cronDone = cronRequests.get(msg.req_id);
        if (cronDone || msg.action?.startsWith('cron_')) {
          cronDone?.(msg);
          break;
        }
        if (outboxAnswered(msg)) break;
        if (decisionAnswered(msg)) break;
        const bgAct = msg.req_id ? state.bgActionReqIds.get(msg.req_id) : null;
        if (bgAct) {
          state.bgActionReqIds.delete(msg.req_id);
          if (bgAct.kind === 'create_project') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            const saveBtn = $('btnWorkNewProjSave');
            if (saveBtn) saveBtn.disabled = false;
            if (msg.ok) {
              toggleWorkNewProjectForm(false);
              if (msg.cwd) {
                openFolder(msg.cwd);
                if (!state.folders.includes(msg.cwd)) state.folders.push(msg.cwd);
                populateFolderSelect(msg.cwd);
                renderSessions();
                revealFolder(msg.cwd);
              }
              showToast(msg.message || 'Project created');
            } else {
              showToast('Error: ' + (msg.error || 'Could not create project'));
            }
            break;
          }
          if (bgAct.kind === 'quick_work_task') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            const quickBtn = $('btnWorkQuickTask');
            if (quickBtn) quickBtn.disabled = false;
            if (msg.ok) {
              closeOverlays();
              if (elInput) elInput.focus();
            } else {
              showToast('Error: ' + (msg.error || 'Could not start session'));
            }
            break;
          }
          if (bgAct.kind === 'work_connect_integration') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkConnectResult(msg, bgAct);
            break;
          }
          if (bgAct.kind === 'work_oauth_complete') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkOAuthCompleteResult(msg, bgAct);
            break;
          }
          if (bgAct.kind === 'work_disconnect_integration') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            if (!msg.ok) {
              renderWorkToolsDialog();
              showToast('Error: ' + (msg.error || 'Could not disconnect'));
            } else {
              showToast('Disconnected');
            }
            break;
          }
          if (bgAct.kind === 'work_admin_save_integration') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkAdminSaveResult(msg, bgAct);
            break;
          }
          if (bgAct.kind === 'work_admin_detect_skill') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkAdminDetectResult(msg, bgAct);
            break;
          }
          if (bgAct.kind === 'work_admin_discover_mcp') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkAdminDiscoverMCPResult(msg, bgAct);
            break;
          }
          if (bgAct.kind === 'work_get_memory') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkGetMemoryResult(msg);
            break;
          }
          if (bgAct.kind === 'work_save_memory') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkSaveMemoryResult(msg);
            break;
          }
          if (bgAct.kind === 'work_scan_todos') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkScanTodosResult(msg);
            break;
          }
          if (bgAct.kind === 'work_create_todo') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkCreateTodoResult(msg);
            break;
          }
          if (bgAct.kind === 'work_update_todo') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkUpdateTodoResult(msg);
            break;
          }
          if (bgAct.kind === 'work_do_todo') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkDoTodoResult(msg);
            break;
          }
          if (bgAct.kind === 'work_admin_delete_integration') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            handleWorkAdminDeleteResult(msg, bgAct);
            break;
          }
          if (bgAct.kind === 'pick_model' && msg.ok) break; // the button shows the new model
          if (bgAct.kind === 'kill_task' && bgAct.taskId) {
            const pend = state.pendingKillIds.get(bgAct.taskId);
            if (!msg.ok) {
              state.pendingKillIds.delete(bgAct.taskId);
              sendWS({ type: 'refresh', req_id: nextReqId() });
            } else if (pend) {
              pend.acked = true;
            }
          }
          if (bgAct.kind === 'dismiss_or_seen' && !msg.ok) {
            const s = bgAct.sess;
            const reqId = nextReqId();
            state.bgActionReqIds.set(reqId, { kind: 'mark_seen', sess: s });
            if (s.task_id) {
              sendWS({ type: 'mark_seen', req_id: reqId, task_id: s.task_id });
            } else if (s.native_id && s.harness) {
              sendWS({ type: 'mark_seen', req_id: reqId, native_id: s.native_id, harness: s.harness });
            }
            break;
          }
          if (bgAct.kind === 'update_host') {
            if (msg.ok && msg.server_busy) {
              openServerRestartSheet({
                source: 'update',
                version: msg.version || '',
                ongoing: Array.isArray(msg.ongoing) ? msg.ongoing : [],
                message: msg.message || '',
              });
            } else if (!msg.ok && msg.error) {
              showToast('Error: ' + msg.error);
            } else if (msg.message) {
              showToast(msg.message);
            }
            break;
          }
          if (bgAct.kind === 'reload_server') {
            if (bgAct.timer) clearTimeout(bgAct.timer);
            if (msg.ok && msg.server_busy) {
              openServerRestartSheet({
                source: 'reload',
                version: '',
                ongoing: Array.isArray(msg.ongoing) ? msg.ongoing : [],
                message: msg.message || '',
              });
            } else if (msg.ok && msg.restarting) {
              showToast(msg.message || 'Restarting host server…');
              setTimeout(() => reloadPWAApp(), 900);
            } else {
              // Older host without restart_server support or unavailable: reload PWA shell directly.
              reloadPWAApp();
            }
            break;
          }
          if (bgAct.kind === 'restart_server_now') {
            if (msg.ok) {
              showToast(msg.message || 'Restarting server now…');
              if (bgAct.reloadPWA) setTimeout(() => reloadPWAApp(), 900);
            } else {
              showToast('Error: ' + (msg.error || 'Server restart failed'));
            }
            break;
          }
          if (bgAct.kind === 'restart_server_idle') {
            if (msg.ok) {
              showToast(msg.message || 'Server will restart once ongoing sessions finish');
              if (bgAct.reloadPWA) reloadPWAApp();
            } else {
              showToast('Error: ' + (msg.error || 'Failed to queue server restart'));
            }
            break;
          }
          if (!msg.ok && msg.error) {
            showToast('Error: ' + msg.error);
          } else if (msg.message) {
            showToast(msg.message);
          } else if (msg.ok && bgAct.kind === 'mark_seen') {
            showToast('Marked seen');
          }
          break;
        }
        const noteSave = finishNoteSave(msg);
        const createRes = finishCreateTask(msg);
        if (createRes === 'handled') {
          break;
        }
        if (!msg.ok && msg.error) {
          showToast('Error: ' + msg.error);
        } else if (msg.message) {
          showToast(msg.message);
        }
        if (!noteSave && msg.ok && msg.task_id && msg.task_id !== state.selectedTaskId) {
          state.selectedTaskId = msg.task_id;
          state.pendingSelectTaskId = msg.task_id;
          saveCurrentViewState();
          sendWS({ type: 'select_task', task_id: msg.task_id });
        }
        break;
      }

      case 'file_list':
        receiveFileIndex(msg);
        break;

      case 'file_content':
        if (!receiveSentImage(msg) && !receiveTreeFolder(msg)) handleFileContent(msg);
        break;

      case 'diff_result':
        handleDiffResult(msg);
        break;

      case 'usage_data':
        if (Array.isArray(msg.usage)) {
          state.usage = msg.usage;
          state.usageUpdatedAt = Date.now();
        }
        state.usageLoading = !!msg.loading;
        if (elUsage && elUsage.classList.contains('open')) {
          renderUsageSheet();
        }
        break;

      case 'models_data':
        state.modelsLoading = !!msg.loading;
        if (Array.isArray(msg.models)) applyIncomingModels(msg.models);
        break;
    }
  }

  function esc(s) {
    return String(s || '')
      .replace(/&/g, '&amp;').replace(/</g, '&lt;')
      .replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  }

  // tsMs parses an ISO timestamp to epoch ms; returns 0 for missing/invalid values and
  // Go's zero time ("0001-01-01T00:00:00Z"), which the server sends for unset timestamps.
  function tsMs(iso) {
    if (!iso) return 0;
    const ms = new Date(iso).getTime();
    if (isNaN(ms) || ms < 946684800000) return 0; // before 2000-01-01 → treat as unset
    return ms;
  }

  // formatTurnDuration mirrors the TUI's turn close tag (prose.go formatTurnDuration):
  // "42s", "3m07s", "1h05m"; empty when under 1s or 24h+.
  function formatTurnDuration(ms) {
    if (!(ms >= 1000) || ms >= 86400000) return '';
    const sec = Math.floor(ms / 1000);
    if (sec < 60) return sec + 's';
    const m = Math.floor(sec / 60);
    if (m < 60) return m + 'm' + String(sec % 60).padStart(2, '0') + 's';
    return Math.floor(m / 60) + 'h' + String(m % 60).padStart(2, '0') + 'm';
  }

  // clockTime renders a local wall-clock time ("3:42 PM"), prefixed with a short date
  // ("Dec 12, 3:42 PM") when it isn't today.
  function clockTime(ms) {
    if (!ms) return '';
    const d = new Date(ms);
    const time = d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
    if (d.toDateString() === new Date().toDateString()) return time;
    return d.toLocaleDateString([], { month: 'short', day: 'numeric' }) + ', ' + time;
  }

