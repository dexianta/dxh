// The static site declares its project path. Relay pages can also live at /r/<id>.
const appBase = document.documentElement.dataset.appBase || '/';
const hosted = appBase !== '/';
const storagePrefix = hosted ? appBase : '';
const PWA_VERSION = 'v156';
const gatewayMode = !!document.head.querySelector('meta[name="dxh-gateway"][content="1"]');
function isSafeHttpURL(raw) {
  const s = String(raw || '').trim();
  if (!/^https?:\/\//i.test(s)) return false;
  try {
    const u = new URL(s);
    return u.protocol === 'http:' || u.protocol === 'https:';
  } catch (_) {
    return false;
  }
}
let gatewayCallback = null;
if (gatewayMode) {
  document.documentElement.dataset.gateway = 'portal';
  const params = new URLSearchParams(location.search);
  if (params.has('magic') || params.has('auth_error')) {
    history.replaceState({}, '', '/');
    gatewayCallback = params;
  }
} else {
  gatewayCallback = takeGatewayFragment();
}
let pendingWorkOAuthCallback = takeWorkOAuthFragment();
// Scrub OAuth codes before any other boot logic or service-worker registration.
function takeGatewayFragment() {
  // A personal relay link owns its entire fragment, including any "=" or "&".
  if (location.pathname.startsWith('/r/')) return;
  const fragment = new URLSearchParams(location.hash.slice(1));
  if (['gateway','gw_gateway','gw_code','gw_error'].some(k => fragment.has(k))) {
    history.replaceState(null, '', appBase);
    return fragment;
  }
}
function takeWorkOAuthFragment() {
  if (location.pathname.startsWith('/r/')) return null;
  const rawHash = location.hash ? location.hash.slice(1) : '';
  if (!rawHash || (!rawHash.includes('work_oauth_code=') && !rawHash.includes('work_oauth_error='))) return null;
  const p = new URLSearchParams(rawHash);
  const code = p.get('work_oauth_code') || '';
  const state = p.get('work_oauth_state') || '';
  const error = p.get('work_oauth_error') || '';
  const error_description = p.get('work_oauth_error_desc') || '';
  try { history.replaceState(null, '', appBase); } catch (_) {}
  if (!code && !error) return null;
  return { code, state, error, error_description };
}
// Set the page and browser chrome before the first paint, even on offline launches.
const mobileTheme = (() => {
  const key = storagePrefix + 'dxh_mobile_theme_v1';
  const names = new Map([
    ['system', 'Follow device'], ['midnight', 'Midnight'], ['daylight', 'Daylight'],
    ['ember', 'Ember'], ['paper', 'Paper'], ['emerald', 'Emerald'], ['plum', 'Plum'],
  ]);
  const light = matchMedia('(prefers-color-scheme: light)');
  const root = document.documentElement;
  const chromeColor = document.querySelector('meta[name="theme-color"]');
  let choice = 'system';
  function apply(value) {
    choice = names.has(value) ? value : 'system';
    root.dataset.theme = choice === 'system' ? (light.matches ? 'daylight' : 'midnight') : choice;
    chromeColor.content = getComputedStyle(root).getPropertyValue('--surface').trim();
  }
  let saved;
  try { saved = localStorage.getItem(key); } catch (_) {}
  apply(saved);
  light.addEventListener('change', () => { if (choice === 'system') apply(choice); });
  return {
    names, get choice() { return choice; },
    select(value) {
      apply(value);
      try { localStorage.setItem(key, choice); } catch (_) {}
    },
  };
})();
// The face for headlines and reading text. Code, labels and controls are always mono.
const readingFont = (() => {
  const key = storagePrefix + 'dxh_mobile_font_v1';
  const names = new Map([['mono', 'Mono'], ['serif', 'Serif']]);
  const root = document.documentElement;
  const apply = value => { root.dataset.font = names.has(value) ? value : 'mono'; };
  let saved;
  try { saved = localStorage.getItem(key); } catch (_) {}
  apply(saved);
  return {
    names, get choice() { return root.dataset.font; },
    select(value) {
      apply(value);
      try { localStorage.setItem(key, root.dataset.font); } catch (_) {}
    },
  };
})();
