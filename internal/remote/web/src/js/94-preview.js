  const previewDialog = $('previewDialog');
  const previewReadyLink = $('previewReadyLink');
  const previewRequests = new Map();
  let previewRefreshPending = 0;
  const localhostPreviewURL = /^https?:\/\/(?:localhost|127\.0\.0\.1|\[::1\]):(\d{1,5})(\/[^\s<>)"'`]*)?$/i;

  function parsePreviewTarget(value, allowPort = true) {
    const match = value.match(localhostPreviewURL) ||
      (allowPort && value.match(/^(\d{1,5})(\/[^\s<>)"'`]*)?$/));
    if (!match) return null;
    const port = Number(match[1]);
    return port > 0 && port <= 65535 ? {port, path: match[2] || ''} : null;
  }

  function previewRequest(type, fields, cb) {
    const req_id = nextReqId();
    const timeout = setTimeout(() => {
      previewRequests.get(req_id)?.({error: 'Host did not respond. Try again in a moment.'});
    }, 10000);
    const finish = msg => {
      clearTimeout(timeout);
      previewRequests.delete(req_id);
      if (Array.isArray(msg.previews) && type !== 'preview_ports') {
        state.previews = msg.previews;
        renderPreviews();
      }
      cb(msg);
    };
    previewRequests.set(req_id, finish);
    if (!state.netOffline && state.connected && state.hostOnline) {
      try { if (sendWS({type, req_id, ...fields})) return; } catch (_) {}
    }
    finish({error: 'Host is offline'});
  }

  function receivePreviewState(msg) {
    state.previewDomain = msg.preview_domain || '';
    if (Array.isArray(msg.previews)) state.previews = msg.previews;
    renderPreviews();
  }

  function resetPreviews() {
    for (const finish of previewRequests.values()) finish({canceled: true});
    state.previews = [];
    state.previewPorts = [];
    state.previewDomain = '';
    previewRefreshPending = 0;
    $('previewForm').reset();
    clearPreviewFeedback();
    if (previewDialog.open) previewDialog.close();
    $('previewActive').replaceChildren();
    $('previewListening').replaceChildren();
    renderPreviews();
  }

  function previewTransport(preview) {
    if (state.connRoute === 'direct' && preview.direct_url) {
      return preview.direct_url.startsWith('http:') ? 'Local' : 'Tailscale';
    }
    if (preview.transport === 'relay') return 'Relay';
    if (preview.transport === 'local') return 'Local';
    return 'Tailscale';
  }

  function renderPreviews() {
    const count = state.previews.length;
    $('previewHeaderDot').hidden = !count;
    $('btnHeaderActions').setAttribute('aria-label', count ? `Session actions, ${count} active localhost ${count === 1 ? 'preview' : 'previews'}` : 'Session actions');
    $('previewCount').hidden = !count;
    $('previewCount').textContent = count || '';
    if (!previewDialog.open) return;

    $('previewRefresh').disabled = !!previewRefreshPending;
    const active = $('previewActive');
    const activeHTML = state.previews.map(preview => `
      <div class="preview-row">
        <div class="preview-row-main">
          <strong class="preview-port">:${esc(preview.port)}</strong>
          <span class="preview-tag">${previewTransport(preview)}</span>
          ${preview.label ? `<span class="preview-label">${esc(preview.label)}</span>` : ''}
        </div>
        <div class="preview-row-actions">
          <button class="opt-btn" type="button" data-preview-open="${esc(preview.port)}" aria-label="Open preview :${esc(preview.port)}">Open ↗</button>
          <button class="opt-btn preview-stop" type="button" data-preview-stop="${esc(preview.port)}" aria-label="Stop preview :${esc(preview.port)}">Stop</button>
        </div>
      </div>`).join('') || `<p class="preview-empty">${previewRefreshPending ? 'Checking active previews…' : 'No active previews.'}</p>`;
    if (active.innerHTML !== activeHTML) active.innerHTML = activeHTML;

    const listening = $('previewListening');
    const portsHTML = state.previewPorts.map(({port, process}) => `
      <div class="preview-row">
        <div class="preview-row-main">
          <strong class="preview-port">:${esc(port)}</strong>
          ${process ? `<span class="preview-label">${esc(process)}</span>` : ''}
        </div>
        ${state.previews.some(preview => preview.port === port)
          ? '<span class="preview-tag preview-live">Active</span>'
          : `<button class="opt-btn" type="button" data-preview-open="${esc(port)}" aria-label="Preview localhost :${esc(port)}">Preview</button>`}
      </div>`).join('') || `<p class="preview-empty">${previewRefreshPending
        ? 'Looking for listening ports…'
        : 'Start a local dev server like <code>npm run dev</code>, then refresh or enter a port above.'}</p>`;
    if (listening.innerHTML !== portsHTML) listening.innerHTML = portsHTML;
  }

  function showPreviewStatus(message, error = false) {
    if (!previewDialog.open) {
      if (message) showToast(message, error ? 6000 : 2600);
      return;
    }
    const status = $('previewStatus');
    status.textContent = message;
    status.hidden = !message;
    status.classList.toggle('error', error);
  }

  function clearPreviewFeedback() {
    const status = $('previewStatus');
    status.hidden = true;
    status.textContent = '';
    previewReadyLink.hidden = true;
    previewReadyLink.removeAttribute('href');
    previewReadyLink.textContent = '';
  }

  function refreshPreviews() {
    if (previewRefreshPending) return;
    clearPreviewFeedback();
    previewRefreshPending = 2;
    renderPreviews();
    for (const type of ['preview_list', 'preview_ports']) {
      previewRequest(type, {}, msg => {
        if (msg.canceled) return;
        previewRefreshPending--;
        if (type === 'preview_ports' && msg.ok) state.previewPorts = msg.preview_ports || [];
        if (!msg.ok && previewDialog.open) showPreviewStatus(msg.error || 'Could not refresh localhost previews.', true);
        renderPreviews();
      });
    }
  }

  function openPreviewSheet() {
    if (!previewDialog.open) {
      closeOverlays();
      previewDialog.showModal();
    }
    refreshPreviews();
  }

  function openLocalPreview(port, path = '', label = '') {
    clearPreviewFeedback();
    let win;
    try { win = window.open('', '_blank'); } catch (_) {}
    try { if (win) win.opener = null; } catch (_) {}
    try {
      if (win) {
        win.document.open();
        win.document.write(`<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="color-scheme" content="dark"><title>Localhost preview</title><body style="margin:0;min-height:100vh;display:grid;place-items:center;background:#14171c;color:#e6edf3;font:16px system-ui">Connecting to localhost:${esc(port)}…</body>`);
        win.document.close();
      }
    } catch (_) {}

    const closeWindow = () => {
      try { if (win && !win.closed) win.close(); } catch (_) {}
    };
    if (previewDialog.open) showPreviewStatus(`Connecting to localhost:${port}…`);
    previewRequest('preview_open', {port, preview_path: path, text: label}, msg => {
      if (msg.canceled) return closeWindow();
      const preview = msg.preview || {};
      const authUrl = (state.connRoute === 'direct' && preview.direct_auth_url) ||
        preview.auth_url || preview.relay_auth_url || preview.direct_auth_url;
      if (!msg.ok || !/^https?:\/\//i.test(authUrl || '')) {
        closeWindow();
        showPreviewStatus(msg.error || 'Host did not return a preview link.', true);
        return;
      }
      try {
        if (win && !win.closed) {
          win.location.replace(authUrl);
          showPreviewStatus('');
          return;
        }
      } catch (_) { closeWindow(); }

      if (!previewDialog.open) openPreviewSheet();
      showPreviewStatus('');
      previewReadyLink.href = authUrl;
      previewReadyLink.textContent = `Open Preview :${port} ↗`;
      previewReadyLink.hidden = false;
      previewReadyLink.focus({preventScroll: true});
    });
  }

  function stopLocalPreview(port) {
    clearPreviewFeedback();
    previewRequest('preview_close', {port}, msg => {
      if (msg.canceled) return;
      if (!msg.ok) showPreviewStatus(msg.error || 'Could not stop preview.', true);
      else if (!previewDialog.open) showToast(`Preview :${port} stopped`);
    });
  }

  function previewCommand(arg) {
    if (!arg) return openPreviewSheet();
    const stop = arg.match(/^(?:stop|close)\s+(\d{1,5})$/i);
    const target = parsePreviewTarget(stop ? stop[1] : arg);
    if (!target) return showToast('Use /preview [port[/path] | stop <port>]');
    if (stop) stopLocalPreview(target.port);
    else openLocalPreview(target.port, target.path);
  }

  $('btnPreviewTop').onclick = () => {
    elHeaderActions.close();
    openPreviewSheet();
  };
  $('previewRefresh').onclick = refreshPreviews;
  $('previewClose').onclick = () => previewDialog.close();
  previewDialog.addEventListener('close', () => {
    if (!previewDialog.open) clearPreviewFeedback();
  });
  $('previewForm').onsubmit = ev => {
    ev.preventDefault();
    const target = parsePreviewTarget($('previewPortInput').value.trim());
    if (!target) return showPreviewStatus('Enter a port from 1 to 65535, with an optional path like 3000/app.', true);
    openLocalPreview(target.port, target.path);
  };
  previewDialog.addEventListener('click', ev => {
    const open = ev.target.closest('[data-preview-open]');
    if (open) {
      const port = Number(open.dataset.previewOpen);
      const active = state.previews.find(preview => preview.port === port);
      const listening = state.previewPorts.find(listener => listener.port === port);
      openLocalPreview(port, active?.path, active?.label || listening?.process);
    }
    const stop = ev.target.closest('[data-preview-stop]');
    if (stop) stopLocalPreview(Number(stop.dataset.previewStop));
  });
  previewReadyLink.onclick = () => {
    const href = previewReadyLink.href;
    setTimeout(() => {
      if (previewReadyLink.href === href) clearPreviewFeedback();
    }, 0);
  };
  elTimeline.addEventListener('click', ev => {
    const chip = ev.target.closest('button[data-preview-port]');
    if (chip) openLocalPreview(Number(chip.dataset.previewPort), chip.dataset.previewPath);
  });
