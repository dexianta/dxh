  // /supervise: another agent checks this session's work after each turn and sends it back
  // until it is done. Turning it on is a form above the message box; while it is on, a line
  // in the same place says so. The supervisor may change files too.
  const SUPERVISE_EYE = '<svg class="sup-eye" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/></svg>';
  const SUPERVISION_OFF = /^supervision by \w+ turned off/;

  // What a supervisor wrote: its messages carry who and which round in their first line.
  function supervisorMessage(text) {
    const m = /^\[Message from (agy|codex|claude) supervisor · ([^\]]+)\]:\s*([\s\S]*)$/.exec(stripAgentMessageMeta(text).trim());
    return m && { harness: m[1], status: m[2], body: m[3].trim() };
  }

  function supervisorMessageHTML(m, at, dk) {
    const fold = dk ? renderFoldableBodyHTML(m.body, dk, 8, 480, 'note') : { attrs: '', cls: '', html: `<div class="prose">${renderMarkdown(m.body, true)}</div>` };
    return `<div class="sup ${m.harness}${fold.cls}"${fold.attrs}><div class="msg-head"><span class="sup-who">${SUPERVISE_EYE} ${m.harness}</span>` +
      `<span>supervisor · ${esc(m.status)}</span><span data-rel-ts="${esc(at)}">${esc(relTime(at))}</span></div>` +
      `${fold.html}</div>`;
  }

  let superviseForm = null; // {taskId, instruction, harness, model, effort} while the form is open

  function sendSupervise(req, action) {
    if (state.task) sendWS({ type: 'supervise', req_id: nextReqId(), task_id: state.task.id, action, supervise: req });
  }

  // "/supervise [instruction]", "/supervise off" and "/supervise on". Then pick who.
  function superviseCommand(arg) {
    const t = state.task;
    const word = arg.toLowerCase();
    if (word === 'off' || word === 'stop') {
      if (t.supervision) sendSupervise(undefined, 'off');
      else showToast("This session isn't supervised");
      return;
    }
    if (word === 'on') { sendSupervise({ again: true }); return; }
    if (t.supervises) { showToast('This session is a supervisor itself'); return; }
    const agents = state.supervisors;
    if (!agents.length) { showToast('No agent on this computer can supervise. It may need a newer dxh.'); return; }
    const on = t.supervision;
    superviseForm = {
      taskId: t.id,
      instruction: arg || on?.instruction || '',
      harness: on?.harness || agents.find(h => h !== t.harness) || agents[0],
      model: on?.model,
      effort: on?.effort,
    };
    $('superviseForm').innerHTML =
      `<div class="sup-title">${SUPERVISE_EYE} ${on ? 'Change who supervises this session' : 'Supervise this session'}</div>` +
      `<div class="sup-what">${superviseForm.instruction ? '“' + esc(superviseForm.instruction) + '”' : 'It sees that your last request gets done. To say more: /supervise &lt;instruction&gt;'}</div>` +
      `<div class="sup-row"><span id="supAgentLabel">Agent</span><div class="sup-seg" role="group" aria-labelledby="supAgentLabel">${agents.map(h => `<button type="button" class="ag ${esc(h)}" data-sup-agent="${esc(h)}">${esc(h)}</button>`).join('')}</div></div>` +
      '<div class="sup-row"><label for="supModel">Model</label><select id="supModel"></select></div>' +
      `<div class="sup-foot"><button type="submit" class="sup-go">${on ? 'Change' : 'Start'}</button><button type="button" class="sup-link" data-sup-cancel>Cancel</button></div>`;
    superviseModels();
    renderSupervision();
    $('superviseForm').querySelector('.sup-go').focus();
  }

  function superviseModels() {
    sendWS({ type: 'get_models', req_id: nextReqId(), harness: superviseForm.harness });
  }

  function closeSuperviseForm() {
    superviseForm = null;
    renderSupervision();
  }

  function renderSuperviseForm() {
    const el = $('superviseForm');
    if (superviseForm && superviseForm.taskId !== state.task?.id) superviseForm = null;
    const f = superviseForm;
    el.hidden = !f;
    if (!f) return;
    el.querySelectorAll('[data-sup-agent]').forEach(b => b.setAttribute('aria-pressed', String(b.dataset.supAgent === f.harness)));
    const pick = buildModelPickerData(f.harness, f.model, f.effort);
    const html = pick.options.map(o => `<option value="${esc(o.id)}"${o === pick.selectedOpt ? ' selected' : ''}>${esc(o.label)}</option>`).join('');
    const sel = $('supModel');
    if (sel._html !== html) { sel._html = html; sel.innerHTML = html; }
  }

  $('superviseForm').onclick = ev => {
    const b = ev.target.closest('button');
    if (!b) return;
    if (b.dataset.supAgent && b.dataset.supAgent !== superviseForm.harness) {
      Object.assign(superviseForm, { harness: b.dataset.supAgent, model: '', effort: '' });
      superviseModels();
    } else if ('supCancel' in b.dataset) {
      closeSuperviseForm();
      return;
    }
    renderSuperviseForm();
  };
  $('superviseForm').onchange = ev => {
    if (ev.target.id === 'supModel') Object.assign(superviseForm, { model: ev.target.value, effort: '' });
  };
  $('superviseForm').onkeydown = ev => {
    if (ev.key !== 'Escape' || ev.isComposing) return;
    ev.preventDefault();
    ev.stopPropagation();
    closeSuperviseForm();
    elInput.focus();
  };
  $('superviseForm').onsubmit = ev => {
    ev.preventDefault();
    const f = superviseForm;
    if (!f) return;
    if (!(state.connected && state.hostOnline)) { showToast('Not connected — try again in a moment'); return; }
    const opt = buildModelPickerData(f.harness, f.model, f.effort).selectedOpt;
    const { model, effort } = resolveModelEffort(opt, f.effort || opt.default_effort);
    sendSupervise({ harness: f.harness, model, effort, instruction: f.instruction });
    closeSuperviseForm();
  };

  function renderSupervision() {
    renderSuperviseForm();
    const el = $('superviseLine');
    const s = state.task?.supervision;
    const show = !!s && !superviseForm;
    el.hidden = !show;
    if (!show) return;
    const needs = s.phase === 'needs_you';
    el.classList.toggle('needs', needs);
    const doing = s.phase === 'checking' ? 'checking the work' : s.note;
    const html = `<span class="sup-dot ${needs ? 'needs' : esc(s.harness)}${s.phase === 'checking' ? ' busy' : ''}" aria-hidden="true"></span>` +
      `<span class="sup-name"><span class="sup-word">supervised by </span><button type="button" class="${esc(s.harness)}" data-sup-open title="Open the supervisor's session">${esc(s.harness)}</button></span>` +
      (needs
        ? `<span class="sup-needs">· needs you${s.note ? ': ' + esc(s.note) : ''}</span>`
        : `${s.model ? `<span class="sup-wide">· ${esc(s.model)}</span>` : ''}<span class="sup-round">· <span class="sup-word">round </span>${Math.max(s.round || 0, 1)} of ${Number(s.max_rounds) || 0}${doing ? `<span class="sup-wide"> · ${esc(doing)}</span>` : ''}</span>`) +
      '<button type="button" class="sup-link" data-sup-off>turn off</button>';
    if (el._html !== html) { el._html = html; el.innerHTML = html; }
  }

  $('superviseLine').onclick = ev => {
    if (ev.target.closest('[data-sup-off]')) { sendSupervise(undefined, 'off'); return; }
    if (!ev.target.closest('[data-sup-open]')) return;
    const id = state.task?.supervision?.supervisor_id;
    const s = id && state.sessions.find(x => x.task_id === id);
    if (s) openSessionEntry(s);
    else showToast('It starts after the next finished turn');
  };
  elTimelineInner.addEventListener('click', ev => {
    if (ev.target.closest('[data-supervise-again]')) sendSupervise({ again: true });
  });
