  // Event wiring
  $('btnDrawer').onclick = toggleSidebar;
  if (sideWide.matches) dockSidebar();
  const elImgInput = $('imgFileInput');
  const btnAttachImg = $('btnAttachImage');
  if (btnAttachImg && elImgInput) {
    btnAttachImg.onclick = () => {
      elImgInput.value = '';
      elImgInput.click();
    };
    elImgInput.onchange = () => {
      if (elImgInput.files && elImgInput.files.length > 0) {
        addFiles(elImgInput.files);
      }
      elImgInput.value = '';
    };
  }
  elAttachmentPreview.addEventListener('close', () => {
    if (!elAttachmentPreview.open) {
      elAttachmentImage.removeAttribute('src');
      setLightboxZoom(false);
      attLightbox = { items: [], idx: 0, waitingKey: '' };
    }
  });
  $('btnAttPrevPrev')?.addEventListener('click', () => stepAttachmentLightbox(-1));
  $('btnAttPrevNext')?.addEventListener('click', () => stepAttachmentLightbox(1));
  $('btnAttPrevZoom')?.addEventListener('click', () => {
    const stage = $('attachmentPreviewStage');
    setLightboxZoom(!(stage && stage.classList.contains('actual-size')));
  });
  elAttachmentImage.addEventListener('click', () => {
    if (!elAttachmentImage.getAttribute('src')) return;
    const stage = $('attachmentPreviewStage');
    setLightboxZoom(!(stage && stage.classList.contains('actual-size')));
  });
  elAttachmentPreview.addEventListener('keydown', ev => {
    if (ev.key === 'ArrowLeft') { ev.preventDefault(); stepAttachmentLightbox(-1); }
    else if (ev.key === 'ArrowRight') { ev.preventDefault(); stepAttachmentLightbox(1); }
  });
  elInput.addEventListener('paste', ev => {
    if (!ev.clipboardData?.files.length) return;
    // Office apps include a picture of copied text or cells. Paste the text.
    if (ev.clipboardData.getData('text/plain') && ev.clipboardData.getData('text/html')) return;
    ev.preventDefault();
    addFiles(ev.clipboardData.files);
  });
  document.addEventListener('dragover', ev => {
    if (!ev.dataTransfer.types.includes('Files')) return;
    ev.preventDefault();
    elComposerBox.classList.add('file-drop');
  });
  document.addEventListener('dragleave', ev => {
    if (!ev.relatedTarget) elComposerBox.classList.remove('file-drop');
  });
  document.addEventListener('drop', ev => {
    elComposerBox.classList.remove('file-drop');
    if (!ev.dataTransfer.types.includes('Files')) return;
    ev.preventDefault();
    if (elBackdrop.classList.contains('open') || document.querySelector('dialog[open]')) return;
    const items = Array.from(ev.dataTransfer.items).filter(item => item.kind === 'file');
    const files = items.filter(item => !item.webkitGetAsEntry?.()?.isDirectory).map(item => item.getAsFile()).filter(Boolean);
    if (files.length < items.length) showToast('Folders can’t be attached');
    addFiles(files);
  });
  $('headerTitle').onclick = openDrawer;
  $('btnCloseDrawer').onclick = closeOverlays;
  drawerBack.onclick = backFromTool;
  document.addEventListener('keydown', ev => {
    if (ev.key !== 'Escape' || ev.defaultPrevented || ev.isComposing || !drawerPages.length) return;
    ev.preventDefault();
    backFromTool();
  });
  $('btnHeaderActions').onclick = ev => {
    const top = ev.currentTarget.closest('.topbar').getBoundingClientRect().bottom + 4;
    elHeaderActions.style.setProperty('--actions-top', `${top}px`);
    elHeaderActions.showModal();
  };
  elHeaderActions.onclick = ev => {
    if (ev.target === elHeaderActions) elHeaderActions.close();
  };
  elSessionItemActions.onclick = ev => {
    if (ev.target === elSessionItemActions) elSessionItemActions.close();
  };
  elSessionItemActions.addEventListener('close', () => {
    resetSessMenuKillArm();
    if (state.sessionMenuAnchor) {
      state.sessionMenuAnchor.classList.remove('menu-target');
      state.sessionMenuAnchor = null;
    }
  });
  $('btnSessMenuOpen').onclick = () => {
    const s = state.sessionMenuTarget;
    elSessionItemActions.close();
    openSessionEntry(s);
  };
  $('btnSessMenuSeen').onclick = () => {
    const s = state.sessionMenuTarget;
    elSessionItemActions.close();
    if (!s) return;
    if (s.task_id && s.task_id === state.manualUnreadTaskId) state.manualUnreadTaskId = '';
    const needsTurn = isYourTurnSession(s);
    const canDismiss = needsTurn && s.state !== 'needs_input';
    const local = findLocalSessionRow(s);
    if (local) {
      local.unread = false;
      if (canDismiss) local.needs_input = false;
      state.renderedSessionsSig = '';
      renderSessions();
      renderHeader();
    }
    const reqId = nextReqId();
    if (canDismiss && s.updated_at && (s.task_id || (s.native_id && s.harness))) {
      state.bgActionReqIds.set(reqId, { kind: 'dismiss_or_seen', sess: s });
      if (s.task_id) {
        sendWS({ type: 'dismiss_question', req_id: reqId, task_id: s.task_id, question_at: s.updated_at });
      } else {
        sendWS({ type: 'dismiss_question', req_id: reqId, native_id: s.native_id, harness: s.harness, question_at: s.updated_at });
      }
    } else if (s.task_id) {
      state.bgActionReqIds.set(reqId, { kind: 'mark_seen', sess: s });
      sendWS({ type: 'mark_seen', req_id: reqId, task_id: s.task_id });
    } else if (s.native_id && s.harness) {
      state.bgActionReqIds.set(reqId, { kind: 'mark_seen', sess: s });
      sendWS({ type: 'mark_seen', req_id: reqId, native_id: s.native_id, harness: s.harness });
    }
  };
  $('btnSessMenuUnread').onclick = () => {
    const s = state.sessionMenuTarget;
    elSessionItemActions.close();
    if (!s) return;
    if (s.task_id && s.task_id === state.selectedTaskId) {
      clearMarkSeenTimer();
      state.manualUnreadTaskId = s.task_id;
      state.lastSentSeenKey = '';
    }
    const local = findLocalSessionRow(s);
    if (local) {
      local.unread = true;
      state.renderedSessionsSig = '';
      renderSessions();
      renderHeader();
    }
    const reqId = nextReqId();
    state.bgActionReqIds.set(reqId, { kind: 'mark_unread', sess: s });
    if (s.task_id) {
      sendWS({ type: 'mark_unread', req_id: reqId, task_id: s.task_id });
    } else if (s.native_id && s.harness) {
      sendWS({ type: 'mark_unread', req_id: reqId, native_id: s.native_id, harness: s.harness });
    }
  };
  $('btnSessMenuKill').onclick = () => {
    const s = state.sessionMenuTarget;
    if (!s || !s.task_id) {
      elSessionItemActions.close();
      return;
    }
    const btn = $('btnSessMenuKill');
    if (btn.dataset.armed !== '1') {
      btn.dataset.armed = '1';
      btn.classList.add('armed');
      const lbl = btn.querySelector('span');
      if (lbl) lbl.textContent = 'Confirm kill & archive';
      return;
    }
    elSessionItemActions.close();
    performKillTask(s.task_id);
  };
  $('btnControls').onclick = openControls;
  $('btnCloseControls').onclick = closeOverlays;
  $('btnMarkUnread').onclick = () => {
    markCurrentTaskUnread();
    closeOverlays();
  };
  $('btnDismissQuestion').onclick = () => {
    const t = state.task;
    if (!t || !t.needs_reply) return;
    sendWS({ type: 'dismiss_question', req_id: nextReqId(), task_id: t.id, question_at: t.updated_at });
    closeOverlays();
  };
  function openServerRestartSheet(info) {
    if (!elServerRestart) return;
    closeOverlays();
    state.pendingServerRestart = info;
    const ongoing = Array.isArray(info.ongoing) ? info.ongoing : [];
    const countLabel = ongoing.length === 1 ? '1 session ongoing' : (ongoing.length + ' sessions ongoing');
    const titleEl = $('serverRestartTitle');
    const subEl = $('serverRestartSub');
    const listEl = $('serverRestartOngoing');
    const cancelBtn = $('btnServerRestartCancel');
    if (titleEl) {
      if (info.source === 'update') {
        titleEl.textContent = info.version
          ? ('Installed v' + info.version + ' · Server is busy')
          : 'Update installed · Server is busy';
      } else {
        titleEl.textContent = '↻ Server is busy — restart now?';
      }
    }
    if (subEl) {
      subEl.textContent = (ongoing.length ? (countLabel + ' — ') : '') +
        'restarting now pauses ongoing work and resumes it automatically once the server is back.';
    }
    if (listEl) {
      if (ongoing.length > 0) {
        const shown = ongoing.slice(0, 4);
        const extra = ongoing.length - shown.length;
        listEl.textContent = shown.join(' · ') + (extra > 0 ? (' +' + extra + ' more') : '');
        listEl.style.display = '';
      } else {
        listEl.style.display = 'none';
      }
    }
    if (cancelBtn) {
      cancelBtn.textContent = info.source === 'reload' ? 'Reload PWA only' : 'Cancel';
    }
    elBackdrop.classList.add('open');
    elServerRestart.classList.add('open');
  }

  $('btnCloseServerRestart')?.addEventListener('click', closeOverlays);
  $('btnServerRestartNow')?.addEventListener('click', () => {
    const src = state.pendingServerRestart?.source || '';
    closeOverlays();
    const reqId = nextReqId();
    state.bgActionReqIds.set(reqId, { kind: 'restart_server_now', reloadPWA: src === 'reload' });
    sendWS({ type: 'restart_server', req_id: reqId, action: 'now' });
    showToast('Restarting server now…');
  });
  $('btnServerRestartIdle')?.addEventListener('click', () => {
    const src = state.pendingServerRestart?.source || '';
    closeOverlays();
    const reqId = nextReqId();
    state.bgActionReqIds.set(reqId, { kind: 'restart_server_idle', reloadPWA: src === 'reload' });
    sendWS({ type: 'restart_server', req_id: reqId, action: 'when_idle' });
  });
  $('btnServerRestartCancel')?.addEventListener('click', () => {
    const src = state.pendingServerRestart?.source || '';
    closeOverlays();
    if (src === 'reload') {
      reloadPWAApp();
    } else {
      showToast('Kept running — server will restart when idle');
    }
  });

  $('btnReloadApp').onclick = () => {
    closeOverlays();
    reloadPWAApp();
  };
  $('btnNewTop').onclick = () => openNewSheet();
  $('btnNotesTop').onclick = () => openNotesSheet('', true);
  $('btnDrawerNotes').onclick = () => openNotesSheet('', true);
  $('btnDrawerUsage').onclick = () => openUsageSheet(false);
  $('btnRefreshUsage').onclick = () => openUsageSheet(true);
  $('btnCloseUsage').onclick = closeOverlays;
  $('btnCloseNotes').onclick = closeOverlays;
  $('notesTabSeg').querySelectorAll('.seg-btn').forEach(b => {
    b.onclick = () => {
      state.notesTab = b.dataset.tab || 'note';
      state.renderedNotesSig = '';
      renderNotesSheet();
    };
  });
  $('btnSaveNoteQuick').onclick = () => {
    const txt = ($('noteQuickInput').value || '').trim();
    if (!txt) {
      showToast('Type something first');
      $('noteQuickInput').focus();
      return;
    }
    const type = state.notesTab === 'note' ? 'save_note' : 'quick_park';
    saveNoteText($('noteQuickInput'), type, txt);
  };
  // With a real keyboard Enter sends (or saves) and Shift+Enter breaks the line; phones, whose
  // keyboards have no such pair, keep Enter for lines and send with the button.
  // (keyCode 229: Safari's Enter that only picks a word in a Chinese or Japanese keyboard)
  const enterSends = ev => ev.key === 'Enter' && !ev.shiftKey && !ev.altKey && !ev.isComposing && ev.keyCode !== 229
    && (ev.metaKey || ev.ctrlKey || matchMedia('(hover: hover) and (pointer: fine)').matches);
  $('noteQuickInput').addEventListener('keydown', ev => {
    if (!enterSends(ev)) return;
    ev.preventDefault();
    $('btnSaveNoteQuick').click();
  });
  $('btnCancelNoteEdit').onclick = () => {
    state.noteEditID = '';
    $('noteEditInput').value = '';
    renderNotesSheet();
  };
  $('btnSaveNoteEdit').onclick = () => {
    const input = $('noteEditInput');
    const text = input.value.trim();
    if (!text) {
      showToast('Enter text for the note');
      input.focus();
      return;
    }
    if (state.noteEditID) saveNoteText(input, 'update_note', text, state.noteEditID);
  };
  $('btnBrowseCatalogHosts').onclick = browseDrawerHosts;
  $('btnNewOnHost').onclick = () => openNewSheet(state.selectedFolder || '');
  $('btnNewDrawer').onclick = () => openNewSheet(state.selectedFolder || '');
  $('btnCancelNew').onclick = backFromTool;
  $('btnSwitchHost').onclick = openConnectSheet;
  $('hostBar').onclick = openConnectSheet;
  $('drawerHostCard').onclick = openConnectSheet;
  $('btnCheckHosts').onclick = checkHosts;
  $('forgetWorkspace').onclick = () => {
    if (!confirm('Forget this workspace on this phone? Individually paired hosts will stay saved.')) return;
    directoryRequest?.abort();
    directoryRequest = null;
    workspaceKey = '';
    localStorage.removeItem(workspaceStorage);
    clearWorkspaceView();
    history.replaceState(null, '', appBase);
    location.reload();
  };
  $('btnDrawerScan').onclick = openQRScanner;
  $('btnConnectScan').onclick = openQRScanner;
  $('btnCloseQR').onclick = closeOverlays;
  $('btnQRCancel').onclick = backFromTool;
  $('btnQRManual').onclick = () => { openConnectSheet(); revealLinkInput(); };
  $('btnQRPhoto').onclick = () => {
    if (elQRFile) { elQRFile.value = ''; elQRFile.click(); }
  };
  if (elQRFile) {
    elQRFile.onchange = () => {
      if (elQRFile.files && elQRFile.files[0]) scanQRFromPhotoFile(elQRFile.files[0]);
    };
  }
  $('btnCancelConnect').onclick = closeOverlays;
  $('btnDoConnect').onclick = submitConnectLink;
  $('connectUrlInput').addEventListener('keydown', ev => {
    if (ev.key === 'Enter') {
      ev.preventDefault();
      submitConnectLink();
    }
  });
  $('btnPasteLink').onclick = async () => {
    revealLinkInput();
    try {
      const txt = await navigator.clipboard.readText();
      if (!elConnect.classList.contains('open')) return;
      if (txt) {
        $('connectUrlInput').value = txt.trim();
        if (parseRemoteLink(txt)) submitConnectLink();
      } else {
        showToast('Clipboard is empty');
      }
    } catch (_) {
      $('connectUrlInput').focus();
      showToast('Long-press the box to paste');
    }
  };
  const themeOptions = $('themeOptions');
  const sysThemeIcon = '<svg class="theme-sys-icon" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true"><circle cx="8" cy="8" r="6" stroke="currentColor" stroke-width="1.4"/><path d="M8 2a6 6 0 0 1 0 12V2Z" fill="currentColor"/></svg>';
  for (const [value, name] of mobileTheme.names) {
    const label = document.createElement('label');
    label.className = value === 'system' ? 'theme-option is-system' : 'theme-option';
    if (value === 'system') {
      label.innerHTML = `<input type="radio" name="theme" value="${value}">
        <span class="theme-tile theme-tile-system"><span class="theme-label">${sysThemeIcon}<span class="theme-name">${name}</span><span class="theme-check" aria-hidden="true"></span></span></span>`;
    } else {
      label.innerHTML = `<input type="radio" name="theme" value="${value}">
        <span class="theme-tile" data-theme="${value}"><span class="theme-label"><span class="theme-name">${name}</span><span class="theme-check" aria-hidden="true"></span></span></span>`;
      const preview = $('themePreview').content.firstElementChild.cloneNode(true);
      label.querySelector('.theme-tile').prepend(preview);
    }
    themeOptions.append(label);
  }
  const fontOptions = $('fontOptions');
  fontOptions.innerHTML = [...readingFont.names].map(([value, name]) => `<label class="font-option">
    <input type="radio" name="reading-font" value="${value}">
    <span class="font-seg"><span class="font-sample ${value}" aria-hidden="true">Aa</span><span class="font-name">${name}</span></span></label>`).join('');
  fontOptions.onchange = event => readingFont.select(event.target.value);
  function openThemePicker() {
    fontOptions.querySelector(`input[value="${readingFont.choice}"]`).checked = true;
    const selected = themeOptions.querySelector(`input[value="${mobileTheme.choice}"]`);
    selected.checked = true;
    showTool($('themeSheet'));
    selected.focus();
  }
  $('themeSheet').onsubmit = ev => {
    if (!drawerPage.contains(ev.currentTarget)) return;
    ev.preventDefault();
    backFromTool();
  };
  themeOptions.onchange = event => mobileTheme.select(event.target.value);
  $('btnDrawerTheme').onclick = $('btnControlsTheme').onclick = openThemePicker;
  $('btnInstallApp').onclick = () => {
    updateInstallButton();
    showTool($('installSheet'));
  };
  function closeInstallSheet() {
    if (drawerPage.contains($('installSheet'))) backFromTool();
    else $('installSheet').close();
  }
  $('closeInstall').onclick = closeInstallSheet;
  $('installNative').onclick = async () => {
    const prompt = deferredInstallPrompt;
    if (!prompt) return;
    // Each event is single-use. Keep a fresh prompt if one arrives while waiting.
    deferredInstallPrompt = null;
    installState = 'prompting';
    updateInstallButton();
    try {
      const result = await prompt.prompt() || await prompt.userChoice;
      if (installState === 'prompting') installState = result.outcome === 'accepted' ? 'accepted' : 'dismissed';
    } catch (_) {
      if (installState === 'prompting') installState = 'failed';
    }
    updateInstallButton();
  };
  elBackdrop.onclick = closeOverlays;
  $('sessFilter').onfocus = () => elDrawer.classList.add('searching');
  $('sessFilter').oninput = renderSessions;
  $('sessFilter').onkeydown = ev => {
    if (ev.key === 'Escape') {
      if ($('sessFilter').value) {
        ev.preventDefault();
        $('sessFilter').value = '';
        renderSessions();
      } else {
        $('sessFilter').blur();
        elDrawer.classList.remove('searching');
      }
      return;
    }
    if (ev.key === 'Enter') {
      const q = ($('sessFilter').value || '').trim();
      if (!q) return;
      const target = $('sessList').querySelector('.folder-result, .sess-item');
      if (target) {
        ev.preventDefault();
        target.click();
      }
    }
  };

  $('btnRefresh').onclick = () => {
    refreshDirectory();
    sendWS({ type: 'refresh', req_id: nextReqId() });
    showToast('Refreshing sessions…');
  };

  elInput.addEventListener('input', () => {
    resizeComposerInput();
    updateComposerState();
    updateFilePicker();
  });
  elInput.addEventListener('keydown', ev => {
    if (filePickerKey(ev)) return;
    if (state.slashOpen) {
      const parsed = parseLeadingSlash(elInput.value);
      const matches = matchingSlashCommands(parsed ? parsed.name : '');
      if (ev.key === 'ArrowDown' && matches.length > 0) {
        ev.preventDefault();
        state.slashCursor = (state.slashCursor + 1) % matches.length;
        updateSlashUI();
        return;
      }
      if (ev.key === 'ArrowUp' && matches.length > 0) {
        ev.preventDefault();
        state.slashCursor = (state.slashCursor - 1 + matches.length) % matches.length;
        updateSlashUI();
        return;
      }
      if ((ev.key === 'Tab' || (ev.key === 'Enter' && !ev.shiftKey && !ev.isComposing && !ev.metaKey && !ev.ctrlKey)) && matches.length > 0) {
        ev.preventDefault();
        pickSlashCommand(matches[state.slashCursor]?.name || matches[0].name);
        return;
      }
      if (ev.key === 'Escape') {
        ev.preventDefault();
        state.slashForced = false;
        state.slashOpen = false;
        elSlashMenu.style.display = 'none';
        if (elBtnSlash) elBtnSlash.classList.remove('active');
        return;
      }
    }
    if (recallPromptKey(ev)) return;
    if (enterSends(ev)) {
      ev.preventDefault();
      sendPrompt();
    }
  });
  if (elBtnSlash) {
    elBtnSlash.onclick = () => {
      if (state.slashOpen) {
        state.slashForced = false;
        state.slashOpen = false;
        elSlashMenu.style.display = 'none';
        elBtnSlash.classList.remove('active');
        return;
      }
      state.slashForced = true;
      state.slashCursor = 0;
      if (!elInput.value.trim()) {
        elInput.value = '/';
      }
      updateComposerState();
      elInput.focus();
    };
  }
  $('btnHelpSheet').onclick = openHelpSheet;
  $('btnCloseHelp').onclick = closeOverlays;
  elSend.onclick = sendPrompt;
  elSaveComposerNote.onclick = () => {
    const text = elInput.value.trim();
    if (state.task && text) saveNoteText(elInput, 'save_note', text);
  };
  elStop.onclick = stopTurn;

  $('ctrlHarness').onchange = ev => {
    if (!state.task) return;
    sendWS({ type: 'switch_harness', req_id: nextReqId(), task_id: state.task.id, harness: ev.currentTarget.value });
    closeOverlays();
  };
  $('ctrlPermissions').onchange = ev => {
    if (!state.task) return;
    sendWS({ type: 'set_permission', req_id: nextReqId(), task_id: state.task.id, mode: ev.currentTarget.value });
    closeOverlays();
  };
  $('ctrlModel').onchange = ev => {
    if (!state.task) return;
    const id = ev.currentTarget.value;
    const opt = state.controlsModelOptions.find(o => o.id === id) || { id, efforts: [], default_effort: '' };
    const pm = providerModelsForHarness(state.task.harness);
    const eff = renderControlsEffortSelect(opt, opt.default_effort || '', pm.effort_label || 'Effort');
    const resolved = resolveModelEffort(opt, eff);
    sendWS({
      type: 'set_model', req_id: nextReqId(), task_id: state.task.id,
      model: resolved.model, effort: resolved.effort,
    });
  };
  $('ctrlEffort').onchange = ev => {
    if (!state.task) return;
    const id = $('ctrlModel').value;
    const opt = state.controlsModelOptions.find(o => o.id === id) || { id, efforts: [], default_effort: '' };
    const resolved = resolveModelEffort(opt, ev.currentTarget.value);
    sendWS({
      type: 'set_model', req_id: nextReqId(), task_id: state.task.id,
      model: resolved.model, effort: resolved.effort,
    });
  };
  $('btnSaveRename').onclick = () => {
    if (!state.task) return;
    const name = $('ctrlRename').value.trim();
    if (!name) return;
    sendWS({ type: 'rename_task', req_id: nextReqId(), task_id: state.task.id, name });
    closeOverlays();
  };
  $('btnKillSess').onclick = () => {
    if (!state.task) return;
    if (!confirm(`Kill and archive "${state.task.name}"?`)) return;
    performKillTask(state.task.id, { openDrawerAfter: true });
  };

  elNew.querySelectorAll('#newHarnessSeg .seg-btn').forEach(b => {
    b.onclick = () => {
      state.newHarness = b.dataset.h;
      elNew.querySelectorAll('#newHarnessSeg .seg-btn').forEach(x => x.classList.toggle('active', x === b));
    };
  });
  $('newFolderCustom').addEventListener('input', () => {
    if (!state.pendingCreateTask) clearNewSheetFeedback();
  });
  $('newFolderCustom').addEventListener('keydown', e => {
    if (e.key === 'Enter' && !state.confirmCreateFolder && !state.pendingCreateTask) {
      e.preventDefault();
      submitNewSession(false);
    }
  });
  $('newFolderSelect').addEventListener('change', () => {
    $('newFolderCustom').value = '';
    if (!state.pendingCreateTask) clearNewSheetFeedback();
  });
  $('btnNewFolderEdit').onclick = () => {
    if (state.pendingCreateTask) return;
    clearNewSheetFeedback();
    const inp = $('newFolderCustom');
    inp.focus();
    inp.select();
  };
  $('btnNewFolderCreate').onclick = () => submitNewSession(true);
  $('btnCreateNew').onclick = () => submitNewSession(false);

  function resumeConnection(networkChanged) {
    state.directSkipUntil = 0;
    if (state.revoked || !tunnelId || (!gateway && !secret)) return;
    if (gateway && state.ws?.readyState === WebSocket.CONNECTING) return;
    if (typeof navigator !== 'undefined' && navigator.onLine === false) {
      state.netOffline = true;
      updateHostUI();
      setBanner('Phone is offline — will reconnect when back online', false, true, true);
      return;
    }
    state.netOffline = false;
    if (!state.connected) {
      state.reconnectAttempt = 0;
      const staleDial = (state.ws || pendingAttempts.length > 0) && (
        networkChanged ||
        (state.ws && (state.ws.readyState === WebSocket.CLOSING || state.ws.readyState === WebSocket.CLOSED)) ||
        (state.wsDialStartedAt > 0 && (Date.now() - state.wsDialStartedAt) > 800)
      );
      if (staleDial || !pendingAttempts.length) {
        forceDropSocket(state.ws, { quiet: true });
        connect();
      }
    } else {
      const ws = state.ws;
      if (!ws || ws.readyState !== WebSocket.OPEN) {
        forceDropSocket(ws, { quiet: true });
        state.reconnectAttempt = 0;
        connect();
      } else {
        // Fast zombie-socket probe on resume (0.7–1.1s instead of 2.5–4s).
        sendPingProbe(networkChanged ? 700 : 1100);
        if (state.connRoute === 'relay' && state.directUrl) {
          maybeUpgradeToDirect(state.directUrl);
        }
      }
    }
    if (hasOtherSavedHosts() && (networkChanged || (Date.now() - state.hostProbeAt) > 30000)) {
      probeSavedHosts();
    }
  }
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') {
      const wasHiddenLong = state.lastHiddenAt > 0 && (Date.now() - state.lastHiddenAt) > 15000;
      state.lastHiddenAt = 0;
      resumeConnection(wasHiddenLong);
      scheduleMarkSeen();
    } else {
      closeVoice();
      state.lastHiddenAt = Date.now();
      clearMarkSeenTimer();
      stopQRScanner();
    }
  });
  window.addEventListener('pagehide', () => { closeVoice(); state.lastHiddenAt = Date.now(); });
  window.addEventListener('focus', () => {
    if (document.visibilityState === 'visible' && !state.connected) {
      resumeConnection(true);
    }
    scheduleMarkSeen();
  });
  window.addEventListener('pageshow', () => resumeConnection(true));
  window.addEventListener('online', () => { state.netOffline = false; resumeConnection(true); refreshDirectory(); });
  window.addEventListener('offline', () => {
    state.netOffline = true;
    directoryError = 'Phone offline';
    if (elDrawer.classList.contains('open')) renderSessions();
    cancelPendingConnect();
    clearDirectProbe();
    updateHostUI();
    if (!state.revoked && tunnelId && secret) {
      setBanner('Phone is offline — will reconnect when back online', false, true, true);
    }
  });

  if (gateway) {
    gateway.onStop(() => {
      state.revoked = true;
      forceDropSocket(state.ws, {quiet:true});
    });
  } else {
    loadOutbox();
    startDirectory();
  }
  updateHostUI();
  updateInstallButton();
  connect();
  if (distributed?.selection.pair) openConnectSheet();
}

if (gatewayMode) startGateway();
else startDistributed();
