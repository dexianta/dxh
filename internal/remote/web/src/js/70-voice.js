  // A clip belongs to exactly one socket and draft. Keep it in memory until
  // the user explicitly taps Transcribe, including at the one-minute limit.
  const voiceLimit = 1024 * 1024;
  function canSendSecureAction() {
    return state.connected && state.hostOnline && state.ws?.readyState === WebSocket.OPEN &&
      (state.connRoute === 'direct' ? state.ws.url.startsWith('wss:') :
        state.connRoute === 'relay' && state.e2eEnabled && hasWebCrypto());
  }

  function canSendVoice() { return canSendSecureAction(); }

  function drawVoiceWave(v) {
    const canvas = $('voiceWave');
    if (!canvas || canvas.hidden) return;
    const rect = canvas.getBoundingClientRect();
    if (rect.width < 8 || rect.height < 4) return;
    const dpr = Math.min(window.devicePixelRatio || 1, 3);
    const w = Math.round(rect.width * dpr);
    const h = Math.round(rect.height * dpr);
    if (canvas.width !== w || canvas.height !== h) {
      canvas.width = w;
      canvas.height = h;
    }
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.clearRect(0, 0, w, h);
    const cs = getComputedStyle(document.documentElement);
    const accent = cs.getPropertyValue('--accent').trim() || '#e89b6d';
    const dim = cs.getPropertyValue('--dim').trim() || '#726153';
    const hotColor = cs.getPropertyValue('--red').trim() || '#e05d6f';
    const barW = Math.max(2, Math.round(3 * dpr));
    const gap = Math.max(2, Math.round(2.5 * dpr));
    const step = barW + gap;
    const maxBars = Math.max(1, Math.floor((w + gap) / step));
    const samples = v.waveSamples || [];
    const startIdx = Math.max(0, samples.length - maxBars);
    const minH = Math.max(2.5 * dpr, barW);
    const maxH = h - 2 * dpr;
    const cy = h / 2;
    const r = barW / 2;
    // Right-align live bars like WhatsApp so new speech scrolls smoothly in from the right.
    const count = samples.length - startIdx;
    const x0 = w - count * step + gap;
    for (let i = 0; i < count; i++) {
      const s = samples[startIdx + i];
      const bh = Math.max(minH, minH + s.level * (maxH - minH));
      const x = x0 + i * step;
      const y = cy - bh / 2;
      ctx.fillStyle = s.hot ? hotColor : (s.level < 0.08 ? dim : accent);
      ctx.beginPath();
      if (ctx.roundRect) {
        ctx.roundRect(x, y, barW, bh, r);
      } else {
        ctx.rect(x, y, barW, bh);
      }
      ctx.fill();
    }
  }

  function startVoiceMeter(v) {
    const AudioCtx = window.AudioContext || window.webkitAudioContext;
    if (!AudioCtx || !v.stream) return;
    try {
      const audioCtx = new AudioCtx();
      if (audioCtx.state === 'suspended') audioCtx.resume().catch(() => {});
      const src = audioCtx.createMediaStreamSource(v.stream);
      const analyser = audioCtx.createAnalyser();
      analyser.fftSize = 256;
      analyser.smoothingTimeConstant = 0.35;
      src.connect(analyser);
      v.audioCtx = audioCtx;
      v.audioSrc = src;
      v.analyser = analyser;
      v.waveSamples = [];
      const buf = new Uint8Array(analyser.fftSize);
      let winRms = 0;
      let winPeak = 0;
      let lastPush = performance.now();
      const tick = now => {
        if (state.voice !== v || !v.analyser) return;
        analyser.getByteTimeDomainData(buf);
        let sumSq = 0;
        let peak = 0;
        for (let i = 0; i < buf.length; i++) {
          const sample = (buf[i] - 128) / 128;
          sumSq += sample * sample;
          const abs = Math.abs(sample);
          if (abs > peak) peak = abs;
        }
        const rms = Math.sqrt(sumSq / buf.length);
        if (rms > winRms) winRms = rms;
        if (peak > winPeak) winPeak = peak;
        if (now - lastPush >= 65) {
          lastPush = now;
          const level = Math.min(1, Math.pow(Math.min(1, winRms * 4.5), 0.72));
          v.waveSamples.push({ level, hot: winPeak >= 0.92 });
          if (v.waveSamples.length > 140) v.waveSamples.shift();
          winRms = 0;
          winPeak = 0;
          drawVoiceWave(v);
        }
        v.waveRaf = requestAnimationFrame(tick);
      };
      drawVoiceWave(v);
      v.waveRaf = requestAnimationFrame(tick);
    } catch (_) {}
  }

  function stopVoiceMeter(v) {
    if (v.waveRaf) { cancelAnimationFrame(v.waveRaf); v.waveRaf = 0; }
    try { v.audioSrc?.disconnect(); } catch (_) {}
    try { v.analyser?.disconnect(); } catch (_) {}
    v.audioSrc = null;
    v.analyser = null;
    if (v.audioCtx) {
      const ctx = v.audioCtx;
      v.audioCtx = null;
      ctx.close().catch(() => {});
    }
  }

  function showVoice(label, canFinish, mode) {
    const isRec = label === 'Recording';
    const isRetry = mode === 'retry';
    $('voiceStatus').classList.toggle('recording', isRec);
    $('voiceLabel').textContent = isRec ? '' : label;
    $('voiceLabel').hidden = isRec;
    $('voiceSpinner').hidden = canFinish;
    $('voiceSpinner').classList.toggle('spinner', !canFinish);
    $('voiceTime').hidden = !canFinish || isRetry;
    const finBtn = $('btnVoiceFinish');
    finBtn.hidden = !canFinish;
    if (isRetry) {
      finBtn.setAttribute('aria-label', 'Retry transcription');
      finBtn.title = 'Retry transcription';
      finBtn.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36M21 3v6h-6"/></svg><span>Retry</span>';
    } else {
      finBtn.setAttribute('aria-label', 'Stop recording and transcribe');
      finBtn.title = 'Stop recording';
      finBtn.innerHTML = '<svg width="13" height="13" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><rect x="5" y="5" width="14" height="14" rx="2.5"/></svg><span>Stop</span>';
    }
    $('voiceHost').textContent = formatHostName(state.hostName, tunnelId);
    const wave = $('voiceWave');
    if (wave) {
      wave.hidden = !canFinish;
      wave.classList.toggle('paused', canFinish && !isRec);
      if (canFinish && state.voice) drawVoiceWave(state.voice);
    }
  }

  async function acquireVoiceWakeLock(v) {
    if (!navigator.wakeLock || typeof navigator.wakeLock.request !== 'function') return;
    if (!v || v.wakeLock || state.voice !== v) return;
    try {
      const lock = await navigator.wakeLock.request('screen');
      if (state.voice !== v) {
        lock.release().catch(() => {});
        return;
      }
      v.wakeLock = lock;
      lock.addEventListener('release', () => {
        if (v.wakeLock === lock) v.wakeLock = null;
      });
    } catch (_) {}
  }

  function releaseVoiceWakeLock(v) {
    const lock = v && v.wakeLock;
    if (!lock) return;
    v.wakeLock = null;
    lock.release().catch(() => {});
  }

  document.addEventListener('visibilitychange', () => {
    const v = state.voice;
    if (document.visibilityState === 'visible' && v) {
      acquireVoiceWakeLock(v);
    }
  });

  function stopRecording(v) {
    clearInterval(v.timer);
    stopVoiceMeter(v);
    if (v.recorder?.state === 'recording') {
      try { v.recorder.stop(); } catch (_) {}
    }
    v.stream?.getTracks().forEach(track => track.stop());
  }

  function closeVoice(reason) {
    const v = state.voice;
    if (!v) return;
    state.voice = null;
    clearTimeout(v.timeout);
    stopRecording(v);
    releaseVoiceWakeLock(v);
    if (v.sent && state.ws === v.ws && canSendVoice()) {
      sendWS({type: 'cancel_transcription', req_id: v.id});
    }
    elInput.readOnly = false;
    elComposerBox.classList.remove('voicing');
    updateComposerState();
    if (reason) showToast(reason);
  }

  function failVoiceForRetry(v, reason) {
    if (state.voice !== v) return;
    clearTimeout(v.timeout);
    v.sending = false;
    v.sent = false;
    v.retryReady = true;
    v.id = bytesToB64URL(crypto.getRandomValues(new Uint8Array(16)));
    showVoice('Failed', true, 'retry');
    if (reason) showToast(reason + ' — tap Retry or ✕');
  }

  async function transcribeVoice(v) {
    if (state.voice !== v || v.sending) return;
    v.sending = true;
    v.retryReady = false;
    showVoice('Transcribing…', false);
    v.timeout = setTimeout(() => {
      if (state.voice === v && v.audioBytes && v.audioBytes.length) {
        failVoiceForRetry(v, 'Transcription timed out');
      } else {
        closeVoice('Transcription timed out. Try again.');
      }
    }, 160000);
    try {
      let bytes = v.audioBytes;
      if (!bytes || !bytes.length) {
        const blob = new Blob(v.chunks);
        if (!blob.size) return closeVoice('No audio captured. Try again.');
        bytes = new Uint8Array(await blob.arrayBuffer());
        v.audioBytes = bytes;
        v.chunks.length = 0;
      }
      if (state.voice !== v) return;
      if (!canSendVoice() || state.task?.id !== v.task) return failVoiceForRetry(v, 'Connection dropped');
      v.ws = state.ws;
      const msg = {type: 'transcribe', req_id: v.id, kind: v.kind, audio: bytesToB64(bytes)};
      // Check cancellation again after encryption, before sending any bytes.
      const frame = state.connRoute === 'relay' ? await encryptE2EEnvelope(secret, msg) : msg;
      if (state.voice !== v) return;
      if (!canSendVoice() || state.task?.id !== v.task) return failVoiceForRetry(v, 'Connection dropped');
      v.ws = state.ws;
      v.ws.send(JSON.stringify(frame));
      v.sent = true;
    } catch (_) {
      if (state.voice === v) {
        if (v.audioBytes && v.audioBytes.length) failVoiceForRetry(v, 'Couldn’t send recording');
        else closeVoice('Couldn’t send the recording. Try again.');
      }
    }
  }

  function receiveVoice(msg) {
    const v = state.voice;
    if (!v?.sent || msg.req_id !== v.id || state.ws !== v.ws || state.task?.id !== v.task) return;
    v.sent = false;
    clearTimeout(v.timeout);
    const text = (msg.text || '').trim();
    if (!msg.ok) {
      if (v.audioBytes && v.audioBytes.length) {
        failVoiceForRetry(v, msg.error || 'Transcription failed');
        return;
      }
      closeVoice(msg.error || 'Transcription failed. Try again.');
      return;
    }
    closeVoice();
    if (!text) return showToast('No speech detected. Try again.');
    const draft = elInput.value;
    elInput.value = draft + (draft && !/\s$/.test(draft) ? ' ' : '') + text;
    resizeComposerInput();
    elInput.scrollTop = elInput.scrollHeight;
    updateComposerState();
  }

  async function startVoice() {
    if (state.voice || !state.task) return;
    if (!window.isSecureContext) return showToast('Open DXH over HTTPS to use the microphone.');
    if (!canSendVoice()) return showToast('Dictation requires an encrypted connection.');
    if (!state.voiceStatus) return showToast('Update DXH on this host to use dictation.');
    if (state.voiceStatus !== 'ready') {
      return showToast('On this host, install FFmpeg and whisper-cli, then put a Whisper model at ~/.dxh/models/whisper.bin.', 7500);
    }
    const mimeType = window.MediaRecorder?.isTypeSupported && ['audio/webm;codecs=opus', 'audio/mp4', 'audio/ogg;codecs=opus']
      .find(type => MediaRecorder.isTypeSupported(type));
    if (!mimeType || !navigator.mediaDevices?.getUserMedia) return showToast('Audio recording is unavailable in this browser.');
    const v = state.voice = {
      ws: state.ws, task: state.task.id, id: bytesToB64URL(crypto.getRandomValues(new Uint8Array(16))),
      kind: mimeType.split(/[\/;]/)[1], chunks: [], size: 0, audioBytes: null, retryReady: false,
    };
    // Acquire Screen Wake Lock immediately inside the user gesture so the phone stays awake while dictating.
    acquireVoiceWakeLock(v);
    elInput.blur();
    elInput.readOnly = true;
    elComposerBox.classList.add('voicing');
    elSlashMenu.style.display = 'none';
    showVoice('Starting mic…', false);
    try {
      v.stream = await navigator.mediaDevices.getUserMedia({audio: {channelCount: 1}});
      if (state.voice !== v) return stopRecording(v);
      const recorder = v.recorder = new MediaRecorder(v.stream, {mimeType, audioBitsPerSecond: 40000});
      const handleInterrupt = () => {
        if (state.voice !== v || v.finish || v.sending) return;
        if (v.size > 0) {
          // Preserve captured audio so a screen lock or OS mic interrupt never loses what was already spoken.
          v.atLimit = true;
          stopRecording(v);
          showVoice('Recorded', true);
          showToast('Mic interrupted — tap Stop to transcribe captured audio');
          return;
        }
        closeVoice('Recording interrupted. Try again.');
      };
      recorder.onerror = handleInterrupt;
      v.stream.getAudioTracks()[0].onended = handleInterrupt;
      recorder.ondataavailable = ev => {
        if (state.voice !== v || !ev.data || !ev.data.size) return;
        if (v.size + ev.data.size > voiceLimit) {
          if (v.size > 0) {
            v.atLimit = true;
            stopRecording(v);
            showVoice('Recorded', true);
            showToast('Size limit reached — tap Stop to transcribe');
            return;
          }
          return closeVoice('Recording too large. Try a shorter clip.');
        }
        v.size += ev.data.size;
        v.chunks.push(ev.data);
      };
      recorder.onstop = () => {
        if (state.voice !== v) return;
        v.stopped = true;
        if (v.finish) transcribeVoice(v);
        else if (!v.atLimit) handleInterrupt();
      };
      // Flush chunks every 1s so audio is continuously captured even if the OS interrupts the mic.
      recorder.start(1000);
      showVoice('Recording', true);
      startVoiceMeter(v);
      $('voiceTime').textContent = '0:00';
      const start = performance.now();
      v.timer = setInterval(() => {
        const seconds = Math.floor((performance.now() - start) / 1000);
        if (seconds < 120) {
          $('voiceTime').textContent = Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0');
        } else {
          v.atLimit = true;
          stopRecording(v);
          showVoice('Recorded', true);
          $('voiceTime').textContent = '2:00';
        }
      }, 250);
    } catch (e) {
      if (state.voice === v) closeVoice(e.name === 'NotAllowedError' ?
        'Allow microphone access for this site, then try again.' : 'Couldn’t open the microphone. Try again.');
    }
  }

  $('btnVoice').onclick = startVoice;
  $('btnVoiceCancel').onclick = () => closeVoice();
  $('btnVoiceFinish').onclick = () => {
    const v = state.voice;
    if (!v) return;
    if (v.retryReady) {
      transcribeVoice(v);
      return;
    }
    if (!v.recorder || v.finish) return;
    v.finish = true;
    if (v.stopped) transcribeVoice(v);
    else stopRecording(v);
  };

  function updateComposerState() {
    const trimmed = elInput.value.trim();
    const hasText = trimmed.length > 0;
    const hasAttachments = state.pendingAttachments.length > 0;
    const isLocalCmd = !hasAttachments && /^\/(help|sessions|controls|theme|host|scan|reload|new|sticky|unread|note|park|refresh|find)\b/i.test(trimmed);
    const onlineTask = state.connected && state.hostOnline && !!state.task;
    const canWrite = !!state.task && !!tunnelId && !state.revoked; // offline too: it goes out on reconnect
    $('btnDismissQuestion').style.display = onlineTask && state.task.needs_reply ? '' : 'none';
    elSend.disabled = state.uploading || !((canWrite && (hasText || hasAttachments)) || isLocalCmd);
    elSaveComposerNote.disabled = !(onlineTask && hasText);
    elSaveComposerNote.classList.toggle('ready', onlineTask && hasText);
    const btnImg = $('btnAttachImage');
    if (btnImg) btnImg.classList.toggle('active', hasAttachments);
    const isRunning = state.task && state.task.state === 'running';
    const curSummary = state.task ? state.sessions.find(s => s.task_id && s.task_id === state.task.id) : null;
    const isYourTurn = !!(state.task && !isRunning && (state.task.state === 'needs_input' || state.task.needs_reply || (curSummary && curSummary.needs_input)));
    elStop.style.display = isRunning ? 'inline-flex' : 'none';
    elStop.disabled = !!state.stopping;
    $('btnVoice').hidden = !onlineTask;
    $('btnVoice').disabled = !!state.pendingSelectTaskId;
    elInput.placeholder = isRunning
      ? 'Queue follow-up or /command…'
      : (isYourTurn ? `Needs you — reply to ${senderDisplayName(state.task.harness)}…`
        : (state.task ? `Message ${senderDisplayName(state.task.harness)} or /command…` : 'Type /help or select a session…'));
    updateSlashUI();
    syncModelPicker();
  }

