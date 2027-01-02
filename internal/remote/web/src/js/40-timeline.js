  function relTime(iso) {
    if (!tsMs(iso)) return '';
    const d = new Date(iso);
    const diff = Math.max(0, Math.floor((Date.now() - d.getTime()) / 1000));
    if (diff < 60) return 'just now';
    if (diff < 3600) return Math.floor(diff / 60) + 'm ago';
    if (diff < 86400) return Math.floor(diff / 3600) + 'h ago';
    return Math.floor(diff / 86400) + 'd ago';
  }
  // In the session list a bare "23m" leaves the room to the name.
  const listAge = iso => relTime(iso).replace(/^just | ago$/, '');

  function splitTableRow(raw) {
    let s = String(raw || '').trim();
    if (s.startsWith('|')) s = s.slice(1);
    if (s.endsWith('|') && !s.endsWith('\\|')) s = s.slice(0, -1);
    const cells = [];
    let cur = '';
    let inCode = false;
    for (let i = 0; i < s.length; i++) {
      const ch = s[i];
      if (ch === '\\' && i + 1 < s.length && s[i + 1] === '|') {
        cur += '|';
        i++;
        continue;
      }
      if (ch === '`') {
        inCode = !inCode;
        cur += ch;
        continue;
      }
      if (ch === '|' && !inCode) {
        cells.push(cur.trim());
        cur = '';
        continue;
      }
      cur += ch;
    }
    cells.push(cur.trim());
    return cells;
  }

  function parseTableSeparator(raw) {
    const t = String(raw || '').trim();
    if (!t.includes('-')) return null;
    if (!/^[|\s:-]+$/.test(t)) return null;
    const cells = splitTableRow(t);
    if (cells.length === 0) return null;
    if (cells.length === 1 && !t.startsWith('|')) return null;
    const aligns = [];
    for (const c of cells) {
      if (!/^:?-{2,}:?$/.test(c)) return null;
      const left = c.startsWith(':');
      const right = c.endsWith(':');
      aligns.push(left && right ? 'center' : (right ? 'right' : 'left'));
    }
    return aligns;
  }

  function looksLikeTableRow(raw) {
    const t = String(raw || '').trim();
    return t.includes('|') && !t.startsWith('\u0000BLOCK');
  }

  function renderMarkdown(text, withPreviews = false) {
    if (!text) return '';
    const inline = raw => inlineMD(raw, withPreviews);
    const norm = String(text).replace(/\r\n/g, '\n');
    const blocks = [];
    const fenced = norm.replace(/(```|~~~)([a-zA-Z0-9_+-]*)[ \t]*\n([\s\S]*?)\1/g, (_, _f, lang, code) => {
      const idx = blocks.length;
      const chips = withPreviews ? [...new Set(Array.from(code.matchAll(bareWebURLs), ([url]) => renderBarePreviewChip(url)))].filter(Boolean).join('') : '';
      blocks.push(`<div class="code-wrap"><div class="code-head"><span>${esc(lang || 'code')}</span><button class="code-copy" data-copy="${idx}">Copy</button></div><pre data-code="${idx}">${esc(code.replace(/\n$/, ''))}</pre>${chips ? `<div class="preview-code-actions">${chips}</div>` : ''}</div>`);
      return `\n\u0000BLOCK${idx}\u0000\n`;
    });

    const lines = fenced.split('\n');
    let out = [];
    let listTag = '';
    let listIndent = 0;
    let olNext = 1;
    let inQuote = false;
    const closeList = () => { if (listTag) { out.push(`</${listTag}>`); listTag = ''; listIndent = 0; } };
    const closeQuote = () => { if (inQuote) { out.push('</blockquote>'); inQuote = false; } };
    const closeAll = () => { closeList(); closeQuote(); };

    for (let i = 0; i < lines.length; i++) {
      const raw = lines[i];
      const trimmed = raw.trim();
      const bm = trimmed.match(/^\u0000BLOCK(\d+)\u0000$/);
      if (bm) {
        closeAll();
        out.push(blocks[Number(bm[1])]);
        continue;
      }
      if (!trimmed) { closeAll(); continue; }

      // Horizontal rule (---, ***, ___)
      if (/^(?:---+|\*\*\*+|___+)$/.test(trimmed)) {
        closeAll();
        out.push('<hr>');
        continue;
      }

      // GFM pipe table (header row + separator row + 0+ body rows)
      if (i + 1 < lines.length && looksLikeTableRow(trimmed)) {
        const aligns = parseTableSeparator(lines[i + 1]);
        if (aligns) {
          closeAll();
          const headers = splitTableRow(trimmed);
          const colCount = Math.max(headers.length, aligns.length);
          const ths = [];
          for (let c = 0; c < colCount; c++) {
            const al = aligns[c] || 'left';
            const style = al !== 'left' ? ` style="text-align:${al}"` : '';
            ths.push(`<th${style}>${inline(headers[c] || '')}</th>`);
          }
          const rowsHtml = [];
          let j = i + 2;
          while (j < lines.length && looksLikeTableRow(lines[j])) {
            const cells = splitTableRow(lines[j]);
            const tds = [];
            for (let c = 0; c < colCount; c++) {
              const al = aligns[c] || 'left';
              const style = al !== 'left' ? ` style="text-align:${al}"` : '';
              tds.push(`<td${style}>${inline(cells[c] || '')}</td>`);
            }
            rowsHtml.push(`<tr>${tds.join('')}</tr>`);
            j++;
          }
          out.push(`<div class="md-table-wrap"><table class="md-table"><thead><tr>${ths.join('')}</tr></thead><tbody>${rowsHtml.join('')}</tbody></table></div>`);
          i = j - 1;
          continue;
        }
      }

      // Blockquotes (> ...)
      const qm = raw.match(/^\s*>\s?(.*)$/);
      if (qm) {
        closeList();
        if (!inQuote) { out.push('<blockquote>'); inQuote = true; }
        if (qm[1].trim()) out.push(`<p>${inline(qm[1])}</p>`);
        continue;
      }
      closeQuote();

      // Headings (# .. ######)
      const hm = raw.match(/^(#{1,6})\s+(.*)$/);
      if (hm) {
        closeList();
        const lvl = Math.min(6, hm[1].length);
        out.push(`<h${lvl}>${inline(hm[2])}</h${lvl}>`);
        continue;
      }

      // Unordered list / task checklist (- , * , + , • )
      const ulm = raw.match(/^(\s*)[-*+•]\s+(.*)$/);
      if (ulm) {
        const ind = ulm[1].length;
        const isSub = ind >= 2;
        if (listTag !== 'ul' || (isSub !== (listIndent >= 2))) {
          closeList();
          out.push(isSub ? '<ul class="sub-list">' : '<ul>');
          listTag = 'ul';
          listIndent = ind;
        }
        const body = ulm[2];
        const tm = body.match(/^\[([ xX])\]\s+(.*)$/);
        if (tm) {
          const done = tm[1].toLowerCase() === 'x';
          out.push(`<li class="task-li"><span class="task-box${done ? ' done' : ''}">${done ? '✓' : '□'}</span> ${inline(tm[2])}</li>`);
        } else {
          out.push(`<li>${inline(body)}</li>`);
        }
        continue;
      }

      // Ordered list (1. ...) — preserve explicit numbers across blank lines & nested sub-lists!
      const olm = raw.match(/^(\s*)(\d+)[.)]\s+(.*)$/);
      if (olm) {
        const ind = olm[1].length;
        const num = Number(olm[2]);
        const isSub = ind >= 2;
        if (listTag !== 'ol' || (isSub !== (listIndent >= 2))) {
          closeList();
          const cls = isSub ? ' class="sub-list"' : '';
          const startAttr = num !== 1 ? ` start="${num}"` : '';
          out.push(`<ol${cls}${startAttr}>`);
          listTag = 'ol';
          listIndent = ind;
          olNext = num;
        }
        const valAttr = (num !== olNext && num > 1) ? ` value="${num}"` : '';
        out.push(`<li${valAttr}>${inline(olm[3])}</li>`);
        olNext = (valAttr ? num : olNext) + 1;
        continue;
      }

      closeList();
      // A paragraph that opens in bold is a run-in heading: it isn't marked as a key phrase.
      const para = inline(raw);
      out.push(`<p${para.startsWith('<strong>') ? ' class="lead"' : ''}>${para}</p>`);
    }
    closeAll();
    return out.join('');
  }

  function fileExtGroup(path) {
    const clean = String(path || '').split(/[?#]/)[0];
    const base = clean.split('/').pop() || '';
    const low = base.toLowerCase();
    if (low === 'makefile' || low === 'dockerfile' || low === 'justfile') return 'sh';
    const dot = low.lastIndexOf('.');
    const ext = dot >= 0 ? low.slice(dot + 1) : '';
    switch (ext) {
      case 'go': return 'go';
      case 'ts': case 'tsx': case 'mts': case 'cts': return 'ts';
      case 'js': case 'jsx': case 'mjs': case 'cjs': return 'js';
      case 'html': case 'htm': case 'css': case 'scss': case 'less': case 'vue': case 'svelte': case 'svg': return 'web';
      case 'py': case 'pyi': case 'ipynb': return 'py';
      case 'rs': case 'c': case 'cc': case 'cpp': case 'h': case 'hpp': case 'swift': case 'zig': case 'java': case 'kt': return 'sys';
      case 'json': case 'yaml': case 'yml': case 'toml': case 'ini': case 'env': case 'xml': case 'webmanifest': return 'cfg';
      case 'md': case 'mdx': case 'txt': case 'rst': return 'md';
      case 'sh': case 'bash': case 'zsh': case 'fish': case 'sql': return 'sh';
      default: return 'go';
    }
  }

  function parseFileHref(rawHref) {
    let href = String(rawHref || '').trim();
    if (href.startsWith('dxh-artifact://')) return { path: href, lineRef: '' };
    let isFile = false;
    if (/^file:\/\//i.test(href)) {
      isFile = true;
      href = href.replace(/^file:\/\//i, '');
    } else if (/^(?:\/|~\/|\.\.?\/)/.test(href)) {
      isFile = true;
    } else if (href && !href.startsWith('#') && !/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(href)) {
      isFile = true;
    }
    if (!isFile) return null;

    let lineRef = '';
    const hashIdx = href.indexOf('#');
    if (hashIdx >= 0) {
      const frag = href.slice(hashIdx + 1);
      href = href.slice(0, hashIdx);
      const lm = frag.match(/^L?(\d+)(?:-L?(\d+))?$/i);
      if (lm) {
        lineRef = lm[2] ? `L${lm[1]}-L${lm[2]}` : `L${lm[1]}`;
      }
    }
    if (!lineRef) {
      const cm = href.match(/:(\d+)(?:(?:-(\d+))|(?::\d+))?$/);
      if (cm) {
        lineRef = cm[2] ? `L${cm[1]}-L${cm[2]}` : `L${cm[1]}`;
        href = href.slice(0, cm.index);
      }
    }
    let decoded = href;
    try { decoded = decodeURIComponent(href); } catch (_) {}
    return { path: decoded, lineRef };
  }

  function renderFileChip(rawLabel, rawHref) {
    const info = parseFileHref(rawHref);
    if (!info) return null;
    let label = String(rawLabel || '').trim();
    if (label.startsWith('`') && label.endsWith('`') && label.length > 2) {
      label = label.slice(1, -1).trim();
    }
    if (!label) {
      label = info.path.split('/').pop() || info.path;
    }

    let lineRef = info.lineRef;
    const labelLineM = label.match(/(?:#(L?\d+(?:-L?\d+)?)|:(\d+(?:-\d+)?)(?::\d+)?)$/i);
    if (labelLineM) {
      const rawRef = labelLineM[1] || labelLineM[2];
      if (!lineRef) lineRef = /^L/i.test(rawRef) ? rawRef : ('L' + rawRef);
      label = label.slice(0, labelLineM.index);
    }

    const slashIdx = label.lastIndexOf('/');
    const dirPart = slashIdx >= 0 ? label.slice(0, slashIdx + 1) : '';
    const namePart = slashIdx >= 0 ? label.slice(slashIdx + 1) : label;
    const grp = fileExtGroup(info.path || label);
    const copyPath = info.path + (lineRef ? ':' + lineRef.replace(/L/gi, '') : '');
    const lineHtml = lineRef ? `<span class="fl-line">:${esc(lineRef.replace(/^L/i, '').replace(/-L/i, '-'))}</span>` : '';
    const dirHtml = dirPart ? `<span class="fl-dir">${esc(dirPart)}</span>` : '';
    return `<button type="button" class="file-link fl-${grp}" data-fpath="${esc(copyPath)}" title="${esc(copyPath)}"><span class="fl-dot" aria-hidden="true"></span><span>${dirHtml}<span class="fl-name">${esc(namePart || label)}</span>${lineHtml}</span></button>`;
  }

  function applyInlineFormatting(h) {
    h = h.replace(/~~([^\n~]+?)~~/g, '<del>$1</del>');
    h = h.replace(/\*\*\*(?!\s)([^\n]+?)\*\*\*/g, (m, inner) => /\s$/.test(inner) ? m : `<strong><em>${inner}</em></strong>`);
    h = h.replace(/\*\*(?!\s)((?:(?!\*\*).)+?)\*\*/g, (m, inner) => /\s$/.test(inner) ? m : `<strong>${inner}</strong>`);
    h = h.replace(/(^|[^A-Za-z0-9_])__(?!\s)([^\n_]+?)__(?=$|[^A-Za-z0-9_])/g, (m, pre, inner) => /\s$/.test(inner) ? m : `${pre}<strong>${inner}</strong>`);
    h = h.replace(/(^|[^*])\*(?!\s|\*)([^*\n]+?)\*(?!\*)/g, (m, pre, inner) => /\s$/.test(inner) ? m : `${pre}<em>${inner}</em>`);
    h = h.replace(/(^|[^A-Za-z0-9_])_(?!\s|_)([^_\n]+?)_(?=$|[^A-Za-z0-9_])/g, (m, pre, inner) => /\s$/.test(inner) ? m : `${pre}<em>${inner}</em>`);
    return h;
  }

  const KNOWN_FILE_EXTS = new Set([
    'go','ts','tsx','js','jsx','mjs','cjs','mts','cts','py','rs','rb','java','kt','kts','swift',
    'c','cc','cpp','cxx','h','hh','hpp','cs','php','scala','zig','lua','ex','exs','erl','hs','ml',
    'html','htm','css','scss','sass','less','vue','svelte','astro','svg','webmanifest',
    'md','mdx','txt','rst','json','jsonc','yaml','yml','toml','ini','xml','csv','tsv',
    'sql','graphql','gql','prisma','proto','tf','hcl',
    'sh','bash','zsh','fish','ps1','dockerfile','makefile','mk','cmake','gradle','mod','sum','lock',
    'env','gitignore','editorconfig','prettierrc','eslintrc','npmrc','gitconfig','zshrc',
    'png','jpg','jpeg','gif','webp','pdf','log','doc','docx','xls','xlsx','ppt','pptx',
    'zip','gz','tar','7z','epub','mp3','mp4','wav','mov','webm','parquet',
  ]);
  const KNOWN_BARE_FILES = new Set([
    'Makefile','Dockerfile','Containerfile','Justfile','Gemfile','Rakefile','Procfile','README','LICENSE','CHANGELOG','go.mod','go.sum',
  ]);
  const NON_FILE_BARE_NAMES = new Set([
    'next.js','node.js','vue.js','react.js','express.js','three.js','bun.sh','docs.rs',
  ]);

  function looksLikeInlineFilePath(raw) {
    const s = String(raw || '').trim();
    if (!s || s.length > 260) return false;
    if (/[\s()[\]{}=;$<>?*'"`|\\]/.test(s)) return false;
    if (/^(?:https?|mailto|ws|wss):\/\//i.test(s)) return false;
    if (/^file:\/\//i.test(s)) return true;
    const stripped = s.replace(/(?:#L?\d+(?:-L?\d+)?|:\d+(?:-\d+|:\d+)?)$/i, '');
    if (!stripped || stripped === '/' || stripped === '.' || stripped === '..') return false;
    if (/^-[a-zA-Z0-9-]/.test(stripped)) return false;
    if (/^\d+(?:\.\d+)+$/.test(stripped)) return false;
    const hasSlash = stripped.includes('/');
    if (stripped.startsWith('/') && stripped.indexOf('/', 1) < 0) return false;
    const base = stripped.slice(stripped.lastIndexOf('/') + 1);
    if (!base || base === '.' || base === '..') return false;
    if (KNOWN_BARE_FILES.has(base)) return true;
    if (base.startsWith('.') && base.length > 1) {
      const head = base.slice(1).split('.')[0].toLowerCase();
      if (KNOWN_FILE_EXTS.has(head)) return true;
    }
    const dot = base.lastIndexOf('.');
    if (dot > 0 && dot < base.length - 1) {
      const ext = base.slice(dot + 1).toLowerCase();
      if (!KNOWN_FILE_EXTS.has(ext)) return false;
      if (!hasSlash) {
        if (NON_FILE_BARE_NAMES.has(base.toLowerCase())) return false;
        if (/^(?:console|window|document|Math|Object|Array|JSON|Promise|Number|String|Boolean|Error|process|this|self|state|msg|err|req|res|ctx|fmt|os|io)\./.test(base)) {
          return false;
        }
      }
      return true;
    }
    return false;
  }

  const bareWebURLs = /\bhttps?:\/\/[^\s<>)"'`\u0001]+/gi;

  function renderPreviewChip(url) {
    const target = parsePreviewTarget(url, false);
    if (!target) return '';
    const {port, path} = target;
    return `<button type="button" class="preview-chip" data-preview-port="${port}"${path ? ` data-preview-path="${esc(path)}"` : ''} title="Preview localhost:${port}${esc(path)}"><span aria-hidden="true">🌐</span> Preview :${port}</button>`;
  }

  function renderBarePreviewChip(url) {
    return renderPreviewChip(url.replace(/[.,;:!?]+$/, ''));
  }

  function previewTextHTML(text, wrap = esc) {
    let html = '';
    let start = 0;
    for (const match of text.matchAll(bareWebURLs)) {
      const chip = renderBarePreviewChip(match[0]);
      if (!chip) continue;
      const end = match.index + match[0].length;
      html += wrap(text.slice(start, end)) + ' ' + chip;
      start = end;
    }
    return html + (start < text.length ? wrap(text.slice(start)) : '');
  }

  function inlineMD(s, withPreviews) {
    const tokens = [];
    const stash = html => {
      const idx = tokens.length;
      tokens.push(html);
      return `\u0001TOK${idx}\u0001`;
    };

    // 0. Preserve backslash-escaped markdown punctuation (e.g. \*literal\*).
    let txt = String(s || '').replace(/\\([\\*_~`[\]|])/g, (_, ch) => stash(esc(ch)));

    // 1. Tokenize inline code spans and markdown links before emphasis formatting.
    txt = txt.replace(/`([^`]+)`|\[([^\]]+)\]\(([^)\s]+)\)/g, (m, code, label, href) => {
      if (code !== undefined) {
        if (looksLikeInlineFilePath(code)) {
          const chip = renderFileChip(code, code);
          if (chip) return stash(chip);
        }
        return stash(withPreviews ? previewTextHTML(code, text => `<code>${esc(text)}</code>`) : `<code>${esc(code)}</code>`);
      }
      if (/^https?:\/\//i.test(href)) {
        const labelHtml = label.replace(/`([^`]+)`|([^`]+)/g, (_, c, plain) => c !== undefined ? `<code>${esc(c)}</code>` : applyInlineFormatting(esc(plain)));
        const chip = withPreviews && renderPreviewChip(href);
        return stash(`<a href="${esc(href)}" target="_blank" rel="noopener noreferrer">${labelHtml}</a>${chip ? ' ' + chip : ''}`);
      }
      const chip = renderFileChip(label, href);
      if (chip) return stash(chip);
      return esc(label);
    });

    // 2. Also highlight bare file:// links outside markdown link syntax.
    txt = txt.replace(/file:\/\/[^\s<>)"'`]+/gi, rawUrl => {
      const clean = rawUrl.replace(/[.,;:!?]+$/, '');
      const trail = rawUrl.slice(clean.length);
      const chip = renderFileChip('', clean);
      return (chip ? stash(chip) : esc(clean)) + trail;
    });

    if (withPreviews) {
      txt = txt.replace(bareWebURLs, (url, offset, text) => {
        const emphasis = text.slice(Math.max(0, offset - 3), offset).match(/(\*{1,3}|_{1,2}|~~)$/)?.[0];
        const closing = emphasis && url.endsWith(emphasis) ? emphasis : '';
        const raw = closing ? url.slice(0, -closing.length) : url;
        const chip = renderBarePreviewChip(raw);
        return chip ? stash(esc(raw)) + closing + ' ' + stash(chip) : url;
      });
    }

    // 3. Highlight known /slash commands outside code spans and URLs.
    txt = txt.replace(/(^|[\s(])(\/(?:new|parallel|note|park|btw|model|permission|usage|skills|theme|diff|preview|clear|compact|notify|copy|find|sessions|rename|switch|auto|ask|send|sidebar|sticky|expand|thinking|history|native|cancel|stop|kill|remote|update|reload|controls|refresh|host|help|quit|exit)\b)/g,
      (_, pre, cmd) => pre + stash(`<span class="cmd-tok">${esc(cmd)}</span>`));

    // 4. Escape remaining plain text and apply bold/italic/strikethrough.
    let h = applyInlineFormatting(esc(txt));
    h = h.replace(/\u0001TOK(\d+)\u0001/g, (_, idx) => tokens[Number(idx)] || '');
    return h;
  }

  // Uploaded documents reach the agent as host paths. Show only their names.
  function displayPrompt(text) {
    return String(text || '').replace(
      /^Attached file: .*[/\\](?:\.dxh[/\\]|dxh-)remote-uploads[/\\]file-\d+-(.+)$/gm, 'Attached file: $1');
  }

  function formatUserPromptHTML(text) {
    const raw = displayPrompt(text);
    const m = raw.match(/^(\/[a-zA-Z0-9_-]+)([\s\S]*)$/);
    let html = m ? `<span class="cmd-tok">${esc(m[1])}</span>` : '';
    let start = m ? m[1].length : 0;
    const refs = [
      ...Array.from(draftFiles(raw), r => ({ ...r, kind: 'file' })),
      ...Array.from(draftSessionRefs(raw), r => ({ ...r, kind: 'session' })),
    ].filter(r => r.start >= start).sort((a, b) => a.start - b.start);
    for (const ref of refs) {
      if (ref.start < start) continue;
      const tok = esc(raw.slice(ref.start, ref.end));
      if (ref.kind === 'session') {
        html += esc(raw.slice(start, ref.start)) + `<button type="button" class="file-link session-link" data-session-ref="${esc(ref.taskId)}" title="Open ${esc(ref.name)}">${tok}</button>`;
      } else {
        html += esc(raw.slice(start, ref.start)) + `<button type="button" class="file-link" data-fpath="${esc(ref.path)}">${tok}</button>`;
      }
      start = ref.end;
    }
    return html + esc(raw.slice(start));
  }

  function groupTurns(timeline) {
    const turns = [];
    let cur = null;
    for (const it of (timeline || [])) {
      if (it.kind === 'user') {
        cur = { user: it, items: [] };
        turns.push(cur);
      } else {
        if (!cur) {
          cur = { user: null, items: [] };
          turns.push(cur);
        }
        cur.items.push(it);
      }
    }
    return turns;
  }

  // Cross-session agent messages ("[Message from X]: …" / "[Reply from X]: …" and
  // "[Side sub-agent …]") mirror internal/core/agentmsg.go + TUI folding so long inter-agent
  // reviews/handoffs never flood mobile screens as giant "You" prompts.
  const AGENT_MSG_ICON = '<svg class="agent-msg-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="5" width="18" height="14" rx="2"/><path d="m3 7 9 6 9-6"/></svg>';
  const SIDE_AGENT_ICON = '<svg class="agent-msg-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6 3v12"/><circle cx="18" cy="6" r="3"/><circle cx="6" cy="18" r="3"/><path d="M18 9a9 9 0 0 1-9 9"/></svg>';

  function stripAgentMessageMeta(text) {
    const raw = String(text || '');
    const trimmed = raw.replace(/[ \t\r\n]+$/, '');
    if (!trimmed.endsWith(']')) return raw;
    const idx = trimmed.lastIndexOf('\n[dxh-meta:');
    if (idx < 0) return trimmed.startsWith('[dxh-meta:') ? '' : raw;
    return trimmed.slice(0, idx).replace(/[ \t\r\n]+$/, '');
  }

  function parseAgentEnvelope(text) {
    const s = stripAgentMessageMeta(text).replace(/^[ \t\r\n]+/, '');
    let prefix = '';
    let isReply = false;
    if (s.startsWith('[Message from ')) {
      prefix = '[Message from ';
    } else if (s.startsWith('[Reply from ')) {
      prefix = '[Reply from ';
      isReply = true;
    } else {
      return null;
    }
    let depth = 1;
    for (let i = prefix.length; i < s.length; i++) {
      if (s[i] === '[') depth++;
      else if (s[i] === ']') {
        depth--;
        if (depth === 0) {
          const rest = s.slice(i + 1);
          if (!rest.startsWith(':')) return null;
          const from = cleanAgentLabel(s.slice(prefix.length, i));
          if (!from) return null;
          return { from, body: rest.slice(1).replace(/^ +/, ''), isReply };
        }
      }
    }
    return null;
  }

  function cleanAgentLabel(label) {
    let cur = String(label || '').trim();
    for (let d = 0; d < 8; d++) {
      const inner = parseAgentEnvelope(cur);
      if (!inner) return cur;
      cur = inner.body.trim();
    }
    return cur;
  }

  function parseAgentMessage(text) {
    if (supervisorMessage(text)) return null;
    return parseAgentEnvelope(text);
  }

  function splitSideSubagentPrefix(text) {
    const trimmed = String(text || '').replace(/^[ \t\r\n]+/, '');
    if (!trimmed.startsWith('[Side sub-agent ')) return null;
    const sep = '\n---\nUser request:\n';
    const sepIdx = trimmed.indexOf(sep);
    const sideChunk = (sepIdx >= 0 ? trimmed.slice(0, sepIdx) : trimmed).trim();
    const rest = sepIdx >= 0 ? trimmed.slice(sepIdx + sep.length) : '';
    const notes = [];
    for (const part of sideChunk.split(/\n\n(?=\[Side sub-agent )/)) {
      const m = /^\[Side sub-agent ([^:\]]+):\s*"([^"]*)"\s*\(([^,)]+)(?:,\s*id:([^)]+))?\)\]\s*([\s\S]*)$/.exec(part.trim());
      if (m) {
        notes.push({ status: m[1].trim(), name: m[2].trim() || 'sub-agent', harness: m[3].trim(), body: m[5].trim() });
      } else if (part.trim()) {
        notes.push({ status: 'update', name: 'sub-agent', harness: '', body: part.trim() });
      }
    }
    return notes.length ? { notes, rest } : null;
  }

  // Returns the user-authored portion of a timeline user item, or "" if it was an inter-agent,
  // supervisor, or standalone side-subagent delivery.
  function effectiveUserPrompt(text) {
    const side = splitSideSubagentPrefix(text);
    const target = side ? side.rest : String(text || '');
    if (!target.trim() || supervisorMessage(target) || parseAgentMessage(target)) return '';
    return target;
  }

  function foldMetaForBody(body, maxLines, maxChars, noun) {
    const clean = String(body || '').trim();
    const lines = clean ? clean.split('\n').length : 0;
    const foldable = lines > maxLines || clean.length > maxChars;
    if (!foldable) return { foldable: false, label: '' };
    const countPart = lines > maxLines ? ` (${lines} lines)` : '';
    return { foldable: true, label: `Show full ${noun}${countPart}` };
  }

  function renderFoldableBodyHTML(body, dk, maxLines, maxChars, noun) {
    const { foldable, label } = foldMetaForBody(body, maxLines, maxChars, noun);
    const open = !foldable || state.openDetails.has(dk);
    const bodyHtml = `<div class="prose agent-msg-body">${renderMarkdown(body, true)}</div>`;
    if (!foldable) return { attrs: '', cls: '', html: bodyHtml };
    const btnLabel = open ? 'Collapse' : label;
    const btnHtml = `<button type="button" class="agent-msg-toggle" aria-expanded="${open}" data-expand-label="${esc(label)}"><span class="agent-msg-toggle-chev" aria-hidden="true">▸</span><span class="agent-msg-toggle-label">${esc(btnLabel)}</span></button>`;
    return {
      attrs: ` data-fold-dk="${esc(dk)}"`,
      cls: open ? '' : ' is-folded',
      html: bodyHtml + btnHtml,
    };
  }

  function agentMessageHTML(msg, at, dk) {
    const kindWord = msg.isReply ? 'reply' : 'message';
    const fold = renderFoldableBodyHTML(msg.body, dk, 6, 320, kindWord);
    return `<div class="agent-msg${msg.isReply ? ' is-reply' : ''}${fold.cls}"${fold.attrs}>` +
      `<div class="msg-head">${AGENT_MSG_ICON}<span class="agent-msg-who" title="${esc(msg.from)}">${esc(msg.from)}</span>` +
      `<span class="agent-msg-kind">· ${kindWord}</span><span data-rel-ts="${esc(at)}">${esc(relTime(at))}</span></div>` +
      `${fold.html}</div>`;
  }

  function sideSubagentNoteHTML(note, at, dk) {
    const fold = renderFoldableBodyHTML(note.body, dk, 5, 280, 'result');
    const meta = [note.harness, note.status].filter(Boolean).join(' · ');
    return `<div class="agent-msg is-side${fold.cls}"${fold.attrs}>` +
      `<div class="msg-head">${SIDE_AGENT_ICON}<span class="agent-msg-who" title="${esc(note.name)}">${esc(note.name)}</span>` +
      `${meta ? `<span class="agent-msg-kind">· ${esc(meta)}</span>` : ''}<span data-rel-ts="${esc(at)}">${esc(relTime(at))}</span></div>` +
      `${fold.html}</div>`;
  }

  function setAgentMsgFold(wrap, open, scrollIfAbove) {
    if (!wrap) return;
    const dk = wrap.dataset.foldDk || '';
    if (dk) {
      if (open) state.openDetails.add(dk);
      else state.openDetails.delete(dk);
    }
    wrap.classList.toggle('is-folded', !open);
    const btn = wrap.querySelector('.agent-msg-toggle');
    if (btn) {
      btn.setAttribute('aria-expanded', String(open));
      const lbl = btn.querySelector('.agent-msg-toggle-label');
      if (lbl) lbl.textContent = open ? 'Collapse' : (btn.dataset.expandLabel || 'Show full message');
    }
    if (!open && scrollIfAbove) {
      const cardTop = wrap.getBoundingClientRect().top;
      const viewTop = elTimeline.getBoundingClientRect().top;
      if (cardTop < viewTop) wrap.scrollIntoView({ block: 'nearest' });
    }
  }

  // A turn the user started; supervisors and inter-agent messages start turns too.
  function askedByUser(turn) {
    const u = turn.user;
    if (!u) return false;
    const eff = effectiveUserPrompt(u.text);
    return !!(eff.trim() || (u.attachments && u.attachments.length));
  }

  // Short prompts read as headlines; a pasted page set in bold would not.
  function longPrompt(text) {
    return String(text || '').length > 320 ? ' long' : '';
  }

  function stripUserImageBadge(text) {
    return String(text || '').replace(/^▸ 📎 \d+ image\(s\)(?: \([^)]*\))?(?:\r?\n|$)/, '').trim();
  }

  // Sent-image thumbnail cache & lazy WS loader (keyed by host + task + content hash).
  const SENT_IMG_CACHE_MAX = 64;
  const SENT_IMG_CONCURRENCY = 3;
  const sentImgCache = new Map();
  const sentImgPending = new Map(); // reqId -> { key, taskId, ref, name, size }
  const sentImgActiveKeys = new Set();
  const sentImgQueued = [];
  let attLightbox = { items: [], idx: 0, waitingKey: '' };

  function sentImgId(ref) {
    const m = String(ref || '').match(/^dxh-artifact:\/\/([0-9a-f]{64})\//);
    return m ? m[1] : String(ref || '');
  }

  function sentImgKey(taskId, ref) {
    return `${tunnelId}|${taskId || ''}|${sentImgId(ref)}`;
  }

  function cacheSentImage(key, entry) {
    if (!key || !entry || !entry.src) return;
    if (sentImgCache.has(key)) sentImgCache.delete(key);
    sentImgCache.set(key, entry);
    while (sentImgCache.size > SENT_IMG_CACHE_MAX) {
      const oldest = sentImgCache.keys().next().value;
      sentImgCache.delete(oldest);
    }
  }

  function clearSentImageCache() {
    sentImgCache.clear();
    resetSentImageRequests();
  }

  function resetSentImageRequests() {
    sentImgPending.clear();
    sentImgActiveKeys.clear();
    sentImgQueued.length = 0;
  }

  function applySentImageToDOM(taskId, ref, entry, failed) {
    const wantKey = sentImgKey(taskId, ref);
    document.querySelectorAll('.sent-att-card[data-att-ref]').forEach(btn => {
      if (sentImgKey(btn.dataset.attTask, btn.dataset.attRef) !== wantKey) return;
      if (entry && entry.src) {
        let img = btn.querySelector('img.sent-att-img');
        if (!img) {
          img = document.createElement('img');
          img.className = 'sent-att-img';
          img.decoding = 'async';
          btn.prepend(img);
        }
        if (img.getAttribute('src') !== entry.src) img.src = entry.src;
        img.alt = btn.dataset.attName || entry.name || 'image';
        btn.classList.remove('loading', 'failed');
        btn.classList.add('loaded');
        btn.dataset.loaded = '1';
      } else if (failed) {
        btn.classList.remove('loading', 'loaded');
        btn.classList.add('failed');
        const sub = btn.querySelector('.sent-att-ph-sub');
        if (sub) sub.textContent = 'Tap to retry';
      }
    });
    if (elAttachmentPreview && elAttachmentPreview.open && attLightbox.waitingKey === wantKey) {
      const cur = attLightbox.items[attLightbox.idx];
      if (cur && entry && entry.src) {
        cur.src = entry.src;
        renderAttachmentLightboxItem();
      } else if (failed) {
        const sub = $('attachmentPreviewSub');
        if (sub) { sub.textContent = 'Could not load image'; sub.hidden = false; }
      }
    }
  }

  function enqueueSentImage(taskId, ref, name, size, prioritize) {
    if (!taskId || !ref || !ref.startsWith('dxh-artifact://')) return;
    const key = sentImgKey(taskId, ref);
    const cached = sentImgCache.get(key);
    if (cached) {
      applySentImageToDOM(taskId, ref, cached, false);
      return;
    }
    if (sentImgActiveKeys.has(key)) return;
    const idx = sentImgQueued.findIndex(q => q.key === key);
    if (idx >= 0) {
      if (prioritize && idx > 0) {
        const [item] = sentImgQueued.splice(idx, 1);
        sentImgQueued.unshift(item);
      }
    } else {
      const job = { key, taskId, ref, name: name || 'image', size: Number(size) || 0 };
      if (prioritize) sentImgQueued.unshift(job);
      else sentImgQueued.push(job);
    }
    pumpSentImages();
  }

  function pumpSentImages() {
    if (!state.connected || !state.hostOnline) return;
    // Re-queue visible unloaded cards after a reconnect.
    if (sentImgQueued.length === 0 && sentImgPending.size === 0) {
      document.querySelectorAll('.sent-att-card[data-att-ref]:not(.loaded):not(.failed)').forEach(btn => {
        const taskId = btn.dataset.attTask || '';
        const ref = btn.dataset.attRef || '';
        if (!taskId || !ref) return;
        const key = sentImgKey(taskId, ref);
        if (sentImgCache.has(key)) {
          applySentImageToDOM(taskId, ref, sentImgCache.get(key), false);
        } else if (!sentImgActiveKeys.has(key) && !sentImgQueued.some(q => q.key === key)) {
          sentImgQueued.push({ key, taskId, ref, name: btn.dataset.attName || 'image', size: Number(btn.dataset.attSize) || 0 });
        }
      });
    }
    while (sentImgPending.size < SENT_IMG_CONCURRENCY && sentImgQueued.length > 0) {
      const job = sentImgQueued.shift();
      if (sentImgCache.has(job.key)) {
        applySentImageToDOM(job.taskId, job.ref, sentImgCache.get(job.key), false);
        continue;
      }
      if (sentImgActiveKeys.has(job.key)) continue;
      const reqId = nextReqId();
      if (!sendWS({ type: 'read_file', req_id: reqId, task_id: job.taskId, path: job.ref })) {
        sentImgQueued.unshift(job);
        break;
      }
      sentImgPending.set(reqId, job);
      sentImgActiveKeys.add(job.key);
    }
  }

  function receiveSentImage(msg) {
    if (!msg || !msg.req_id || !sentImgPending.has(msg.req_id)) return false;
    const job = sentImgPending.get(msg.req_id);
    sentImgPending.delete(msg.req_id);
    sentImgActiveKeys.delete(job.key);
    const f = msg.ok && msg.file;
    if (f && f.image_data && /^image\/(png|jpeg|gif|webp)$/i.test(f.mime_type || '')) {
      const entry = {
        src: `data:${f.mime_type};base64,${f.image_data}`,
        name: f.name || job.name,
        mime: f.mime_type,
        size: f.size || job.size,
      };
      cacheSentImage(job.key, entry);
      applySentImageToDOM(job.taskId, job.ref, entry, false);
    } else {
      applySentImageToDOM(job.taskId, job.ref, null, true);
    }
    pumpSentImages();
    return true;
  }

  const sentImgObserver = typeof IntersectionObserver !== 'undefined'
    ? new IntersectionObserver(entries => {
        for (const ent of entries) {
          if (!ent.isIntersecting) continue;
          const btn = ent.target;
          sentImgObserver.unobserve(btn);
          if (btn.classList.contains('loaded')) continue;
          enqueueSentImage(btn.dataset.attTask, btn.dataset.attRef, btn.dataset.attName, btn.dataset.attSize, false);
        }
      }, { root: elTimeline, rootMargin: '240px 0px' })
    : null;

  function observeSentImages(root) {
    if (!root) return;
    root.querySelectorAll('.sent-att-card[data-att-ref]:not(.loaded)').forEach(btn => {
      const taskId = btn.dataset.attTask || '';
      const ref = btn.dataset.attRef || '';
      if (!taskId || !ref) return;
      const cached = sentImgCache.get(sentImgKey(taskId, ref));
      if (cached) {
        applySentImageToDOM(taskId, ref, cached, false);
        return;
      }
      if (sentImgObserver) sentImgObserver.observe(btn);
      else enqueueSentImage(taskId, ref, btn.dataset.attName, btn.dataset.attSize, false);
    });
  }

  function renderSentAttachmentsHTML(taskId, atts, outboxId) {
    if (!Array.isArray(atts) || atts.length === 0) return '';
    const multi = atts.length > 1;
    const modeCls = multi ? 'multi' : 'single';
    const cards = atts.map((att, idx) => {
      const name = att.name || `image-${idx + 1}`;
      const size = Number(att.size || att.bytes || 0);
      const sizeTxt = size ? fmtBytes(size) : '';
      let src = att.previewUrl || '';
      const ref = att.ref || '';
      if (!src && ref) {
        const cached = sentImgCache.get(sentImgKey(taskId, ref));
        if (cached) src = cached.src;
      }
      const stateCls = src ? 'loaded' : 'loading';
      const attrs = outboxId
        ? `data-ob-id="${esc(outboxId)}" data-att-idx="${idx}"`
        : `data-att-task="${esc(taskId)}" data-att-ref="${esc(ref)}" data-att-idx="${idx}"`;
      const imgTag = src
        ? `<img class="sent-att-img" src="${esc(src)}" alt="${esc(name)}" decoding="async">`
        : `<img class="sent-att-img" alt="${esc(name)}" decoding="async">`;
      return `<button type="button" class="sent-att-card ${modeCls} ${stateCls}" ${attrs} data-att-name="${esc(name)}" data-att-size="${size}" aria-label="Preview ${esc(name)}" aria-haspopup="dialog" aria-controls="attachmentPreview">${imgTag}<span class="sent-att-ph"><span class="sent-att-ph-name">📎 ${esc(name)}</span>${sizeTxt ? `<span class="sent-att-ph-sub">${esc(sizeTxt)}</span>` : ''}</span></button>`;
    }).join('');
    return `<div class="sent-atts ${modeCls}">${cards}</div>`;
  }

  function setLightboxZoom(full) {
    const stage = $('attachmentPreviewStage');
    const btn = $('btnAttPrevZoom');
    if (stage) stage.classList.toggle('actual-size', !!full);
    if (btn) btn.textContent = full ? 'Fit' : 'Actual size';
  }

  function renderAttachmentLightboxItem() {
    const items = attLightbox.items || [];
    const item = items[attLightbox.idx];
    if (!item) return;
    setLightboxZoom(false);
    $('attachmentPreviewTitle').textContent = item.name || 'Image preview';
    const subEl = $('attachmentPreviewSub');
    const footEl = $('attachmentPreviewFoot');
    const countEl = $('attachmentPreviewCount');
    const prevBtn = $('btnAttPrevPrev');
    const nextBtn = $('btnAttPrevNext');
    const zoomBtn = $('btnAttPrevZoom');
    const saveLink = $('btnAttPrevSave');
    const multi = items.length > 1;
    if (prevBtn) { prevBtn.hidden = !multi; prevBtn.disabled = attLightbox.idx <= 0; }
    if (nextBtn) { nextBtn.hidden = !multi; nextBtn.disabled = attLightbox.idx >= items.length - 1; }
    if (countEl) {
      countEl.textContent = multi ? `${attLightbox.idx + 1} / ${items.length}` : '';
      countEl.hidden = !multi;
    }

    let src = item.src || '';
    if (!src && item.taskId && item.ref) {
      const cached = sentImgCache.get(sentImgKey(item.taskId, item.ref));
      if (cached) { src = cached.src; item.src = src; }
    }
    if (src) {
      attLightbox.waitingKey = '';
      elAttachmentImage.src = src;
      elAttachmentImage.alt = item.name || 'Image preview';
      if (zoomBtn) zoomBtn.hidden = false;
      if (saveLink) {
        saveLink.href = src;
        saveLink.download = item.name || 'image.jpg';
        saveLink.hidden = false;
      }
      if (subEl) {
        subEl.textContent = item.size ? fmtBytes(item.size) : '';
        subEl.hidden = !item.size;
      }
      if (footEl) footEl.hidden = false;
    } else {
      attLightbox.waitingKey = item.taskId && item.ref ? sentImgKey(item.taskId, item.ref) : '';
      elAttachmentImage.removeAttribute('src');
      elAttachmentImage.alt = item.name || 'Loading image';
      if (zoomBtn) zoomBtn.hidden = true;
      if (saveLink) saveLink.hidden = true;
      if (subEl) {
        subEl.textContent = item.size ? `${fmtBytes(item.size)} · Loading…` : 'Loading…';
        subEl.hidden = false;
      }
      if (footEl) footEl.hidden = !multi;
      if (item.taskId && item.ref) {
        enqueueSentImage(item.taskId, item.ref, item.name, item.size, true);
      }
    }
  }

  function openAttachmentLightbox(items, startIdx) {
    if (!Array.isArray(items) || items.length === 0) return;
    attLightbox = {
      items: items.map(it => Object.assign({}, it)),
      idx: Math.max(0, Math.min(items.length - 1, Number(startIdx) || 0)),
      waitingKey: '',
    };
    renderAttachmentLightboxItem();
    if (!elAttachmentPreview.open) elAttachmentPreview.showModal();
  }

  function stepAttachmentLightbox(delta) {
    if (!elAttachmentPreview.open || !attLightbox.items || attLightbox.items.length <= 1) return;
    const next = attLightbox.idx + delta;
    if (next < 0 || next >= attLightbox.items.length) return;
    attLightbox.idx = next;
    renderAttachmentLightboxItem();
  }

  function buildTurnBlocks(t, turn, ti, isLast) {
    const blocks = [];
    if (turn.user) {
      const side = splitSideSubagentPrefix(turn.user.text);
      if (side) {
        side.notes.forEach((note, ni) => {
          const dk = `${t.id}:t${ti}:side:${ni}`;
          blocks.push({
            key: `side:${ni}`,
            sig: JSON.stringify([turn.user.timestamp, note.name, note.status, note.harness, note.body]),
            html: sideSubagentNoteHTML(note, turn.user.timestamp, dk),
          });
        });
      }
      const userRaw = side ? side.rest : (turn.user.text || '');
      const sent = supervisorMessage(userRaw);
      const agentMsg = !sent ? parseAgentMessage(userRaw) : null;
      const atts = Array.isArray(turn.user.attachments) ? turn.user.attachments : [];
      if (sent) {
        blocks.push({
          key: 'sup',
          sig: JSON.stringify([turn.user.timestamp, userRaw]),
          html: supervisorMessageHTML(sent, turn.user.timestamp, `${t.id}:t${ti}:sup`),
        });
      } else if (agentMsg) {
        blocks.push({
          key: 'agent',
          sig: JSON.stringify([turn.user.timestamp, agentMsg.from, agentMsg.isReply, agentMsg.body]),
          html: agentMessageHTML(agentMsg, turn.user.timestamp, `${t.id}:t${ti}:agent`),
        });
      } else if (!side || userRaw.trim() || atts.length) {
        const bodyText = atts.length ? stripUserImageBadge(userRaw) : userRaw;
        const attSig = atts.map(a => a.ref || a.name || '').join(',');
        const attHtml = atts.length ? renderSentAttachmentsHTML(t.id, atts, '') : '';
        const bubbleHtml = bodyText
          ? `<div class="user-bubble${longPrompt(bodyText)}">${formatUserPromptHTML(bodyText)}</div>${attHtml}`
          : (attHtml
              ? `<div class="user-bubble img-only">${attHtml}</div>`
              : `<div class="user-bubble${longPrompt(userRaw)}">${formatUserPromptHTML(userRaw)}</div>`);
        blocks.push({
          key: 'user',
          sig: JSON.stringify([turn.user.timestamp, userRaw, attSig]),
          html: `<div class="msg-head"><span class="who you">You</span><span data-rel-ts="${esc(turn.user.timestamp)}">${esc(relTime(turn.user.timestamp))}</span></div>${bubbleHtml}`,
        });
      }
    }
    const items = turn.items;
    for (let i = 0; i < items.length; i++) {
      const it = items[i];
      if (it.kind === 'tool') {
        const startIdx = i;
        const dk = `${t.id}:t${ti}:b${startIdx}`;
        const burst = [];
        while (i < items.length && items[i].kind === 'tool') {
          burst.push(items[i]);
          i++;
        }
        i--;
        const anyRun = burst.some(x => x.tool && (x.tool.status === 'running' || x.tool.status === 'pending'));
        const anyErr = burst.some(x => x.tool && x.tool.status === 'failed');
        const dotCls = anyRun ? 'running' : (anyErr ? 'error' : 'ok');
        const label = burst.length === 1 && burst[0].tool
          ? `${burst[0].tool.name}${burst[0].tool.info ? ' ' + burst[0].tool.info : ''}`
          : (isWorkMode()
            ? (burst.length === 1 ? '1 step' : `${burst.length} steps`)
            : (burst.length === 1 ? '1 tool action' : `${burst.length} tool actions`));
        const rows = burst.map(x => {
          const tl = x.tool || {};
          const st = tl.status === 'failed' ? '✗' : (tl.status === 'running' ? '✦' : '●');
          return `<div>${st} <strong>${esc(tl.name || 'tool')}</strong> ${previewTextHTML(tl.info || '')}</div>`;
        }).join('');
        const openAttr = state.openDetails.has(dk) ? ' open' : '';
        blocks.push({
          key: `tool:${startIdx}`,
          sig: JSON.stringify([dotCls, label, rows]),
          html: `<details class="tool-group" data-dk="${esc(dk)}"${openAttr}><summary>${statusIcon(dotCls)}<span class="${anyRun ? 'tool-running' : ''}">${esc(label)}</span></summary><div class="tool-list">${rows}</div></details>`,
        });
      } else if (it.kind === 'thinking') {
        const dk = `${t.id}:t${ti}:th${i}`;
        const openAttr = state.openDetails.has(dk) ? ' open' : '';
        const preview = (it.text || '').trim().split('\n')[0].slice(0, 72);
        blocks.push({
          key: `think:${i}`,
          sig: JSON.stringify([it.text || '']),
          html: `<details class="think-box" data-dk="${esc(dk)}"${openAttr}><summary><span>○ Thought${preview ? ' · ' + esc(preview) : ''}</span></summary><div class="think-body">${previewTextHTML(it.text || '')}</div></details>`,
        });
      } else if (it.kind === 'assistant') {
        const h = it.harness || t.harness || 'assistant';
        const label = senderDisplayName(h);
        const isStreamingItem = isLast && t.state === 'running' && i === items.length - 1;
        blocks.push({
          key: `asst:${i}`,
          sig: JSON.stringify([h, label, it.timestamp, it.text || '', isStreamingItem]),
          html: `<div class="msg-head"><span class="who ${esc(h)}">${esc(label)}</span><span data-rel-ts="${esc(it.timestamp)}">${esc(relTime(it.timestamp))}</span></div><div class="prose">${renderMarkdown(it.text || '', true)}${isStreamingItem ? '<span class="stream-cursor" aria-hidden="true"></span>' : ''}</div>`,
        });
      } else if (it.kind === 'error') {
        blocks.push({
          key: `err:${i}`,
          sig: it.text || '',
          html: `<div class="err-note">✕ ${previewTextHTML(it.text || '')}</div>`,
        });
      } else if (it.kind === 'system' && supervisorMessage(it.text)) {
        blocks.push({ key: `sys:${i}`, sig: it.text, html: supervisorMessageHTML(supervisorMessage(it.text), it.timestamp, `${t.id}:t${ti}:sys:${i}`) });
      } else if (it.kind === 'system' && SUPERVISION_OFF.test(it.text || '')) {
        const again = isLast && !t.supervision && !items.slice(i + 1).some(x => supervisorMessage(x.text) || SUPERVISION_OFF.test(x.text || ''));
        blocks.push({
          key: `sys:${i}`,
          sig: it.text + again,
          html: `<div class="sys-note sup-off">${SUPERVISE_EYE} <span>${esc(it.text)}</span>${again ? ' · <button type="button" class="sup-link" data-supervise-again>turn back on</button>' : ''}</div>`,
        });
      } else if (it.kind === 'system') {
        blocks.push({
          key: `sys:${i}`,
          sig: it.text || '',
          html: `<div class="sys-note">· ${previewTextHTML(it.text || '')}</div>`,
        });
      }
    }
    // Turn footer: how long the turn took and when it last produced output, so the latest
    // timestamp sits at the bottom instead of only in the header above a long reply.
    // Skipped while the turn is still running — the working bar shows live elapsed then.
    if (items.length && !(isLast && t.state === 'running')) {
      let endMs = 0;
      let endIso = '';
      for (const it of items) {
        const ms = tsMs(it.timestamp);
        if (ms > endMs) { endMs = ms; endIso = it.timestamp; }
      }
      // A last turn that's paused on input or still has background work isn't finished, so a
      // "took" figure would be partial — show only when it last produced output.
      const bgActive = (Array.isArray(t.subagents) && t.subagents.some(s => s.status === 'running' || s.status === 'in_progress'))
        || (Array.isArray(t.bg_tasks) && t.bg_tasks.length > 0);
      const unfinished = isLast && (t.state === 'needs_input' || bgActive);
      const startMs = turn.user && !unfinished ? tsMs(turn.user.timestamp) : 0;
      if (endMs) {
        const dur = startMs ? formatTurnDuration(endMs - startMs) : '';
        const parts = [];
        if (dur) parts.push(`<span class="tf-dur">took ${esc(dur)}</span>`);
        parts.push(`<span>${esc(clockTime(endMs))}</span>`);
        parts.push(`<span data-rel-ts="${esc(endIso)}">${esc(relTime(endIso))}</span>`);
        blocks.push({
          key: 'foot',
          sig: JSON.stringify([startMs, endMs]),
          html: `<div class="turn-foot">${parts.join('<span class="tf-sep">·</span>')}</div>`,
        });
      }
    }
    return blocks;
  }

  function bindCodeCopyButtons(root) {
    root.querySelectorAll('.code-copy').forEach(btn => {
      if (btn.dataset.bound) return;
      btn.dataset.bound = '1';
      btn.onclick = () => {
        const wrap = btn.closest('.code-wrap');
        const pre = wrap ? wrap.querySelector('pre') : null;
        if (pre && navigator.clipboard) {
          navigator.clipboard.writeText(pre.textContent || '');
          showToast('Copied code');
        }
      };
    });
  }

  function patchTurnBody(bodyEl, blocks) {
    // Remember open <details> and expanded agent-message folds before updating any changed block.
    bodyEl.querySelectorAll('details[data-dk]').forEach(d => {
      if (d.open) state.openDetails.add(d.dataset.dk);
      else state.openDetails.delete(d.dataset.dk);
    });
    bodyEl.querySelectorAll('[data-fold-dk]').forEach(el => {
      if (!el.classList.contains('is-folded')) state.openDetails.add(el.dataset.foldDk);
      else state.openDetails.delete(el.dataset.foldDk);
    });
    const existing = new Map();
    Array.from(bodyEl.children).forEach(ch => {
      if (ch.dataset && ch.dataset.bkey) existing.set(ch.dataset.bkey, ch);
    });
    // Remove blocks no longer present.
    const nextKeys = new Set(blocks.map(b => b.key));
    Array.from(bodyEl.children).forEach(ch => {
      if (!ch.dataset || !nextKeys.has(ch.dataset.bkey)) ch.remove();
    });
    // Patch or insert blocks in order, keeping unchanged DOM nodes (and their animations!) intact.
    blocks.forEach((b, idx) => {
      let node = existing.get(b.key);
      if (!node) {
        node = document.createElement('div');
        node.dataset.bkey = b.key;
        node.dataset.bsig = b.sig;
        node.innerHTML = b.html;
        bindCodeCopyButtons(node);
        observeSentImages(node);
      } else if (node.dataset.bsig !== b.sig) {
        node.dataset.bsig = b.sig;
        node.innerHTML = b.html;
        bindCodeCopyButtons(node);
        observeSentImages(node);
      }
      const curAtIdx = bodyEl.children[idx];
      if (curAtIdx !== node) {
        bodyEl.insertBefore(node, curAtIdx || null);
      }
    });
  }

  $('workIcon').innerHTML = statusIcon('running');
  $('jumpDot').innerHTML = statusIcon('running');
  elTimelineInner.addEventListener('click', ev => {
    const btn = ev.target.closest('.agent-msg-toggle');
    if (!btn) return;
    const wrap = btn.closest('[data-fold-dk]');
    if (wrap) setAgentMsgFold(wrap, wrap.classList.contains('is-folded'), true);
  });

  function renderWorkingBar() {
    const t = state.task;
    if (!t) {
      elWorkingBar.style.display = 'none';
      return;
    }
    const activeSubOrBg = (Array.isArray(t.subagents) && t.subagents.some(s => s.status === 'running' || s.status === 'in_progress'))
      || (Array.isArray(t.bg_tasks) && t.bg_tasks.length > 0);
    const isActive = t.state === 'running' || activeSubOrBg;
    if (!isActive) {
      elWorkingBar.style.display = 'none';
      return;
    }
    const verb = state.stopping ? 'Stopping…' : t.state === 'running' ? `${senderDisplayName(t.harness)} is working…` : 'background work running…';
    if (elWorkVerb.textContent !== verb) elWorkVerb.textContent = verb;
    const sinceIso = t.running_since || '';
    if (sinceIso) {
      if (elWorkElapsed.dataset.since !== sinceIso) {
        elWorkElapsed.dataset.since = sinceIso;
        elWorkElapsed.textContent = formatElapsedSince(sinceIso);
      }
      elWorkElapsed.style.display = '';
    } else {
      elWorkElapsed.dataset.since = '';
      elWorkElapsed.textContent = '';
      elWorkElapsed.style.display = 'none';
    }
    const detailTxt = t.last_activity ? '· ' + t.last_activity : '';
    if (elWorkDetail.textContent !== detailTxt) elWorkDetail.textContent = detailTxt;
    const canExpand = activeSubOrBg || (Array.isArray(t.steps) && t.steps.length > 0);
    elWorkingBar.classList.toggle('expandable', canExpand);
    elWorkingBar.onclick = canExpand ? () => {
      if (!state.task) return;
      state.stripExpandedTaskId = state.task.id;
      state.stripExpanded = !state.stripExpanded;
      renderStrips();
    } : null;
    elWorkDetail.style.display = detailTxt ? '' : 'none';
    elWorkingBar.style.display = 'flex';
  }

  function isTimelineAtBottom() {
    const gap = elTimeline.scrollHeight - elTimeline.scrollTop - elTimeline.clientHeight;
    return gap <= 36;
  }

  function updateJumpBottomUI() {
    if (!elJumpBottom) return;
    const canScroll = elTimeline.scrollHeight > elTimeline.clientHeight + 48;
    const show = !!state.task && state.userScrolledUp && canScroll;
    elJumpBottom.classList.toggle('show', show);
    elJumpBottom.classList.toggle('has-new', show && state.hasNewBelow);
    const label = state.hasNewBelow ? '↓ New content' : '↓ Jump to bottom';
    if (elJumpBottomLabel.textContent !== label) elJumpBottomLabel.textContent = label;
  }

  function hideStickyPrompt() {
    if (!elStickyQ) return;
    elStickyQ.style.display = 'none';
    elStickyQ.classList.remove('expanded');
    state.stickyTurnEl = null;
    placeAttnPill();
  }

  function computeTimelineSig(t, activeSubOrBg, turnLimit) {
    const items = Array.isArray(t.timeline) ? t.timeline : [];
    const n = items.length;
    const parts = [t.id || '', t.loading ? 'loading' : '', t.state || '', activeSubOrBg ? '1' : '0', String(turnLimit), String(n)];
    parts.push(hqHidden.get(t.id)?.get(t.id) || '');
    for (let i = 0; i < n; i++) {
      const it = items[i];
      if (!it) continue;
      const txt = typeof it.text === 'string' ? it.text : '';
      const tl = txt.length;
      const head = tl <= 64 ? txt : (txt.slice(0, 32) + '\u0002' + txt.slice(tl - 32));
      let extra = '';
      if (it.tool) {
        const info = typeof it.tool.info === 'string' ? it.tool.info : '';
        extra = '|' + (it.tool.id || '') + ':' + (it.tool.name || '') + ':' + (it.tool.status || '') + ':' + info.length + ':' + info.slice(-24);
      }
      if (it.side) {
        const res = typeof it.side.result === 'string' ? it.side.result : '';
        extra += '|s:' + (it.side.child_task_id || '') + ':' + (it.side.status || '') + ':' + res.length + ':' + res.slice(-24);
      }
      if (Array.isArray(it.attachments) && it.attachments.length) {
        extra += '|a:' + it.attachments.map(a => a.ref || a.name || '').join(',');
      }
      parts.push((it.kind || '') + ':' + (it.harness || '') + ':' + (it.ts || '') + ':' + tl + ':' + head + extra);
    }
    return parts.join('\u0001');
  }

  function updateStickyPrompt() {
    if (!elStickyQ) return;
    if (!state.stickyPromptOn || !state.task) {
      hideStickyPrompt();
      return;
    }
    const turns = state.promptTurnEls;
    if (!turns || !turns.length) {
      hideStickyPrompt();
      return;
    }
    const tlTop = elTimeline.getBoundingClientRect().top;
    // Binary search for the last turn whose top is <= tlTop + 4 (O(log N) instead of O(N) layout queries).
    let lo = 0, hi = turns.length - 1, cand = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const r = turns[mid].getBoundingClientRect();
      if (r.top <= tlTop + 4) {
        cand = mid;
        lo = mid + 1;
      } else {
        hi = mid - 1;
      }
    }
    let activeTurn = null;
    if (cand >= 0) {
      const turnEl = turns[cand];
      const r = turnEl.getBoundingClientRect();
      if (r.bottom > tlTop + 68) {
        const bubble = turnEl.querySelector('.user-bubble');
        const bRect = bubble ? bubble.getBoundingClientRect() : null;
        if (!bRect || bRect.bottom <= tlTop + 4) {
          activeTurn = turnEl;
        }
      }
    }
    if (!activeTurn) {
      hideStickyPrompt();
      return;
    }
    const promptTxt = activeTurn.dataset.prompt || '';
    const turnNum = activeTurn.dataset.tnum || '';
    if (state.stickyTurnEl !== activeTurn) {
      elStickyQ.classList.remove('expanded');
      state.stickyTurnEl = activeTurn;
    }
    const tag = turnNum ? `#${turnNum}` : 'YOU';
    if (elStickyQTag.textContent !== tag) elStickyQTag.textContent = tag;
    if (elStickyQText.textContent !== promptTxt) elStickyQText.textContent = promptTxt;
    elStickyQ.style.display = 'flex';
    placeAttnPill();
  }

  function scrollTimelineToBottom(smooth) {
    state.userScrolledUp = false;
    state.hasNewBelow = false;
    if (state.renderedTaskId) delete state.scrollByTask[state.renderedTaskId];
    updateJumpBottomUI();
    if (smooth && elTimeline.scrollTo) {
      elTimeline.scrollTo({ top: elTimeline.scrollHeight, behavior: 'smooth' });
    } else {
      elTimeline.scrollTop = elTimeline.scrollHeight;
    }
  }

  function saveCurrentTaskScroll() {
    if (!state.renderedTaskId) return;
    if (state.userScrolledUp) {
      state.scrollByTask[state.renderedTaskId] = {
        top: elTimeline.scrollTop,
        scrollHeight: elTimeline.scrollHeight,
        hasNew: state.hasNewBelow,
      };
    } else {
      delete state.scrollByTask[state.renderedTaskId];
    }
  }

  function renderTimeline() {
    const t = visibleHQTask(state.task);
    renderWorkingBar();
    if (!t) {
      saveCurrentTaskScroll();
      if (state.renderedTaskId && !state.userScrolledUp) {
        delete state.turnLimitByTask[state.renderedTaskId];
      }
      state.renderedTaskId = '';
      state.renderedTurnSigs = [];
      state.renderedWindowStart = 0;
      state.promptTurnEls = [];
      if (elLoadEarlierBar) elLoadEarlierBar.hidden = true;
      state.userScrolledUp = false;
      state.hasNewBelow = false;
      updateJumpBottomUI();
      hideStickyPrompt();
      if (!tunnelId || (!gateway && !secret)) {
        const checkingPair = !workspaceKey && !!directoryRequest;
        const sig = 'unpaired:' + checkingPair + ':' + workspaceKey.length + ':' + directoryError + ':' + !!workspaceCheckedAt + ':' + loadSavedHosts().length;
        if (state.renderedSignature !== sig) {
          state.renderedSignature = sig;
          if (checkingPair) {
            elTimelineInner.innerHTML = '<div class="empty-state"><p>Checking workspace…</p></div>';
            return;
          }
          if (workspaceKey) {
            const message = directoryError ? 'Check your connection or scan a new workspace link.'
              : workspaceCheckedAt ? 'No computers are online. Run /remote on an enrolled computer.' : 'Checking your computers…';
            elTimelineInner.innerHTML = `<div class="empty-state"><h2>Your workspace</h2><p>${message}</p><button class="opt-btn" id="btnWorkspaceHosts">View hosts</button></div>`;
            $('btnWorkspaceHosts').onclick = openConnectSheet;
            return;
          }
          elTimelineInner.innerHTML = `<div class="empty-state"><img src="/icons/icon.svg?v=5" width="64" height="64" alt=""><h2>DXH remote</h2><p>Run <code>/remote</code> on your computer. Scan the QR code here or paste the link.</p><div class="empty-actions"><button class="opt-btn primary" id="btnEmptyScan" type="button">Scan QR code</button><button class="opt-btn" id="btnEmptyConnect" type="button">Paste link</button></div></div>`;
          const login = $('btnConnectGateway').cloneNode(true);
          login.id = 'btnEmptyGateway';
          login.onclick = () => distributed.openLogin();
          elTimelineInner.querySelector('.empty-state').append(login);
          if (hosted && !isStandalone()) {
            const intro = elTimelineInner.querySelector('.empty-state p');
            intro.insertAdjacentHTML('beforebegin', '<button id="btnEmptyInstall" class="opt-btn" type="button" aria-haspopup="dialog" hidden></button>');
            $('btnEmptyInstall').onclick = () => $('btnInstallApp').click();
            updateInstallButton();
            if (!$('btnEmptyInstall').hidden) intro.prepend('Open DXH from your home screen first. ');
          }
          const scanBtn = $('btnEmptyScan');
          if (scanBtn) scanBtn.onclick = () => openQRScanner();
          const btn = $('btnEmptyConnect');
          if (btn) btn.onclick = () => openConnectSheet();
        }
        return;
      }
      const emptySig = 'empty:' + state.sessions.length + ':' + (isWorkMode() ? (state.workMode.title || 'work') : '');
      if (state.renderedSignature !== emptySig) {
        state.renderedSignature = emptySig;
        if (isWorkMode()) {
          const wt = state.workMode.title || 'DXH Work';
          elTimelineInner.innerHTML = `<div class="empty-state"><img src="/icons/icon.svg?v=5" width="64" height="64" alt=""><h2>${esc(wt)}</h2><p>${state.sessions.length ? 'Pick a session from ☰ or tap ＋ to start one.' : 'Pick a project from ☰ or tap ＋ to start a session.'}</p></div>`;
        } else {
          elTimelineInner.innerHTML = `<div class="empty-state"><img src="/icons/icon.svg?v=5" width="64" height="64" alt=""><h2>DXH remote</h2><p>${state.sessions.length ? 'Pick a session from ☰ or tap ＋ to start one.' : 'No active sessions yet. Tap ＋ to start one.'}</p></div>`;
        }
      }
      return;
    }

    const activeSubOrBg = (Array.isArray(t.subagents) && t.subagents.some(s => s.status === 'running' || s.status === 'in_progress'))
      || (Array.isArray(t.bg_tasks) && t.bg_tasks.length > 0);
    const isWorking = t.state === 'running' || t.state === 'needs_input';
    const isRunningNow = t.state === 'running' || activeSubOrBg;
    const turnLimit = state.turnLimitByTask[t.id] || INITIAL_VISIBLE_TURNS;

    const sig = computeTimelineSig(t, activeSubOrBg, turnLimit);
    if (sig === state.renderedSignature) {
      return;
    }
    state.renderedSignature = sig;

    const sameTask = state.renderedTaskId === t.id && !!elTimelineInner.querySelector('.turn');
    let savedScroll = null;
    if (!sameTask) {
      saveCurrentTaskScroll();
      if (state.renderedTaskId && !state.userScrolledUp) {
        delete state.turnLimitByTask[state.renderedTaskId];
      }
      savedScroll = state.scrollByTask[t.id] || null;
    }
    const shouldFollow = sameTask
      ? (!state.userScrolledUp && isTimelineAtBottom())
      : !savedScroll;
    const turns = groupTurns(t.timeline);

    if (turns.length === 0) {
      state.renderedTaskId = '';
      state.renderedTurnSigs = [];
      state.renderedWindowStart = 0;
      state.promptTurnEls = [];
      if (elLoadEarlierBar) elLoadEarlierBar.hidden = true;
      state.userScrolledUp = false;
      state.hasNewBelow = false;
      updateJumpBottomUI();
      hideStickyPrompt();
      let hint = isWorkMode() ? 'Ask a question, use an integration, or generate files in this project.' : 'Ready for your prompt.';
      if (t.loading) hint = '<span class="spinner" aria-hidden="true"></span> Loading conversation…';
      else if (hqHidden.get(t.id)?.has(t.id)) hint = 'View cleared. Use /restore to show earlier messages.';
      const loc = isWorkMode()
        ? (workDefaultProject() && projectRootForCwd(t.cwd) === workDefaultProject() ? 'Quick session' : (t.folder || folderBaseLabel(t.cwd)))
        : t.cwd;
      elTimelineInner.innerHTML = `<div class="empty-state"><h2>${esc(t.name)}</h2><p>${esc(loc)}<br>${hint}</p></div>`;
      return;
    }

    let hiddenCount = Math.max(0, turns.length - turnLimit);
    // While something further up is being read, a new turn doesn't push the oldest one off the
    // page: everything would jump. The page is trimmed again once back at the bottom.
    if (sameTask && !shouldFollow) hiddenCount = Math.min(hiddenCount, state.renderedWindowStart);
    const visibleTurns = hiddenCount > 0 ? turns.slice(hiddenCount) : turns;
    if (elLoadEarlierBar && elBtnLoadEarlier) {
      if (hiddenCount > 0) {
        const nextChunk = Math.min(hiddenCount, LOAD_EARLIER_STEP);
        elBtnLoadEarlier.textContent = `↑ Load ${nextChunk} earlier turn${nextChunk === 1 ? '' : 's'} (${hiddenCount} hidden)`;
        elLoadEarlierBar.hidden = false;
      } else {
        elLoadEarlierBar.hidden = true;
      }
    }

    // If switching tasks or leaving an empty-state placeholder, clear cleanly once.
    if (!sameTask) {
      elTimelineInner.innerHTML = '';
      state.renderedTaskId = t.id;
      state.renderedTurnSigs = [];
      state.renderedWindowStart = hiddenCount;
      state.userScrolledUp = !!savedScroll;
      state.hasNewBelow = savedScroll ? !!savedScroll.hasNew : false;
    } else if (state.renderedWindowStart > hiddenCount) {
      // User expanded earlier turns: prepend empty wrappers so existing DOM nodes stay untouched.
      const prepended = state.renderedWindowStart - hiddenCount;
      const frag = document.createDocumentFragment();
      for (let k = 0; k < prepended; k++) {
        const turnEl = document.createElement('div');
        turnEl.className = 'turn';
        const bodyEl = document.createElement('div');
        bodyEl.className = 'turn-body';
        turnEl.appendChild(bodyEl);
        frag.appendChild(turnEl);
      }
      elTimelineInner.prepend(frag);
      state.renderedTurnSigs = new Array(prepended).fill('').concat(state.renderedTurnSigs);
      state.renderedWindowStart = hiddenCount;
    } else if (state.renderedWindowStart !== hiddenCount) {
      state.renderedTurnSigs = [];
      state.renderedWindowStart = hiddenCount;
    }

    // Trim extra turn wrappers if history shrank (e.g. /clear or window slide).
    while (elTimelineInner.children.length > visibleTurns.length) {
      elTimelineInner.lastElementChild.remove();
    }

    // Count user prompts in hidden prefix so visible turn numbers (#N) remain accurate.
    let userTurnNum = 0;
    for (let hi = 0; hi < hiddenCount; hi++) {
      const ht = turns[hi];
      if (askedByUser(ht)) userTurnNum++;
    }

    // Incrementally patch only changed turns & blocks so CSS animations never reset on streaming updates!
    let contentChanged = false;
    const nextPromptEls = [];
    visibleTurns.forEach((turn, vi) => {
      const ti = hiddenCount + vi;
      const isLast = ti === turns.length - 1;
      const turnActive = isLast && (isWorking || isRunningNow);
      const turnRunning = isLast && isRunningNow;

      let turnEl = elTimelineInner.children[vi];
      if (!turnEl || !turnEl.classList.contains('turn')) {
        turnEl = document.createElement('div');
        turnEl.className = 'turn';
        const bodyEl = document.createElement('div');
        bodyEl.className = 'turn-body';
        turnEl.appendChild(bodyEl);
        elTimelineInner.appendChild(turnEl);
        contentChanged = true;
      }
      turnEl.classList.toggle('active', turnActive);
      turnEl.classList.toggle('running', turnRunning);
      if (askedByUser(turn)) {
        userTurnNum++;
        const attCount = Array.isArray(turn.user.attachments) ? turn.user.attachments.length : 0;
        const effText = effectiveUserPrompt(turn.user.text);
        const cleanBody = attCount ? stripUserImageBadge(displayPrompt(effText)) : displayPrompt(effText).trim();
        const promptLabel = attCount
          ? (cleanBody ? `📎${attCount > 1 ? attCount : ''} ${cleanBody}` : `📎 ${attCount} image${attCount === 1 ? '' : 's'}`)
          : cleanBody;
        turnEl.dataset.prompt = promptLabel;
        turnEl.dataset.tnum = String(userTurnNum);
        nextPromptEls.push(turnEl);
      } else {
        delete turnEl.dataset.prompt;
        delete turnEl.dataset.tnum;
      }

      const blocks = buildTurnBlocks(t, turn, ti, isLast);
      const tSig = blocks.map(b => b.key + '=' + b.sig).join('\u0001');
      if (state.renderedTurnSigs[vi] !== tSig) {
        state.renderedTurnSigs[vi] = tSig;
        patchTurnBody(turnEl.firstElementChild, blocks);
        contentChanged = true;
      }
    });
    state.renderedTurnSigs.length = visibleTurns.length;
    state.promptTurnEls = nextPromptEls;

    if (shouldFollow) {
      elTimeline.scrollTop = elTimeline.scrollHeight;
      state.userScrolledUp = false;
      state.hasNewBelow = false;
    } else if (savedScroll) {
      elTimeline.scrollTop = savedScroll.top;
      if (elTimeline.scrollHeight > savedScroll.scrollHeight + 12) {
        state.hasNewBelow = true;
      }
      if (isTimelineAtBottom()) {
        state.userScrolledUp = false;
        state.hasNewBelow = false;
      }
    } else if (sameTask && contentChanged) {
      state.hasNewBelow = true;
    }
    updateJumpBottomUI();
    updateStickyPrompt();
    if (contentChanged) refreshChatFind();
  }

  function formatElapsedSince(iso) {
    if (!iso) return '';
    const t0 = new Date(iso).getTime();
    if (isNaN(t0)) return '';
    const sec = Math.max(0, Math.floor((Date.now() - t0) / 1000));
    if (sec < 60) return sec + 's';
    const m = Math.floor(sec / 60);
    const s = sec % 60;
    return m + 'm' + (s < 10 ? '0' : '') + s + 's';
  }

  function tickLiveElapsed() {
    document.querySelectorAll('.work-elapsed[data-since]').forEach(el => {
      const txt = formatElapsedSince(el.dataset.since);
      if (txt && el.textContent !== txt) el.textContent = txt;
    });
  }
  setInterval(tickLiveElapsed, 1000);

  // Relative ages ("just now", "5m ago") are baked into block HTML that only re-renders when
  // the block's content changes, so refresh them in place or they go stale.
  function tickRelTimes() {
    document.querySelectorAll('[data-cron-next]').forEach(el => {
      el.textContent = cronNext(el.dataset.cronNext);
    });
    document.querySelectorAll('[data-rel-ts]').forEach(el => {
      const txt = (el.classList.contains('sess-time') ? listAge : relTime)(el.dataset.relTs);
      if (el.textContent !== txt) el.textContent = txt;
    });
  }
  setInterval(tickRelTimes, 30000);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) tickRelTimes(); });

