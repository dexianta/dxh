  function openDrawer() {
    closeOverlays();
    state.drawerFolderOrder = null;
    state.foldersClosed = false;
    elDrawer.classList.add('open');
    if (sideWide.matches) document.documentElement.classList.add('side-docked');
    else elBackdrop.classList.add('open');
    $('btnDrawer').setAttribute('aria-expanded', 'true');
    renderSessions();
    updateHostUI();
    refreshDirectory();
    refreshSavedCatalog();
    listScrollRestore('restore');
    if (hasOtherSavedHosts() && (Date.now() - state.hostProbeAt) > 15000) {
      probeSavedHosts();
    }
  }

  function hideSidebar() {
    document.documentElement.classList.remove('side-docked');
    closeOverlays();
  }

  function toggleSidebar() {
    if (!sideWide.matches) { openDrawer(); return; }
    sideOpen = !sideDocked();
    try { localStorage.setItem('dxh_sidebar', sideOpen ? 'shown' : 'hidden'); } catch (_) {}
    if (sideOpen) openDrawer();
    else hideSidebar();
  }

  // Resizing moves only the list: an open file, preview or dialog stays as it is.
  function dockSidebar() {
    const covered = drawerCovers();
    if (!covered && !sideOpen) return;
    document.documentElement.classList.add('side-docked');
    elDrawer.classList.add('open');
    if (covered) elBackdrop.classList.remove('open');
    $('btnDrawer').setAttribute('aria-expanded', 'true');
    renderSessions();
    updateHostUI();
  }

  function undockSidebar() {
    if (!sideDocked()) return;
    while (drawerPages.length) backFromTool();
    document.documentElement.classList.remove('side-docked');
    elDrawer.classList.remove('open', 'searching');
    state.drawerFolderOrder = null;
    $('btnDrawer').setAttribute('aria-expanded', 'false');
    scheduleMarkSeen();
  }

  sideWide.addEventListener('change', () => { if (sideWide.matches) dockSidebar(); else undockSidebar(); });

  const DEFAULT_PROVIDER_MODELS = {
    agy: {
      harness: 'agy',
      effort_label: 'Thinking',
      live: false,
      models: [
        { id: 'gemini-4-neon', label: 'Gemini 4 Neon', default_effort: 'high', efforts: ['low', 'medium', 'high', 'xhigh'], combine_effort: true, is_default: true },
        { id: 'gemini-4-carbon', label: 'Gemini 4 Carbon', default_effort: 'medium', efforts: ['low', 'medium', 'high'], combine_effort: true },
        { id: 'gemini-4-hydrogen', label: 'Gemini 4 Hydrogen', default_effort: 'high', efforts: ['low', 'medium', 'high', 'xhigh'], combine_effort: true },
        { id: 'gemini-pro-orchestrator', label: 'Orchestrator (Carbon)', default_effort: '', efforts: [] },
      ],
    },
    codex: {
      harness: 'codex',
      effort_label: 'Reasoning',
      live: false,
      models: [
        { id: 'gpt-5.3-codex', label: 'gpt-5.3-codex', default_effort: 'medium', efforts: ['low', 'medium', 'high', 'xhigh'], is_default: true },
        { id: 'gpt-5.2-codex', label: 'gpt-5.2-codex', default_effort: 'medium', efforts: ['low', 'medium', 'high', 'xhigh'] },
        { id: 'o3', label: 'o3', default_effort: 'high', efforts: ['low', 'medium', 'high', 'xhigh'] },
      ],
    },
    claude: {
      harness: 'claude',
      effort_label: 'Effort',
      live: true,
      models: [
        { id: 'claude-opus-5-5', label: 'Claude Opus 5.5', default_effort: 'high', efforts: ['low', 'medium', 'high', 'xhigh', 'max'], is_default: true },
        { id: 'claude-fable-5-2', label: 'Claude Fable 5.2', default_effort: 'high', efforts: ['low', 'medium', 'high', 'xhigh', 'max'] },
        { id: 'claude-sonnet-5-5', label: 'Claude Sonnet 5.5', default_effort: 'medium', efforts: ['low', 'medium', 'high', 'xhigh', 'max'] },
        { id: 'claude-haiku-5-5', label: 'Claude Haiku 5.5', default_effort: 'low', efforts: [] },
      ],
    },
  };

  function applyIncomingModels(list) {
    if (!Array.isArray(list)) return;
    for (const pm of list) {
      if (!pm || !pm.harness || !Array.isArray(pm.models) || !pm.models.length) continue;
      const h = String(pm.harness).toLowerCase();
      const prev = state.models[h];
      if (prev && prev.live && !pm.live) continue;
      state.models[h] = pm;
    }
    if (elControls.classList.contains('open')) {
      syncControlsModelPickers();
    }
    syncModelPicker();
    renderSuperviseForm();
  }

  function splitModelEffort(model, effort) {
    const m = String(model || '').trim();
    const e = String(effort || '').trim();
    if (!m) return { base: '', effort: e };
    const low = m.toLowerCase();
    for (const tier of ['xhigh', 'medium', 'high', 'low', 'max']) {
      const suffix = '-' + tier;
      if (low.endsWith(suffix)) {
        const base = m.slice(0, m.length - suffix.length);
        if (!e) return { base, effort: tier };
        if (e.toLowerCase() === tier) return { base, effort: e };
        return { base: m, effort: e };
      }
    }
    return { base: m, effort: e };
  }

  function providerModelsForHarness(harness) {
    const h = String(harness || '').toLowerCase();
    const cur = state.models[h];
    if (cur && Array.isArray(cur.models) && cur.models.length) return cur;
    return DEFAULT_PROVIDER_MODELS[h] || { harness: h, effort_label: 'Effort', live: false, models: [] };
  }

  function claudeAliasModelID(options, model) {
    const alias = String(model || '').trim().toLowerCase();
    if (!['opus', 'sonnet', 'haiku', 'fable'].includes(alias)) return '';
    const found = options.find(o => String(o.id || '').toLowerCase().startsWith('claude-' + alias + '-'));
    return found ? found.id : '';
  }

  function buildModelPickerData(harness, curModel, curEffort) {
    const h = String(harness || '').toLowerCase();
    const pm = providerModelsForHarness(h);
    const options = (pm.models || []).map(o => ({
      id: String(o.id || ''),
      label: String(o.label || o.id || ''),
      default_effort: String(o.default_effort || ''),
      efforts: Array.isArray(o.efforts) ? o.efforts.map(e => String(e)) : [],
      combine_effort: !!o.combine_effort,
      is_default: !!o.is_default,
    }));
    const curM = String(curModel || '').trim();
    const curE = String(curEffort || '').trim();
    const split = splitModelEffort(curM, curE);

    if ((!pm.live && h !== 'claude') || !curM) {
      if (!options.some(o => o.id === '')) {
        options.unshift({
          id: '',
          label: 'Default (' + (h || 'provider') + ')',
          default_effort: '',
          efforts: (!curM && curE) ? [curE] : [],
          combine_effort: false,
          is_default: false,
        });
      }
    }

    let selectedIdx = -1;
    if (!curM) {
      selectedIdx = options.findIndex(o => o.id === '');
    } else if (h === 'agy') {
      selectedIdx = options.findIndex(o => o.id === curM || (o.combine_effort && split.base && o.id === split.base));
    } else if (h === 'claude') {
      const target = claudeAliasModelID(options, split.base) || split.base;
      selectedIdx = options.findIndex(o => o.id === target);
    } else {
      selectedIdx = options.findIndex(o => o.id === curM);
    }

    if (selectedIdx < 0 && curM) {
      options.unshift({
        id: curM,
        label: curM,
        default_effort: curE,
        efforts: curE ? [curE] : [],
        combine_effort: false,
        is_default: false,
      });
      selectedIdx = 0;
    }
    if (selectedIdx < 0) selectedIdx = 0;

    const selectedOpt = options[selectedIdx] || { id: '', label: 'Default', default_effort: '', efforts: [], combine_effort: false };
    const efforts = selectedOpt.efforts.slice();
    const targetEff = (h === 'agy' || h === 'claude') ? split.effort : curE;
    let selectedEffort = '';
    if (efforts.length) {
      const exact = targetEff ? efforts.find(e => e.toLowerCase() === targetEff.toLowerCase()) : '';
      if (exact) {
        selectedEffort = exact;
      } else if (targetEff) {
        efforts.push(targetEff);
        selectedEffort = targetEff;
      } else {
        const def = selectedOpt.default_effort && efforts.find(e => e.toLowerCase() === selectedOpt.default_effort.toLowerCase());
        selectedEffort = def || efforts[0];
      }
    }
    return {
      options,
      selectedOpt,
      efforts,
      selectedEffort,
      effortLabel: pm.effort_label || 'Effort',
    };
  }

  function resolveModelEffort(opt, effort) {
    if (!opt || !opt.id) return { model: '', effort: String(effort || '').trim() };
    const effs = Array.isArray(opt.efforts) ? opt.efforts : [];
    if (!opt.combine_effort) {
      if (!effs.length) return { model: opt.id, effort: '' };
      return { model: opt.id, effort: String(effort || '').trim() };
    }
    let eff = String(effort || '').trim();
    if (!eff) eff = opt.default_effort || '';
    if (!eff && effs.length) eff = effs[0];
    if (eff) return { model: opt.id + '-' + eff, effort: '' };
    return { model: opt.id, effort: '' };
  }

  function renderControlsEffortSelect(opt, effort, effortLabel) {
    const effRow = $('ctrlEffortRow');
    const effLabelEl = $('ctrlEffortLabel');
    const effSel = $('ctrlEffort');
    if (effLabelEl && effortLabel) effLabelEl.textContent = effortLabel;
    const effs = (opt && Array.isArray(opt.efforts)) ? opt.efforts.slice() : [];
    if (!effs.length) {
      effSel.innerHTML = '';
      effRow.hidden = true;
      return '';
    }
    let chosen = effort ? effs.find(e => e.toLowerCase() === String(effort).toLowerCase()) : '';
    if (!chosen && effort) {
      effs.push(String(effort));
      chosen = String(effort);
    }
    if (!chosen) {
      const def = opt.default_effort && effs.find(e => e.toLowerCase() === opt.default_effort.toLowerCase());
      chosen = def || effs[0];
    }
    effSel.innerHTML = effs.map(e => `<option value="${esc(e)}">${esc(e)}</option>`).join('');
    effSel.value = chosen;
    effRow.hidden = false;
    return chosen;
  }

  function syncControlsModelPickers() {
    if (!state.task) return;
    const data = buildModelPickerData(state.task.harness, state.task.model, state.task.effort);
    state.controlsModelOptions = data.options;
    const modelSel = $('ctrlModel');
    modelSel.innerHTML = data.options.map(o => `<option value="${esc(o.id)}">${esc(o.label || o.id)}</option>`).join('');
    modelSel.value = data.selectedOpt.id;
    renderControlsEffortSelect(data.selectedOpt, data.selectedEffort, data.effortLabel);
  }

  function syncControlsSheet(forceRename) {
    if (!state.task) return;
    $('ctrlHarness').value = state.task.harness;
    $('ctrlPermissions').value = state.task.permission_mode || 'auto';
    syncControlsModelPickers();
    if (forceRename || document.activeElement !== $('ctrlRename')) {
      $('ctrlRename').value = state.task.name || '';
    }
    $('ctrlSticky').checked = state.stickyPromptOn;
  }

  function openControls() {
    if (!state.task) { openDrawer(); return; }
    closeOverlays();
    elControls.classList.add('open');
    elBackdrop.classList.add('open');
    elControls.scrollTop = 0;
    syncControlsSheet(true);
    if (state.connected) {
      sendWS({ type: 'get_models', req_id: nextReqId(), harness: state.task.harness });
    }
  }

  function syncNewSheetUI() {
    const busy = !!state.pendingCreateTask;
    $('newMachine').disabled = busy;
    const confirming = !!state.confirmCreateFolder;
    const confirmBox = $('newFolderConfirm');
    if (confirmBox) {
      confirmBox.classList.toggle('open', confirming);
      if (confirming) {
        $('newFolderConfirmPath').textContent = state.confirmCreateFolder.displayPath || state.confirmCreateFolder.cwd || '';
      }
      $('btnNewFolderCreate').disabled = busy;
      $('btnNewFolderCreate').textContent = (busy && state.pendingCreateTask && state.pendingCreateTask.createDir) ? 'Creating…' : 'Create folder';
      $('btnNewFolderEdit').disabled = busy;
    }
    const createBtn = $('btnCreateNew');
    if (createBtn) {
      createBtn.style.display = confirming ? 'none' : '';
      createBtn.disabled = busy;
      createBtn.textContent = busy ? 'Creating…' : 'Create';
    }
  }

  function clearNewSheetFeedback() {
    state.confirmCreateFolder = null;
    const errEl = $('newSheetError');
    if (errEl) {
      errEl.textContent = '';
      errEl.classList.remove('open');
    }
    syncNewSheetUI();
  }

  function showNewSheetError(message) {
    state.confirmCreateFolder = null;
    const errEl = $('newSheetError');
    if (errEl) {
      errEl.textContent = message || '';
      errEl.classList.toggle('open', !!message);
    }
    syncNewSheetUI();
  }

  function submitNewSession(createDir) {
    if (state.pendingCreateTask) return;
    if (!state.connected || !state.hostOnline) {
      showNewSheetError('This host is unavailable. Reconnect or select another host.');
      return;
    }
    const cwd = isWorkMode()
      ? ($('newFolderSelect').value || '')
      : (($('newFolderCustom').value || '').trim() || $('newFolderSelect').value || '');
    const name = ($('newName').value || '').trim();
    const prompt = ($('newPrompt').value || '').trim();
    const harness = isWorkMode() ? 'work' : state.newHarness;
    if (!createDir) {
      clearNewSheetFeedback();
    } else {
      const errEl = $('newSheetError');
      if (errEl) {
        errEl.textContent = '';
        errEl.classList.remove('open');
      }
    }
    const reqID = nextReqId();
    const payload = {
      type: 'create_task',
      req_id: reqID,
      harness,
      cwd,
      name,
      prompt,
    };
    if (createDir) payload.create_dir = true;
    if (!sendWS(payload)) {
      showNewSheetError('Not connected to host');
      showToast('Not connected');
      return;
    }
    state.pendingCreateTask = { reqID, harness, cwd, name, prompt, createDir: !!createDir };
    syncNewSheetUI();
  }

  function finishCreateTask(msg) {
    const pending = state.pendingCreateTask;
    if (!pending || msg.req_id !== pending.reqID) return '';
    state.pendingCreateTask = null;
    if (msg.ok) {
      clearNewSheetFeedback();
      if (elNew.classList.contains('open')) {
        closeOverlays();
      }
      return 'ok';
    }
    if (msg.error_code === 'folder_not_found' && elNew.classList.contains('open')) {
      const errEl = $('newSheetError');
      if (errEl) {
        errEl.textContent = '';
        errEl.classList.remove('open');
      }
      state.confirmCreateFolder = {
        cwd: pending.cwd,
        displayPath: msg.cwd || pending.cwd,
      };
      syncNewSheetUI();
      return 'handled';
    }
    if (elNew.classList.contains('open')) {
      showNewSheetError(msg.error || 'Failed to create session');
      return 'handled';
    }
    syncNewSheetUI();
    return '';
  }

  function updateMachinePicker() {
    const picker = $('newMachine');
    $('newMachineField').hidden = !machines.has(tunnelId);
    if (!machines.has(tunnelId)) return;
    const choices = Array.from(machines.values(), h => [h.tunnelId, machineName(h), workspaceStatus(h)]);
    const sig = JSON.stringify([tunnelId, choices]);
    if (picker.dataset.sig === sig) return;
    picker.dataset.sig = sig;
    picker.replaceChildren();
    for (const [id, name, status] of choices) {
      const option = new Option(name + (status === 'online' ? '' : status === 'offline' ? ' · Offline' : ' · Unknown'), id);
      option.disabled = status !== 'online';
      picker.add(option);
    }
    picker.value = tunnelId;
  }

  $('newMachine').onchange = () => {
    const id = $('newMachine').value;
    $('newMachine').value = tunnelId;
    if (id === tunnelId || state.pendingCreateTask) return;
    const form = {name: $('newName').value, prompt: $('newPrompt').value};
    visitMachine(id, {create: true, form});
  };

  function openNewSheet(preferredCwd, form, switchedHost = false) {
    const real = cwd => (cwd && cwd !== OTHER_FOLDER && cwd !== REMOTE_FORKS_TAB) ? normFolderCwd(cwd) : '';
    const rawExplicit = String(preferredCwd || '').trim();
    const explicit = real(rawExplicit);
    const inDrawer = elDrawer.classList.contains('open');
    if (inDrawer && !switchedHost && machineFilter && machineFilter !== tunnelId) {
      visitMachine(machineFilter, {create: true, cwd: explicit});
      return;
    }
    if (!tunnelId || (!gateway && !secret)) {
      openConnectSheet();
      showToast('Connect to a host to start a session');
      return;
    }
    updateMachinePicker();
    showTool(elNew);
    const activeTaskFolder = state.task ? real(sessionProjectRoot(state.task) || state.task.cwd) : '';
    const pick = explicit || (inDrawer ? real(state.selectedFolder) : activeTaskFolder) || activeTaskFolder || real(state.selectedFolder);
    populateFolderSelect(pick);
    const sel = $('newFolderSelect');
    const optExists = pick && Array.from(sel.options).some(o => o.value === pick);
    if (optExists) {
      sel.value = pick;
      $('newFolderCustom').value = '';
    } else if (explicit) {
      $('newFolderCustom').value = explicit;
    } else {
      $('newFolderCustom').value = '';
    }
    $('newName').value = form?.name || '';
    $('newPrompt').value = form?.prompt || '';
    $('newPrompt').placeholder = isWorkMode() ? 'What would you like help with?' : 'What should the agent work on?';
    if (isWorkMode()) state.newHarness = 'work';
    clearNewSheetFeedback();
  }

  function fmtBytes(n) {
    if (n < 1024) return n + ' B';
    if (n >= 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + ' MB';
    return Math.max(1, Math.round(n / 1024)) + ' KB';
  }

  function renderAttachStrip() {
    const strip = $('attachStrip');
    if (!strip) return;
    if (state.pendingAttachments.length === 0) {
      strip.style.display = 'none';
      strip.innerHTML = '';
      updateComposerState();
      return;
    }
    strip.style.display = 'flex';
    strip.innerHTML = state.pendingAttachments.map((item, i) => {
      const meta = '<span class="attach-chip-meta"><span class="attach-chip-name">' + esc(item.name) +
        '</span><span class="attach-chip-size">' + esc(fmtBytes(item.bytes)) + '</span></span>';
      const kind = item.name.match(/\.([a-z0-9]{1,5})$/i)?.[1] || 'file';
      const preview = item.file
        ? `<div class="attach-file"><span class="attach-file-type">${kind}</span>${meta}</div>`
        : `<button class="attach-chip-preview" type="button" data-idx="${i}" aria-label="Preview ${esc(item.name)}" aria-haspopup="dialog" aria-controls="attachmentPreview"><img src="${esc(item.previewUrl)}" alt="">${meta}</button>`;
      return `<div class="attach-chip" title="${esc(item.name)}">${preview}<button class="attach-chip-del" type="button" data-idx="${i}" aria-label="Remove ${esc(item.name)}">✕</button></div>`;
    }).join('');
    strip.querySelectorAll('.attach-chip-preview').forEach(btn => {
      btn.onclick = () => {
        const idx = Number(btn.dataset.idx);
        const imgs = [];
        let targetIdx = 0;
        state.pendingAttachments.forEach((item, i) => {
          if (item.file) return;
          if (i === idx) targetIdx = imgs.length;
          imgs.push({ name: item.name, size: item.bytes, src: item.previewUrl });
        });
        if (!imgs.length) return;
        openAttachmentLightbox(imgs, targetIdx);
      };
    });
    strip.querySelectorAll('.attach-chip-del').forEach(btn => {
      btn.onclick = () => {
        const idx = Number(btn.dataset.idx);
        if (!Number.isNaN(idx) && idx >= 0 && idx < state.pendingAttachments.length) {
          state.pendingAttachments.splice(idx, 1);
          renderAttachStrip();
        }
      };
    });
    updateComposerState();
  }

  function compressImageFile(file, maxBytesPerImg) {
    return new Promise((resolve, reject) => {
      const url = URL.createObjectURL(file);
      const img = new Image();
      img.onload = () => {
        try {
          let w = img.naturalWidth || img.width;
          let h = img.naturalHeight || img.height;
          if (!w || !h) { URL.revokeObjectURL(url); reject(new Error('empty image')); return; }
          const maxDim = 1600;
          if (w > maxDim || h > maxDim) {
            const scale = maxDim / Math.max(w, h);
            w = Math.max(1, Math.round(w * scale));
            h = Math.max(1, Math.round(h * scale));
          }
          const canvas = document.createElement('canvas');
          const ctx = canvas.getContext('2d');
          let mime = 'image/jpeg';
          let dataUrl = '';
          let quality = 0.84;
          for (let attempt = 0; attempt < 5; attempt++) {
            canvas.width = w;
            canvas.height = h;
            ctx.clearRect(0, 0, w, h);
            ctx.drawImage(img, 0, 0, w, h);
            dataUrl = canvas.toDataURL(mime, quality);
            const approxBytes = Math.floor((dataUrl.length - (dataUrl.indexOf(',') + 1)) * 0.75);
            if (approxBytes <= maxBytesPerImg) break;
            if (quality > 0.56) {
              quality -= 0.14;
            } else {
              w = Math.max(320, Math.round(w * 0.75));
              h = Math.max(320, Math.round(h * 0.75));
            }
          }
          URL.revokeObjectURL(url);
          const comma = dataUrl.indexOf(',');
          const b64 = comma >= 0 ? dataUrl.slice(comma + 1) : dataUrl;
          const bytes = Math.floor(b64.length * 0.75);
          const baseName = (file.name || 'photo.jpg').replace(/\.[^.]+$/, '') + '.jpg';
          resolve({ name: baseName, mime_type: mime, data: b64, bytes, previewUrl: dataUrl });
        } catch (err) {
          URL.revokeObjectURL(url);
          reject(err);
        }
      };
      img.onerror = () => {
        URL.revokeObjectURL(url);
        reject(new Error('could not decode image'));
      };
      img.src = url;
    });
  }

  async function addFiles(fileList) {
    const files = Array.from(fileList || []);
    if (files.length === 0) return;
    const draft = state.pendingAttachments;
    const maxCount = 4;
    const maxTotalBytes = 1350 * 1024;
    const addDocument = file => {
      if (!state.fileLimit) return showToast('Connect to an updated host to attach files');
      if (file.size > state.fileLimit) return showToast(file.name + ' is too large · limit ' + fmtBytes(state.fileLimit));
      draft.push({name: file.name, bytes: file.size, file});
      renderAttachStrip();
    };
    for (const file of files) {
      if (state.pendingAttachments.length >= maxCount) {
        showToast(`Max ${maxCount} files per message`);
        break;
      }
      if (!/^image\/(jpeg|png|gif|webp|heic|heif|avif|bmp)$/i.test(file.type)) {
        addDocument(file);
        continue;
      }
      const usedBytes = draft.reduce((acc, it) => acc + (it.file ? 0 : it.bytes), 0);
      const remSlots = Math.max(1, maxCount - state.pendingAttachments.length);
      const budget = Math.min(450 * 1024, Math.max(120 * 1024, Math.floor((maxTotalBytes - usedBytes) / remSlots)));
      // Some browsers cannot decode formats such as HEIC. Send the original instead.
      const compressed = await compressImageFile(file, budget).catch(() => null);
      if (draft !== state.pendingAttachments || draft.length >= maxCount) return;
      if (!compressed) {
        if (state.fileLimit) addDocument(file);
        else showToast('Could not read picture');
        continue;
      }
      if (usedBytes + compressed.bytes > maxTotalBytes) {
        showToast('Image too large — remove one or send separately');
        break;
      }
      draft.push(compressed);
      renderAttachStrip();
    }
  }

  let lastComposerHeight = 0;
  let lastComposerLen = 0;
  function resizeComposerInput() {
    const val = elInput.value;
    if (!val) {
      if (lastComposerHeight !== 0) {
        elInput.style.height = '';
        lastComposerHeight = 0;
      }
      lastComposerLen = 0;
      return;
    }
    const grew = val.length >= lastComposerLen;
    lastComposerLen = val.length;
    if (grew && lastComposerHeight > 0 && elInput.scrollHeight <= lastComposerHeight) {
      return;
    }
    const resetAuto = !grew || lastComposerHeight === 0;
    if (resetAuto) {
      elInput.style.height = 'auto';
    }
    const nextH = Math.min(140, elInput.scrollHeight);
    if (resetAuto || nextH !== lastComposerHeight) {
      elInput.style.height = nextH + 'px';
      lastComposerHeight = nextH;
    }
  }

  // Drafts stay in this tab. The same task ID can occur on different hosts.
  const drafts = new Map();
  function forgetDrafts(id) {
    for (const [key, draft] of drafts) if (draft.host === id) drafts.delete(key);
    state.outbox = state.outbox.filter(e => e.tid !== id);
    saveOutbox();
  }

  function stashDraft() {
    if (recalling() && recall.draft) elInput.value = recall.draft; // the sent one can be recalled again
    recall = null;
    if (state.task?.id && (elInput.value || state.pendingAttachments.length)) {
      const key = JSON.stringify([tunnelId, state.task.id]);
      drafts.set(key, {
        host: tunnelId, secret, text: elInput.value, attachments: state.pendingAttachments,
        start: elInput.selectionStart, end: elInput.selectionEnd,
      });
      // Bound retained image memory when visiting many tasks.
      if (drafts.size > 8) drafts.delete(drafts.keys().next().value);
    }
    clearComposerInput();
  }

  const taskViews = new Map(); // conversations seen last, to open them without waiting
  function setCurrentTask(task) {
    // The confirmation overtakes older updates, which still ask what was just answered.
    const a = state.answered;
    if (a && a.taskId === task.id && a.inputId === task.pending_input?.id && Date.now() - a.at < 10000) {
      task = { ...task, pending_input: null };
    }
    const viewKey = JSON.stringify([tunnelId, task.id]);
    taskViews.delete(viewKey);
    if (!task.loading) taskViews.set(viewKey, task);
    if (taskViews.size > 4) taskViews.delete(taskViews.keys().next().value);
    if (state.stopping && (state.stopping.taskId !== task.id || task.state !== 'running')) state.stopping = null;
    if (state.task?.id === task.id) { state.task = task; return; }
    if (state.task) stashDraft();
    closeChatFind(false);
    state.task = task;
    const key = JSON.stringify([tunnelId, task.id]);
    const draft = drafts.get(key);
    if (!draft || elInput.value || state.pendingAttachments.length) return;
    drafts.delete(key);
    if (draft.secret !== secret) return;
    elInput.value = draft.text;
    elInput.setSelectionRange(draft.start, draft.end);
    state.pendingAttachments = draft.attachments;
    renderAttachStrip();
    resizeComposerInput();
  }

  // ↑ and ↓ step through what you sent in this chat, as in the terminal. A recalled message
  // counts as untouched only while the box still holds exactly that text, so typing, sending
  // or dictating ends it without any bookkeeping.
  let recall = null; // {taskId, index, text, draft}
  const recalling = () => !!recall && recall.taskId === state.task?.id && recall.text === elInput.value;

  function sentPrompts() {
    const t = state.task;
    if (!t) return [];
    return (t.timeline || []).filter(it => it.kind === 'user').map(it => effectiveUserPrompt(it.text)).filter(Boolean)
      .concat(t.queued_prompts || [], state.outbox.filter(e => e.tid === tunnelId && e.taskId === t.id).map(e => e.text))
      .map(text => stripUserImageBadge(displayPrompt(text).replace(/^Attached file: .*$/gm, '')))
      .filter(Boolean);
  }

  function recallPromptKey(ev) {
    if (ev.key !== 'ArrowUp' && ev.key !== 'ArrowDown') return false;
    if (ev.shiftKey || ev.altKey || ev.metaKey || ev.ctrlKey || ev.isComposing || state.voice) return false;
    const up = ev.key === 'ArrowUp';
    const active = recalling();
    if (!up && !active) return false;
    // In a taller text the arrows move the cursor, unless it is at an end already.
    const { selectionStart: at, selectionEnd: to, value } = elInput;
    if (at !== to) return false;
    const css = getComputedStyle(elInput);
    const lines = (elInput.scrollHeight - parseFloat(css.paddingTop) - parseFloat(css.paddingBottom)) / (parseFloat(css.lineHeight) || 20);
    if (value && lines >= 1.8 && at !== 0 && !(active && at === value.length)) return false;

    const sent = sentPrompts();
    if (!sent.length) return false;
    ev.preventDefault();
    let index = active ? Math.min(recall.index, sent.length) : sent.length;
    const draft = active ? recall.draft : value;
    index += up ? -1 : 1;
    if (index < 0) return true;
    const text = index < sent.length ? sent[index] : draft;
    recall = index < sent.length ? { taskId: state.task.id, index, text, draft } : null;
    elInput.value = text;
    if (recall) recall.text = elInput.value; // the box normalizes line breaks
    elInput.setSelectionRange(text.length, text.length);
    filePicker.hidden = true;
    resizeComposerInput();
    updateComposerState();
    elInput.scrollTop = elInput.scrollHeight;
    return true;
  }

  function clearComposerInput() {
    closeVoice();
    filePicker.hidden = true;
    elInput.value = '';
    elInput.style.height = 'auto';
    state.slashForced = false;
    state.slashOpen = false;
    state.pendingAttachments = [];
    renderAttachStrip();
    updateComposerState();
  }

  const HOST_COMMANDS = new Set(['sub', 'diff', 'compact', 'clear', 'review', 'supervise', 'model', 'permission', 'auto', 'ask',
    'rename', 'stop', 'cancel', 'kill', 'preview']);

  // The outbox: every message is on screen from the moment Send is tapped until it is in the
  // conversation. It survives a dropped connection, and the app being closed (text only), and
  // goes out again by itself: its id makes the host run it once however often it arrives.
  //   waiting: for a connection · sending: on its way · accepted: not in the conversation
  //   yet · failed: up to the user
  const OUTBOX_KEY = storagePrefix + 'dxh_outbox';
  const OUTBOX_MAX_WAIT = 10 * 60 * 1000; // don't surprise anyone with an old message
  let outboxTimer = null;

  function saveOutbox() {
    if (gateway) return;
    try {
      const keep = state.outbox.filter(e => e.status !== 'accepted').slice(-20)
        .map(({ id, tid, taskId, text, imageCount, at, baseline, status, error, everSent, boot }) =>
          ({ id, tid, taskId, text, imageCount, at, baseline, status, error, everSent, boot }));
      if (keep.length) localStorage.setItem(OUTBOX_KEY, JSON.stringify(keep));
      else localStorage.removeItem(OUTBOX_KEY);
    } catch (_) {}
  }

  function loadOutbox() {
    let saved = [];
    try { saved = JSON.parse(localStorage.getItem(OUTBOX_KEY) || '[]'); } catch (_) {}
    for (const e of Array.isArray(saved) ? saved : []) {
      if (!e || !e.id || !e.taskId || Date.now() - e.at > 7 * 24 * 3600 * 1000) continue;
      e.images = [];
      if (e.status === 'sending') e.status = 'waiting';
      if (e.imageCount && e.status === 'waiting') {
        e.status = 'failed';
        e.error = 'the app closed before the images were sent';
      }
      state.outbox.push(e);
    }
    if (state.outbox.length) startOutboxTimer();
  }

  function newMessageId() {
    const b = new Uint8Array(16);
    crypto.getRandomValues(b);
    return Array.from(b, x => x.toString(16).padStart(2, '0')).join('');
  }

  function flatText(v) { return String(v || '').replace(/\s+/g, ' ').trim(); }

  // How often a message like e is in the conversation or its queue. The host puts a line about
  // images above the text and cuts very long ones short.
  function countShown(t, e) {
    const want = flatText(e.text);
    let n = 0;
    const shown = (t.timeline || []).filter(it => it.kind === 'user').map(it => ({
      text: it.text || '',
      hasAtts: Array.isArray(it.attachments) && it.attachments.length > 0,
    })).concat((t.queued_prompts || []).map(text => ({ text, hasAtts: false })));
    for (const item of shown) {
      let got = flatText(item.text);
      if (e.imageCount && (item.hasAtts || got.startsWith('▸ 📎'))) {
        const stripped = flatText(stripUserImageBadge(item.text));
        if (stripped === want || got.endsWith(want)) n++;
        continue;
      }
      const cut = '…(truncated)';
      if (got.endsWith(cut)) {
        got = got.slice(0, -cut.length).trim();
        if (got && want.startsWith(got)) n++;
      } else if (got === want) n++;
    }
    return n;
  }

  // Pre-seed the sent thumbnail cache by content SHA-256 so images sent from this tab
  // appear instantly in the committed timeline without an extra round-trip.
  function seedSentImageCache(taskId, images) {
    if (!taskId || !Array.isArray(images) || !images.length || typeof crypto === 'undefined' || !crypto.subtle) return;
    const hostTid = tunnelId;
    for (const img of images) {
      if (!img || !img.data || !img.previewUrl) continue;
      try {
        const bin = atob(img.data);
        const bytes = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
        crypto.subtle.digest('SHA-256', bytes).then(buf => {
          const hex = Array.from(new Uint8Array(buf), b => b.toString(16).padStart(2, '0')).join('');
          const key = `${hostTid}|${taskId}|${hex}`;
          cacheSentImage(key, {
            src: img.previewUrl,
            name: img.name || 'image.jpg',
            mime: img.mime_type || 'image/jpeg',
            size: img.bytes || bytes.length,
          });
        }).catch(() => {});
      } catch (_) {}
    }
  }

  // How many like e are accounted for without it: shown already, or on their way before it.
  function baselineFor(t, e) {
    const earlier = state.outbox.slice(0, state.outbox.indexOf(e))
      .filter(o => o.tid === e.tid && o.taskId === e.taskId && o.status !== 'failed' && flatText(o.text) === flatText(e.text));
    return countShown(t, e) + earlier.length;
  }

  function queueMessage(text, images) {
    const t = state.task;
    if (images && images.length) seedSentImageCache(t.id, images);
    const e = {
      id: newMessageId(), tid: tunnelId, taskId: t.id, text, images, imageCount: images.length,
      at: Date.now(), status: 'waiting', error: '', everSent: false, boot: '',
    };
    state.outbox.push(e);
    e.baseline = t.loading || t.cached ? null : baselineFor(t, e);
    startOutboxTimer();
    if (state.connected) flushOutbox(false);
    else dialNow();
    saveOutbox();
    renderOutbox();
  }

  // A tap shouldn't sit out the pause between two connection attempts.
  function dialNow() {
    if (state.revoked || state.connected || pendingAttempts.length > 0) return;
    state.reconnectAttempt = 0;
    connect();
  }

  function transmitMessage(e) {
    e.reqId = nextReqId();
    const payload = { type: 'send_prompt', req_id: e.reqId, msg_id: e.id, task_id: e.taskId, text: e.text };
    if (e.images.length) payload.attachments = e.images.map(img => ({ name: img.name, mime_type: img.mime_type, data: img.data }));
    if (!sendWS(payload)) return;
    e.status = 'sending';
    e.everSent = true;
    e.boot = state.bootId;
    e.movedAt = Date.now();
    e.unsent = Infinity;
    e.probedAt = 0;
    // Nothing heard for a while, as when the phone was asleep: is the connection still there?
    if (Date.now() - state.heardAt > 8000) probeFor(e);
  }

  function probeFor(e) {
    e.probedAt = Date.now();
    sendPingProbe(e.images.length ? 6000 : 2500);
  }

  function failMessage(e, why) {
    e.status = 'failed';
    e.error = why;
  }

  // flushOutbox sends what waits. One that went out before and wasn't confirmed only goes
  // again once it can't run twice: the host still knows its id, or (synced) the conversation
  // just received doesn't have it.
  function flushOutbox(synced) {
    if (!state.connected || !state.hostOnline) return;
    pumpSentImages();
    for (const e of state.outbox) {
      if (e.tid !== tunnelId || e.status !== 'waiting') continue;
      if (Date.now() - e.at > OUTBOX_MAX_WAIT) { // the timer stands still while the phone sleeps
        failMessage(e, 'no connection for a while');
        continue;
      }
      if (e.everSent) {
        if (!synced) continue;
        const seen = state.task && !state.task.loading && !state.task.cached && state.task.id === e.taskId;
        // The conversation only settles it for plain messages: it words the others differently.
        const plain = !e.imageCount && e.text.length < 2000 && !e.text.startsWith('/');
        if (!(e.boot && e.boot === state.bootId) && !(seen && plain)) {
          failMessage(e, 'the connection dropped, so it may not have arrived');
          continue;
        }
      }
      transmitMessage(e);
    }
    saveOutbox();
    renderOutbox();
  }

  function outboxDisconnected() {
    for (const e of state.outbox) if (e.tid === tunnelId && e.status === 'sending') e.status = 'waiting';
    releaseDecision(state.pendingDecision ? 'Connection dropped — check your answer went through' : '');
    state.stopping = null;
    saveOutbox();
    renderOutbox();
  }

  // On its way right now, so changing hosts should wait a moment.
  function outboxBusy() {
    return state.outbox.some(e => e.tid === tunnelId && e.status === 'sending' && Date.now() - e.movedAt < 5000);
  }

  function outboxAnswered(msg) {
    const e = msg.req_id && state.outbox.find(o => o.reqId === msg.req_id && o.tid === tunnelId);
    if (!e) return false;
    if (!msg.ok) failMessage(e, msg.error || 'the host refused it');
    else if (msg.message) { // it became something else, e.g. a side sub-agent
      dropMessage(e);
      showToast(msg.message);
    } else {
      e.status = 'accepted';
      e.movedAt = Date.now();
    }
    saveOutbox();
    renderOutbox();
    return true;
  }

  function dropMessage(e) {
    state.outbox = state.outbox.filter(o => o !== e);
  }

  // Lets go of messages the conversation shows now.
  function reconcileOutbox() {
    const t = state.task;
    if (!t || t.loading || t.cached || !state.outbox.length) return;
    const before = state.outbox.length;
    for (const e of state.outbox) {
      if (e.tid !== tunnelId || e.taskId !== t.id) continue;
      // Not sent yet, or written before the conversation was here: whatever it shows is older.
      if (!e.everSent || e.baseline == null) e.baseline = baselineFor(t, e);
    }
    state.outbox = state.outbox.filter(e => e.tid !== tunnelId || e.taskId !== t.id || countShown(t, e) <= e.baseline);
    if (state.outbox.length !== before) saveOutbox();
  }

  function startOutboxTimer() {
    if (outboxTimer) return;
    outboxTimer = setInterval(() => {
      const now = Date.now();
      let changed = false;
      for (const e of state.outbox.slice()) {
        if (e.status === 'accepted' && now - e.movedAt > 8000) {
          dropMessage(e); // confirmed, and the conversation words it differently
          changed = true;
        } else if (e.status === 'waiting' && now - e.at > OUTBOX_MAX_WAIT) {
          failMessage(e, 'no connection for a while');
          changed = true;
        } else if (e.status === 'sending' && e.tid === tunnelId) {
          const unsent = state.ws ? state.ws.bufferedAmount : 0;
          if (unsent > 0 && unsent < e.unsent) { e.unsent = unsent; e.movedAt = now; } // still uploading
          if (now - e.movedAt > 20000) {
            failMessage(e, 'no answer from the host');
            changed = true;
          } else if (now - Math.max(e.movedAt, e.probedAt) > (e.images.length ? 7000 : 3000)) {
            probeFor(e); // if the connection is dead, find out now and send again on a new one
          }
        }
      }
      if (changed) { saveOutbox(); renderOutbox(); }
      if (!state.outbox.some(e => e.status !== 'failed')) { clearInterval(outboxTimer); outboxTimer = null; }
    }, 500);
  }

  const elOutbox = $('outbox');
  function renderOutbox() {
    const mine = state.task ? state.outbox.filter(e => e.tid === tunnelId && e.taskId === state.task.id) : [];
    const sig = JSON.stringify(mine.map(e => [e.id, e.status, e.error, state.connected]));
    if (elOutbox.dataset.sig === sig) return;
    const follow = isTimelineAtBottom();
    elOutbox.dataset.sig = sig;
    elTimeline.classList.toggle('has-outbox', mine.length > 0);
    elOutbox.innerHTML = mine.map(e => {
      const failed = e.status === 'failed';
      const label = failed ? 'Not sent · ' + e.error
        : e.status === 'accepted' ? 'Sent'
          : e.status === 'waiting' ? 'Waiting for connection…' : 'Sending…';
      const spin = failed || e.status === 'accepted' ? '' : '<span class="spinner" aria-hidden="true"></span>';
      const hasImgThumbs = Array.isArray(e.images) && e.images.length > 0;
      const attHtml = hasImgThumbs ? renderSentAttachmentsHTML(e.taskId, e.images, e.id) : '';
      const imgBadge = !hasImgThumbs && e.imageCount ? `▸ 📎 ${e.imageCount} image(s)${e.text ? '\n' : ''}` : '';
      const bubbleHtml = e.text || imgBadge
        ? `<div class="user-bubble${longPrompt(e.text)}">${formatUserPromptHTML(imgBadge + e.text)}</div>${attHtml}`
        : `<div class="user-bubble img-only">${attHtml}</div>`;
      const actions = failed
        ? '<button class="opt-btn primary" type="button" data-ob="retry">Retry</button><button class="opt-btn" type="button" data-ob="edit">Edit</button><button class="opt-btn" type="button" data-ob="drop">Discard</button>'
        : e.status === 'waiting' && !e.everSent ? '<button class="opt-btn" type="button" data-ob="edit">Edit</button>' : '';
      return `<div class="turn${failed ? ' failed' : ''}" data-id="${esc(e.id)}"><div class="turn-body"><div data-bkey="user">` +
        `<div class="msg-head"><span class="who you">You</span><span class="ob-state">${spin}${esc(label)}</span></div>` +
        bubbleHtml +
        (actions ? `<div class="ob-actions">${actions}</div>` : '') + '</div></div></div>';
    }).join('');
    if (follow && mine.length) elTimeline.scrollTop = elTimeline.scrollHeight;
  }
  elOutbox.addEventListener('click', ev => {
    const btn = ev.target.closest('[data-ob]');
    const e = btn && state.outbox.find(o => o.id === btn.closest('[data-id]').dataset.id);
    if (!e) return;
    if (btn.dataset.ob === 'retry') {
      if (e.imageCount && !e.images.length) { showToast('The images are gone — use Edit and add them again'); return; }
      Object.assign(e, { status: 'waiting', error: '', at: Date.now(), everSent: false });
      startOutboxTimer();
      if (state.connected) flushOutbox(false);
      else dialNow();
    } else {
      dropMessage(e);
      if (btn.dataset.ob === 'edit') {
        elInput.value = e.text + (elInput.value.trim() ? '\n' + elInput.value : '');
        state.pendingAttachments = e.images.concat(state.pendingAttachments);
        renderAttachStrip();
        resizeComposerInput();
        updateComposerState();
        elInput.focus();
      }
    }
    saveOutbox();
    renderOutbox();
  });

  async function uploadFiles(items) {
    const ws = state.ws, task = state.task.id, draft = state.pendingAttachments;
    const paths = [];
    const checkDraft = () => {
      if (ws !== state.ws || task !== state.task?.id || draft !== state.pendingAttachments ||
          draft.length !== items.length || items.some((item, i) => draft[i] !== item)) {
        throw new Error('Upload stopped because the session or attachments changed');
      }
    };
    for (const [i, item] of items.entries()) {
      if (!item.file) continue;
      const file = item.file, item_id = nextReqId();
      // A retry only needs the files this host has not received yet.
      if (item.uploaded?.host === tunnelId) {
        paths.push(item.uploaded.path);
        continue;
      }
      let offset = 0;
      do {
        const part = await file.slice(offset, offset + FILE_CHUNK_BYTES).arrayBuffer().catch(() => {
          throw new Error('Could not read ' + file.name + ' · remove it and attach it again');
        });
        const bytes = new Uint8Array(part);
        checkDraft();
        const label = $('attachStrip').children[i].querySelector('.attach-chip-size');
        label.textContent = 'Uploading ' + Math.floor(offset * 100 / (file.size || 1)) + '%';
        const reply = await transferChunk(ws, {
          type: 'upload_file', item_id, name: file.name, task_id: task,
          chunk: {size: file.size, offset, data: bytesToB64(bytes)}
        });
        checkDraft();
        offset += bytes.length;
        if (offset === file.size) {
          if (!reply.path) throw new Error('Upload incomplete');
          item.uploaded = {host: tunnelId, path: reply.path};
          paths.push(reply.path);
          label.textContent = 'Uploaded';
        }
      } while (offset < file.size);
    }
    return paths;
  }

  async function sendPrompt() {
    if (state.voice || state.uploading) return;
    const text = elInput.value.trim();
    const hasAttachments = state.pendingAttachments.length > 0;
    if (!text && !hasAttachments) return;
    const slashM = text.match(/^\/([a-zA-Z0-9_-]+)(?:\s+([\s\S]*))?$/);
    if (slashM && (!hasAttachments || /^(sub|cron|schedule)$/i.test(slashM[1]))) {
      const cmd = slashM[1].toLowerCase();
      const arg = (slashM[2] || '').trim();
      if (HOST_COMMANDS.has(cmd) && !(state.connected && state.hostOnline)) {
        showToast('Not connected — try again in a moment'); // the command stays in the box
        return;
      }
      switch (cmd) {
        case 'sub': {
          if (!state.task) { openDrawer(); return; }
          if (!arg && !hasAttachments) { showToast('Usage: /sub [agy|codex|claude] <prompt>'); return; }
          break;
        }
        case 'diff':
          clearComposerInput();
          openDiffSheet();
          return;
        case 'preview':
          clearComposerInput();
          previewCommand(arg);
          return;
        case 'grep':
        case 'find':
          clearComposerInput();
          openChatFind(arg);
          return;
        case 'compact': {
          clearComposerInput();
          if (!state.task) { openDrawer(); return; }
          sendWS({ type: 'compact', req_id: nextReqId(), task_id: state.task.id, text: arg });
          showToast('Compacting session…');
          return;
        }
        case 'cron':
        case 'schedule':
          if (cronCommand(cmd, arg)) return;
          break;
        case 'hq':
        case 'topics':
        case 'agents':
          clearComposerInput();
          hqCommand(arg);
          return;
        case 'clear':
        case 'restore':
          clearComposerInput();
          hqCommand([cmd, arg].filter(Boolean).join(' '));
          return;
        case 'review': {
          clearComposerInput();
          if (!state.task) { openDrawer(); return; }
          sendWS({ type: 'review', req_id: nextReqId(), task_id: state.task.id, text: arg });
          showToast('Starting code review…');
          return;
        }
        case 'supervise':
          clearComposerInput();
          if (!state.task) { openDrawer(); return; }
          superviseCommand(arg);
          return;
        case 'help':
        case '?':
          clearComposerInput();
          openHelpSheet();
          return;
        case 'sessions':
          clearComposerInput();
          openDrawer();
          return;
        case 'usage':
        case 'limits':
          clearComposerInput();
          openUsageSheet(false);
          return;
        case 'controls':
          clearComposerInput();
          openControls();
          return;
        case 'theme': {
          clearComposerInput();
          const name = arg.toLowerCase();
          if (mobileTheme.names.has(name)) {
            mobileTheme.select(name);
            showToast('Theme · ' + mobileTheme.names.get(name));
          } else {
            elInput.blur();
            openThemePicker();
          }
          return;
        }
        case 'host':
          clearComposerInput();
          openConnectSheet();
          return;
        case 'scan':
          clearComposerInput();
          openQRScanner();
          return;
        case 'update': {
          clearComposerInput();
          if (!state.connected || !state.hostOnline) {
            showToast('Host is offline');
            return;
          }
          sendBgAction({ type: 'update_host', text: arg }, { kind: 'update_host' });
          showToast(arg.toLowerCase() === 'check' ? 'Checking for host updates…' : 'Updating dxh on host…');
          return;
        }
        case 'reload': {
          clearComposerInput();
          if (!state.connected || !state.hostOnline) {
            reloadPWAApp();
            return;
          }
          sendBgAction({ type: 'restart_server', action: 'prompt' }, {
            kind: 'reload_server',
            timeoutMs: 2500,
            onTimeout: () => reloadPWAApp(),
            onSendFail: () => reloadPWAApp(),
          });
          showToast('Checking host server…');
          return;
        }
        case 'unread':
          clearComposerInput();
          if (!state.task) { showToast('No active session'); return; }
          markCurrentTaskUnread();
          return;
        case 'refresh':
          clearComposerInput();
          refreshDirectory();
          sendWS({ type: 'refresh', req_id: nextReqId() });
          showToast('Refreshing sessions…');
          return;
        case 'sticky': {
          clearComposerInput();
          const low = arg.toLowerCase();
          if (low === 'on' || low === 'show') state.stickyPromptOn = true;
          else if (low === 'off' || low === 'hide') state.stickyPromptOn = false;
          else state.stickyPromptOn = !state.stickyPromptOn;
          saveStickyPref(state.stickyPromptOn);
          updateStickyPrompt();
          showToast(state.stickyPromptOn ? 'Sticky question enabled' : 'Sticky question hidden');
          return;
        }
        case 'new': {
          clearComposerInput();
          openNewSheet();
          if (arg) {
            const parts = arg.split(/\s+/);
            if (/^(agy|codex|claude)$/i.test(parts[0])) {
              state.newHarness = parts[0].toLowerCase();
              elNew.querySelectorAll('#newHarnessSeg .seg-btn').forEach(x => x.classList.toggle('active', x.dataset.h === state.newHarness));
              if (parts.length > 1) $('newName').value = parts.slice(1).join(' ');
            } else {
              $('newName').value = arg;
            }
          }
          return;
        }
        case 'draft':
        case 'note':
        case 'park': {
          const oldDraftAction = cmd === 'draft' && /^(edit|review|load|send|clear|discard|delete|mode)$/i.test(arg);
          if (!arg || oldDraftAction) {
            clearComposerInput();
            openNotesSheet(cmd === 'park' ? 'park' : 'note');
          } else {
            saveNoteText(elInput, cmd === 'park' ? 'quick_park' : 'save_note', arg);
          }
          return;
        }
        case 'switch': {
          clearComposerInput();
          if (!state.task) { openDrawer(); return; }
          openControls();
          showToast('/switch is now “Fork to” in Session controls');
          return;
        }
        case 'model': {
          clearComposerInput();
          if (!state.task) { openDrawer(); return; }
          if (!arg) { openControls(); return; }
          const parts = arg.split(/\s+/);
          sendWS({ type: 'set_model', req_id: nextReqId(), task_id: state.task.id, model: parts[0], effort: parts.slice(1).join(' ') });
          return;
        }
        case 'permission':
        case 'auto':
        case 'ask': {
          clearComposerInput();
          if (!state.task) { openDrawer(); return; }
          const mode = (cmd === 'auto' || cmd === 'ask') ? cmd : arg.toLowerCase();
          if (mode === 'auto' || mode === 'ask') {
            sendWS({ type: 'set_permission', req_id: nextReqId(), task_id: state.task.id, mode });
          } else {
            openControls();
          }
          return;
        }
        case 'rename': {
          clearComposerInput();
          if (!state.task) { openDrawer(); return; }
          if (!arg) { openControls(); return; }
          sendWS({ type: 'rename_task', req_id: nextReqId(), task_id: state.task.id, name: arg });
          return;
        }
        case 'stop':
        case 'cancel': {
          clearComposerInput();
          stopTurn();
          return;
        }
        case 'kill': {
          clearComposerInput();
          if (!state.task) return;
          if (!confirm(`Kill and archive "${state.task.name}"?`)) return;
          performKillTask(state.task.id, { openDrawerAfter: true });
          return;
        }
      }
    }
    if (!state.task) return;
    if (state.manualUnreadTaskId === state.task.id) state.manualUnreadTaskId = '';
    const sub = slashM?.[1].toLowerCase() === 'sub';
    let message = sub ? (slashM[2] || '').trim() : text;
    const attachments = state.pendingAttachments.slice();
    const images = attachments.filter(item => !item.file);
    if (attachments.length > images.length) {
      if (!state.connected || !state.hostOnline) return showToast('Reconnect to upload files');
      state.uploading = true;
      updateComposerState();
      try {
        const paths = await uploadFiles(attachments);
        if (elInput.value.trim() !== text) return showToast('Draft changed · send again when ready');
        message = [message, ...paths.map(path => 'Attached file: ' + path)].filter(Boolean).join('\n');
      } catch (err) {
        showToast(err.message);
        return;
      } finally {
        state.uploading = false;
        renderAttachStrip();
      }
    }
    if (sub) {
      const payload = { type: 'sub', req_id: nextReqId(), task_id: state.task.id, text: message };
      if (images.length) payload.attachments = images.map(({name, mime_type, data}) => ({name, mime_type, data}));
      if (!sendWS(payload)) return;
      clearComposerInput();
      showToast('Spawning side sub-agent…');
      return;
    }
    clearComposerInput();
    queueMessage(message, images);
    scrollTimelineToBottom(true);
  }

  // Opening the keyboard or growing a draft reduces the chat's height without
  // a scroll gesture. Only follow the latest turn if the reader was there.
  let timelineHeight = elTimeline.clientHeight;
  function syncTimelineHeight() {
    const height = elTimeline.clientHeight;
    if (timelineHeight === height) return;
    // When the chat grows the browser already clamps the scroll position.
    // Forcing it down again can undo a scroll as the command menu closes.
    const shrinking = height < timelineHeight;
    timelineHeight = height;
    if (shrinking && state.task && !state.userScrolledUp) elTimeline.scrollTop = elTimeline.scrollHeight;
    updateJumpBottomUI();
  }
  if (typeof ResizeObserver !== 'undefined') {
    // Wrapping, late images and expanded steps can move turns without a scroll.
    const observer = new ResizeObserver(() => {
      syncTimelineHeight();
      updateStickyPrompt();
    });
    observer.observe(elTimeline);
    observer.observe(elTimelineInner);
  }
  let scrollRafId = 0;
  elTimeline.addEventListener('scroll', () => {
    if (scrollRafId) return;
    scrollRafId = requestAnimationFrame(() => {
      scrollRafId = 0;
      // WebKit can dispatch a resize-induced scroll before the observer runs.
      syncTimelineHeight();
      const atBottom = isTimelineAtBottom();
      state.userScrolledUp = !atBottom;
      if (atBottom) state.hasNewBelow = false;
      saveCurrentTaskScroll();
      updateJumpBottomUI();
      updateStickyPrompt();
    });
  }, { passive: true });
  if (elBtnLoadEarlier) {
    elBtnLoadEarlier.onclick = () => {
      const t = state.task;
      if (!t) return;
      const prevH = elTimeline.scrollHeight;
      const prevTop = elTimeline.scrollTop;
      const curLimit = state.turnLimitByTask[t.id] || INITIAL_VISIBLE_TURNS;
      state.turnLimitByTask[t.id] = curLimit + LOAD_EARLIER_STEP;
      state.userScrolledUp = true;
      state.renderedSignature = '';
      renderTimeline();
      const delta = elTimeline.scrollHeight - prevH;
      if (delta > 0) elTimeline.scrollTop = prevTop + delta;
      saveCurrentTaskScroll();
      updateStickyPrompt();
    };
  }
  elJumpBottom.onclick = () => scrollTimelineToBottom(true);
  $('stickyQMain').onclick = () => {
    if (!elStickyQ) return;
    elStickyQ.classList.toggle('expanded');
    placeAttnPill();
  };
  if ($('btnStickyTurns')) $('btnStickyTurns').onclick = () => toggleTurnJumpPop();
  $('btnStickyJump').onclick = () => {
    if (state.stickyTurnEl && state.stickyTurnEl.scrollIntoView) {
      state.stickyTurnEl.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
  };
  if ($('chatFindInput')) {
    $('chatFindInput').oninput = ev => {
      const query = ev.currentTarget.value;
      clearTimeout(findTimer);
      findTimer = setTimeout(() => runChatFind(query, true), 120);
    };
    $('chatFindInput').onkeydown = ev => {
      if (ev.key === 'Enter') {
        ev.preventDefault();
        // Enter goes on to older matches; typed quickly, it may come before the search has run.
        if (findLower(ev.currentTarget.value.trim()) !== state.findQuery) runChatFind(ev.currentTarget.value, true);
        else stepChatFind(ev.shiftKey ? 1 : -1);
      } else if (ev.key === 'Escape') {
        closeChatFind();
      }
    };
  }
  if ($('btnFindPrev')) $('btnFindPrev').onclick = () => stepChatFind(-1);
  if ($('btnFindNext')) $('btnFindNext').onclick = () => stepChatFind(1);
  document.addEventListener('keydown', ev => {
    // On a Mac, Ctrl+F moves the cursor in a text field.
    const mod = /Mac/.test(navigator.platform) ? ev.metaKey && !ev.ctrlKey : ev.ctrlKey && !ev.metaKey;
    if (!mod || ev.altKey || ev.shiftKey || ev.key.toLowerCase() !== 'f') return;
    // Pressed again, the browser's own search is still there.
    if (!state.task || document.activeElement === $('chatFindInput') || document.querySelector('dialog[open], .sheet.open')) return;
    ev.preventDefault();
    openChatFind();
  });
  if ($('btnFindTurns')) $('btnFindTurns').onclick = () => toggleTurnJumpPop();
  if ($('btnFindClose')) $('btnFindClose').onclick = () => closeChatFind();
  if ($('btnFindTop')) $('btnFindTop').onclick = () => { elHeaderActions.close(); openChatFind(); };
  $('btnBrowseFiles').onclick = () => {
    elHeaderActions.close();
    if (!state.task?.cwd) return showToast('Open a session first');
    openFileViewer(state.task.cwd);
  };
  if ($('btnDiffTop')) $('btnDiffTop').onclick = () => { elHeaderActions.close(); openDiffSheet(); };
  $('btnStickyHide').onclick = () => {
    state.stickyPromptOn = false;
    saveStickyPref(false);
    hideStickyPrompt();
    showToast('Sticky question hidden · Re-enable in Session controls');
  };
  $('ctrlSticky').onchange = ev => {
    state.stickyPromptOn = ev.currentTarget.checked;
    saveStickyPref(state.stickyPromptOn);
    updateStickyPrompt();
    showToast(state.stickyPromptOn ? 'Sticky question enabled' : 'Sticky question hidden');
  };

  function handleSentAttachmentClick(card) {
    if (!card) return;
    const obId = card.dataset.obId;
    if (obId) {
      const e = state.outbox.find(o => o.id === obId);
      if (!e || !Array.isArray(e.images) || !e.images.length) return;
      openAttachmentLightbox(
        e.images.map(img => ({ name: img.name, size: img.bytes, src: img.previewUrl })),
        Number(card.dataset.attIdx) || 0,
      );
      return;
    }
    const container = card.closest('.sent-atts');
    const cards = container ? Array.from(container.querySelectorAll('.sent-att-card[data-att-ref]')) : [card];
    const items = cards.map(c => {
      const taskId = c.dataset.attTask || '';
      const ref = c.dataset.attRef || '';
      const cached = sentImgCache.get(sentImgKey(taskId, ref));
      return {
        taskId,
        ref,
        name: c.dataset.attName || cached?.name || 'image',
        size: Number(c.dataset.attSize) || cached?.size || 0,
        src: cached?.src || '',
      };
    });
    const idx = Math.max(0, cards.indexOf(card));
    if (card.classList.contains('failed')) {
      card.classList.remove('failed');
      card.classList.add('loading');
      const sub = card.querySelector('.sent-att-ph-sub');
      if (sub) sub.textContent = card.dataset.attSize ? fmtBytes(Number(card.dataset.attSize)) : '';
      enqueueSentImage(card.dataset.attTask, card.dataset.attRef, card.dataset.attName, card.dataset.attSize, true);
    }
    openAttachmentLightbox(items, idx);
  }

  elTimeline.addEventListener('click', ev => {
    const attCard = ev.target && ev.target.closest ? ev.target.closest('.sent-att-card') : null;
    if (attCard) {
      handleSentAttachmentClick(attCard);
      return;
    }
    const fl = ev.target && ev.target.closest ? ev.target.closest('.file-link') : null;
    if (!fl) return;
    if (fl.dataset.sessionRef) {
      const sess = (state.sessions || []).find(s => s.task_id === fl.dataset.sessionRef);
      if (sess) {
        openSessionEntry(sess);
        renderAll();
      } else {
        showToast('Session is no longer active');
      }
      return;
    }
    const fpath = fl.dataset.fpath || '';
    if (!fpath) return;
    openFileViewer(fpath);
  });

  $('fileViewerBody').addEventListener('click', ev => {
    // Local Markdown links are rendered as file chips, never as web navigations.
    const fl = ev.target.closest('.fv-md .file-link');
    if (!fl) return;
    ev.preventDefault();
    const fpath = fl.dataset.fpath;
    if (!fpath) return;
    let baseDir = '';
    if (state.fileView && state.fileView.path) {
      const p = state.fileView.path;
      const slash = p.lastIndexOf('/');
      if (slash > 0) baseDir = p.slice(0, slash);
    }
    openFileViewer(fpath, { pushHistory: true, baseDir });
  });
  $('btnCloseFile').onclick = () => { if (workPaneView()) closeWorkPane(); else closeOverlays(); };
  $('btnFileBack').onclick = () => {
    if (state.fileHistory.length === 0) { if (isWorkMode()) openWorkFiles(); return; }
    const prev = state.fileHistory.pop();
    if (typeof prev === 'string') {
      openFileViewer(prev, { keepHistory: true });
    } else if (prev && prev.path) {
      openFileViewer(prev.path, { keepHistory: true, restore: prev });
    }
  };
  $('btnFileWrap').onclick = () => {
    state.fileWrap = !state.fileWrap;
    $('btnFileWrap').classList.toggle('active', !!state.fileWrap);
    const wrapEl = $('fileViewerBody').querySelector('.fv-code-wrap');
    if (wrapEl) wrapEl.classList.toggle('wrap', !!state.fileWrap);
    else renderFileViewer();
  };
  $('btnFileViewport').onclick = () => {
    state.fileDesktopViewport = !state.fileDesktopViewport;
    renderFileViewer();
  };
  $('btnFileMdMode').onclick = () => {
    state.fileScripts = false;
    state.fileMdPreview = !state.fileMdPreview;
    renderFileViewer();
  };
  window.addEventListener('resize', () => {
    if (elFileSheet && elFileSheet.classList.contains('fv-html-mode') && state.fileDesktopViewport) {
      applyDesktopPreviewScale();
    }
  });
  $('btnFileCopy').onclick = () => {
    const display = state.fileCopyPath || '';
    if (!display) return;
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(display).then(
        () => showToast('Copied ' + display),
        () => showToast(display)
      );
    } else {
      showToast(display);
    }
  };

