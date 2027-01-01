  // DXH Work admin: skill catalog presets, JSON schema validation, automatic actions, and editor.
  const workAdminState = {
    mode: 'list', // 'list' | 'edit'
    editingName: '', // non-empty when editing an existing integration
    type: 'cli',
    saving: false,
    detecting: false,
    detected: false,
    addMode: 'catalog', // 'catalog' (Google/Slack picker) | 'install' (curl | sh) | 'manual' (MCP / custom JSON)
    selectedPreset: '',
    editOAuthCreds: false,
    runningScript: false,
    detectNote: '',
    detectOutput: '',
    error: '',
    output: '',
    banner: null, // { ok: boolean, text: string, output?: string }
  };

  function isWorkAdmin() {
    return !!(isWorkMode() && state.workMode && state.workMode.is_admin);
  }

  function workAdminRecordMap() {
    const map = new Map();
    const recs = Array.isArray(state.workMode?.admin_integrations) ? state.workMode.admin_integrations : [];
    for (const r of recs) {
      if (r && r.config && r.config.name) {
        map.set(String(r.config.name).toLowerCase(), r);
      }
    }
    return map;
  }

  function resetWorkAdminEditor() {
    workAdminState.mode = 'list';
    workAdminState.editingName = '';
    workAdminState.type = 'cli';
    workAdminState.addMode = 'catalog';
    workAdminState.selectedPreset = '';
    workAdminState.editOAuthCreds = false;
    workAdminState.saving = false;
    workAdminState.detecting = false;
    workAdminState.detected = false;
    workAdminState.runningScript = false;
    workAdminState.detectNote = '';
    workAdminState.detectOutput = '';
    workAdminState.error = '';
    workAdminState.output = '';
    $('workToolsDialog')?.classList.remove('admin-editing');
  }

  function openWorkAdminEditor(existingName = '') {
    if (!isWorkAdmin()) return;
    const rec = existingName ? workAdminRecordMap().get(String(existingName).toLowerCase()) : null;
    const cfg = rec?.config || null;
    workAdminState.mode = 'edit';
    workAdminState.editingName = cfg ? cfg.name : '';
    workAdminState.type = cfg?.type || 'http';
    workAdminState.addMode = cfg ? 'manual' : 'catalog';
    workAdminState.selectedPreset = '';
    workAdminState.editOAuthCreds = false;
    workAdminState.saving = false;
    workAdminState.detecting = false;
    workAdminState.detected = false;
    workAdminState.runningScript = false;
    workAdminState.detectNote = '';
    workAdminState.detectOutput = '';
    workAdminState.error = '';
    workAdminState.output = '';
    workAdminState.banner = null;
    renderWorkAdminEditor(rec);
  }

  const WORK_SKILL_TEMPLATES = {
    cli: {
      name: 'my-skill',
      label: 'My Skill',
      description: 'What this skill lets teammates do',
      type: 'cli',
      command: 'my-cli',
      read_only_subcommands: ['list', 'read'],
      allow_subcommands: ['create', 'update', 'delete'],
      per_user_config: false,
    },
    http: {
      name: 'my-api',
      label: 'My API',
      description: 'Query an internal REST API',
      type: 'http',
      base_url: 'https://api.example.com',
      auth_header: 'Authorization',
      auth_env: 'MY_API_TOKEN',
      endpoints: [
        {
          name: 'list',
          method: 'GET',
          path: '/items',
          description: 'List items',
        },
      ],
    },
    mcp: {
      name: 'linear',
      label: 'Linear',
      description: 'Search and update Linear issues via Remote MCP',
      type: 'mcp',
      mcp_url: 'https://mcp.linear.app/mcp',
      mcp_auth: 'oauth',
    },
    skill: {
      name: 'weekly-report',
      label: 'Weekly Report',
      description: 'Step-by-step guide for generating weekly reports',
      type: 'skill',
      skill: 'weekly-report/SKILL.md',
    },
  };

  const WORK_OAUTH_PRESETS = {
    'google-calendar': {
      id: 'google-calendar',
      group: 'Google Workspace',
      provider: 'google',
      providerLabel: 'Google',
      apiName: 'Google Calendar API',
      label: 'Google Calendar',
      tagline: 'View upcoming events and create calendar invites',
      icon: WORK_SKILL_ICONS['google-calendar'].svg,
      config: {
        name: 'google-calendar',
        label: 'Google Calendar',
        description: 'View upcoming events and create calendar invites with your Google account',
        type: 'http',
        base_url: 'https://www.googleapis.com/calendar/v3',
        oauth: {
          provider: 'google',
          authorize_url: 'https://accounts.google.com/o/oauth2/v2/auth',
          token_url: 'https://oauth2.googleapis.com/token',
          revoke_url: 'https://oauth2.googleapis.com/revoke',
          userinfo_url: 'https://www.googleapis.com/oauth2/v3/userinfo',
          userinfo_field: 'email',
          scopes: ['openid', 'email', 'https://www.googleapis.com/auth/calendar.readonly', 'https://www.googleapis.com/auth/calendar.events'],
          extra_auth_params: { access_type: 'offline', prompt: 'consent' },
        },
        endpoints: [
          {
            name: 'list_events',
            method: 'GET',
            path: '/calendars/primary/events',
            description: 'List upcoming calendar events',
            rows_field: 'items',
            params: [
              { name: 'timeMin', in: 'query' },
              { name: 'timeMax', in: 'query' },
              { name: 'maxResults', in: 'query' },
              { name: 'singleEvents', in: 'query' },
              { name: 'orderBy', in: 'query' },
              { name: 'q', in: 'query' },
            ],
          },
          {
            name: 'get_event',
            method: 'GET',
            path: '/calendars/primary/events/{eventId}',
            description: 'Read details of one calendar event',
            params: [
              { name: 'eventId', in: 'path', required: true },
            ],
          },
          {
            name: 'create_event',
            method: 'POST',
            path: '/calendars/primary/events',
            description: 'Create a new calendar event',
            confirm: true,
            params: [
              { name: 'summary', in: 'body', required: true },
              { name: 'description', in: 'body' },
              { name: 'start', in: 'body', required: true },
              { name: 'end', in: 'body', required: true },
              { name: 'attendees', in: 'body' },
            ],
          },
        ],
      },
    },
    gmail: {
      id: 'gmail',
      group: 'Google Workspace',
      provider: 'google',
      providerLabel: 'Google',
      apiName: 'Gmail API',
      label: 'Gmail',
      tagline: 'Search threads, read emails, and create drafts',
      icon: WORK_SKILL_ICONS.gmail.svg,
      config: {
        name: 'gmail',
        label: 'Gmail',
        description: 'Search threads, read emails, and create Gmail drafts with your Google account',
        type: 'http',
        base_url: 'https://gmail.googleapis.com/gmail/v1',
        oauth: {
          provider: 'google',
          authorize_url: 'https://accounts.google.com/o/oauth2/v2/auth',
          token_url: 'https://oauth2.googleapis.com/token',
          revoke_url: 'https://oauth2.googleapis.com/revoke',
          userinfo_url: 'https://www.googleapis.com/oauth2/v3/userinfo',
          userinfo_field: 'email',
          scopes: ['openid', 'email', 'https://www.googleapis.com/auth/gmail.readonly', 'https://www.googleapis.com/auth/gmail.compose'],
          extra_auth_params: { access_type: 'offline', prompt: 'consent' },
        },
        endpoints: [
          {
            name: 'list_messages',
            method: 'GET',
            path: '/users/me/messages',
            description: 'Search or list recent Gmail messages',
            rows_field: 'messages',
            params: [
              { name: 'q', in: 'query' },
              { name: 'maxResults', in: 'query' },
            ],
          },
          {
            name: 'get_message',
            method: 'GET',
            path: '/users/me/messages/{id}',
            description: 'Read a specific Gmail message by ID',
            params: [
              { name: 'id', in: 'path', required: true },
              { name: 'format', in: 'query' },
            ],
          },
          {
            name: 'list_threads',
            method: 'GET',
            path: '/users/me/threads',
            description: 'Search or list recent Gmail threads',
            rows_field: 'threads',
            params: [
              { name: 'q', in: 'query' },
              { name: 'maxResults', in: 'query' },
            ],
          },
          {
            name: 'get_thread',
            method: 'GET',
            path: '/users/me/threads/{id}',
            description: 'Read all messages in a Gmail thread',
            params: [
              { name: 'id', in: 'path', required: true },
              { name: 'format', in: 'query' },
            ],
          },
          {
            name: 'create_draft',
            method: 'POST',
            path: '/users/me/drafts',
            description: 'Create a Gmail draft (does not send)',
            confirm: false,
            params: [
              { name: 'message', in: 'body', required: true },
            ],
          },
        ],
      },
    },
    'google-drive': {
      id: 'google-drive',
      group: 'Google Workspace',
      provider: 'google',
      providerLabel: 'Google',
      apiName: 'Google Drive API',
      label: 'Google Drive',
      tagline: 'Search, read, and export Docs, Sheets & Drive files',
      icon: WORK_SKILL_ICONS['google-drive'].svg,
      config: {
        name: 'google-drive',
        label: 'Google Drive',
        description: 'Search and inspect Google Drive files with your Google account',
        type: 'http',
        base_url: 'https://www.googleapis.com/drive/v3',
        oauth: {
          provider: 'google',
          authorize_url: 'https://accounts.google.com/o/oauth2/v2/auth',
          token_url: 'https://oauth2.googleapis.com/token',
          revoke_url: 'https://oauth2.googleapis.com/revoke',
          userinfo_url: 'https://www.googleapis.com/oauth2/v3/userinfo',
          userinfo_field: 'email',
          scopes: ['openid', 'email', 'https://www.googleapis.com/auth/drive.readonly'],
          extra_auth_params: { access_type: 'offline', prompt: 'consent' },
        },
        endpoints: [
          {
            name: 'list_files',
            method: 'GET',
            path: '/files',
            description: 'Search Google Drive files',
            rows_field: 'files',
            params: [
              { name: 'q', in: 'query' },
              { name: 'pageSize', in: 'query' },
              { name: 'fields', in: 'query' },
              { name: 'orderBy', in: 'query' },
            ],
          },
          {
            name: 'get_file',
            method: 'GET',
            path: '/files/{fileId}',
            description: 'Get metadata for a Drive file',
            params: [
              { name: 'fileId', in: 'path', required: true },
              { name: 'fields', in: 'query' },
            ],
          },
          {
            name: 'export_file',
            method: 'GET',
            path: '/files/{fileId}/export',
            description: 'Export a Google Doc or Sheet as text/plain or text/csv',
            params: [
              { name: 'fileId', in: 'path', required: true },
              { name: 'mimeType', in: 'query', required: true },
            ],
          },
        ],
      },
    },
    slack: {
      id: 'slack',
      group: 'Team Chat',
      provider: 'slack',
      providerLabel: 'Slack',
      apiName: 'Slack App',
      label: 'Slack',
      tagline: 'Search messages, read channels & threads, and post updates',
      icon: WORK_SKILL_ICONS.slack.svg,
      config: {
        name: 'slack',
        label: 'Slack',
        description: 'Search Slack messages, browse channels, and post updates as yourself',
        type: 'http',
        base_url: 'https://slack.com/api',
        oauth: {
          provider: 'slack',
          authorize_url: 'https://slack.com/oauth/v2/authorize',
          token_url: 'https://slack.com/api/oauth.v2.access',
          revoke_url: 'https://slack.com/api/auth.revoke',
          userinfo_url: 'https://slack.com/api/auth.test',
          userinfo_field: 'user',
          extra_auth_params: { user_scope: 'channels:read,channels:history,groups:read,groups:history,im:read,im:history,mpim:read,mpim:history,users:read,search:read,chat:write' },
          token_field: 'authed_user.access_token',
          refresh_token_field: 'authed_user.refresh_token',
        },
        endpoints: [
          {
            name: 'search_messages',
            method: 'GET',
            path: '/search.messages',
            description: 'Search Slack messages visible to the user',
            params: [
              { name: 'query', in: 'query', required: true },
              { name: 'count', in: 'query' },
              { name: 'sort', in: 'query' },
            ],
          },
          {
            name: 'list_channels',
            method: 'GET',
            path: '/conversations.list',
            description: 'List Slack channels and DMs',
            rows_field: 'channels',
            params: [
              { name: 'types', in: 'query' },
              { name: 'limit', in: 'query' },
              { name: 'exclude_archived', in: 'query' },
            ],
          },
          {
            name: 'channel_history',
            method: 'GET',
            path: '/conversations.history',
            description: 'Read recent messages in a Slack channel or DM',
            rows_field: 'messages',
            params: [
              { name: 'channel', in: 'query', required: true },
              { name: 'limit', in: 'query' },
              { name: 'oldest', in: 'query' },
            ],
          },
          {
            name: 'thread_replies',
            method: 'GET',
            path: '/conversations.replies',
            description: 'Read replies in a Slack thread',
            rows_field: 'messages',
            params: [
              { name: 'channel', in: 'query', required: true },
              { name: 'ts', in: 'query', required: true },
              { name: 'limit', in: 'query' },
            ],
          },
          {
            name: 'list_users',
            method: 'GET',
            path: '/users.list',
            description: 'List workspace members to resolve user names',
            rows_field: 'members',
            params: [
              { name: 'limit', in: 'query' },
            ],
          },
          {
            name: 'post_message',
            method: 'POST',
            path: '/chat.postMessage',
            description: 'Post a message to a Slack channel or DM',
            confirm: true,
            params: [
              { name: 'channel', in: 'body', required: true },
              { name: 'text', in: 'body', required: true },
              { name: 'thread_ts', in: 'body' },
            ],
          },
        ],
      },
    },
  };

  const WORK_CATALOG_GROUPS = [
    { title: 'Google Workspace', provider: 'google', items: ['google-calendar', 'gmail', 'google-drive'] },
    { title: 'Team Chat', provider: 'slack', items: ['slack'] },
  ];

  const WORK_SKILL_AGENT_PROMPT = [
    'Generate a DXH Work skill JSON config (and optional bash setup script) for <TOOL_NAME>.',
    'Required top-level fields:',
    '- name: lowercase id ([a-z0-9_-]+)',
    '- label: display name',
    '- description: one-line summary for team members',
    '- type: "cli" | "http" | "skill"',
    'For type="cli": command, optional skill (SKILL.md path), per_user_config (bool), device_auth ({server_url, start_path, token_path, verify_path, config_rel_path, logout_command}), env_passthrough (non-secret env vars).',
    'List each permitted CLI command once. Use read_only_subcommands for reads, allow_subcommands for routine actions like creating a draft (automatic in Auto mode), and confirm_subcommands for sensitive actions such as deleting, sharing or publishing (always ask).',
    'For type="http": base_url, optional auth_header/auth_env, endpoints ([{name, method, path, description, confirm, read_only (a POST that changes nothing, e.g. search), rows_field (response key holding the result list), params:[{name, in:"query"|"path"|"body", required}]}]).',
    'For type="skill": skill (path to SKILL.md).',
    'If a one-time bash setup script is needed, install binaries to $DXH_WORK_BIN_DIR and skills to $DXH_WORK_SKILL_DIR without interactive login.',
  ].join('\n');

  function validateWorkSkillJSON(raw) {
    const text = String(raw || '').trim();
    if (!text) return { ok: false, msg: 'JSON is empty' };
    let obj;
    try {
      obj = JSON.parse(text);
    } catch (err) {
      return { ok: false, msg: err?.message || 'Invalid JSON' };
    }
    if (!obj || typeof obj !== 'object' || Array.isArray(obj)) {
      return { ok: false, msg: 'Must be a JSON object { … }' };
    }
    const name = String(obj.name || '').trim();
    if (!name) return { ok: false, msg: 'Missing "name"' };
    if (!/^[a-z0-9][a-z0-9_-]{0,47}$/.test(name.toLowerCase())) {
      return { ok: false, msg: '"name" must be lowercase letters, numbers, - or _' };
    }
    const t = String(obj.type || (obj.command ? 'cli' : obj.mcp_url ? 'mcp' : obj.base_url ? 'http' : obj.skill ? 'skill' : '')).trim().toLowerCase();
    if (t === 'cli') {
      if (!String(obj.command || '').trim()) return { ok: false, msg: 'CLI skill requires "command"' };
      const ro = Array.isArray(obj.read_only_subcommands) ? obj.read_only_subcommands.length : 0;
      const al = Array.isArray(obj.allow_subcommands) ? obj.allow_subcommands.length : 0;
      const cf = Array.isArray(obj.confirm_subcommands) ? obj.confirm_subcommands.length : 0;
      if (ro + al + cf === 0) return { ok: false, msg: 'Add read_only_subcommands, allow_subcommands, or confirm_subcommands' };
    } else if (t === 'mcp') {
      const u = String(obj.mcp_url || '').trim();
      if (!u) return { ok: false, msg: 'Remote MCP requires "mcp_url"' };
      if (!/^https:\/\//i.test(u) && !/^http:\/\/(localhost|127\.0\.0\.1|\[::1\])(?::\d+)?(\/|$)/i.test(u)) {
        return { ok: false, msg: '"mcp_url" must use https://' };
      }
    } else if (t === 'http') {
      if (!String(obj.base_url || '').trim()) return { ok: false, msg: 'HTTP skill requires "base_url"' };
      if (!Array.isArray(obj.endpoints) || obj.endpoints.length === 0) return { ok: false, msg: 'HTTP skill requires non-empty "endpoints"' };
    } else if (t === 'skill') {
      if (!String(obj.skill || '').trim()) return { ok: false, msg: 'Guide requires "skill" path' };
    } else {
      return { ok: false, msg: 'Set "type" to "cli", "mcp", "http", or "skill"' };
    }
    return { ok: true, msg: `Valid ${t.toUpperCase()} config`, obj };
  }

  function workSkillMetaText(config) {
    if (!config || typeof config !== 'object') return '';
    const t = String(config.type || (config.command ? 'cli' : config.mcp_url ? 'mcp' : config.base_url ? 'http' : config.skill ? 'skill' : '')).trim().toLowerCase();
    const parts = [];
    if (t === 'cli') {
      parts.push('CLI');
      if (config.command) parts.push(String(config.command));
      if (config.skill) parts.push('SKILL.md');
      const reads = Array.isArray(config.read_only_subcommands) ? config.read_only_subcommands.length : 0;
      if (reads) parts.push(`${reads} read-only`);
      if (config.device_auth || config.per_user_config) parts.push('per-user sign-in');
    } else if (t === 'mcp') {
      parts.push('Remote MCP');
      if (config.mcp_url) parts.push(String(config.mcp_url).replace(/^https?:\/\//, ''));
      const reads = Array.isArray(config.read_only_tools) ? config.read_only_tools.length : 0;
      if (reads) parts.push(`${reads} read-only`);
      if (config.mcp_auth === 'oauth' || config.oauth || (!config.auth_env && config.mcp_auth !== 'none')) parts.push('per-user OAuth');
      else if (config.auth_env) parts.push('server key');
    } else if (t === 'http') {
      parts.push('HTTP API');
      if (config.base_url) parts.push(String(config.base_url).replace(/^https?:\/\//, ''));
      const eps = Array.isArray(config.endpoints) ? config.endpoints.length : 0;
      if (eps) parts.push(`${eps} endpoint${eps === 1 ? '' : 's'}`);
      if (config.oauth) parts.push('per-user OAuth');
    } else if (t === 'skill') {
      parts.push('Guide');
      if (config.skill) parts.push(String(config.skill).split('/').slice(-2).join('/'));
    }
    return parts.join(' · ');
  }

  // Edit action confirmations in the JSON draft (CLI subcommands, MCP tools, and mutating HTTP endpoints).
  // Saving still goes through the normal admin validation and live catalog update.
  function renderWorkAutoActions(config, editor) {
    const section = $('waAutoActions');
    const list = $('waAutoList');
    if (!section || !list) return;
    section.hidden = true;
    list.replaceChildren();
    if (!config) return;
    const t = String(config.type || (config.command ? 'cli' : config.mcp_url ? 'mcp' : config.base_url ? 'http' : '')).trim().toLowerCase();
    if (t === 'http') {
      const eps = Array.isArray(config.endpoints) ? config.endpoints : [];
      const mutating = eps.filter(ep => ep && ep.name && String(ep.method || 'GET').toUpperCase() !== 'GET' && !ep.read_only);
      if (!mutating.length) return;
      section.hidden = false;
      const refresh = () => {
        const checked = list.querySelectorAll('input:checked').length;
        const cnt = $('waAutoCount');
        if (cnt) cnt.textContent = checked + ' of ' + mutating.length;
        const allBtn = $('btnWorkAutoAll');
        const noneBtn = $('btnWorkAutoNone');
        if (allBtn) allBtn.disabled = checked === mutating.length;
        if (noneBtn) noneBtn.disabled = checked === 0;
      };
      const setAll = selected => {
        for (const ep of mutating) ep.confirm = !selected;
        list.querySelectorAll('input[type="checkbox"]').forEach(cb => { cb.checked = selected; });
        editor.value = JSON.stringify(config, null, 2);
        refresh();
      };
      const allBtn = $('btnWorkAutoAll');
      const noneBtn = $('btnWorkAutoNone');
      if (allBtn?.parentElement) allBtn.parentElement.hidden = mutating.length < 2;
      if (allBtn) allBtn.onclick = () => setAll(true);
      if (noneBtn) noneBtn.onclick = () => setAll(false);
      for (const ep of mutating) {
        const label = document.createElement('label');
        label.className = 'work-action-pill';
        const box = document.createElement('input');
        box.type = 'checkbox';
        box.checked = !ep.confirm;
        box.onchange = () => {
          ep.confirm = !box.checked;
          editor.value = JSON.stringify(config, null, 2);
          refresh();
        };
        const text = document.createElement('span');
        text.textContent = ep.name;
        label.append(box, text);
        list.append(label);
      }
      refresh();
      return;
    }
    if (t !== 'cli' && t !== 'mcp') return;
    const roKey = t === 'mcp' ? 'read_only_tools' : 'read_only_subcommands';
    const allowKey = t === 'mcp' ? 'allow_tools' : 'allow_subcommands';
    const confirmKey = t === 'mcp' ? 'confirm_tools' : 'confirm_subcommands';
    const groups = [roKey, allowKey, confirmKey];
    const valid = items => Array.isArray(items) && items.every(s => typeof s === 'string');
    if (!groups.every(key => config[key] == null || valid(config[key]))) return;
    const normalize = s => s.trim().replace(/\s+/g, ' ');
    const [reads, allowed, confirmed] = groups.map(key => new Set((config[key] || []).map(normalize)));
    const extraMcpMutating = t === 'mcp' && Array.isArray(config.mcp_tools)
      ? config.mcp_tools.filter(spec => spec && spec.name && !spec.read_only).map(spec => normalize(spec.name))
      : [];
    const commands = [...new Set([...allowed, ...confirmed, ...extraMcpMutating])].filter(s => s && !reads.has(s)).sort();
    if (!commands.length) return;
    section.hidden = false;
    const refresh = () => {
      const checked = list.querySelectorAll('input:checked').length;
      const cnt = $('waAutoCount');
      if (cnt) cnt.textContent = checked + ' of ' + commands.length;
      const allBtn = $('btnWorkAutoAll');
      const noneBtn = $('btnWorkAutoNone');
      if (allBtn) allBtn.disabled = checked === commands.length;
      if (noneBtn) noneBtn.disabled = checked === 0;
    };
    const setAll = selected => {
      const cmdSet = new Set(commands);
      const target = selected ? allowKey : confirmKey;
      for (const key of [allowKey, confirmKey]) {
        const items = (config[key] || []).filter(s => !cmdSet.has(normalize(s)));
        if (key === target) items.push(...commands);
        if (items.length) config[key] = items;
        else delete config[key];
      }
      list.querySelectorAll('input[type="checkbox"]').forEach(cb => { cb.checked = selected; });
      editor.value = JSON.stringify(config, null, 2);
      refresh();
    };
    const allBtn = $('btnWorkAutoAll');
    const noneBtn = $('btnWorkAutoNone');
    if (allBtn?.parentElement) allBtn.parentElement.hidden = commands.length < 2;
    if (allBtn) allBtn.onclick = () => setAll(true);
    if (noneBtn) noneBtn.onclick = () => setAll(false);
    for (const command of commands) {
      const label = document.createElement('label');
      label.className = 'work-action-pill';
      const box = document.createElement('input');
      box.type = 'checkbox';
      box.checked = allowed.has(command) || (!confirmed.has(command) && t === 'cli');
      box.onchange = () => {
        const target = box.checked ? allowKey : confirmKey;
        for (const key of [allowKey, confirmKey]) {
          const items = (config[key] || []).filter(s => normalize(s) !== command);
          if (key === target) items.push(command);
          if (items.length) config[key] = items;
          else delete config[key];
        }
        editor.value = JSON.stringify(config, null, 2);
        refresh();
      };
      const text = document.createElement('span');
      text.textContent = command;
      label.append(box, text);
      list.append(label);
    }
    refresh();
  }

  function renderWorkAdminEditor(initialRec, opts = {}) {
    const dlg = $('workToolsDialog');
    const titleEl = $('workToolsTitle');
    const subEl = $('workToolsSub');
    const backBtn = $('btnWorkAdminBack');
    const addBtn = $('btnWorkAdminAdd');
    const editHeadBtn = $('btnWorkDetailEdit');
    const barEl = $('workToolsBar');
    const bodyEl = $('workToolsBody');
    const wrapEl = $('workToolsAdmin');
    if (!wrapEl) return;

    dlg?.classList.remove('skill-detail');
    dlg?.classList.add('admin-editing');
    if (backBtn) {
      backBtn.hidden = false;
      backBtn.textContent = '← Back';
    }
    if (addBtn) addBtn.hidden = true;
    if (editHeadBtn) {
      editHeadBtn.hidden = true;
      delete editHeadBtn.dataset.adminEdit;
    }
    if (barEl) barEl.hidden = true;
    if (bodyEl) bodyEl.hidden = true;
    wrapEl.hidden = false;

    const editing = !!workAdminState.editingName;
    const presetObj = !editing && workAdminState.selectedPreset ? WORK_OAUTH_PRESETS[workAdminState.selectedPreset] : null;
    const cfg = opts.configOverride || initialRec?.config || (presetObj ? structuredClone(presetObj.config) : null);
    const savedScript = opts.scriptOverride != null ? String(opts.scriptOverride) : String(initialRec?.setup_script || '');
    const savedMcpUrl = opts.mcpUrlOverride != null ? String(opts.mcpUrlOverride) : String(cfg?.mcp_url || '');
    const type = (cfg?.type || workAdminState.type || 'cli').toLowerCase();
    const isCatalogPicker = !editing && workAdminState.addMode === 'catalog' && !presetObj;
    const isInstallFlow = !editing && workAdminState.addMode === 'install';
    const isMcpFlow = !editing && workAdminState.addMode === 'mcp';
    const awaitingDetect = isInstallFlow && !workAdminState.detected;
    const awaitingMcpDiscover = isMcpFlow && !workAdminState.detected;
    const showDetailsForm = !isCatalogPicker && !awaitingDetect && !awaitingMcpDiscover;
    const oauthProvider = String(cfg?.oauth?.provider || presetObj?.provider || '').toLowerCase();
    const oauthProviderStatus = oauthProvider ? (state.workMode?.admin_oauth_providers?.[oauthProvider] || null) : null;
    const hasGuidedOAuth = showDetailsForm && type === 'http' && !!cfg?.oauth && (oauthProvider === 'google' || oauthProvider === 'slack');
    const showCredInputs = hasGuidedOAuth && (!oauthProviderStatus?.configured || workAdminState.editOAuthCreds);
    const openAdvanced = (!editing && workAdminState.addMode === 'manual') || (editing && !hasGuidedOAuth && (type === 'http' || type === 'mcp'));
    const showOAuthHint = !hasGuidedOAuth && (type === 'mcp' || (type === 'http' && !!cfg?.oauth));

    if (titleEl) {
      titleEl.textContent = editing
        ? `Edit ${cfg?.label || cfg?.name || workAdminState.editingName}`
        : presetObj ? `Add ${presetObj.label}` : 'Add skill';
    }
    if (subEl) subEl.textContent = 'for everyone on this server';

    const initialObj = cfg || WORK_SKILL_TEMPLATES[type] || WORK_SKILL_TEMPLATES.cli;
    const initialJSON = JSON.stringify(initialObj, null, 2);
    const initialLabel = String(initialObj.label || initialObj.name || '');
    const initialDesc = String(initialObj.description || '');
    const initialRunSetup = editing || workAdminState.detected ? false : Boolean(savedScript.trim());
    const adminMap = workAdminRecordMap();

    const catalogHtml = isCatalogPicker
      ? WORK_CATALOG_GROUPS.map(grp => {
          const pSt = state.workMode?.admin_oauth_providers?.[grp.provider];
          const badge = pSt?.configured
            ? `<span class="work-catalog-ready">✓ OAuth ready</span>`
            : '';
          const rows = grp.items.map(id => {
            const p = WORK_OAUTH_PRESETS[id];
            if (!p) return '';
            const installed = adminMap.has(id);
            return `<button type="button" class="work-catalog-row${installed ? ' is-added' : ''}" data-catalog-pick="${esc(id)}">` +
              `<span class="work-catalog-icon" aria-hidden="true">${p.icon}</span>` +
              `<span class="work-catalog-text">` +
                `<strong>${esc(p.label)}</strong>` +
                `<small>${esc(p.tagline)}</small>` +
              `</span>` +
              `<span class="work-catalog-action">${installed ? 'Added · Edit' : 'Set up →'}</span>` +
            `</button>`;
          }).join('');
          return `<div class="work-catalog-group">` +
            `<div class="work-catalog-head"><h3>${esc(grp.title)}</h3>${badge}</div>` +
            `<div class="work-catalog-list">${rows}</div>` +
          `</div>`;
        }).join('') +
        `<div class="work-admin-hint">Installing an internal CLI (<code>curl … | sh</code>), Remote MCP server, or custom HTTP API? Switch tabs above.</div>`
      : '';

    const guidedOAuthHtml = hasGuidedOAuth
      ? (() => {
          const pName = oauthProvider === 'google' ? 'Google' : 'Slack';
          const apiName = presetObj?.apiName || (oauthProvider === 'google' ? 'the Google API' : 'Slack');
          const hint = oauthProviderStatus?.client_id_hint || '';
          const steps = oauthProvider === 'google'
            ? `<ol class="work-oauth-steps">` +
                `<li>Open <strong>Google Cloud Console → APIs &amp; Services → Credentials</strong> (you can reuse your existing Sign in with Google OAuth Web Client).</li>` +
                `<li>Add the redirect URI below and enable <strong>${esc(apiName)}</strong> in that project.</li>` +
                `<li>Paste the Client ID &amp; Client Secret once — shared across Calendar, Gmail &amp; Drive.</li>` +
              `</ol>`
            : `<ol class="work-oauth-steps">` +
                `<li>Open <strong>api.slack.com/apps</strong> → your Slack app → <strong>OAuth &amp; Permissions</strong>.</li>` +
                `<li>Add the redirect URL below and add User Token Scopes (<code>channels:read</code>, <code>channels:history</code>, <code>groups:read</code>, <code>groups:history</code>, <code>im:read</code>, <code>im:history</code>, <code>users:read</code>, <code>search:read</code>, <code>chat:write</code>).</li>` +
                `<li>Paste your App Client ID &amp; Client Secret from <strong>Basic Information → App Credentials</strong>.</li>` +
              `</ol>`;
          return `<div class="work-oauth-card">` +
            `<div class="work-oauth-card-head">` +
              `<strong>${esc(pName)} OAuth credentials</strong>` +
              (oauthProviderStatus?.configured && !showCredInputs
                ? `<button type="button" class="work-tool-link-btn" id="btnWorkOAuthChangeCreds">Change</button>`
                : (oauthProviderStatus?.configured
                    ? `<button type="button" class="work-tool-link-btn" id="btnWorkOAuthCancelCreds">Keep saved</button>`
                    : '')) +
            `</div>` +
            (oauthProviderStatus?.configured && !showCredInputs
              ? `<div class="work-oauth-saved-row"><span class="work-dot ready" aria-hidden="true"></span><span>Using saved ${esc(pName)} credentials${hint ? ` (<code>${esc(hint)}</code>)` : ''}</span></div>`
              : `${steps}` +
                `<div class="work-oauth-cb-bar">` +
                  `<span>Redirect URI:</span><code>${esc(workOAuthRedirectURI())}</code>` +
                  `<button type="button" class="work-tool-link-btn" id="btnCopyOAuthCallback">Copy</button>` +
                `</div>` +
                `<div class="work-admin-field">` +
                  `<label for="waOAuthClientId">${esc(pName)} Client ID</label>` +
                  `<input type="text" id="waOAuthClientId" placeholder="${oauthProvider === 'google' ? '1234567890-abc.apps.googleusercontent.com' : '1234567890.9876543210'}" autocomplete="off" spellcheck="false">` +
                `</div>` +
                `<div class="work-admin-field">` +
                  `<label for="waOAuthClientSecret">${esc(pName)} Client Secret</label>` +
                  `<input type="password" id="waOAuthClientSecret" placeholder="${oauthProviderStatus?.has_secret ? 'Leave blank to keep saved secret' : 'Paste Client Secret (stored privately on server)'}" autocomplete="new-password" spellcheck="false">` +
                `</div>`) +
          `</div>`;
        })()
      : '';

    wrapEl.innerHTML = `<form id="workAdminForm" class="work-admin-form" novalidate>` +
      (!editing
        ? `<div class="work-tools-tabs" role="group" aria-label="Setup method">` +
            `<button type="button" class="work-tools-tab" data-admin-addmode="catalog" aria-pressed="${workAdminState.addMode === 'catalog'}">Integrations</button>` +
            `<button type="button" class="work-tools-tab" data-admin-addmode="install" aria-pressed="${workAdminState.addMode === 'install'}">Install CLI</button>` +
            `<button type="button" class="work-tools-tab" data-admin-addmode="mcp" aria-pressed="${workAdminState.addMode === 'mcp'}">Remote MCP</button>` +
            `<button type="button" class="work-tools-tab" data-admin-addmode="manual" aria-pressed="${workAdminState.addMode === 'manual'}">Custom</button>` +
          `</div>`
        : '') +
      catalogHtml +
      (awaitingDetect
        ? `<div class="work-admin-field">` +
            `<label for="waScript">Install command (bash, admin-only)</label>` +
            `<textarea id="waScript" rows="4" placeholder="curl -fsSL https://example.com/install.sh | sh" spellcheck="false">${esc(savedScript)}</textarea>` +
            `<div class="work-admin-hint">Paste the skill's install command. The server runs it in a clean env (no secrets), detects the installed CLI or <code>SKILL.md</code>, and drafts the setup for you to review before publishing.</div>` +
          `</div>` +
          `<div id="waFeedback" class="work-admin-feedback" hidden></div>` +
          `<div class="work-admin-actions">` +
            `<button type="button" class="opt-btn" id="btnWorkAdminCancel">Cancel</button>` +
            `<button type="button" class="opt-btn primary" id="btnWorkAdminDetect">Install &amp; detect</button>` +
          `</div>`
        : '') +
      (awaitingMcpDiscover
        ? `<div class="work-admin-field">` +
            `<label for="waMcpUrl">MCP server URL</label>` +
            `<input type="url" id="waMcpUrl" value="${esc(savedMcpUrl)}" placeholder="https://mcp.example.com/mcp" autocomplete="off" spellcheck="false">` +
            `<div class="work-admin-hint">Paste any Streamable HTTP MCP URL. DXH probes its tools and OAuth 2.1 metadata automatically. Each user connects with their own account.</div>` +
          `</div>` +
          `<details class="work-admin-section">` +
            `<summary>Optional server API key (instead of per-user OAuth)</summary>` +
            `<div class="work-admin-row">` +
              `<div class="work-admin-field">` +
                `<label for="waMcpAuthEnv">Env var name</label>` +
                `<input type="text" id="waMcpAuthEnv" placeholder="API_KEY_ENV" autocomplete="off" spellcheck="false">` +
              `</div>` +
              `<div class="work-admin-field">` +
                `<label for="waMcpAuthHeader">Header (optional)</label>` +
                `<input type="text" id="waMcpAuthHeader" placeholder="Authorization" autocomplete="off" spellcheck="false">` +
              `</div>` +
            `</div>` +
          `</details>` +
          `<div class="work-oauth-cb-bar">` +
            `<span>OAuth callback URL:</span><code>${esc(workOAuthRedirectURI())}</code>` +
            `<button type="button" class="work-tool-link-btn" id="btnCopyOAuthCallback">Copy</button>` +
          `</div>` +
          `<div id="waFeedback" class="work-admin-feedback" hidden></div>` +
          `<div class="work-admin-actions">` +
            `<button type="button" class="opt-btn" id="btnWorkAdminCancel">Cancel</button>` +
            `<button type="button" class="opt-btn primary" id="btnWorkAdminDiscoverMCP">Discover &amp; draft</button>` +
          `</div>`
        : '') +
      (showDetailsForm
        ? (presetObj
            ? `<button type="button" class="work-tool-link-btn work-catalog-back" id="btnWorkCatalogBack">← All integrations</button>`
            : '') +
          (workAdminState.detectNote
            ? `<div class="work-detect-banner">` +
                `<div>✓ ${esc(workAdminState.detectNote)}</div>` +
                (workAdminState.detectOutput
                  ? `<details class="work-detect-out"><summary>Install output</summary><pre class="work-admin-output">${esc(workAdminState.detectOutput)}</pre></details>`
                  : '') +
              `</div>`
            : '') +
          (!editing && workAdminState.addMode === 'manual'
            ? `<div class="work-admin-field">` +
                `<label>Starter template</label>` +
                `<div class="work-tools-tabs" role="group" aria-label="Skill template">` +
                  `<button type="button" class="work-tools-tab" data-admin-tpl="http" aria-pressed="${type === 'http'}">HTTP API</button>` +
                  `<button type="button" class="work-tools-tab" data-admin-tpl="mcp" aria-pressed="${type === 'mcp'}">Remote MCP</button>` +
                  `<button type="button" class="work-tools-tab" data-admin-tpl="cli" aria-pressed="${type === 'cli'}">CLI skill</button>` +
                  `<button type="button" class="work-tools-tab" data-admin-tpl="skill" aria-pressed="${type === 'skill'}">Guide (SKILL.md)</button>` +
                `</div>` +
              `</div>`
            : '') +
          guidedOAuthHtml +
          `<div class="work-admin-basic">` +
            `<div class="work-admin-field">` +
              `<label for="waLabel">Display name</label>` +
              `<input type="text" id="waLabel" value="${esc(initialLabel)}" placeholder="e.g. Markfile" autocomplete="off">` +
            `</div>` +
            `<div class="work-admin-field">` +
              `<label for="waDesc">Description</label>` +
              `<input type="text" id="waDesc" value="${esc(initialDesc)}" placeholder="One-line summary shown to teammates" autocomplete="off">` +
            `</div>` +
            `<div id="waMetaSummary" class="work-admin-meta-strip"></div>` +
            `<div id="waOAuthCallbackBar" class="work-oauth-cb-bar"${showOAuthHint ? '' : ' hidden'}>` +
              `<span>OAuth callback URL:</span><code>${esc(workOAuthRedirectURI())}</code>` +
              `<button type="button" class="work-tool-link-btn" id="btnCopyOAuthCallback">Copy</button>` +
            `</div>` +
          `</div>` +
          `<details class="work-admin-section" id="waAutoActions" open hidden>` +
            `<summary>Automatic actions <span class="work-admin-status" id="waAutoCount"></span></summary>` +
            `<div class="work-auto-toolbar">` +
              `<div class="work-admin-hint">Selected actions run automatically in Auto mode. Unselected actions always ask for confirmation.</div>` +
              `<div class="work-auto-bulk">` +
                `<button type="button" class="work-tool-link-btn" id="btnWorkAutoAll">Select all</button>` +
                `<button type="button" class="work-tool-link-btn" id="btnWorkAutoNone">Deselect all</button>` +
              `</div>` +
            `</div>` +
            `<div id="waAutoList"></div>` +
          `</details>` +
          `<details class="work-admin-section" id="waScriptSection">` +
            `<summary>Install / update script <span class="work-admin-status">${savedScript.trim() ? 'saved' : 'optional'}</span></summary>` +
            `<div class="work-admin-field">` +
              `<textarea id="waScript" rows="3" placeholder="curl -fsSL https://example.com/install.sh | sh" spellcheck="false">${esc(savedScript)}</textarea>` +
              `<div class="work-admin-script-row">` +
                `<label class="work-admin-check">` +
                  `<input type="checkbox" id="waRunSetup" ${initialRunSetup ? 'checked' : ''}>` +
                  `<span>Run setup script on save</span>` +
                `</label>` +
                `<button type="button" class="work-tool-link-btn" id="btnWorkAdminRedetect">Run &amp; re-detect</button>` +
              `</div>` +
              `<div class="work-admin-hint">Admin-only (never shown to teammates or the agent). Clean env with <code>$DXH_WORK_BIN_DIR</code> and <code>$DXH_WORK_SKILL_DIR</code>.</div>` +
            `</div>` +
          `</details>` +
          `<details class="work-admin-section" id="waAdvancedSection" ${openAdvanced ? 'open' : ''}>` +
            `<summary>Advanced (JSON) <span id="waJsonStatus" class="work-admin-status"></span></summary>` +
            `<div class="work-admin-field">` +
              `<div class="work-admin-label-row">` +
                `<label for="waJson">Skill config (JSON)</label>` +
                `<div class="work-admin-label-actions">` +
                  `<button type="button" class="work-tool-link-btn" id="btnWorkAdminFmt">Format</button>` +
                  `<button type="button" class="work-tool-link-btn" id="btnWorkAdminPrompt">Copy agent prompt</button>` +
                `</div>` +
              `</div>` +
              `<textarea id="waJson" class="work-admin-json" rows="14" spellcheck="false" autocomplete="off">${esc(initialJSON)}</textarea>` +
            `</div>` +
            `<details class="work-admin-section">` +
              `<summary>Field reference</summary>` +
              `<dl class="work-admin-schema">` +
                `<dt>name / label / type</dt><dd>Lowercase ID, display name, and <code>"cli"</code>, <code>"http"</code>, or <code>"skill"</code>.</dd>` +
                `<dt>command / skill</dt><dd>Executable name on server PATH (or <code>$DXH_WORK_BIN_DIR</code>) and optional <code>SKILL.md</code> path.</dd>` +
                `<dt>read_only_subcommands</dt><dd>Commands that only read data. Their results can be used in Python.</dd>` +
                `<dt>allow_subcommands</dt><dd>Routine actions such as creating a draft. Run immediately in Auto mode and ask in Ask mode.</dd>` +
                `<dt>confirm_subcommands</dt><dd>Sensitive actions such as deleting, sharing or publishing. Always ask for approval.</dd>` +
                `<dt>per_user_config / device_auth</dt><dd>Isolates each user's HOME/XDG credentials and enables browser Connect sign-in.</dd>` +
                `<dt>base_url / auth_env / endpoints</dt><dd>For <code>"http"</code>: origin URL, server env var name for token, and typed endpoint list.</dd>` +
                `<dt>read_only / rows_field</dt><dd>Mark a POST as read-only only if it never changes data. Use the response field containing a list to count returned items.</dd>` +
              `</dl>` +
            `</details>` +
          `</details>` +
          `<div id="waFeedback" class="work-admin-feedback" hidden></div>` +
          `<div class="work-admin-actions">` +
            (editing ? `<button type="button" class="work-tool-link-btn" id="btnWorkAdminRemove">Remove for everyone</button>` : '') +
            `<button type="button" class="opt-btn" id="btnWorkAdminCancel">Cancel</button>` +
            `<button type="submit" class="opt-btn primary" id="btnWorkAdminSave">${editing ? 'Save changes' : 'Publish skill'}</button>` +
          `</div>`
        : '') +
    `</form>`;

    const updateLiveStatus = (fromBasicInput = false) => {
      const stEl = $('waJsonStatus');
      const ta = $('waJson');
      if (!ta) return;
      const v = validateWorkSkillJSON(ta.value);
      renderWorkAutoActions(v.obj, ta);
      const metaEl = $('waMetaSummary');
      if (metaEl) metaEl.textContent = v.obj ? workSkillMetaText(v.obj) : '';
      const cbBar = $('waOAuthCallbackBar');
      if (cbBar) {
        const isOAuth = !hasGuidedOAuth && !!(v.obj && (v.obj.type === 'mcp' || v.obj.mcp_url || v.obj.oauth));
        cbBar.hidden = !isOAuth;
      }
      if (!fromBasicInput && v.obj) {
        const lbl = $('waLabel');
        const desc = $('waDesc');
        if (lbl && document.activeElement !== lbl) lbl.value = String(v.obj.label || v.obj.name || '');
        if (desc && document.activeElement !== desc) desc.value = String(v.obj.description || '');
      }
      if (stEl) {
        stEl.className = 'work-admin-status ' + (v.ok ? 'ok' : 'err');
        stEl.textContent = v.ok ? `✓ ${v.msg}` : v.msg;
      }
    };

    const syncBasicFieldToJSON = (field, rawVal) => {
      const ta = $('waJson');
      if (!ta) return;
      try {
        const parsed = JSON.parse(ta.value);
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return;
        const val = String(rawVal || '').trim();
        if (val) parsed[field] = val;
        else delete parsed[field];
        ta.value = JSON.stringify(parsed, null, 2);
        updateLiveStatus(true);
      } catch {}
    };

    const syncRunToggle = (scriptEdited = false) => {
      const ta = $('waScript');
      const cb = $('waRunSetup');
      const redetectBtn = $('btnWorkAdminRedetect');
      const trimmed = (ta?.value || '').trim();
      if (redetectBtn) redetectBtn.disabled = !trimmed || workAdminState.detecting || workAdminState.saving;
      if (cb) {
        if (!trimmed) {
          cb.checked = false;
          cb.disabled = true;
        } else {
          cb.disabled = false;
          if (scriptEdited && trimmed !== savedScript.trim()) {
            cb.checked = true;
          }
        }
      }
      renderWorkAdminFeedback();
    };

    wrapEl.querySelectorAll('[data-admin-addmode]').forEach(b => {
      b.onclick = () => {
        if (workAdminState.saving || workAdminState.detecting) return;
        const nextMode = b.dataset.adminAddmode || 'catalog';
        if (nextMode === workAdminState.addMode && !workAdminState.selectedPreset) return;
        const curScript = $('waScript')?.value ?? savedScript;
        workAdminState.addMode = nextMode;
        workAdminState.selectedPreset = '';
        workAdminState.editOAuthCreds = false;
        workAdminState.detected = false;
        workAdminState.detectNote = '';
        workAdminState.detectOutput = '';
        if (nextMode === 'manual') workAdminState.type = 'http';
        else if (nextMode === 'mcp') workAdminState.type = 'mcp';
        else workAdminState.type = 'cli';
        workAdminState.error = '';
        workAdminState.output = '';
        renderWorkAdminEditor(initialRec, { scriptOverride: curScript });
      };
    });

    wrapEl.querySelectorAll('[data-catalog-pick]').forEach(b => {
      b.onclick = () => {
        const id = b.dataset.catalogPick || '';
        if (!id || !WORK_OAUTH_PRESETS[id]) return;
        if (adminMap.has(id)) {
          openWorkAdminEditor(id);
          return;
        }
        workAdminState.selectedPreset = id;
        workAdminState.editOAuthCreds = false;
        workAdminState.type = 'http';
        workAdminState.error = '';
        workAdminState.output = '';
        renderWorkAdminEditor(null);
      };
    });

    $('btnWorkCatalogBack')?.addEventListener('click', () => {
      workAdminState.selectedPreset = '';
      workAdminState.editOAuthCreds = false;
      workAdminState.error = '';
      renderWorkAdminEditor(null);
    });

    $('btnWorkOAuthChangeCreds')?.addEventListener('click', () => {
      workAdminState.editOAuthCreds = true;
      workAdminState.error = '';
      renderWorkAdminEditor(initialRec, { configOverride: cfg });
      $('waOAuthClientId')?.focus();
    });

    $('btnWorkOAuthCancelCreds')?.addEventListener('click', () => {
      workAdminState.editOAuthCreds = false;
      workAdminState.error = '';
      renderWorkAdminEditor(initialRec, { configOverride: cfg });
    });

    $('btnCopyOAuthCallback')?.addEventListener('click', () => {
      const uri = workOAuthRedirectURI();
      if (navigator.clipboard?.writeText) {
        navigator.clipboard.writeText(uri)
          .then(() => showToast('Copied OAuth callback URL'))
          .catch(() => showToast('Could not copy'));
      }
    });

    $('btnWorkAdminDiscoverMCP')?.addEventListener('click', () => triggerWorkAdminDiscoverMCP(initialRec));

    wrapEl.querySelectorAll('[data-admin-tpl]').forEach(b => {
      b.onclick = () => {
        const nextType = b.dataset.adminTpl || 'cli';
        workAdminState.type = nextType;
        wrapEl.querySelectorAll('[data-admin-tpl]').forEach(btn => {
          btn.setAttribute('aria-pressed', String(btn.dataset.adminTpl === nextType));
        });
        const ta = $('waJson');
        if (ta) ta.value = JSON.stringify(WORK_SKILL_TEMPLATES[nextType] || WORK_SKILL_TEMPLATES.cli, null, 2);
        workAdminState.error = '';
        renderWorkAdminFeedback();
        updateLiveStatus();
      };
    });

    $('waLabel')?.addEventListener('input', ev => syncBasicFieldToJSON('label', ev.target.value));
    $('waDesc')?.addEventListener('input', ev => syncBasicFieldToJSON('description', ev.target.value));
    $('waJson')?.addEventListener('input', () => updateLiveStatus(false));
    $('waScript')?.addEventListener('input', () => syncRunToggle(true));
    $('waRunSetup')?.addEventListener('change', () => renderWorkAdminFeedback());
    $('btnWorkAdminDetect')?.addEventListener('click', () => triggerWorkAdminDetect(initialRec));
    $('btnWorkAdminRedetect')?.addEventListener('click', () => triggerWorkAdminDetect(initialRec));
    $('btnWorkAdminFmt')?.addEventListener('click', () => {
      const ta = $('waJson');
      if (!ta) return;
      try {
        const parsed = JSON.parse(ta.value);
        ta.value = JSON.stringify(parsed, null, 2);
        workAdminState.error = '';
      } catch (err) {
        workAdminState.error = 'Invalid JSON: ' + (err?.message || 'parse error');
      }
      renderWorkAdminFeedback();
      updateLiveStatus();
    });
    $('btnWorkAdminPrompt')?.addEventListener('click', () => {
      if (navigator.clipboard?.writeText) {
        navigator.clipboard.writeText(WORK_SKILL_AGENT_PROMPT)
          .then(() => showToast('Copied skill schema prompt for your agent'))
          .catch(() => showToast('Could not copy to clipboard'));
      } else {
        showToast('Clipboard unavailable');
      }
    });
    $('btnWorkAdminCancel')?.addEventListener('click', () => {
      resetWorkAdminEditor();
      renderWorkToolsDialog();
    });
    $('btnWorkAdminRemove')?.addEventListener('click', ev => removeWorkSkill(ev.currentTarget, workAdminState.editingName));
    $('workAdminForm')?.addEventListener('submit', ev => {
      if (awaitingDetect) {
        ev.preventDefault();
        triggerWorkAdminDetect(initialRec);
        return;
      }
      if (awaitingMcpDiscover) {
        ev.preventDefault();
        triggerWorkAdminDiscoverMCP(initialRec);
        return;
      }
      submitWorkAdminForm(ev);
    });
    syncRunToggle(false);
    if (showDetailsForm) {
      updateLiveStatus();
      if (showCredInputs) $('waOAuthClientId')?.focus();
      else if (openAdvanced) $('waJson')?.focus();
      else $('waLabel')?.focus();
    } else if (awaitingMcpDiscover) {
      $('waMcpUrl')?.focus();
    } else if (awaitingDetect) {
      $('waScript')?.focus();
    }
  }

  function triggerWorkAdminDiscoverMCP(initialRec) {
    if (workAdminState.saving || workAdminState.detecting) return;
    if (!state.connected || !state.hostOnline) {
      workAdminState.error = 'Server offline — cannot reach MCP server right now.';
      renderWorkAdminFeedback();
      return;
    }
    const mcpUrl = ($('waMcpUrl')?.value || '').trim();
    const authEnv = ($('waMcpAuthEnv')?.value || '').trim();
    const authHeader = ($('waMcpAuthHeader')?.value || '').trim();
    if (!mcpUrl) {
      workAdminState.error = 'Enter a remote MCP URL (e.g. https://mcp.linear.app/mcp).';
      renderWorkAdminFeedback();
      $('waMcpUrl')?.focus();
      return;
    }
    workAdminState.detecting = true;
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminFeedback();

    sendBgAction(
      { type: 'work_admin_discover_mcp', mcp_url: mcpUrl, auth_env: authEnv, auth_header: authHeader },
      {
        kind: 'work_admin_discover_mcp',
        timeoutMs: 30000,
        meta: { mcpUrl, initialRec },
        onTimeout: () => {
          workAdminState.detecting = false;
          workAdminState.error = 'Timed out probing MCP server — check the URL and try again.';
          renderWorkAdminFeedback();
        },
        onSendFail: () => {
          workAdminState.detecting = false;
          workAdminState.error = 'Not connected to server.';
          renderWorkAdminFeedback();
        },
      },
    );
  }

  function handleWorkAdminDiscoverMCPResult(msg, bgAct) {
    workAdminState.detecting = false;
    if (!msg.ok || !msg.integration) {
      workAdminState.error = msg.error || 'Could not discover MCP server.';
      workAdminState.output = '';
      renderWorkAdminFeedback();
      return;
    }
    const detected = msg.integration;
    workAdminState.detected = true;
    workAdminState.type = 'mcp';
    workAdminState.detectNote = String(msg.detect_note || msg.message || `Discovered ${detected.label || detected.name} — review and publish.`);
    workAdminState.detectOutput = '';
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminEditor(bgAct?.initialRec || null, {
      configOverride: detected,
      mcpUrlOverride: bgAct?.mcpUrl || detected.mcp_url || '',
    });
  }

  function triggerWorkAdminDetect(initialRec) {
    if (workAdminState.saving || workAdminState.detecting) return;
    if (!state.connected || !state.hostOnline) {
      workAdminState.error = 'Server offline — cannot run install command right now.';
      renderWorkAdminFeedback();
      return;
    }
    const setupScript = ($('waScript')?.value || '').trim();
    if (!setupScript) {
      workAdminState.error = 'Paste an install command first (e.g. curl -fsSL https://example.com/install.sh | sh).';
      renderWorkAdminFeedback();
      $('waScript')?.focus();
      return;
    }

    workAdminState.detecting = true;
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminFeedback();

    sendBgAction(
      { type: 'work_admin_detect_skill', setup_script: setupScript },
      {
        kind: 'work_admin_detect_skill',
        timeoutMs: 150000,
        meta: { script: setupScript, initialRec },
        onTimeout: () => {
          workAdminState.detecting = false;
          workAdminState.error = 'Timed out waiting for install & detect — check host logs and try again.';
          renderWorkAdminFeedback();
        },
        onSendFail: () => {
          workAdminState.detecting = false;
          workAdminState.error = 'Not connected to server.';
          renderWorkAdminFeedback();
        },
      },
    );
  }

  function handleWorkAdminDetectResult(msg, bgAct) {
    workAdminState.detecting = false;
    if (!msg.ok || !msg.integration) {
      workAdminState.error = msg.error || 'Could not detect skill from install script.';
      workAdminState.output = String(msg.message || '').trim();
      renderWorkAdminFeedback();
      return;
    }
    const detected = msg.integration;
    workAdminState.detected = true;
    workAdminState.type = detected.type || 'cli';
    workAdminState.detectNote = String(msg.detect_note || `Detected ${detected.label || detected.name} — review and publish.`);
    workAdminState.detectOutput = String(msg.message || '').trim();
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminEditor(bgAct?.initialRec || null, {
      configOverride: detected,
      scriptOverride: bgAct?.script || '',
    });
  }

  function renderWorkAdminFeedback() {
    const box = $('waFeedback');
    const saveBtn = $('btnWorkAdminSave');
    const detectBtn = $('btnWorkAdminDetect');
    const discoverMcpBtn = $('btnWorkAdminDiscoverMCP');
    const redetectBtn = $('btnWorkAdminRedetect');
    const busy = workAdminState.saving || workAdminState.detecting;
    const willRunScript = Boolean(($('waScript')?.value || '').trim() && $('waRunSetup')?.checked);
    if (detectBtn) {
      detectBtn.disabled = busy;
      detectBtn.textContent = workAdminState.detecting ? 'Installing & detecting…' : 'Install & detect';
    }
    if (discoverMcpBtn) {
      discoverMcpBtn.disabled = busy;
      discoverMcpBtn.textContent = workAdminState.detecting ? 'Discovering…' : 'Discover & draft';
    }
    if (redetectBtn) {
      redetectBtn.disabled = busy || !($('waScript')?.value || '').trim();
      redetectBtn.textContent = workAdminState.detecting ? 'Detecting…' : 'Run & re-detect';
    }
    if (saveBtn) {
      saveBtn.disabled = busy;
      if (workAdminState.saving) {
        saveBtn.textContent = workAdminState.runningScript ? 'Running setup…' : 'Saving…';
      } else if (workAdminState.editingName) {
        saveBtn.textContent = willRunScript ? 'Run script & save' : 'Save changes';
      } else {
        saveBtn.textContent = willRunScript ? 'Install & publish' : 'Publish skill';
      }
    }
    if (!box) return;
    if (workAdminState.detecting) {
      box.hidden = false;
      box.className = 'work-admin-feedback';
      box.innerHTML = '<div>Running install command and detecting skill on server…</div>';
      return;
    }
    if (workAdminState.saving) {
      box.hidden = false;
      box.className = 'work-admin-feedback';
      box.innerHTML = workAdminState.runningScript
        ? '<div>Running setup script and verifying on server…</div>'
        : '<div>Saving and verifying on server…</div>';
      return;
    }
    if (workAdminState.error) {
      box.hidden = false;
      box.className = 'work-admin-feedback error';
      box.innerHTML = `<div>${esc(workAdminState.error)}</div>` +
        (workAdminState.output ? `<pre class="work-admin-output">${esc(workAdminState.output)}</pre>` : '');
      return;
    }
    box.hidden = true;
    box.innerHTML = '';
  }

  function submitWorkAdminForm(ev) {
    ev.preventDefault();
    if (workAdminState.saving) return;
    if (!state.connected || !state.hostOnline) {
      workAdminState.error = 'Server offline — cannot save skill right now.';
      renderWorkAdminFeedback();
      return;
    }
    const rawJSON = ($('waJson')?.value || '').trim();
    let ig;
    try {
      ig = JSON.parse(rawJSON);
      if (!ig || typeof ig !== 'object' || Array.isArray(ig)) {
        throw new Error('Config must be a JSON object.');
      }
    } catch (err) {
      workAdminState.error = 'Invalid JSON: ' + (err?.message || 'parse error');
      renderWorkAdminFeedback();
      $('waJson')?.focus();
      return;
    }
    const name = String(ig.name || '').trim().toLowerCase();
    if (!name) {
      workAdminState.error = 'JSON must include a non-empty "name" field (lowercase letters, numbers, dashes).';
      renderWorkAdminFeedback();
      $('waJson')?.focus();
      return;
    }
    ig.name = name;
    const setupScript = ($('waScript')?.value || '').trim();
    const runSetup = Boolean(setupScript && $('waRunSetup')?.checked);
    const oauthClientId = ($('waOAuthClientId')?.value || '').trim();
    const oauthClientSecret = ($('waOAuthClientSecret')?.value || '').trim();

    workAdminState.saving = true;
    workAdminState.runningScript = runSetup;
    workAdminState.error = '';
    workAdminState.output = '';
    renderWorkAdminFeedback();

    const payload = {
      type: 'work_admin_save_integration',
      integration: ig,
      setup_script: setupScript,
      run_setup: runSetup,
    };
    if (oauthClientId) payload.oauth_client_id = oauthClientId;
    if (oauthClientSecret) payload.oauth_client_secret = oauthClientSecret;
    const failSave = errText => {
      workAdminState.saving = false;
      workAdminState.runningScript = false;
      workAdminState.error = errText;
      renderWorkAdminFeedback();
    };
    sendBgAction(payload, {
      kind: 'work_admin_save_integration',
      timeoutMs: 130000,
      meta: { name: ig.name, label: ig.label || ig.name },
      onTimeout: () => failSave('Timed out waiting for server setup — check host logs and try again.'),
      onSendFail: () => failSave('Not connected to server.'),
    });
  }

  function handleWorkAdminSaveResult(msg, bgAct) {
    workAdminState.saving = false;
    if (msg.ok) {
      const out = String(msg.message || '').trim();
      resetWorkAdminEditor();
      workAdminState.banner = {
        ok: true,
        text: `Published ${bgAct?.label || bgAct?.name || 'skill'} live to all users.`,
        output: out,
      };
      renderWorkToolsDialog();
      showToast(`Published ${bgAct?.label || bgAct?.name || 'skill'}`);
      return;
    }
    workAdminState.error = msg.error || 'Could not install skill';
    workAdminState.output = String(msg.message || '').trim();
    renderWorkAdminFeedback();
  }

  function removeWorkSkill(btn, name) {
    if (!name || workAdminState.saving) return;
    if (!state.connected || !state.hostOnline) { showToast('Server offline'); return; }
    if (btn.dataset.confirming !== '1') {
      btn.dataset.confirming = '1';
      btn.textContent = 'Confirm: remove for everyone';
      btn.classList.add('confirming');
      setTimeout(() => { if (btn.dataset.confirming === '1') resetWorkRemoveButton(btn); }, 4500);
      return;
    }
    delete btn.dataset.confirming;
    btn.disabled = true;
    btn.textContent = 'Removing…';
    sendBgAction(
      { type: 'work_admin_delete_integration', name },
      {
        kind: 'work_admin_delete_integration',
        timeoutMs: 15000,
        meta: { name },
        onTimeout: () => handleWorkAdminDeleteResult({ error: 'Timed out removing skill' }, { name }),
        onSendFail: () => handleWorkAdminDeleteResult({ error: 'Not connected to server' }, { name }),
      },
    );
  }

  function resetWorkRemoveButton(btn = $('btnWorkAdminRemove')) {
    if (!btn) return;
    delete btn.dataset.confirming;
    btn.disabled = false;
    btn.textContent = 'Remove for everyone';
    btn.classList.remove('confirming');
  }

  function handleWorkAdminDeleteResult(msg, bgAct) {
    resetWorkRemoveButton();
    if (msg.ok) {
      const delKey = String(bgAct?.name || '').toLowerCase();
      if (workAdminState.editingName === bgAct?.name) resetWorkAdminEditor();
      if (workDetailItem && workDetailItem.kind === 'integration' && workDetailItem.name === delKey) {
        workDetailItem = null;
        workDetailLastKey = '';
      }
      workAdminState.banner = { ok: true, text: msg.message || `Removed ${bgAct?.name || 'skill'}.` };
      renderWorkToolsDialog();
      showToast(msg.message || 'Removed skill');
    } else {
      renderWorkToolsDialog();
      showToast('Error: ' + (msg.error || 'Could not remove skill'));
    }
  }

