  let qrStream = null;
  let qrAttempt = 0;
  let qrLoopTimer = null;
  let qrCanvas = null;
  let qrCtx = null;
  let qrDetector = null;
  let jsqrPromise = null;

  function ensureJsQR() {
    if (typeof window.jsQR === 'function') return Promise.resolve(window.jsQR);
    if (jsqrPromise) return jsqrPromise;
    jsqrPromise = new Promise((resolve, reject) => {
      const s = document.createElement('script');
      s.src = appBase + 'jsqr.min.js';
      s.async = true;
      s.onload = () => {
        if (typeof window.jsQR === 'function') resolve(window.jsQR);
        else reject(new Error('QR decoder failed to load'));
      };
      s.onerror = () => {
        jsqrPromise = null;
        reject(new Error('Unable to load QR decoder'));
      };
      document.head.appendChild(s);
    });
    return jsqrPromise;
  }

  function stopQRScanner() {
    qrAttempt++;
    if (qrLoopTimer) {
      clearTimeout(qrLoopTimer);
      qrLoopTimer = null;
    }
    if (qrStream) {
      try { qrStream.getTracks().forEach(t => t.stop()); } catch (_) {}
      qrStream = null;
    }
    if (elQRVideo) {
      try { elQRVideo.pause(); } catch (_) {}
      elQRVideo.srcObject = null;
    }
  }

  function pairLink(parsed) {
    if (!hosted && parsed.origin !== location.origin) {
      closeOverlays();
      location.href = parsed.href;
      return;
    }
    if (parsed.workspace) {
      activateWorkspace(parsed.workspace, parsed.origin);
      return;
    }
    const machine = machines.get(parsed.tunnelId);
    if (hosted && machine && (machine.relay !== parsed.origin || machine.secret !== parsed.secret)) {
      // User explicitly scanned/pasted a fresh single-host QR (e.g. moved to a new relay);
      // drop the stale workspace entry for this tunnel so the new link pairs cleanly.
      machines.delete(parsed.tunnelId);
      directoryTag = '';
      if (machineFilter === parsed.tunnelId) machineFilter = '';
      saveWorkspace();
    }
    // Scanning or pasting here says "this is my computer", so it joins the others. A link that
    // merely opened this page doesn't: Hosts asks about that one.
    const scannedKey = hostCatalogKey({tunnelId:parsed.tunnelId, relay:parsed.origin});
    if (hostLinks()[scannedKey] !== 'off') {
      setHostLink(scannedKey, 'want');
      linkTries.delete(scannedKey);
      justScanned.add(scannedKey);
    }
    if (!tunnelId || !secret || !deviceOriginOK(parsed.origin) ||
        (parsed.tunnelId === tunnelId && (parsed.secret !== secret || parsed.origin !== relayOrigin))) {
      switchConnection(parsed.tunnelId, parsed.secret, parsed.origin);
      showToast('Connecting…');
      return;
    }
    // Saving a QR is independent of which session the phone is viewing.
    const h = {
      tunnelId: parsed.tunnelId, secret: parsed.secret,
      relay: hosted ? parsed.origin : undefined, updatedAt:Date.now(),
    };
    const saved = loadSavedHosts();
    const previous = saved.find(host => hostCatalogKey(host) === hostCatalogKey(h));
    if (previous?.secret === h.secret) Object.assign(h, previous);
    else {
      if (previous) cancelHostEnrollment(previous);
      savedCatalog.delete(hostCatalogKey(h));
    }
    writeSavedHosts([h, ...saved.filter(host => host.tunnelId !== h.tunnelId)]);
    openConnectSheet();
    showToast('Host saved');
    if (hostLinks()[scannedKey] === 'want') requestHostEnrollment(h);
  }

  function handleScannedQR(raw) {
    const val = String(raw || '').trim();
    if (!val) return false;
    const parsed = parseRemoteLink(val);
    if (parsed) {
      stopQRScanner();
      if (elQRStatus) elQRStatus.textContent = 'QR decoded — connecting…';
      // Frame decoding retries silently. Surface pairing failures separately.
      try {
        pairLink(parsed);
      } catch (_) {
        openConnectSheet();
        showToast('QR decoded but pairing failed. Try scanning again.');
      }
      return true;
    }
    stopQRScanner();
    openConnectSheet();
    revealLinkInput();
    $('connectUrlInput').value = val;
    showToast(hosted ? 'Scan a full HTTPS link from DXH' : 'QR did not contain a dxh link');
    return true;
  }

  function decodeSourceToQR(source, srcW, srcH) {
    if (!srcW || !srcH || typeof window.jsQR !== 'function') return '';
    if (!qrCanvas) {
      qrCanvas = document.createElement('canvas');
      qrCtx = qrCanvas.getContext('2d', { willReadFrequently: true });
    }
    const tryCrop = (sx, sy, sw, sh, maxDim) => {
      const scale = Math.min(1, maxDim / Math.max(sw, sh));
      const w = Math.max(1, Math.round(sw * scale));
      const h = Math.max(1, Math.round(sh * scale));
      if (qrCanvas.width !== w) qrCanvas.width = w;
      if (qrCanvas.height !== h) qrCanvas.height = h;
      qrCtx.drawImage(source, sx, sy, sw, sh, 0, 0, w, h);
      const imgData = qrCtx.getImageData(0, 0, w, h);
      const res = window.jsQR(imgData.data, w, h, { inversionAttempts: 'attemptBoth' });
      return (res && res.data) ? res.data : '';
    };
    // Pass 1: full frame up to 960px.
    const full = tryCrop(0, 0, srcW, srcH, 960);
    if (full) return full;
    // Pass 2: high-res center crop (matches the reticle for dense terminal half-block QRs).
    const cw = Math.round(srcW * 0.65);
    const ch = Math.round(srcH * 0.65);
    const sx = Math.round((srcW - cw) / 2);
    const sy = Math.round((srcH - ch) / 2);
    return tryCrop(sx, sy, cw, ch, 960);
  }

  async function scanQRFrameLoop() {
    if (!qrStream || !elQR.classList.contains('open')) return;
    const attempt = qrAttempt;
    try {
      if (elQRVideo.readyState >= 2 && elQRVideo.videoWidth > 0) {
        if (qrDetector) {
          try {
            const codes = await qrDetector.detect(elQRVideo);
            if (attempt !== qrAttempt) return;
            if (codes && codes.length > 0 && codes[0].rawValue) {
              if (handleScannedQR(codes[0].rawValue)) return;
            }
          } catch (_) {
            qrDetector = null;
          }
        }
        if (typeof window.jsQR === 'function') {
          const decoded = decodeSourceToQR(elQRVideo, elQRVideo.videoWidth, elQRVideo.videoHeight);
          if (decoded && handleScannedQR(decoded)) return;
        }
      }
    } catch (_) {}
    if (qrStream && elQR.classList.contains('open')) {
      qrLoopTimer = setTimeout(scanQRFrameLoop, 140);
    }
  }

  async function openQRScanner() {
    if (gateway) return;
    showTool(elQR);
    // Permission prompts can outlive a trip back to Hosts and into Scan again.
    const attempt = ++qrAttempt;
    elQRStatus.textContent = 'Starting camera…';

    if (!qrDetector && typeof window.BarcodeDetector === 'function') {
      try {
        const fmts = await window.BarcodeDetector.getSupportedFormats();
        if (Array.isArray(fmts) && fmts.includes('qr_code')) {
          qrDetector = new window.BarcodeDetector({ formats: ['qr_code'] });
        }
      } catch (_) {
        qrDetector = null;
      }
    }
    // Always load jsQR in parallel so dark-mode terminal QRs & iPadOS WebKit work reliably.
    if (attempt !== qrAttempt) return;
    ensureJsQR().catch(() => {});

    if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
      elQRStatus.textContent = 'Live camera unavailable here — tap Take / Pick Photo below.';
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        video: { facingMode: { ideal: 'environment' }, width: { ideal: 1280 }, height: { ideal: 720 } },
        audio: false,
      });
      if (attempt !== qrAttempt || !elQR.classList.contains('open')) {
        stream.getTracks().forEach(t => t.stop());
        return;
      }
      qrStream = stream;
      elQRVideo.setAttribute('playsinline', '');
      elQRVideo.muted = true;
      elQRVideo.srcObject = stream;
      await elQRVideo.play();
      if (attempt !== qrAttempt) return;
      elQRStatus.textContent = 'Point camera at /remote QR code…';
      await ensureJsQR().catch(() => {});
      if (attempt === qrAttempt) scanQRFrameLoop();
    } catch (err) {
      if (attempt !== qrAttempt) return;
      const msg = (err && err.name === 'NotAllowedError')
        ? 'Camera permission denied — allow access or tap Take / Pick Photo.'
        : 'Camera unavailable — tap Take / Pick Photo below to scan.';
      elQRStatus.textContent = msg;
    }
  }

  async function scanQRFromPhotoFile(file) {
    if (!file) return;
    const attempt = qrAttempt;
    elQRStatus.textContent = 'Decoding QR photo…';
    try {
      await ensureJsQR();
      const url = URL.createObjectURL(file);
      const img = new Image();
      img.onload = async () => {
        URL.revokeObjectURL(url);
        let decoded = '';
        if (qrDetector) {
          try {
            const codes = await qrDetector.detect(img);
            if (codes && codes.length > 0 && codes[0].rawValue) decoded = codes[0].rawValue;
          } catch (_) {}
        }
        if (attempt !== qrAttempt) return;
        if (!decoded) {
          decoded = decodeSourceToQR(img, img.naturalWidth || img.width, img.naturalHeight || img.height);
        }
        if (decoded) {
          handleScannedQR(decoded);
        } else {
          elQRStatus.textContent = 'No QR code found in photo — try getting closer.';
          showToast('No QR code detected');
        }
      };
      img.onerror = () => {
        URL.revokeObjectURL(url);
        elQRStatus.textContent = 'Could not read that image.';
      };
      img.src = url;
    } catch (_) {
      elQRStatus.textContent = 'QR decoder unavailable.';
    }
  }

  function saveNoteText(input, type, text, itemID = '') {
    if (state.pendingNoteSave) {
      showToast('A save is already in progress');
      return;
    }
    const reqID = nextReqId();
    const inPanel = input !== elInput && $('notesContent').parentNode === $('hq-notes');
    const taskID = inPanel ? hqRoot : state.task?.id || '';
    if (!sendWS({ type, req_id: reqID, task_id: taskID, item_id: itemID, text })) {
      showToast('Not connected');
      return;
    }
    state.pendingNoteSave = { reqID, input, value: input.value, itemID, taskID };
  }

  function finishNoteSave(msg) {
    const pending = state.pendingNoteSave;
    if (!pending || msg.req_id !== pending.reqID) return false;
    state.pendingNoteSave = null;
    if (!msg.ok || pending.input.value !== pending.value) return true;
    if (pending.input === elInput && state.task?.id !== pending.taskID) return true;
    pending.input.value = '';
    if (pending.input === elInput) elInput.dispatchEvent(new Event('input'));
    if (pending.itemID === state.noteEditID && pending.itemID) {
      state.noteEditID = '';
      renderNotesSheet();
    }
    return true;
  }

  function notesForCurrentView() {
    if (!hqRoot) return [];
    const project = sessionProjectRoot(hqSession(hqRoot) || state.task);
    return state.parked.filter(p => sessionProjectRoot(p) === project);
  }

  function renderNotesSheet() {
    const inPanel = $('notesContent').parentNode === $('hq-notes');
    const itemsForView = inPanel ? notesForCurrentView() : state.parked;
    const notes = itemsForView.filter(p => p.kind === 'note');
    const parks = itemsForView.filter(p => p.kind !== 'note');
    $('notesTabCount').textContent = notes.length ? `(${notes.length})` : '';
    $('parkedTabCount').textContent = parks.length ? `(${parks.length})` : '';
    $('notesTabSeg').querySelectorAll('.seg-btn').forEach(b => {
      b.classList.toggle('active', b.dataset.tab === state.notesTab);
    });
    const isNote = state.notesTab === 'note';
    const editingHere = notes.some(p => p.id === state.noteEditID);
    $('noteEditField').style.display = isNote && editingHere ? '' : 'none';
    $('noteQuickLabel').textContent = isNote ? 'Quick Note' : 'Quick Park Topic';
    $('noteQuickInput').placeholder = isNote ? 'Jot down a note or idea…' : 'Topic or idea to revisit later…';
    $('btnSaveNoteQuick').textContent = isNote ? 'Save Note' : 'Quick Park';
    const scope = (inPanel && hqSession(hqRoot)) || state.task;
    const curCwd = scope?.cwd || '';
    const curFolder = scope?.folder || '';
    $('noteFolderHint').textContent = curFolder ? `Linked to ${curFolder}` : 'General (no session selected)';

    const rawList = isNote ? notes : parks;
    const same = [];
    const other = [];
    for (const p of rawList) {
      if (curCwd && p.cwd === curCwd) same.push(p);
      else other.push(p);
    }
    const items = [...same, ...other];
    const sig = JSON.stringify([state.notesTab, curCwd, items.map(p => [p.id, p.title, p.note, p.content, p.updated_at])]);
    if (sig === state.renderedNotesSig) return;
    state.renderedNotesSig = sig;

    const listEl = $('notesList');
    if (items.length === 0) {
      listEl.innerHTML = `<div style="padding:18px;text-align:center;color:var(--muted);font-size:13px">${isNote ? 'No notes yet. Jot one down above!' : 'No parked discussions yet.'}</div>`;
      return;
    }
    listEl.innerHTML = items.map(p => {
      const glyph = p.kind === 'note' ? '✎' : '❖';
      const isHere = !!(curCwd && p.cwd === curCwd);
      const tagHtml = isHere
        ? `<span class="note-tag here">${esc(p.folder || 'this folder')}</span>`
        : (p.folder ? `<span class="note-tag">${esc(p.folder)}</span>` : '');
      const bodyTxt = (p.kind === 'note' && p.note) ? p.note : (p.content || p.note || p.title || '');
      return `<details class="note-card" data-nid="${esc(p.id)}">` +
        `<summary>` +
          `<div class="note-card-top"><span style="color:var(--accent)">${glyph}</span><span class="note-card-title">${esc(p.title)}</span><button class="note-card-del" type="button" data-note-del="${esc(p.id)}" aria-label="Delete ${esc(p.title)}" title="Delete">✕</button></div>` +
          `<div class="note-card-meta">${tagHtml}${p.source_harness ? `<span>${esc(p.source_harness)}</span>` : ''}<span>${esc(relTime(p.updated_at))}</span></div>` +
        `</summary>` +
        `<div class="note-card-body">` +
          `<div class="note-card-text">${esc(bodyTxt)}</div>` +
          `<div class="note-card-actions">` +
            (state.task ? `<button class="queue-btn" type="button" data-note-copy="${esc(p.id)}" title="Add to your message">Use</button>` : '') +
            (isNote ? `<button class="queue-btn" type="button" data-note-edit="${esc(p.id)}">Edit</button>`
              : (state.task ? `<button class="queue-btn primary" type="button" data-note-load="${esc(p.id)}">Load into chat</button>` : '')) +
            `<button class="queue-btn" type="button" style="color:var(--red)" data-note-del="${esc(p.id)}">Delete</button>` +
          `</div>` +
        `</div>` +
      `</details>`;
    }).join('');

    listEl.querySelectorAll('[data-note-copy]').forEach(btn => {
      btn.onclick = () => {
        const item = state.parked.find(x => x.id === btn.dataset.noteCopy);
        if (!item) return;
        const txt = (item.kind === 'note' && item.note) ? item.note : (item.content || item.title || '');
        const cur = elInput.value.trim();
        elInput.value = cur ? (cur + '\n' + txt) : txt;
        resizeComposerInput();
        updateComposerState();
        closeOverlays();
        elInput.focus();
        showToast('Added to your message');
      };
    });
    listEl.querySelectorAll('[data-note-edit]').forEach(btn => {
      btn.onclick = () => {
        const item = state.parked.find(x => x.id === btn.dataset.noteEdit);
        if (!item) return;
        const editing = notes.some(p => p.id === state.noteEditID);
        if (editing && state.noteEditID !== item.id) {
          showToast('Save or cancel the current edit first');
          return;
        }
        if (!editing) {
          state.noteEditID = item.id;
          $('noteEditInput').value = item.note || item.content || '';
        }
        renderNotesSheet();
        $('noteEditInput').focus();
      };
    });
    listEl.querySelectorAll('[data-note-load]').forEach(btn => {
      btn.onclick = () => {
        if (!state.task) return;
        sendWS({ type: 'load_parked', req_id: nextReqId(), task_id: state.task.id, item_id: btn.dataset.noteLoad });
        closeOverlays();
      };
    });
    listEl.querySelectorAll('[data-note-del]').forEach(btn => {
      btn.onclick = ev => {
        if (ev) {
          ev.preventDefault();
          ev.stopPropagation();
        }
        const id = btn.dataset.noteDel;
        const item = state.parked.find(x => x.id === id);
        if (!confirm(`Delete "${item ? item.title : 'item'}"?`)) return;
        sendWS({ type: 'delete_parked', req_id: nextReqId(), item_id: id });
      };
    });
  }

  function openNotesSheet(preferredTab, all = false) {
    const contextual = hqRoot && !all;
    const items = contextual ? notesForCurrentView() : state.parked;
    if (preferredTab === 'note' || preferredTab === 'park') {
      state.notesTab = preferredTab;
    } else {
      const hasNotes = items.some(p => p.kind === 'note');
      const hasParks = items.some(p => p.kind !== 'note');
      if (!hasNotes && hasParks) state.notesTab = 'park';
      else state.notesTab = 'note';
    }
    state.renderedNotesSig = '';
    if (contextual) {
      closeOverlays();
      showHQPanel('notes');
    } else {
      elNotes.append($('notesContent'));
      showTool(elNotes);
      renderNotesSheet();
    }
  }

  function renderSavedHosts() {
    const hosts = availableHosts();
    const list = $('savedHostsList');
    const {up, total, known} = getSavedHostsSummary();
    const summary = $('savedHostsSummary');
    $('workspaceSettings').hidden = !workspaceKey;
    $('btnCheckHosts').hidden = !total && !workspaceKey && !$('gwGroups').childElementCount;
    $('connectNewSection').classList.toggle('sheet-divider', !!total);
    let status = known === total ? up + ' of ' + total + ' online' : up + ' online · ' + (total - known) + ' unconfirmed';
    if (!total) status = workspaceKey ? 'Waiting for hosts' : $('gwGroups').childElementCount ? '' : 'No computers yet';
    if (state.netOffline) status = 'Phone offline';
    else if (directoryError) status = directoryError;
    else if (checkingHosts) status = 'Checking status…';
    else if (total && known === total) {
      const checkedAt = Math.max(workspaceCheckedAt, state.hostProbeAt);
      if (checkedAt) status += ' · Checked ' + relTime(checkedAt);
    }
    if (summary.textContent !== status) summary.textContent = status;
    const markup = linkAskMarkup(hosts) + hosts.map(h => {
      const current = h.tunnelId === tunnelId;
      const workspace = machines.has(h.tunnelId);
      const eff = getHostEffectiveStatus(h);
      const health = state.hostHealth[h.tunnelId] || {};
      const title = workspace ? machineName(h) : formatHostName(h.hostName || eff.hostName, h.tunnelId);
      const [color, label] = ({
        online: ['up', 'Online'], offline: ['down', 'Offline'], revoked: ['down', 'Revoked'],
        checking: ['connecting', 'Checking…'], connecting: ['connecting', 'Connecting…'],
      })[eff.status] || ['', 'Unknown'];
      const meta = [];
      if (hosted && h.relay) {
        try {
          let rHost = new URL(h.relay).host;
          if (rHost.endsWith('.trycloudflare.com')) rHost = 'trycloudflare.com';
          if (rHost) meta.push(rHost);
        } catch (_) {}
      }
      if (workspace) {
        meta.push('Workspace');
        if (eff.status === 'online') {
          const n = sessionCount(h);
          meta.push(n + (n === 1 ? ' session' : ' sessions'));
        }
      } else {
        if (eff.status === 'online') {
          const n = current && state.connected && state.hostOnline ? state.sessions.length : (Number(health.sessionCount) || 0);
          const attn = current && state.connected && state.hostOnline
            ? state.sessions.filter(s => s.needs_input).length
            : (Number(health.needsInputCount) || 0);
          const run = current && state.connected && state.hostOnline
            ? state.sessions.filter(isWorkingSession).length
            : (Number(health.runningCount) || 0);
          if (n > 0) meta.push(n + (n === 1 ? ' session' : ' sessions'));
          if (attn > 0) meta.push('▲ ' + attn + ' needs you');
          else if (run > 0) meta.push('● ' + run + ' running');
        }
        if (health.dxhVersion) meta.push('v' + health.dxhVersion);
        if (health.harnesses?.length) meta.push(health.harnesses.join(', '));
      }
      if (eff.route) meta.push(eff.route === 'direct' ? 'Direct' : 'Relay');
      if (eff.status === 'offline') {
        const since = workspace ? h.offlineSince : health.offlineSec && health.checkedAt - health.offlineSec * 1000;
        if (since && relTime(since)) meta.push('Disconnected ' + relTime(since));
      }
      const id = esc(h.tunnelId);
      return '<div class="host-row' + (current ? ' active' : '') + '">' +
        '<button class="host-pick" type="button" data-pick-host="' + id + '" aria-current="' + current + '">' +
          '<span class="host-pick-name">' + esc(title) + (current ?
            '<svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m2 8 4 4 8-8"/></svg>' : '') + '</span>' +
          '<span class="host-status-pill ' + color + '"><span class="host-dot ' + color + '" aria-hidden="true"></span>' + label + '</span>' +
          '<span class="host-pick-meta">' + esc(meta.join(' · ')) + '</span></button>' +
        (workspace ? '' : '<button class="host-del" type="button" aria-label="Forget ' + esc(title) + '" data-del-host="' + id + '">✕</button>' + hostLinkMarkup(h, eff.status, hosts)) +
        '</div>';
    }).join('') + workspaceOrphansMarkup(hosts);
    if (list.renderedMarkup !== markup) {
      list.innerHTML = markup;
      list.renderedMarkup = markup;
    }
  }

  // One switch per computer: may my other computers open its sessions?
  function hostLinkMarkup(h, status, hosts) {
    const key = hostCatalogKey(h);
    if (!deviceOriginOK(hostOrigin(h)) || status === 'revoked') return '';
    const catalog = savedCatalog.get(key);
    const linked = isLinked(h) || !!catalog?.joined && !membersKnown(hostOrigin(h));
    const note = text => hosts.length > 1 ? '<div class="host-link note"><span>' + text + '</span></div>' : '';
    if (!linked && catalog?.joined && membersKnown(hostOrigin(h))) {
      return note('Linked from another phone. To manage it here, run <b>/remote off</b> and then <b>/remote</b> on that computer, and scan it again.');
    }
    if (!linked && catalog?.eligible === false && !catalog.joined) {
      return note('Linking with your other computers isn’t available for this one on this relay.');
    }
    const pending = queuedEnrollments.get(key);
    const want = hostLinks()[key] === 'want';
    let small = '';
    if (!linked && want) {
      if (pending?.running) small = 'Linking…';
      else if (status === 'offline') small = 'Links when it’s online';
      else small = linkTries.get(key)?.error || 'Linking…';
    } else if (linked && hosts.some(x => hostOrigin(x) !== hostOrigin(h))) small = 'Only by those on the same relay';
    return '<label class="host-link"><span>Reachable from my other computers' + (small ? '<small>' + esc(small) + '</small>' : '') + '</span>' +
      '<input class="ctl-switch" type="checkbox" role="switch" data-link-host="' + esc(h.tunnelId) + '"' + (linked || want ? ' checked' : '') + '></label>';
  }

  // Computers saved before linking was automatic: ask about them together, once.
  function linkAsk(hosts = availableHosts()) {
    const links = hostLinks();
    for (const origin of new Set(hosts.map(hostOrigin))) {
      if (!deviceOriginOK(origin)) continue;
      const mine = hosts.filter(h => hostOrigin(h) === origin && !machines.has(h.tunnelId) && getHostEffectiveStatus(h).status !== 'revoked');
      const undecided = mine.filter(h => {
        const c = savedCatalog.get(hostCatalogKey(h));
        return !links[hostCatalogKey(h)] && !isLinked(h) && !c?.joined && c?.eligible !== false;
      });
      const others = new Set((workspaceMemberList.get(origin) || []).map(m => m.id));
      for (const h of mine) if (links[hostCatalogKey(h)] === 'want') others.add(h.tunnelId);
      if (undecided.some(h => savedCatalog.get(hostCatalogKey(h))?.eligible) && undecided.length + others.size > 1) {
        return {hosts:undecided, others:others.size};
      }
    }
    return null;
  }

  function linkAskMarkup(hosts) {
    const ask = linkAsk(hosts);
    if (!ask) return '';
    const names = ask.hosts.map(h => '<b>' + esc(machineName(h)) + '</b>');
    if (ask.others) names.push(ask.others === 1 ? 'the one already linked' : 'the ' + ask.others + ' already linked');
    const list = names.length > 1 ? names.slice(0, -1).join(', ') + ' and ' + names.at(-1) : names[0];
    return '<div class="link-ask" role="group" aria-label="Link your computers">Let your computers reach each other?' +
      '<small>' + list + ' could open and control each other’s sessions. Say yes only if you trust them all.</small>' +
      '<div class="host-actions"><button class="opt-btn primary" type="button" data-link-all="1">Link them</button>' +
      '<button class="opt-btn" type="button" data-link-all="0">Not now</button></div></div>';
  }

  // Linked computers this phone isn't paired with (added from another install, or forgotten
  // while the relay was away): listed after the cards so they can still be unlinked.
  function workspaceOrphansMarkup(hosts) {
    let out = '';
    for (const [origin, members] of workspaceMemberList) {
      for (const m of members) {
        if (hosts.some(h => hostOrigin(h) === origin && h.tunnelId === m.id)) continue;
        const [color, label] = m.online ? ['up', 'Online'] : ['down', 'Offline'];
        const meta = [];
        if (hosted) { try { meta.push(new URL(origin).host); } catch (_) {} }
        meta.push('Linked', 'Not paired on this phone');
        out += '<div class="host-row orphan">' +
          '<div class="host-pick"><span class="host-pick-name">' + esc(m.name || m.id) + '</span>' +
            '<span class="host-status-pill ' + color + '"><span class="host-dot ' + color + '" aria-hidden="true"></span>' + label + '</span>' +
            '<span class="host-pick-meta">' + esc(meta.join(' · ')) + '</span></div>' +
          '<button class="opt-btn host-workspace-action quiet" type="button" data-leave-origin="' + esc(origin) + '" data-leave-orphan="' + esc(m.id) + '" data-leave-name="' + esc(m.name || m.id) + '">Unlink</button>' +
          '</div>';
      }
    }
    return out;
  }

  // The relay no longer lets the other computers reach it. False when that couldn't be confirmed.
  async function unlinkComputer(origin, id) {
    const key = origin + '/r/' + id;
    const pending = queuedEnrollments.get(key);
    if (pending) {
      cancelHostEnrollment(pending.host);
      await pending.settled; // it may just have been added
    }
    let hasOwner = false;
    try { hasOwner = !!localStorage.getItem(ownerPrefix + origin); } catch (_) {}
    if (!hasOwner) return true; // this phone never linked anything there
    relinked.set(key, Date.now()); // the reconnect can come before the answer
    try { noteMembers(origin, await deviceRequest(origin, 'remove', id)); }
    catch (_) { relinked.delete(key); return false; }
    noteRelink(key);
    if (savedCatalog.has(key)) {
      savedCatalog.set(key, {...savedCatalog.get(key), joined:false, eligible:undefined, checkedAt:0});
    }
    return true;
  }

  async function setReachable(h, on) {
    const key = hostCatalogKey(h);
    linkTries.delete(key);
    justScanned.delete(key);
    if (on) {
      setHostLink(key, 'want');
      requestHostEnrollment(h);
    } else {
      setHostLink(key, 'off');
      if (!await unlinkComputer(hostOrigin(h), h.tunnelId)) {
        showToast('Could not unlink ' + machineName(h) + '. Check your connection and try again.', 4000);
      }
      refreshDevices();
    }
    $('savedHostsList').renderedMarkup = null; // the tapped switch may differ from what was drawn
    renderSavedHosts();
  }

  async function forgetHost(h, name, button) {
    const key = hostCatalogKey(h);
    const linked = isLinked(h) || ['want', 'done'].includes(hostLinks()[key]);
    if (!confirm(linked ? 'Forget ' + name + ' on this phone and unlink it from your other computers?' : 'Forget ' + name + ' on this phone?')) return;
    if (linked) {
      button.disabled = true;
      setHostLink(key, 'off'); // nothing may link it again meanwhile
      const gone = await unlinkComputer(hostOrigin(h), h.tunnelId);
      button.disabled = false;
      if (!gone && !confirm('Could not unlink ' + name + '. Forget it on this phone anyway? Your other computers may still reach it.')) {
        setHostLink(key, 'done');
        renderSavedHosts();
        return;
      }
    }
    if (!savedLinkIsCurrent(h)) return;
    if (h.tunnelId === tunnelId) switchConnection('', '');
    setHostLink(key, '');
    savedCatalog.delete(key);
    removeSavedHost(h.tunnelId);
    forgetDrafts(h.tunnelId);
    delete state.hostHealth[h.tunnelId];
    if (!tunnelId && workspaceKey) {
      directoryTag = '';
      refreshDirectory();
    }
    updateHostUI();
    renderTimeline();
    renderSavedHosts();
    if (linked) refreshDevices();
    showToast('Removed ' + name);
  }

  $('savedHostsList').onclick = ev => {
    const btn = ev.target.closest('[data-pick-host],[data-del-host],[data-link-host],[data-link-all],[data-leave-orphan]');
    if (!btn) return;
    if (btn.dataset.leaveOrphan) {
      const {leaveName:name, leaveOrigin:origin, leaveOrphan:orphan} = btn.dataset;
      if (!confirm('Unlink ' + name + '? Your other computers will no longer reach it.')) return;
      btn.disabled = true;
      unlinkComputer(origin, orphan).then(gone => {
        btn.disabled = false;
        showToast(gone ? 'Unlinked ' + name : 'Could not unlink ' + name + '. Check your connection and try again.');
        refreshDevices();
      });
      return;
    }
    if (btn.dataset.linkAll) {
      for (const h of linkAsk()?.hosts || []) {
        setHostLink(hostCatalogKey(h), btn.dataset.linkAll === '1' ? 'want' : 'off');
        if (btn.dataset.linkAll === '1') requestHostEnrollment(h);
      }
      renderSavedHosts();
      return;
    }
    const id = btn.dataset.pickHost || btn.dataset.delHost || btn.dataset.linkHost;
    const h = availableHosts().find(x => x.tunnelId === id);
    if (!h) return;
    const name = machineName(h);
    if (btn.dataset.linkHost) { setReachable(h, btn.checked); return; }
    if (outboxBusy()) { showToast('Wait for your message to finish sending'); return; }
    if (btn.dataset.delHost) {
      forgetHost(h, name, btn);
    } else if (id === tunnelId && secret) {
      closeOverlays();
      if (!state.connected || !state.hostOnline) forceReconnectNow('Reconnecting to ' + name + '…');
    } else if (machines.has(id)) {
      visitMachine(id, {});
    } else {
      switchConnection(id, h.secret);
      showToast('Switching to ' + name);
    }
  };

  // Management credentials belong to this browser installation and relay.
  // Computers see only a digest. Never send the credential through a host.
  const ownerPrefix = storagePrefix + 'dxh_device_owner_v1:';
  // What was decided for each computer: 'want' = link it as soon as it can be reached, 'done' =
  // linked (from then on the relay's list is the truth), 'off' = keep it to itself. Nothing =
  // never asked. Kept apart from the saved hosts, whose records are rebuilt on every sync.
  const hostLinksKey = storagePrefix + 'dxh_host_links_v1';
  const linkTries = new Map();   // host key → {at, error} of the last failed try
  const justScanned = new Set(); // host keys to announce when they are linked
  const LINK_RETRY_MS = 60000;

  // Linking or unlinking makes a computer reconnect to the relay: a moment offline that isn't news.
  const relinked = new Map(); // host key → when
  function linkBlip() { return Date.now() - (relinked.get(relayOrigin + '/r/' + tunnelId) || 0) < 10000; }
  function noteRelink(key) {
    relinked.set(key, Date.now());
    setTimeout(probeSavedHosts, 1500);
  }
  const workspaceMembers = new Map();
  const workspaceMemberList = new Map(); // origin → [{id, name, online}], from the relay
  const queuedEnrollments = new Map();
  let refreshingSavedCatalog = false;

  function deviceOriginOK(origin) {
    return hosted ? validRelay(origin) : origin === location.origin && isSecureContext;
  }

  function hostOrigin(h) { return hosted ? h.relay : defaultRelay; }
  function hostCatalogKey(h) { return hostOrigin(h) + '/r/' + h.tunnelId; }
  function savedLinkIsCurrent(h) {
    return loadSavedHosts().some(saved => hostCatalogKey(saved) === hostCatalogKey(h) && saved.secret === h.secret);
  }

  function hostLinks() {
    try {
      const v = JSON.parse(localStorage.getItem(hostLinksKey));
      return v && typeof v === 'object' && !Array.isArray(v) ? v : {};
    } catch (_) { return {}; }
  }
  function setHostLink(key, value) {
    const links = hostLinks();
    if (value) links[key] = value; else delete links[key];
    try { localStorage.setItem(hostLinksKey, JSON.stringify(links)); }
    catch (_) { showToast('Could not save this on your phone'); }
  }
  function isLinked(h) { return !!workspaceMembers.get(hostOrigin(h))?.has(h.tunnelId); }
  // Before the relay's list has arrived, "linked, but not by me" can't be told from "linked".
  function membersKnown(origin) {
    if (workspaceMembers.has(origin)) return true;
    try { return !localStorage.getItem(ownerPrefix + origin); } catch (_) { return false; }
  }
  function noteMembers(origin, data) {
    if (!Array.isArray(data?.members)) return;
    workspaceMembers.set(origin, new Set(data.members.map(member => member.id)));
    workspaceMemberList.set(origin, data.members);
  }

  // pursueLinks links what should be linked and isn't yet: computers that were offline when
  // scanned, or whose last try failed a while ago.
  function pursueLinks() {
    const links = hostLinks();
    for (const h of loadSavedHosts()) {
      const key = hostCatalogKey(h);
      if (links[key] !== 'want' || queuedEnrollments.has(key) || machines.has(h.tunnelId)) continue;
      const seen = savedCatalog.get(key);
      if (isLinked(h)) { setHostLink(key, 'done'); continue; }
      if (!deviceOriginOK(hostOrigin(h)) || !seen?.eligible && !seen?.joined) continue;
      if (seen.joined && membersKnown(hostOrigin(h))) continue; // another phone's
      if (Date.now() - (linkTries.get(key)?.at || 0) > LINK_RETRY_MS) requestHostEnrollment(h);
    }
  }

  function withHostState(h, signal, handle) {
    const origin = hostOrigin(h);
    if (!deviceOriginOK(origin) || !hasWebCrypto()) return Promise.reject(Error('Secure connection required'));
    return new Promise((resolve, reject) => {
      const url = new URL('/ws/client', origin);
      url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
      url.searchParams.set('tunnel', h.tunnelId);
      const ws = new WebSocket(url);
      let done = false;
      let secure = false;
      let received = false;
      function finish(error, result) {
        if (done) return;
        done = true;
        clearTimeout(timeout);
        signal?.removeEventListener('abort', abort);
        detachAndCloseWS(ws);
        if (error) reject(error); else resolve(result);
      }
      const abort = () => finish(Error('Cancelled'));
      const timeout = setTimeout(() => finish(Error('Host did not respond')), 7000);
      if (signal?.aborted) { abort(); return; }
      signal?.addEventListener('abort', abort, {once:true});
      ws.onopen = () => ws.send(JSON.stringify({type:'auth', token:deriveRelayAuthToken(h.secret), e2e:true}));
      ws.onerror = () => finish(Error('Host unavailable'));
      ws.onclose = () => { if (!received) finish(Error('Host disconnected')); };
      ws.onmessage = async ev => {
        if (done || received) return;
        try {
          const wire = JSON.parse(ev.data);
          if (wire.type === 'auth_err' || wire.type === 'revoked') {
            if (isLinkGone(wire.error || wire.reason)) {
              if (savedLinkIsCurrent(h)) {
                savedCatalog.delete(hostCatalogKey(h));
                state.hostHealth[h.tunnelId] = {status:'revoked', checkedAt:Date.now()};
              }
              finish(Error('Pairing revoked'));
            } else finish(Error('Host offline'));
            return;
          }
          if (wire.type === 'auth_ok') {
            if (!wire.online) { finish(Error('Host offline')); return; }
            if (!wire.e2e) { finish(Error('Host does not support secure discovery')); return; }
            secure = true;
            return;
          }
          if (wire.type !== 'e2e' || !secure) return;
          const state = await decryptE2EEnvelope(h.secret, wire);
          if (done || received || state.type !== 'state_sync') return;
          received = true;
          clearTimeout(timeout);
          finish(null, await handle(state, ws));
        } catch (error) { finish(error); }
      };
    });
  }

  function cacheHostState(h, msg) {
    if (!savedLinkIsCurrent(h)) return;
    const key = hostCatalogKey(h);
    const previous = savedCatalog.get(key);
    savedCatalog.set(key, {
      sessions: Array.isArray(msg.sessions) ? msg.sessions : previous?.sessions || [],
      eligible: 'device_challenge' in msg || msg.type === 'state_sync' ? !!msg.device_challenge : previous?.eligible,
      joined: 'device_joined' in msg || msg.type === 'state_sync' ? !!msg.device_joined : previous?.joined,
      checkedAt: Date.now(),
    });
    const hostName = msg.host_name || h.hostName;
    if (hostName && h.hostName !== hostName) {
      writeSavedHosts(loadSavedHosts().map(saved => hostCatalogKey(saved) === key ? {...saved, hostName} : saved));
    }
    state.hostHealth[h.tunnelId] = {...state.hostHealth[h.tunnelId], status:'online', hostName, checkedAt:Date.now()};
  }

  function receiveDeviceState(msg) {
    const h = loadSavedHosts().find(saved => saved.tunnelId === tunnelId && saved.secret === secret && hostOrigin(saved) === relayOrigin);
    if (!h) return;
    cacheHostState(h, msg);
    pursueLinks();
  }

  async function refreshSavedCatalog() {
    if (gateway) return;
    if (refreshingSavedCatalog || document.hidden || state.netOffline) return;
    refreshingSavedCatalog = true;
    try {
      const hosts = loadSavedHosts().filter(h => deviceOriginOK(hostOrigin(h)) && !machines.has(h.tunnelId));
      const keys = new Set(hosts.map(hostCatalogKey));
      for (const key of savedCatalog.keys()) if (!keys.has(key)) savedCatalog.delete(key);
      const read = hosts.filter(h => {
        const key = hostCatalogKey(h);
        return (h.tunnelId !== tunnelId || !state.connected || !state.hostOnline) &&
          getHostEffectiveStatus(h).status !== 'revoked' && !queuedEnrollments.has(key) &&
          Date.now() - (savedCatalog.get(key)?.checkedAt || 0) > 12000;
      });
      // Keep at most three brief catalog sockets open at once.
      for (let i = 0; i < read.length; i += 3) {
        await Promise.all(read.slice(i, i + 3).map(async h => {
          try { await withHostState(h, null, msg => cacheHostState(h, msg)); }
          catch (error) {
            const key = hostCatalogKey(h);
            if (savedLinkIsCurrent(h) && getHostEffectiveStatus(h).status !== 'revoked') {
              savedCatalog.set(key, {...savedCatalog.get(key), checkedAt:Date.now()});
              if (error.message === 'Host offline') {
                state.hostHealth[h.tunnelId] = {...state.hostHealth[h.tunnelId], status:'offline', checkedAt:Date.now()};
              }
            }
          }
        }));
        if (elDrawer.classList.contains('open')) renderSessions();
        if (elConnect.classList.contains('open')) renderSavedHosts();
      }
      wakeEnrollments();
      pursueLinks();
    } finally { refreshingSavedCatalog = false; }
  }

  async function deviceRequest(origin, action, id, signal) {
    if (!deviceOriginOK(origin)) throw Error('Invalid relay');
    const owner = localStorage.getItem(ownerPrefix + origin);
    if (!owner) throw Error('Nothing linked from this phone');
    const request = new AbortController();
    const abort = () => request.abort();
    if (signal?.aborted) abort();
    signal?.addEventListener('abort', abort, {once:true});
    const timeout = setTimeout(abort, 8000);
    try {
      const res = await fetch(origin + '/api/devices', {
        method:'POST', redirect:'error', credentials:'omit', cache:'no-store',
        headers:{Authorization:'Bearer ' + owner, 'Content-Type':'application/json'},
        body:JSON.stringify({action, id}), signal:request.signal,
      });
      if (res.status === 409 && action === 'add') return null;
      if (res.status === 404 && action === 'remove') return null; // it already isn't linked
      if (res.status === 429) throw Error('The relay is busy or full. Trying again later.');
      if (!res.ok) throw Error('The relay could not do that');
      return await res.json();
    } finally {
      clearTimeout(timeout);
      signal?.removeEventListener('abort', abort);
    }
  }
  function cancelHostEnrollment(h) {
    const key = hostCatalogKey(h);
    const entry = queuedEnrollments.get(key);
    if (!entry) return;
    queuedEnrollments.delete(key);
    entry.controller.abort();
    renderSavedHosts();
  }

  function requestHostEnrollment(h) {
    const key = hostCatalogKey(h);
    if (queuedEnrollments.has(key) || !savedLinkIsCurrent(h) || !deviceOriginOK(hostOrigin(h))) return;
    queuedEnrollments.set(key, {
      host:h, controller:new AbortController(), running:false, settled:null,
      waiting:getHostEffectiveStatus(h).status === 'offline',
    });
    if (queuedEnrollments.get(key).waiting) setTimeout(probeSavedHosts, 1500); // perhaps it is only reconnecting
    renderSavedHosts();
    runNextEnrollment();
  }

  // Those that were waiting for their computer go on once it is seen online.
  function wakeEnrollments() {
    for (const entry of Array.from(queuedEnrollments.values())) {
      if (!savedLinkIsCurrent(entry.host)) cancelHostEnrollment(entry.host);
      else if (!entry.running && getHostEffectiveStatus(entry.host).status === 'online') entry.waiting = false;
    }
    runNextEnrollment();
  }

  // One at a time: linking makes a computer reconnect, and the relay limits how fast a phone may ask.
  let enrolling = false;
  function runNextEnrollment() {
    if (enrolling) return;
    const entry = Array.from(queuedEnrollments.values()).find(e => !e.waiting && !e.running);
    if (!entry) return;
    enrolling = true;
    entry.settled = runEnrollment(entry).finally(() => {
      enrolling = false;
      runNextEnrollment();
    });
  }

  async function runEnrollment(entry) {
    const {host:h, controller} = entry;
    const key = hostCatalogKey(h);
    const origin = hostOrigin(h);
    entry.running = true;
    renderSavedHosts();
    let already = false;
    try {
      await withHostState(h, controller.signal, async (msg, ws) => {
        cacheHostState(h, msg);
        if (msg.device_joined) {
          if (localStorage.getItem(ownerPrefix + origin)) {
            noteMembers(origin, await deviceRequest(origin, 'list', undefined, controller.signal));
            if (isLinked(h)) { already = true; return; }
          }
          throw Error('Linked from another phone');
        }
        if (!msg.device_challenge) throw Error('Linking isn’t available for this computer on this relay');
        const storageKey = ownerPrefix + origin;
        if (!localStorage.getItem(storageKey)) {
          localStorage.setItem(storageKey, bytesToB64URL(crypto.getRandomValues(new Uint8Array(32))));
        }
        const owner = localStorage.getItem(storageKey);
        const hash = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(owner));
        const frame = await encryptE2EEnvelope(h.secret, {
          type:'device_offer', device_owner:bytesToB64URL(new Uint8Array(hash)), device_challenge:msg.device_challenge
        });
        if (controller.signal.aborted || !savedLinkIsCurrent(h)) throw Error('Pairing changed');
        ws.send(JSON.stringify(frame));
        for (let i = 0; i < 12 && !controller.signal.aborted; i++) {
          relinked.set(key, Date.now()); // the reconnect can come before the answer
          const data = await deviceRequest(origin, 'add', h.tunnelId, controller.signal);
          if (data) { noteRelink(key); noteMembers(origin, data); return; }
          await new Promise(resolve => setTimeout(resolve, 350));
        }
        throw Error('The computer did not confirm. Trying again later.');
      });
      if (controller.signal.aborted) return; // switched off meanwhile: unlinkComputer finishes that
      setHostLink(key, 'done');
      linkTries.delete(key);
      const others = (workspaceMemberList.get(origin)?.length || 1) - 1;
      if (justScanned.delete(key) && others > 0 && !already) {
        const named = loadSavedHosts().find(saved => hostCatalogKey(saved) === key) || h; // its name may be new
        showToast(machineName(named) + ' is linked with your other computer' + (others > 1 ? 's' : ''), 8000,
          {label:'Undo', run:() => setReachable(h, false)});
      }
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error.message === 'Host offline') {
        entry.waiting = true;
        setTimeout(probeSavedHosts, 2000); // perhaps it is only reconnecting
      }
      else linkTries.set(key, {at:Date.now(), error:error.message});
    } finally {
      if (!entry.waiting && queuedEnrollments.get(key) === entry) queuedEnrollments.delete(key);
      entry.running = false;
      renderSavedHosts();
      refreshDevices();
    }
  }

  // refreshDevices asks each relay which computers this phone has linked there. The host cards
  // show it, with any this phone isn't paired with listed after them.
  async function refreshDevices() {
    let origins;
    try {
      origins = Object.keys(localStorage).filter(k => k.startsWith(ownerPrefix))
        .map(k => k.slice(ownerPrefix.length)).filter(deviceOriginOK);
    } catch (_) { return; }
    for (const origin of Array.from(workspaceMemberList.keys())) {
      if (!origins.includes(origin)) { workspaceMemberList.delete(origin); workspaceMembers.delete(origin); }
    }
    await Promise.all(origins.map(async origin => {
      try {
        noteMembers(origin, await deviceRequest(origin, 'list'));
      } catch (_) {} // keep what the relay last said
    }));
    renderSavedHosts();
  }

  let checkingHosts = false;
  async function checkHosts() {
    if (checkingHosts) return;
    checkingHosts = true;
    distributed?.refreshGroups();
    refreshDevices();
    refreshSavedCatalog();
    $('btnCheckHosts').disabled = true;
    renderSavedHosts();
    try {
      await Promise.all([refreshDirectory(), probeSavedHosts()]);
    } finally {
      checkingHosts = false;
      $('btnCheckHosts').disabled = false;
      renderSavedHosts();
    }
  }

  function revealLinkInput() {
    $('pairByLink').hidden = false;
    $('connectUrlInput').focus();
  }

  function openConnectSheet() {
    if (gateway) return gateway.choose();
    // Hosts → Scan → Paste link returns to the existing host form.
    if (drawerPages.at(-1)?.tool === elQR) backFromTool();
    if (drawerPages.at(-1)?.tool !== elConnect) {
      $('connectUrlInput').value = '';
      $('pairByLink').hidden = availableHosts().length > 0;
      $('workspaceSettings').open = false;
    }
    updateInstallButton();
    showTool(elConnect);
    elConnect.scrollTop = 0;
    checkHosts();
  }

  function submitConnectLink() {
    const parsed = parseRemoteLink($('connectUrlInput').value);
    if (!parsed) {
      showToast(hosted ? 'Paste the full HTTPS link from DXH' : 'Paste a host or workspace link from dxh');
      return;
    }
    pairLink(parsed);
  }

