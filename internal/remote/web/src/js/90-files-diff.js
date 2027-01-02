  function renderAll() {
    renderHQ();
    syncWorkPane();
    renderHeader();
    renderSupervision();
    reconcileOutbox();
    renderTimeline();
    renderOutbox();
    renderStrips();
    renderInputCard(false);
    if (elDrawer.classList.contains('open')) {
      renderSessions();
    }
    if (elNotes.classList.contains('open') || (hqRoot && hqTab === 'notes')) {
      renderNotesSheet();
    }
    if (elControls.classList.contains('open')) {
      syncControlsSheet();
    }
    updateComposerState();
    scheduleMarkSeen();
  }

  let catalogScroll = 0;
  function listScrollRestore(action) {
    if (elDrawer.classList.contains('choosing-host')) return;
    const list = $('sessList');
    if (action === 'restore') list.scrollTop = catalogScroll;
    else if (elDrawer.classList.contains('open')) catalogScroll = list.scrollTop;
  }

  // The same tools can be opened from chat or from the drawer. Move the
  // original node (including its fields and handlers) only for drawer visits.
  const drawerPages = [];
  const drawerCatalog = $('drawerCatalog');
  const drawerPage = $('drawerPage');
  const drawerBack = $('btnDrawerBack');
  function showTool(tool) {
    const dialog = tool instanceof HTMLDialogElement;
    if (!elDrawer.classList.contains('open')) {
      if (dialog) { tool.showModal(); return; }
      closeOverlays();
      tool.classList.add('open');
      elBackdrop.classList.add('open');
      return;
    }
    if (drawerPages.at(-1)?.tool === tool) return;
    catalogOpenAttempt++;
    elDrawer.classList.remove('searching');
    const previous = drawerPages.at(-1);
    if (previous) {
      previous.scroll = previous.tool.scrollTop;
      previous.tool.classList.remove('open');
    }
    const slot = document.createComment(tool.id);
    drawerPages.push({tool, slot, trigger: document.activeElement});
    tool.replaceWith(slot);
    drawerPage.append(tool);
    drawerCatalog.inert = true;
    drawerPage.hidden = false;
    if (dialog) tool.show();
    else tool.classList.add('open');
    tool.scrollTop = 0;
    focusDrawerBack();
  }

  function focusDrawerBack() {
    const hosts = drawerPages.length > 1 || elDrawer.classList.contains('choosing-host');
    drawerBack.title = hosts ? 'Back to hosts' : 'Back to sessions';
    drawerBack.setAttribute('aria-label', drawerBack.title);
    drawerBack.focus({preventScroll:true});
  }

  function removeDrawerPage() {
    const {tool, slot, trigger} = drawerPages.pop();
    if (tool === elQR) stopQRScanner();
    if (tool instanceof HTMLDialogElement) tool.close();
    else tool.classList.remove('open');
    slot.replaceWith(tool);
    if (!drawerPages.length) {
      drawerPage.hidden = true;
      drawerCatalog.inert = false;
    }
    return trigger;
  }

  function backFromTool() {
    if (!drawerPages.length) { closeOverlays(); return; }
    if (drawerPages.at(-1).tool === elNew) {
      if (workspaceTarget?.fromDrawer) workspaceTarget = null;
      state.pendingCreateTask = null;
      clearNewSheetFeedback();
    }
    const trigger = removeDrawerPage();
    const previous = drawerPages.at(-1);
    if (previous) {
      previous.tool.classList.add('open');
      previous.tool.scrollTop = previous.scroll;
      focusDrawerBack();
    }
    if (trigger?.isConnected && elDrawer.contains(trigger)) trigger.focus({preventScroll:true});
    else if (!previous) $('btnCloseDrawer').focus({preventScroll:true});
  }

  function closeOverlays() {
    if (hqDialog.open) hqDialog.close();
    if (previewDialog.open) previewDialog.close();
    catalogOpenAttempt++;
    if (workspaceTarget?.fromDrawer) workspaceTarget = null;
    elDrawer.classList.toggle('closing-tool', drawerPages.length > 0);
    while (drawerPages.length) removeDrawerPage();
    listScrollRestore('save');
    stopQRScanner();
    if (elHeaderActions.open) elHeaderActions.close();
    if (elSessionItemActions && elSessionItemActions.open) elSessionItemActions.close();
    if (elAttachmentPreview.open) elAttachmentPreview.close();
    if ($('quickSwitchDialog')?.open) $('quickSwitchDialog').close();
    elDrawer.classList.remove('searching');
    if (!sideDocked()) elDrawer.classList.remove('open');
    // Beside the chat, folders may move up again, but never under the pointer.
    if (!sideDocked() || !elDrawer.matches(':hover')) state.drawerFolderOrder = null;
    elControls.classList.remove('open');
    elNew.classList.remove('open');
    elConnect.classList.remove('open');
    if (elQR) elQR.classList.remove('open');
    elNotes.classList.remove('open');
    if (elUsage) elUsage.classList.remove('open');
    if (elHelp) elHelp.classList.remove('open');
    if (elServerRestart) elServerRestart.classList.remove('open');
    state.pendingServerRestart = null;
    // Beside the chat, files stay open while other things come and go.
    if (!workPaneView()) resetFileViewer();
    state.diffReqId = '';
    state.pendingCreateTask = null;
    const tjp = $('turnJumpPop');
    if (tjp) tjp.hidden = true;
    const ftb = $('btnFindTurns');
    if (ftb) ftb.classList.remove('active');
    clearNewSheetFeedback();
    elBackdrop.classList.remove('open');
    if (!sideDocked()) $('btnDrawer').setAttribute('aria-expanded', 'false');
    scheduleMarkSeen();
  }

  function resetFileViewer() {
    revokePreviewURL();
    elFileSheet.classList.remove('open', 'fv-html-mode', 'download-only', 'tree-open', 'fullscreen', 'pane-list');
    $('btnFileTree').hidden = $('btnFileFull').hidden = $('btnFileScripts').hidden = true;
    state.fileScripts = false;
    $('fileViewerBody').style.overflow = '';
    $('fileViewerBody').innerHTML = '';
    state.fileReqId = '';
  }

  function openDiffSheet() {
    if (!state.connected || !state.hostOnline) {
      showToast('Host is offline');
      return;
    }
    if (!state.task) {
      showToast('Open a session first');
      return;
    }
    const reqId = nextReqId();
    closeOverlays();
    state.diffReqId = reqId;
    state.fileHistory = [];
    state.fileView = null;
    $('btnDownload').hidden = true;
    $('fileSheetName').textContent = 'Git diff';
    $('fileSheetPath').textContent = state.task.cwd || '';
    $('fileSheetRange').style.display = 'none';
    $('fileSheetMeta').style.display = 'none';
    $('btnFileViewport').style.display = 'none';
    $('btnFileMdMode').style.display = 'none';
    $('btnFileWrap').style.display = 'none';
    $('btnFileBack').style.display = 'none';
    elFileSheet.classList.remove('fv-html-mode');
    $('fileViewerBody').style.overflow = '';
    $('fileViewerBody').innerHTML = '<div class="fv-status">Loading git diff…</div>';
    elFileSheet.classList.add('open');
    elBackdrop.classList.add('open');
    sendWS({ type: 'diff', req_id: reqId, task_id: state.task.id });
  }

  function handleDiffResult(msg) {
    if (!msg || !state.diffReqId || (msg.req_id && msg.req_id !== state.diffReqId)) return;
    const bodyEl = $('fileViewerBody');
    const metaEl = $('fileSheetMeta');
    if (!msg.ok || !msg.diff) {
      bodyEl.innerHTML = `<div class="fv-status err">${esc((msg && msg.error) || 'Unable to load git diff')}</div>`;
      return;
    }
    const d = msg.diff;
    const files = Array.isArray(d.files) ? d.files : [];
    $('fileSheetName').textContent = d.branch ? `Git diff · ${d.branch}` : 'Git diff';
    $('fileSheetPath').textContent = d.cwd || (state.task && state.task.cwd) || '';
    const totAdd = files.reduce((s, f) => s + (Number(f.additions) || 0), 0);
    const totDel = files.reduce((s, f) => s + (Number(f.deletions) || 0), 0);
    metaEl.style.display = 'block';
    metaEl.textContent = files.length === 0
      ? 'Working tree clean'
      : `${files.length} changed file${files.length === 1 ? '' : 's'} · +${totAdd} −${totDel}` + (d.truncated ? ' · truncated' : '');
    if (files.length === 0) {
      bodyEl.innerHTML = '<div class="fv-status">Working tree is clean — no uncommitted changes.</div>';
      return;
    }
    const chips = files.map((f, idx) =>
      `<button type="button" class="diff-file-chip" data-diff-idx="${idx}">` +
        `<span class="diff-file-badge">${esc(f.status || 'M')}</span>` +
        `<span class="df-name">${esc(f.path)}</span>` +
        (f.additions ? `<span class="df-add">+${f.additions}</span>` : '') +
        (f.deletions ? `<span class="df-del">−${f.deletions}</span>` : '') +
      `</button>`
    ).join('');
    const sections = files.map((f, idx) => {
      const lines = String(f.diff || '').split('\n').map(ln => {
        let cls = 'diff-ln';
        if (ln.startsWith('@@')) cls += ' hunk';
        else if (ln.startsWith('+++') || ln.startsWith('---') || ln.startsWith('diff --git') || ln.startsWith('index ')) cls += ' meta';
        else if (ln.startsWith('+')) cls += ' add';
        else if (ln.startsWith('-')) cls += ' del';
        return `<span class="${cls}">${esc(ln)}</span>`;
      }).join('');
      return `<section class="diff-file-sec" id="diffSec_${idx}">` +
        `<div class="diff-file-sec-head"><span class="diff-file-badge">${esc(f.status || 'M')}</span><span>${esc(f.path)}</span></div>` +
        `<pre class="diff-code">${lines || '<span class="diff-ln meta">(no diff preview)</span>'}</pre>` +
      `</section>`;
    }).join('');
    bodyEl.innerHTML = `<div class="diff-files-bar">${chips}</div>${sections}`;
    bodyEl.querySelectorAll('.diff-file-chip').forEach(btn => {
      btn.onclick = () => {
        const sec = $('diffSec_' + btn.dataset.diffIdx);
        if (sec && sec.scrollIntoView) sec.scrollIntoView({ behavior: 'smooth', block: 'start' });
      };
    });
    bodyEl.scrollTop = 0;
  }

  // Search inside one conversation. The terminal follows the same rules (find_match.go):
  // every word has to be there, in any order, and part of a word is enough. Only when nothing
  // matches that way are close spellings accepted.
  const FIND_BLOCKS = 'p,li,tr,h1,h2,h3,h4,h5,h6,pre,summary,blockquote,div';
  const FIND_WORD = /[\p{L}\p{N}]+/gu;
  const findMarks = typeof Highlight === 'function' && globalThis.CSS?.highlights;

  function findLower(text) {
    const low = text.toLowerCase();
    return low.length === text.length ? low : Array.from(text, c => c.toLowerCase().length === c.length ? c.toLowerCase() : c).join('');
  }

  function findTerms(query, near) {
    return near ? query.match(FIND_WORD) || [] : query.split(/\s+/).filter(Boolean);
  }

  // How much of word matches term with a mistake or two: a missing, extra or wrong letter, or
  // two swapped ones. Short words must be right.
  function nearPrefix(term, word) {
    const typos = term.length >= 8 ? 2 : term.length >= 4 ? 1 : 0;
    if (!typos || word.length < Math.max(4, term.length - typos) || word[0] !== term[0]) return 0;
    const n = Math.min(word.length, term.length + typos);
    let before = [], row = Array.from({length: n + 1}, (_, j) => j);
    for (let i = 1; i <= term.length; i++) {
      const next = [i];
      for (let j = 1; j <= n; j++) {
        next[j] = Math.min(row[j] + 1, next[j - 1] + 1, row[j - 1] + (term[i - 1] === word[j - 1] ? 0 : 1));
        if (i > 1 && j > 1 && term[i - 1] === word[j - 2] && term[i - 2] === word[j - 1]) next[j] = Math.min(next[j], before[j - 2] + 1);
      }
      before = row;
      row = next;
    }
    let best = typos + 1, end = 0;
    for (let j = 1; j <= n; j++) if (row[j] <= best) { best = row[j]; end = j; }
    return best > typos ? 0 : end;
  }

  // Where the words are in text, or null unless all of them are there.
  function findSpans(text, terms, near) {
    if (!terms.length) return null;
    const spans = [];
    for (const term of terms) {
      const had = spans.length;
      for (let i = text.indexOf(term); i >= 0; i = text.indexOf(term, i + term.length)) spans.push([i, i + term.length]);
      if (spans.length === had && near) {
        for (const m of text.matchAll(FIND_WORD)) {
          const n = nearPrefix(term, m[0]);
          if (n) spans.push([m.index, m.index + n]);
        }
      }
      if (spans.length === had) return null;
    }
    return spans.sort((x, y) => x[0] - y[0]);
  }

  // The matching paragraphs on the page, oldest first, each as the ranges to highlight.
  function findOnPage(terms, near) {
    const hits = [];
    let nodes = [], text = '', block = null;
    const flush = () => {
      let from = 0;
      for (const line of block?.matches('p,li,tr') ? [text] : text.split('\n')) {
        const spans = findSpans(findLower(line), terms, near);
        if (spans) hits.push(spans.map(([a, b]) => findRange(nodes, from + a, from + b)));
        from += line.length + 1;
      }
      nodes = [];
      text = '';
    };
    const walker = document.createTreeWalker(elTimelineInner, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT, node =>
      node.nodeType === 3 ? NodeFilter.FILTER_ACCEPT
        : node.matches('svg,style,.copy-btn,.code-copy,.empty-state') ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_SKIP);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const own = node.parentElement.closest(FIND_BLOCKS);
      if (own !== block) { flush(); block = own; }
      nodes.push([text.length, node]);
      text += node.data;
    }
    flush();
    return hits;
  }

  function findRange(nodes, a, b) {
    const range = document.createRange();
    const at = pos => {
      let i = nodes.length - 1;
      while (i > 0 && nodes[i][0] > pos) i--;
      return [nodes[i][1], pos - nodes[i][0]];
    };
    range.setStart(...at(a));
    const [node, offset] = at(b - 1);
    range.setEnd(node, offset + 1);
    return range;
  }

  function clearFindHighlights() {
    findMarks?.delete('find');
    findMarks?.delete('find-now');
    elTimelineInner.querySelectorAll('.turn.turn-find-hit').forEach(el => el.classList.remove('turn-find-hit'));
  }

  function closeChatFind(redraw = true) {
    const bar = $('chatFindBar');
    if (bar) bar.hidden = true;
    $('chatFindInput').blur();
    placeAttnPill();
    const pop = $('turnJumpPop');
    if (pop) pop.hidden = true;
    const ftb = $('btnFindTurns');
    if (ftb) ftb.classList.remove('active');
    clearTimeout(findTimer);
    state.findQuery = '';
    state.findMatches = [];
    state.findIdx = -1;
    clearFindHighlights();
    if (redraw && hqRoot && hqHidden.has(hqRoot)) renderTimeline();
  }

  function openChatFind(initialQuery) {
    if (!state.task) { showToast('Open a session first'); return; }
    const bar = $('chatFindBar');
    const inp = $('chatFindInput');
    if (!bar || !inp) return;
    bar.hidden = false;
    placeAttnPill();
    if (hqRoot && hqHidden.has(hqRoot)) renderTimeline();
    if (typeof initialQuery === 'string' && initialQuery.trim()) {
      inp.value = initialQuery.trim();
    }
    runChatFind(inp.value, true);
    inp.focus();
    inp.select();
  }

  function turnSearchableText(turn) {
    const parts = [];
    if (turn.user && turn.user.text) parts.push(turn.user.text);
    for (const it of (turn.items || [])) {
      if (it.text) parts.push(it.text);
      if (it.tool && it.tool.name) parts.push(it.tool.name + ' ' + (it.tool.info || ''));
    }
    return parts.join('\n').toLowerCase();
  }

  function jumpToTurnIndex(turnIdx, highlight) {
    const t = state.task;
    if (!t) return;
    const turns = groupTurns(t.timeline);
    if (turnIdx < 0 || turnIdx >= turns.length) return;
    const needed = turns.length - turnIdx;
    const curLimit = state.turnLimitByTask[t.id] || INITIAL_VISIBLE_TURNS;
    if (needed > curLimit) {
      state.turnLimitByTask[t.id] = needed;
      state.userScrolledUp = true;
      state.renderedSignature = '';
      renderTimeline();
    }
    const visIdx = turnIdx - state.renderedWindowStart;
    const turnEl = elTimelineInner.children[visIdx];
    if (!turnEl) return;
    clearFindHighlights();
    if (highlight) turnEl.classList.add('turn-find-hit');
    state.userScrolledUp = true;
    turnEl.scrollIntoView({ behavior: 'smooth', block: 'start' });
    updateStickyPrompt();
  }

  // Bring in the turns that match but are still folded behind "Load earlier".
  function showTurnsWith(terms, near) {
    const t = state.task;
    const turns = groupTurns(t.timeline);
    const first = turns.findIndex(turn => findSpans(findLower(turnSearchableText(turn)), terms, near));
    if (first < 0 || turns.length - first <= (state.turnLimitByTask[t.id] || INITIAL_VISIBLE_TURNS)) return;
    const hadNew = state.hasNewBelow;
    state.turnLimitByTask[t.id] = turns.length - first;
    state.userScrolledUp = true;
    state.renderedSignature = '';
    renderTimeline();
    state.hasNewBelow = hadNew; // older turns came in, nothing new
    updateJumpBottomUI();
  }

  let findTimer = 0;
  function runChatFind(query, jumpNow) {
    clearTimeout(findTimer);
    const q = findLower(String(query || '').trim());
    const fresh = q !== state.findQuery;
    state.findQuery = q;
    state.findMatches = [];
    state.findNear = false;
    // One letter is in every paragraph.
    if (state.task && (q.length > 1 || /[^\x00-\x7f]/.test(q))) {
      for (const near of [false, true]) {
        const terms = findTerms(q, near);
        if (jumpNow) showTurnsWith(terms, near);
        state.findMatches = findOnPage(terms, near);
        if (state.findMatches.length) { state.findNear = near; break; }
      }
    }
    const n = state.findMatches.length;
    if (fresh || jumpNow || state.findIdx < 0 || state.findIdx >= n) state.findIdx = n - 1;
    showFind(jumpNow);
  }

  // The page changed under an open search, as while a reply streams in: mark it again.
  function refreshChatFind() {
    clearTimeout(findTimer);
    if (state.findQuery) findTimer = setTimeout(() => runChatFind(state.findQuery, false), 250);
  }

  function showFind(jump) {
    const n = state.findMatches.length;
    const now = state.findMatches[state.findIdx];
    const countEl = $('chatFindCount');
    const cut = !n && /^… \d+ earlier timeline/.test(state.task?.timeline?.[0]?.text || '');
    // Counted from the newest, where the search starts.
    countEl.textContent = n ? (state.findNear ? '≈ ' : '') + `${n - state.findIdx}/${n}` : state.findQuery.length > 1 ? 'none' : '';
    countEl.title = state.findNear ? 'Nothing matches exactly. These are close spellings.' : cut ? 'The oldest part of this chat is not on this device.' : '';
    if (cut && jump) countEl.textContent = 'none in the part loaded here';
    clearFindHighlights();
    if (!now) return;
    if (findMarks) {
      findMarks.set('find', new Highlight(...state.findMatches.filter(m => m !== now).flat()));
      const mark = new Highlight(...now);
      mark.priority = 1;
      findMarks.set('find-now', mark);
    }
    const at = now[0].startContainer.parentElement;
    if (!findMarks) at.closest('.turn')?.classList.add('turn-find-hit');
    if (!jump) return;
    for (let d = at.closest('details'); d; d = d.parentElement.closest('details')) d.open = true;
    for (let f = at.closest('[data-fold-dk].is-folded'); f; f = f.parentElement?.closest('[data-fold-dk].is-folded')) setAgentMsgFold(f, true, false);
    state.userScrolledUp = true;
    // Turns off screen only have a guessed height until they are shown, so aim twice.
    const aim = () => {
      if (state.findMatches[state.findIdx] !== now || !at.isConnected) return;
      const top = now[0].getBoundingClientRect().top - elTimeline.getBoundingClientRect().top;
      elTimeline.scrollTop += top - elTimeline.clientHeight * .35;
    };
    at.scrollIntoView({block: 'center'});
    aim();
    requestAnimationFrame(() => { aim(); requestAnimationFrame(() => { aim(); updateStickyPrompt(); }); });
  }

  // Up to older matches, down to newer ones, and round again.
  function stepChatFind(delta) {
    const n = state.findMatches.length;
    if (!n) return;
    if (state.findMatches.some(m => !m[0].startContainer.isConnected)) runChatFind(state.findQuery, false);
    state.findIdx = (state.findIdx + delta + state.findMatches.length) % state.findMatches.length;
    showFind(true);
  }

  function toggleTurnJumpPop(forceOpen) {
    const pop = $('turnJumpPop');
    const btn = $('btnFindTurns');
    if (!pop || !state.task) return;
    const open = typeof forceOpen === 'boolean' ? forceOpen : pop.hidden;
    if (!open) {
      pop.hidden = true;
      if (btn) btn.classList.remove('active');
      return;
    }
    const turns = groupTurns(state.task.timeline);
    const rows = [];
    let num = 0;
    for (let i = 0; i < turns.length; i++) {
      const txt = displayPrompt(effectiveUserPrompt(turns[i].user?.text)).trim();
      if (!txt) continue;
      num++;
      rows.push({ idx: i, num, text: txt.replace(/\s+/g, ' ').slice(0, 120) });
    }
    if (rows.length === 0) {
      showToast('No turns to jump to yet');
      return;
    }
    pop.innerHTML = `<div class="turn-jump-head"><span>Jump to turn (${rows.length})</span><button type="button" class="chat-find-btn" id="btnCloseTurnPop" aria-label="Close">✕</button></div>` +
      rows.slice().reverse().map(r =>
        `<button type="button" class="turn-jump-row" data-jump-turn="${r.idx}"><span class="turn-jump-num">#${r.num}</span><span class="turn-jump-txt">${esc(r.text)}</span></button>`
      ).join('');
    pop.hidden = false;
    if (btn) btn.classList.add('active');
    const closeBtn = $('btnCloseTurnPop');
    if (closeBtn) closeBtn.onclick = () => toggleTurnJumpPop(false);
    pop.querySelectorAll('.turn-jump-row').forEach(row => {
      row.onclick = () => {
        const idx = Number(row.dataset.jumpTurn);
        toggleTurnJumpPop(false);
        jumpToTurnIndex(idx, true);
      };
    });
  }

  function formatFileSize(bytes) {
    if (bytes == null || bytes < 0) return '';
    if (bytes < 1024) return bytes + ' B';
    if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB';
    return (bytes / (1024 * 1024)).toFixed(1) + ' MB';
  }

  const HTML_DESKTOP_WIDTH = 1280;

  // Keep only one chunk per transfer in flight, including on encrypted relays.
  const fileRequests = new Map();
  const FILE_CHUNK_BYTES = 256 * 1024;
  const FILE_CHUNK_TIMEOUT = 30000;
  let downloadId = '';
  function interruptFileTransfers() {
    for (const finish of fileRequests.values()) finish({error: 'File transfer interrupted'});
  }
  function transferChunk(ws, request) {
    return new Promise((resolve, reject) => {
      const req_id = nextReqId();
      const timer = setTimeout(() => finish({error: 'File transfer timed out'}), FILE_CHUNK_TIMEOUT);
      function finish(msg) {
        clearTimeout(timer);
        fileRequests.delete(req_id);
        if (state.ws !== ws || !msg.ok) reject(new Error(msg.error || 'File transfer interrupted'));
        else resolve(msg);
      }
      fileRequests.set(req_id, finish);
      if (state.ws !== ws || !sendWS({...request, req_id})) finish({error: 'Host disconnected'});
    });
  }

  $('btnDownload').onclick = async function () {
    const f = state.fileView, id = state.fileReqId, ws = state.ws;
    if (!f || !id || f.is_dir || f.size > state.fileLimit) return;
    const size = f.size || 0, parts = [];
    downloadId = id;
    this.disabled = true;
    try {
      let offset = 0, revision;
      do {
        this.textContent = 'Saving ' + Math.floor(offset * 100 / (size || 1)) + '%';
        const {chunk} = await transferChunk(ws, {
          type: 'download_file', task_id: state.selectedTaskId, path: f.path, chunk: {size, offset, revision}
        });
        if (state.fileReqId !== id) return;
        const data = b64ToBytes(chunk.data || '');
        if (chunk.size !== size || chunk.offset !== offset || offset + data.length > size || (size && !data.length)) {
          throw new Error('Incomplete file download');
        }
        revision = chunk.revision;
        parts.push(data);
        offset += data.length;
      } while (offset < size);
      const link = document.createElement('a');
      link.href = URL.createObjectURL(new Blob(parts, {type: 'application/octet-stream'}));
      link.download = f.name;
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 60000);
    } catch (err) {
      showToast(err.message);
    } finally {
      if (downloadId === id) downloadId = '';
      if (state.fileReqId === id) {
        this.disabled = false;
        this.textContent = 'Download';
      }
    }
  };

  function filePreviewKind(name) {
    const n = String(name || '');
    if (/\.(?:md|mdx)$/i.test(n)) return 'md';
    if (/\.(?:html|htm)$/i.test(n)) return 'html';
    if (/\.svg$/i.test(n)) return 'svg';
    return '';
  }

  function applyDesktopPreviewScale() {
    const bodyEl = $('fileViewerBody');
    const box = bodyEl && bodyEl.querySelector('.fv-html-stage-box');
    const stage = box && box.querySelector('.fv-html-stage');
    if (!bodyEl || !box || !stage) return;
    const availW = Math.max(240, bodyEl.clientWidth);
    const availH = Math.max(320, bodyEl.clientHeight);
    const scale = Math.min(1, availW / HTML_DESKTOP_WIDTH);
    const stageH = Math.max(800, Math.ceil(availH / scale));
    stage.style.width = HTML_DESKTOP_WIDTH + 'px';
    stage.style.height = stageH + 'px';
    stage.style.transform = scale < 1 ? `scale(${scale})` : '';
    box.style.width = Math.floor(HTML_DESKTOP_WIDTH * scale) + 'px';
    box.style.height = Math.floor(stageH * scale) + 'px';
  }

  // A single index serves both the reader and the draft picker. Keep only a
  // handful of recently used task roots and ignore replies after a refresh.
  const fileIndexes = new Map();
  const wideReader = matchMedia('(min-width: 768px)');
  const filePicker = $('filePicker');
  const fileFilter = $('fileFilter');
  function indexKey() { return JSON.stringify([tunnelId, state.selectedTaskId, state.task?.cwd]); }
  function fileIndex(refresh = false) {
    const key = indexKey();
    let index = fileIndexes.get(key);
    if (index && !refresh && !index.error) return index;
    // Beside the chat the list stays usable while it refreshes.
    index = {entries:isWorkMode() && index?.entries || new Map(), root:index?.root, expanded:index?.expanded || new Set(), pending:new Map(), loaded:new Set(), request:nextReqId()};
    fileIndexes.set(key, index);
    if (fileIndexes.size > 5) fileIndexes.delete(fileIndexes.keys().next().value);
    const req = index.request;
    sendWS({type:'list_files', req_id:req, task_id:state.selectedTaskId});
    setTimeout(() => {
      if (index.request === req) receiveFileIndex({req_id:req, error:'Index unavailable. Try Refresh.'});
    }, 8000);
    return index;
  }

  function receiveFileIndex(msg) {
    if (!msg.req_id) return;
    const index = [...fileIndexes.values()].find(i => i.request === msg.req_id);
    if (!index) return;
    index.request = '';
    if (!msg.ok) index.error = msg.error || 'Unable to list files';
    else {
      index.root = msg.root;
      if (isWorkMode()) index.entries = new Map();
      index.truncated = msg.truncated;
      for (const e of msg.entries) index.entries.set(e.rel_path, e);
    }
    if (index !== fileIndexes.get(indexKey())) return;
    if (state.fileReqId) revealFile(index);
    if (!filePicker.hidden) renderFilePicker(index);
  }

  function revealFile(index) {
    const f = state.fileView;
    if (f && index.root && f.path.startsWith(index.root + '/')) {
      // The focused file can itself be beyond the index cap.
      const parts = f.path.slice(index.root.length + 1).split('/');
      let rel = '';
      for (const part of parts) {
        rel = rel ? rel + '/' + part : part;
        const path = index.root + '/' + rel;
        const is_dir = path !== f.path || f.is_dir;
        if (!index.entries.has(rel)) index.entries.set(rel, {path,rel_path:rel,is_dir});
        if (is_dir) index.expanded.add(rel);
      }
    }
    renderFileTree(index);
    $('fileRows').querySelector('.active')?.scrollIntoView({block:'nearest'});
  }

  function loadTreeFolder(index, entry) {
    if (!index.truncated || index.loaded.has(entry.path) || [...index.pending.values()].includes(entry)) return;
    const req = nextReqId();
    index.pending.set(req,entry);
    sendWS({type:'read_file', task_id:state.selectedTaskId, req_id:req, path:entry.path});
    setTimeout(() => {
      if (index.pending.has(req)) receiveTreeFolder({req_id:req, error:'Directory request timed out'});
    },8000);
  }
  function receiveTreeFolder(msg) {
    const index = [...fileIndexes.values()].find(i => i.pending.has(msg.req_id));
    if (!index) return false;
    const entry = index.pending.get(msg.req_id);
    index.pending.delete(msg.req_id);
    if (msg.ok && msg.file?.is_dir) {
      index.loaded.add(entry.path);
      for (const child of msg.file.entries || []) {
        const rel_path = entry.rel_path + '/' + child.name;
        index.entries.set(rel_path, {...child,rel_path});
      }
    } else if (index === fileIndexes.get(indexKey())) showToast(msg.error || 'Cannot open folder');
    if (index === fileIndexes.get(indexKey())) renderFileTree(index);
    return true;
  }

  // Reward contiguous runs and word boundaries. Prefer a basename match over
  // the same characters scattered across parent folders.
  function findFiles(index, query, limit) {
    const q = query.trim().toLowerCase();
    const chars = Array.from(q);
    const results = [];
    for (const entry of index.entries.values()) {
      if (entry.is_dir) continue;
      const path = entry.rel_path.toLowerCase();
      const base = path.lastIndexOf('/') + 1;
      const hits = [];
      let at = q && path.slice(base).includes(q) ? base : 0;
      let score = -path.length / 10;
      for (const ch of chars) {
        const pos = path.indexOf(ch, at);
        if (pos < 0) break;
        score += (pos >= base ? 5 : 0) + (pos === at ? 8 : 0) + (!pos || /[\/_.-]/.test(path[pos-1]) ? 7 : 0);
        hits.push([pos,ch.length]);
        at = pos + ch.length;
      }
      if (hits.length === chars.length) results.push({entry,hits,score});
    }
    return results.sort((a,b) => b.score - a.score || a.entry.rel_path.localeCompare(b.entry.rel_path)).slice(0,limit);
  }
  function markedPath(path, hits) {
    let html = '', start = 0;
    for (const [pos,len] of hits) {
      html += esc(path.slice(start,pos)) + '<mark>' + esc(path.slice(pos,pos+len)) + '</mark>';
      start = pos + len;
    }
    return html + esc(path.slice(start));
  }

  function renderFileTree(index = fileIndexes.get(indexKey())) {
    if (!index) return;
    const q = fileFilter.value.trim();
    if (isWorkMode() && !q) return renderWorkFileList(index);
    const note = $('fileTreeNote');
    note.hidden = !index.truncated;
    note.textContent = index.pending.size ? 'Loading folder…' : 'Partial index · Expand folders to load more.';
    $('btnFileRefresh').disabled = !!index.request;
    const rows = [];
    if (isWorkMode()) $('fileRows').classList.remove('empty');
    function row(entry, label, depth) {
      const current = entry.path === state.fileView?.path;
      const expanded = entry.is_dir ? ` aria-expanded="${index.expanded.has(entry.rel_path)}"` : '';
      rows.push(`<button type="button" class="fv-row${current ? ' active' : ''}" data-rel="${esc(entry.rel_path)}" style="--indent:${Math.min(depth,8)*13}px"${expanded}${current ? ' aria-current="true"' : ''}><span>${label}</span></button>`);
    }
    if (q) {
      for (const {entry,hits} of findFiles(index,q,250)) row(entry,markedPath(entry.rel_path,hits),0);
    } else {
      const children = new Map();
      for (const entry of index.entries.values()) {
        const rel = entry.rel_path;
        const parent = rel.substring(0,rel.lastIndexOf('/'));
        if (!children.has(parent)) children.set(parent,[]);
        children.get(parent).push(entry);
      }
      function branch(parent,depth) {
        const items = children.get(parent) || [];
        items.sort((a,b) => Number(!!b.is_dir)-Number(!!a.is_dir) || a.rel_path.localeCompare(b.rel_path));
        for (const e of items) {
          row(e,esc(e.rel_path.split('/').pop()),depth);
          if (e.is_dir && index.expanded.has(e.rel_path)) branch(e.rel_path,depth+1);
        }
      }
      branch('',0);
    }
    const empty = index.error || (index.request ? 'Loading files…' : q ? 'No matching files' : 'No files');
    $('fileRows').innerHTML = rows.join('') || `<div class="fv-status">${esc(empty)}</div>`;
  }
  function toggleFileTree(open) {
    elFileSheet.classList.toggle('tree-open', open);
    $('btnFileTree').classList.toggle('active',open);
    $('btnFileTree').setAttribute('aria-expanded',open);
    if (open) $('fileRows').querySelector('.active')?.scrollIntoView({block:'nearest'});
    applyDesktopPreviewScale();
  }
  $('btnFileTree').onclick = () => toggleFileTree(!elFileSheet.classList.contains('tree-open'));
  $('fileTreeShade').onclick = () => toggleFileTree(false);
  wideReader.addEventListener('change', () => { if (state.fileReqId && !isWorkMode()) toggleFileTree(wideReader.matches); });
  $('btnFileRefresh').onclick = () => renderFileTree(fileIndex(true));
  fileFilter.oninput = () => renderFileTree();
  $('fileRows').onclick = ev => {
    const index = fileIndexes.get(indexKey());
    const entry = index?.entries.get(ev.target.closest('[data-rel]')?.dataset.rel);
    if (!entry) return;
    if (!entry.is_dir) return openFileViewer(entry.path,{pushHistory:true});
    if (!index.expanded.delete(entry.rel_path)) {
      index.expanded.add(entry.rel_path);
      loadTreeFolder(index, entry);
    }
    renderFileTree(index);
  };

  let mention = null;
  function findMentionSessions(query, limit) {
    const q = String(query || '').trim().toLowerCase();
    const chars = Array.from(q);
    const curId = state.task?.id || '';
    const curCwd = state.task?.cwd || '';
    const results = [];
    for (const s of (state.sessions || [])) {
      if (!s || !s.task_id || s.task_id === curId || s.archived) continue;
      const name = String(s.name || '').trim();
      if (!name) continue;
      const low = name.toLowerCase();
      const hits = [];
      let at = 0;
      let score = -name.length / 10;
      for (const ch of chars) {
        const pos = low.indexOf(ch, at);
        if (pos < 0) break;
        score += (pos === at ? 8 : 0) + (!pos || /[\s/_.-]/.test(low[pos - 1]) ? 7 : 0);
        hits.push([pos, ch.length]);
        at = pos + ch.length;
      }
      if (hits.length !== chars.length) {
        const idLow = String(s.task_id).toLowerCase();
        if (!q || (idLow !== q && !(q.startsWith('t_') && idLow.startsWith(q)))) continue;
        hits.length = 0;
        score = -50;
      }
      if (curCwd && s.cwd === curCwd) score += 20;
      if (isYourTurnSession(s)) score += 15;
      else if (isWorkingSession(s)) score += 10;
      results.push({ sess: s, name, hits, score });
    }
    return results.sort((a, b) => b.score - a.score || a.name.localeCompare(b.name)).slice(0, limit);
  }
  function updateFilePicker() {
    const caret = elInput.selectionStart;
    if (!state.task || !state.hostOnline || state.voice || state.slashOpen || elInput.selectionEnd !== caret) {
      filePicker.hidden = true;
      return;
    }
    const before = elInput.value.slice(0, caret);
    const fileMatch = before.match(/(?:^|\s)@([^\s@"]*)$/);
    if (fileMatch) {
      mention = { kind: 'file', query: fileMatch[1], start: caret - fileMatch[1].length - 1, end: caret, cursor: 0 };
      renderFilePicker(fileIndex());
      return;
    }
    const sessMatch = !isWorkMode() && before.match(/(?:^|\s)#([^\s#"]*)$/);
    if (sessMatch) {
      mention = { kind: 'session', query: sessMatch[1], start: caret - sessMatch[1].length - 1, end: caret, cursor: 0 };
      renderSessionPicker();
      return;
    }
    filePicker.hidden = true;
  }
  function renderFilePicker(index) {
    if (!mention || mention.kind !== 'file') return;
    const matches = findFiles(index,mention.query,40);
    filePicker.setAttribute('aria-label', 'Project files');
    filePicker.hidden = false;
    filePicker.innerHTML = matches.map(({entry,hits},i) =>
      `<div class="file-option${i === mention.cursor ? ' active' : ''}" data-rel="${esc(entry.rel_path)}">
        <button type="button" class="file-choice"><span>${markedPath(entry.rel_path,hits)}</span></button>
        <button type="button" class="file-peek" aria-label="Preview ${esc(entry.rel_path)}">Preview</button>
      </div>`
    ).join('') || `<div class="fv-status">${esc(index.error || (index.request ? 'Loading files…' : 'No matching files'))}</div>`;
  }
  function renderSessionPicker() {
    if (!mention || mention.kind !== 'session') return;
    const matches = findMentionSessions(mention.query, 24);
    if (mention.query && !matches.length) {
      filePicker.hidden = true;
      return;
    }
    filePicker.setAttribute('aria-label', 'Live sessions');
    filePicker.hidden = false;
    filePicker.innerHTML = matches.map(({ sess, name, hits }, i) => {
      const meta = [sess.harness, isYourTurnSession(sess) ? 'needs you' : isWorkingSession(sess) ? 'running' : ''].filter(Boolean).join(' · ');
      return `<div class="file-option session-option${i === mention.cursor ? ' active' : ''}" data-session-id="${esc(sess.task_id)}" data-session-name="${esc(name)}">
        <button type="button" class="file-choice"><span>#${markedPath(name, hits)}</span>${meta ? `<span class="sess-pick-meta">${esc(meta)}</span>` : ''}</button>
        <button type="button" class="file-peek" aria-label="Open ${esc(name)}">Open</button>
      </div>`;
    }).join('') || `<div class="fv-status">No other live sessions</div>`;
  }
  function pickFile(row, preview) {
    filePicker.hidden = true;
    if (row.dataset.sessionId) {
      const sid = row.dataset.sessionId;
      if (preview) {
        const sess = (state.sessions || []).find(s => s.task_id === sid);
        if (sess) { openSessionEntry(sess); renderAll(); }
        return;
      }
      const name = row.dataset.sessionName || '';
      const ref = /[\s"#]/.test(name) ? JSON.stringify(name) : name;
      elInput.setRangeText('#' + ref + ' ', mention.start, mention.end, 'end');
      elInput.focus();
      elInput.dispatchEvent(new Event('input'));
      return;
    }
    const rel = row.dataset.rel;
    if (preview) return openFileViewer(rel);
    const ref = /[\s"@]/.test(rel) ? JSON.stringify(rel) : rel;
    elInput.setRangeText('@' + ref + ' ',mention.start,mention.end,'end');
    elInput.focus();
    elInput.dispatchEvent(new Event('input'));
  }
  filePicker.onclick = ev => {
    const row = ev.target.closest('.file-option');
    if (row) pickFile(row,!!ev.target.closest('.file-peek'));
  };
  document.addEventListener('pointerdown', ev => {
    if (ev.target !== elInput && !filePicker.contains(ev.target)) filePicker.hidden = true;
  });
  // Share reference parsing between caret hit testing and sent messages.
  function* draftFiles(text) {
    for (const match of text.matchAll(/(?:^|\s)(@("(?:\\.|[^"\\])*"|[^\s@"]+))/g)) {
      let path = match[2];
      if (path.startsWith('"')) {
        try { path = JSON.parse(path); } catch { continue; }
      } else if (!looksLikeInlineFilePath(path) && !fileIndexes.get(indexKey())?.entries.has(path)) continue;
      const end = match.index + match[0].length;
      yield {start:end-match[1].length,end,path};
    }
  }
  function resolveSessionMention(raw) {
    const target = String(raw || '').trim();
    if (!target) return null;
    const curId = state.task?.id || '';
    const list = state.sessions || [];
    const byId = list.find(s => s && s.task_id && s.task_id !== curId && s.task_id === target && !s.archived);
    if (byId) return byId;
    const low = target.toLowerCase();
    const matches = list.filter(s => s && s.task_id && s.task_id !== curId && !s.archived && String(s.name || '').trim().toLowerCase() === low);
    if (!matches.length) return null;
    if (matches.length === 1) return matches[0];
    const curCwd = state.task?.cwd || '';
    return (curCwd && matches.find(s => s.cwd === curCwd)) || matches[0];
  }
  function* draftSessionRefs(text) {
    const src = String(text || '');
    if (isWorkMode() || !src.includes('#')) return;
    let inFence = false;
    let fenceChar = '';
    let offset = 0;
    const lines = src.split('\n');
    for (let li = 0; li < lines.length; li++) {
      const line = lines[li];
      const lineStart = offset;
      offset += line.length + 1;
      const trimmed = line.trim();
      if (trimmed.startsWith('```') || trimmed.startsWith('~~~')) {
        const ch = trimmed[0];
        if (!inFence) { inFence = true; fenceChar = ch; continue; }
        if (ch === fenceChar) { inFence = false; fenceChar = ''; continue; }
      }
      if (inFence) continue;
      for (const match of line.matchAll(/(?:^|\s)(#("(?:\\.|[^"\\])*"|[^\s#"]+))/g)) {
        let raw = match[2];
        let endTrim = 0;
        if (raw.startsWith('"')) {
          try { raw = JSON.parse(raw); } catch { continue; }
        } else {
          const cleaned = raw.replace(/[,.:;?!)\]}`'"]+$/, '');
          endTrim = raw.length - cleaned.length;
          raw = cleaned;
        }
        const sess = resolveSessionMention(raw);
        if (!sess) continue;
        const fullEnd = lineStart + match.index + match[0].length;
        const start = fullEnd - match[1].length;
        yield { start, end: fullEnd - endTrim, taskId: sess.task_id, name: sess.name || raw };
      }
    }
  }
  elInput.addEventListener('click', () => {
    if (elInput.selectionStart !== elInput.selectionEnd) return;
    const caret = elInput.selectionStart;
    for (const ref of draftFiles(elInput.value)) {
      if (caret >= ref.start && caret <= ref.end) return openFileViewer(ref.path);
    }
    updateFilePicker();
  });
  function filePickerKey(ev) {
    if (filePicker.hidden || ev.isComposing) return false;
    const rows = filePicker.querySelectorAll('.file-option');
    if (ev.key === 'Escape') filePicker.hidden = true;
    else if (!rows.length) return false;
    else if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
      rows[mention.cursor].classList.remove('active');
      mention.cursor = (mention.cursor + (ev.key === 'ArrowDown' ? 1 : -1) + rows.length) % rows.length;
      rows[mention.cursor].classList.add('active');
      rows[mention.cursor].scrollIntoView({block:'nearest'});
    } else if (ev.key === 'Tab' || (ev.key === 'Enter' && !ev.shiftKey && !ev.metaKey && !ev.ctrlKey)) {
      pickFile(rows[mention.cursor],false);
    } else return false;
    ev.preventDefault();
    return true;
  }

  function setReaderFull(full) {
    elFileSheet.classList.toggle('fullscreen',full);
    const btn = $('btnFileFull');
    btn.title = full ? 'Exit full screen' : 'Full screen';
    btn.setAttribute('aria-label',btn.title);
    btn.textContent = full ? '⤡' : '⤢';
    applyDesktopPreviewScale();
  }
  $('btnFileFull').onclick = () => setReaderFull(!elFileSheet.classList.contains('fullscreen'));
  $('btnFileScripts').onclick = () => {
    state.fileScripts = !state.fileScripts;
    renderFileViewer();
  };

  function openFileViewer(fpath, opts) {
    const target = String(fpath || '').trim();
    if (!target) return;
    if (!state.connected || !state.hostOnline) {
      showToast('Host offline — cannot load file');
      return;
    }
    const pushHist = opts && opts.pushHistory;
    if (pushHist && state.fileView && state.fileView.path) {
      state.fileHistory.push({
        path: state.fileView.path + (state.fileView.focus_start ? '#L' + state.fileView.focus_start + '-L' + (state.fileView.focus_end || state.fileView.focus_start) : ''),
        scrollTop: $('fileViewerBody').scrollTop,
        mdPreview: state.fileMdPreview,
        desktopViewport: state.fileDesktopViewport,
      });
    } else if (!opts || !opts.keepHistory) {
      state.fileHistory = [];
    }
    const reqId = nextReqId();
    state.fileReqId = reqId;
    state.fileView = null;
    $('btnDownload').hidden = true;
    revokePreviewURL();
    state.fileCopyPath = target;
    state.fileScripts = false;
    $('btnFileScripts').hidden = true;
    filePicker.hidden = true;
    fileFilter.value = '';
    state.filePendingRestore = (opts && opts.restore) ? opts.restore : null;
    state.fileMdPreview = false;
    state.fileDesktopViewport = false;

    const cleanTarget = target.replace(/(?:#L?\d+(?:-L?\d+)?|:\d+(?:-\d+|:\d+)?)$/i, '');
    const guessName = cleanTarget.split('/').pop() || cleanTarget;
    $('fileSheetName').textContent = guessName;
    elFileSheet.classList.remove('download-only');
    $('fileSheetPath').textContent = target;
    $('fileSheetRange').style.display = 'none';
    $('fileSheetMeta').style.display = 'none';
    $('btnFileViewport').style.display = 'none';
    $('btnFileMdMode').style.display = 'none';
    $('btnFileWrap').style.display = 'none';
    $('btnFileBack').style.display = state.fileHistory.length > 0 ? '' : 'none';
    elFileSheet.classList.remove('fv-html-mode');
    $('fileViewerBody').style.overflow = '';
    $('fileViewerBody').innerHTML = `<div class="fv-status">Loading ${esc(guessName)}…</div>`;

    if (!elFileSheet.classList.contains('open')) {
      closeOverlays();
      state.fileReqId = reqId;
      elFileSheet.classList.add('open');
      if (isWorkMode()) showWorkPane('files');
      else elBackdrop.classList.add('open');
    }
    if (isWorkMode() && isWorkFilesRoot(target)) elFileSheet.classList.add('pane-list');

    $('btnFileTree').hidden = $('btnFileFull').hidden = false;
    if (isWorkMode()) {
      if (!pushHist && !opts?.keepHistory) setReaderFull(false);
      toggleFileTree(false);
      $('btnFileTree').hidden = true;
      renderWorkFileHead(isWorkFilesRoot(target));
    } else if (!pushHist && !opts?.keepHistory) {
      setReaderFull(false);
      toggleFileTree(wideReader.matches);
    } else if (!wideReader.matches) toggleFileTree(false);
    renderFileTree(fileIndex());
    const reqCwd = (opts && opts.baseDir) || (state.task && state.task.cwd) || '';
    sendWS({
      type: 'read_file',
      req_id: reqId,
      task_id: state.selectedTaskId || '',
      cwd: reqCwd,
      path: target,
    });
  }

  function handleFileContent(msg) {
    if (!msg || !state.fileReqId || (msg.req_id && msg.req_id !== state.fileReqId)) return;
    if (isWorkMode()) elFileSheet.classList.toggle('pane-list', !!(msg.ok && msg.file && isWorkFileList(msg.file)));
    if (!msg.ok || !msg.file) {
      const errTxt = (msg && msg.error) || 'Unable to load file';
      $('fileViewerBody').innerHTML = `<div class="fv-status err">${esc(errTxt)}</div>`;
      return;
    }
    state.fileView = msg.file;
    const f = msg.file;
    const pkind = filePreviewKind(f.name);
    if (state.filePendingRestore && typeof state.filePendingRestore.mdPreview === 'boolean') {
      state.fileMdPreview = !!pkind && state.filePendingRestore.mdPreview;
    } else {
      state.fileMdPreview = !!pkind && !f.focus_start;
    }
    if (state.filePendingRestore && typeof state.filePendingRestore.desktopViewport === 'boolean') {
      state.fileDesktopViewport = pkind === 'html' && state.filePendingRestore.desktopViewport;
    } else {
      state.fileDesktopViewport = false;
    }
    if (f.download_only) setReaderFull(false);
    renderFileViewer();
    const index = fileIndexes.get(indexKey());
    if (index) revealFile(index);
    if (state.filePendingRestore && typeof state.filePendingRestore.scrollTop === 'number') {
      const savedTop = state.filePendingRestore.scrollTop;
      requestAnimationFrame(() => { $('fileViewerBody').scrollTop = savedTop; });
    }
    state.filePendingRestore = null;
  }

  const sourceLanguages = {
    py:'py', pyw:'py', pyi:'py', go:'go', js:'js', jsx:'js', ts:'js', tsx:'js', mjs:'js', cjs:'js', mts:'js', cts:'js',
    json:'json', jsonc:'json', html:'html', htm:'html', svg:'html', css:'css', sh:'sh', bash:'sh', zsh:'sh', bashrc:'sh', zshrc:'sh',
  };
  const keywords = {
    py:'and as assert async await break case class continue def del elif else except False finally for from global if import in is lambda match None nonlocal not or pass raise return True try while with yield',
    go:'break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false',
    js:'abstract as async await break case catch class const continue debugger declare default delete do else enum export extends false finally for from function get if implements import in instanceof interface keyof let new null of private protected public readonly return set static super switch this throw true try type typeof undefined var void while with yield',
    json:'true false null',
    sh:'if then else elif fi case esac for select while until do done in function return exit export local readonly declare source set echo printf cd test break continue true false',
  };
  for (const lang in keywords) keywords[lang] = new Set(keywords[lang].split(' '));

  // Consume complete tokens before creating line markup. A quoted string or
  // block comment can span many rows, but a span never crosses a row boundary.
  function highlightFile(name, text) {
    let lang = sourceLanguages[name.split('.').pop().toLowerCase()];
    if (!lang && /^#!.*\b(?:bash|sh|zsh)\b/.test(text)) lang = 'sh';
    if (!lang || typeof lang !== 'string') return esc(text).split('\n');
    const rows = [''];
    let pos = 0, tag = '', embedded = '';
    function emit(end, kind) {
      const parts = text.slice(pos,end).split('\n');
      for (let i=0; i<parts.length; i++) {
        if (i) rows.push('');
        const value = esc(parts[i]);
        rows[rows.length-1] += kind && value ? `<span class="tok-${kind}">${value}</span>` : value;
      }
      pos = end;
    }
    function match(re) {
      re.lastIndex = pos;
      return re.exec(text)?.[0];
    }
    function block(endMarker) {
      const end = text.indexOf(endMarker,pos+2);
      emit(end < 0 ? text.length : end+endMarker.length,'com');
    }
    function quoted(delimiter, prefix) {
      let i = pos + prefix + delimiter.length;
      while (i < text.length) {
        if (text.startsWith(delimiter,i)) { i += delimiter.length; break; }
        if (text[i] === '\n' && delimiter.length === 1 && delimiter !== '`' && lang !== 'sh' && lang !== 'html') break;
        if (text[i] === '\\' && lang !== 'html' && !(lang === 'go' && delimiter === '`') && !(lang === 'sh' && delimiter === "'")) i++;
        i++;
      }
      emit(i,delimiter.length === 3 ? 'doc' : 'str');
    }
    while (pos < text.length) {
      const c = text[pos];
      if (embedded && c === '<' && text.slice(pos,pos+embedded.length+2).toLowerCase() === '</' + embedded) {
        lang = 'html';
        embedded = '';
      }
      if (lang === 'html') {
        if (text.startsWith('<!--',pos)) { block('-->'); continue; }
        const start = match(/<\/?!?[\w:-]+/y);
        if (start) { tag = start.slice(1).toLowerCase(); emit(pos+start.length,'kw'); continue; }
        if (!tag) {
          const next = text.indexOf('<',pos+1);
          emit(next < 0 ? text.length : next);
        } else if (c === '>') {
          if (tag === 'style' || tag === 'script') {
            embedded = tag;
            lang = tag === 'style' ? 'css' : 'js';
          }
          tag = '';
          emit(pos+1,'kw');
        } else if (c === '"' || c === "'") quoted(c,0);
        else {
          const attr = match(/[\w:-]+/y);
          emit(pos+(attr?.length || 1),attr && 'type');
        }
        continue;
      }

      const hash = lang === 'py' || lang === 'sh';
      if (!hash && text.startsWith('/*',pos)) { block('*/'); continue; }
      if (hash ? c === '#' && (lang !== 'sh' || !pos || /\s/.test(text[pos-1])) : lang !== 'css' && text.startsWith('//',pos)) {
        const end = text.indexOf('\n',pos);
        emit(end < 0 ? text.length : end,'com');
        continue;
      }
      if (lang === 'py') {
        const str = match(/(?:[rubf]{1,2})?(?:"{3}|'{3}|"|')/iy);
        if (str) {
          const delim = str.match(/["']+$/)[0];
          quoted(delim,str.length-delim.length);
          continue;
        }
      }
      if (c === '"' || c === "'" || c === '`') { quoted(c,0); continue; }
      const dec = (lang === 'py' || lang === 'js' || lang === 'css') && match(/@[\w.-]+/y);
      if (dec) { emit(pos+dec.length,'dec'); continue; }
      const variable = lang === 'sh' && match(/\$(?:\{[^}\n]*\}|[\w?#@]+)/y);
      if (variable) { emit(pos+variable.length,'type'); continue; }
      const num = lang === 'css' && match(/#[a-f\d]{3,8}\b/iy) || match(/(?:0x[\da-f_]+|0b[01_]+|0o[0-7_]+|(?:\d[\d_]*\.?[\d_]*|\.\d+)(?:e[+-]?\d+)?)/iy);
      if (num) { emit(pos+num.length,'num'); continue; }
      const word = match(lang === 'css' ? /[-\w]+/y : /[a-zA-Z_$][\w$]*/y);
      if (word) {
        const end = pos+word.length;
        let kind;
        if (keywords[lang]?.has(word)) kind = 'kw';
        else if (text[end] === '(') kind = 'fn';
        else if (lang === 'css') kind = text[end] === ':' ? 'kw' : 'type';
        else if (/^(?:[A-Z]|(?:int\d*|uint\d*|float\d*|str|string|bool|boolean|byte|rune|error|number|any|dict|list|tuple)$)/.test(word)) kind = 'type';
        emit(end,kind);
      } else emit(pos+(match(/\s+/y)?.length || 1));
    }
    return rows;
  }

  let previewURL = '';
  function revokePreviewURL() {
    if (previewURL) URL.revokeObjectURL(previewURL);
    previewURL = '';
  }

  function renderFileViewer() {
    revokePreviewURL();
    const f = state.fileView;
    if (!f) return;
    const rangeStr = f.focus_start
      ? (f.focus_end && f.focus_end !== f.focus_start ? `L${f.focus_start}-${f.focus_end}` : `L${f.focus_start}`)
      : '';
    const relDisplay = (f.rel_path || f.path || '') + (f.focus_start ? `:${f.focus_start}${f.focus_end && f.focus_end !== f.focus_start ? '-' + f.focus_end : ''}` : '');
    state.fileCopyPath = relDisplay;

    $('fileSheetName').textContent = f.name || 'File';
    $('fileSheetPath').textContent = f.rel_path || f.path || '';
    const rangeEl = $('fileSheetRange');
    if (rangeStr) {
      rangeEl.textContent = rangeStr;
      rangeEl.style.display = '';
    } else {
      rangeEl.style.display = 'none';
    }
    $('btnFileBack').style.display = state.fileHistory.length > 0 ? '' : 'none';
    if (isWorkMode()) renderWorkFileHead(isWorkFileList(f));

    const bodyEl = $('fileViewerBody');
    const metaEl = $('fileSheetMeta');
    const vpBtn = $('btnFileViewport');
    const mdBtn = $('btnFileMdMode');
    const wrapBtn = $('btnFileWrap');
    elFileSheet.classList.remove('fv-html-mode');
    bodyEl.style.overflow = '';

    const download = $('btnDownload');
    download.hidden = f.is_dir || !state.fileLimit || f.path.startsWith('dxh-artifact://');
    // Raw, Preview and Wrap redraw the viewer. Keep an active download's progress.
    if (downloadId !== state.fileReqId) {
      download.disabled = f.size > state.fileLimit;
      download.textContent = download.disabled ? 'Over ' + fmtBytes(state.fileLimit) : 'Download';
    }
    if (f.download_only) {
      metaEl.style.display = 'none';
      elFileSheet.classList.add('download-only');
      $('fileSheetPath').textContent = formatFileSize(f.size || 0) + (relDisplay !== f.name ? ' · ' + relDisplay : '');
      bodyEl.replaceChildren();
      if (isWorkMode()) bodyEl.innerHTML = `<div class="fv-status"><strong>${esc(workFileName(f.name))}</strong><br>${esc(formatFileSize(f.size || 0))}<br><br>This kind of file can’t be shown here. Download it to open it.</div>`;
      return;
    }
    if (f.is_dir) {
      vpBtn.style.display = 'none';
      mdBtn.style.display = 'none';
      wrapBtn.style.display = 'none';
      const entries = Array.isArray(f.entries) ? f.entries : [];
      metaEl.style.display = f.truncated ? 'block' : 'none';
      if (f.truncated) metaEl.textContent = `Showing first ${entries.length} entries`;
      if (entries.length === 0) {
        bodyEl.innerHTML = '<div class="fv-status">Empty directory</div>';
        return;
      }
      bodyEl.innerHTML = `<div class="fv-dir">${entries.map(e =>
        `<button type="button" class="fv-dir-item" data-entry-path="${esc(e.path)}"><span>${e.is_dir ? '📁' : '📄'}</span><span>${esc(e.name)}${e.is_dir ? '/' : ''}</span><span class="fv-dir-sz">${e.is_dir ? '' : esc(formatFileSize(e.size))}</span></button>`
      ).join('')}</div>`;
      bodyEl.querySelectorAll('.fv-dir-item').forEach(btn => {
        btn.onclick = () => openFileViewer(btn.dataset.entryPath || '', { pushHistory: true });
      });
      return;
    }

    if (f.image_data && f.mime_type) {
      vpBtn.style.display = 'none';
      mdBtn.style.display = 'none';
      wrapBtn.style.display = 'none';
      metaEl.style.display = f.size ? 'block' : 'none';
      if (f.size) metaEl.textContent = `${f.mime_type} · ${formatFileSize(f.size)}`;
      if (!/^image\/(png|jpeg|gif|webp)$/i.test(f.mime_type)) {
        bodyEl.innerHTML = '<div class="fv-status err">Unsupported image type</div>';
        return;
      }
      bodyEl.innerHTML = '';
      const wrap = document.createElement('div');
      wrap.className = 'fv-img-wrap';
      const img = document.createElement('img');
      img.className = 'fv-img';
      img.src = `data:${f.mime_type};base64,${f.image_data}`;
      img.alt = f.name || 'image';
      wrap.appendChild(img);
      if ((f.path || '').startsWith('dxh-artifact://')) {
        const zoom = document.createElement('button');
        zoom.type = 'button';
        zoom.textContent = 'Actual size';
        zoom.onclick = () => {
          const full = wrap.classList.toggle('actual-size');
          zoom.textContent = full ? 'Fit image' : 'Actual size';
        };
        bodyEl.appendChild(zoom);
        const save = document.createElement('a');
        save.href = img.src;
        save.download = f.name;
        save.textContent = 'Save image';
        bodyEl.appendChild(save);
      }
      bodyEl.appendChild(wrap);
      return;
    }

    const pkind = filePreviewKind(f.name);
    const isRichPreview = !!pkind && !!state.fileMdPreview;
    const isHtmlOrSvgPreview = (pkind === 'html' || pkind === 'svg') && isRichPreview;
    mdBtn.style.display = pkind ? '' : 'none';
    mdBtn.textContent = state.fileMdPreview ? 'Raw' : 'Preview';
    mdBtn.classList.toggle('active', !!state.fileMdPreview);
    vpBtn.style.display = (pkind === 'html' && isRichPreview) ? '' : 'none';
    vpBtn.textContent = state.fileDesktopViewport ? '1280px' : 'Fit';
    vpBtn.classList.toggle('active', !!state.fileDesktopViewport);
    wrapBtn.style.display = isRichPreview ? 'none' : '';
    wrapBtn.classList.toggle('active', !!state.fileWrap);

    const scripts = $('btnFileScripts');
    scripts.hidden = pkind !== 'html' || !isRichPreview;
    scripts.classList.toggle('active',state.fileScripts);
    scripts.setAttribute('aria-pressed',state.fileScripts);

    const startLine = f.start_line || 1;
    const lines = isRichPreview ? (f.content || '').split('\n') : highlightFile(f.name || '',f.content || '');
    const endLine = startLine + lines.length - 1;
    const metaParts = [];
    if (f.truncated && f.total_lines) {
      metaParts.push(`Showing lines ${startLine}–${endLine} of ${f.total_lines}`);
    } else if (f.total_lines) {
      metaParts.push(`${f.total_lines} lines`);
    }
    if (f.size) metaParts.push(formatFileSize(f.size));
    if (isHtmlOrSvgPreview) {
      metaParts.push(f.truncated ? 'sandboxed preview · truncated' : 'sandboxed preview');
    }
    metaEl.style.display = metaParts.length > 0 ? 'block' : 'none';
    metaEl.textContent = metaParts.join(' · ');

    if (pkind === 'md' && state.fileMdPreview) {
      bodyEl.innerHTML = `<div class="prose fv-md">${renderMarkdown(f.content || '')}</div>`;
      bindCodeCopyButtons(bodyEl);
      bodyEl.scrollTop = 0;
      return;
    }

    if (isHtmlOrSvgPreview) {
      elFileSheet.classList.add('fv-html-mode');
      bodyEl.style.overflow = 'hidden';
      bodyEl.innerHTML = '';
      const wrap = document.createElement('div');
      wrap.className = 'fv-html-wrap' + (pkind === 'html' && state.fileDesktopViewport ? ' desktop' : '');
      const frame = document.createElement('iframe');
      frame.className = 'fv-html-frame';
      frame.setAttribute('sandbox', '');
      frame.setAttribute('referrerpolicy', 'no-referrer');
      frame.title = pkind === 'svg' ? 'SVG preview' : 'HTML preview';
      if (pkind === 'svg') {
        frame.srcdoc = '<!doctype html><html><head><meta charset="utf-8"><style>'
          + 'html,body{margin:0;width:100%;height:100%;display:flex;align-items:center;justify-content:center;background:#fff;overflow:auto;padding:12px;box-sizing:border-box}'
          + 'svg{max-width:100%;max-height:100%;height:auto}'
          + '</style></head><body>' + String(f.content || '') + '</body></html>';
      } else if (state.fileScripts) {
        frame.setAttribute('sandbox', 'allow-scripts');
        const policy = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:;";
        const blob = new Blob(['<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="' + policy + '">', f.content || ''], {type:'text/html'});
        if (gatewayMode || document.documentElement.hasAttribute('data-app-base')) {
          // Blob navigations inherit the initiating document's CSP. The opaque
          // launcher owns the URL so the app keeps its hash-only script policy.
          frame.src = appBase + 'icons/preview.html';
          frame.addEventListener('load', () => {
            if (frame.isConnected) frame.contentWindow.postMessage(blob, '*');
          }, {once:true});
        } else {
          // The standalone ZIP has no launcher or server-injected policy.
          previewURL = URL.createObjectURL(blob);
          frame.src = previewURL;
        }
      } else {
        frame.srcdoc = String(f.content || '');
      }
      if (pkind === 'html' && state.fileDesktopViewport) {
        const box = document.createElement('div');
        box.className = 'fv-html-stage-box';
        const stage = document.createElement('div');
        stage.className = 'fv-html-stage';
        stage.appendChild(frame);
        box.appendChild(stage);
        wrap.appendChild(box);
        bodyEl.appendChild(wrap);
        requestAnimationFrame(applyDesktopPreviewScale);
      } else {
        wrap.appendChild(frame);
        bodyEl.appendChild(wrap);
      }
      return;
    }

    const fStart = f.focus_start || 0;
    const fEnd = f.focus_end || fStart;
    const rows = lines.map((line, i) => {
      const ln = startLine + i;
      const isFocus = fStart > 0 && ln >= fStart && ln <= fEnd;
      return `<div class="fv-line${isFocus ? ' focus' : ''}" data-ln="${ln}"><span class="fv-ln">${ln}</span><span class="fv-code">${line || ' '}</span></div>`;
    }).join('');
    bodyEl.innerHTML = `<div class="fv-code-wrap${state.fileWrap ? ' wrap' : ''}">${rows}</div>`;
    if (fStart > 0) {
      const targetRow = bodyEl.querySelector(`.fv-line[data-ln="${fStart}"]`);
      if (targetRow) {
        requestAnimationFrame(() => {
          const top = Math.max(0, targetRow.offsetTop - Math.floor(bodyEl.clientHeight * 0.3));
          bodyEl.scrollTop = top;
        });
      } else {
        bodyEl.scrollTop = 0;
      }
    } else {
      bodyEl.scrollTop = 0;
    }
  }

