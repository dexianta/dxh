// dxh remote PWA Service Worker
// Network-first for app shell pages with bounded timeout + 5xx/offline fallback so Tailscale-direct
// sessions still boot cleanly when the relay is temporarily unreachable.
const BASE = new URL(self.registration.scope).pathname;
const PREFIX = BASE === '/' ? '' : BASE;
const CACHE_NAME = PREFIX + 'dxh-pwa-v156';
const SECONDARY_ASSETS = [
  // Match the version in the page so even the previous cache-first worker
  // fetches the new launcher artwork on the first navigation after an update.
  '/manifest.webmanifest?v=5',
  '/jsqr.min.js',
  '/icons/icon-180.png?v=5',
  '/icons/icon-192.png?v=5',
  '/icons/icon-512.png?v=5',
  '/icons/icon-maskable-512.png?v=5',
  '/icons/icon.svg?v=5',
].map(path => BASE + path.slice(1));

self.addEventListener('install', event => {
  event.waitUntil((async () => {
    const cache = await caches.open(CACHE_NAME);
    let shellCached = false;
    try {
      const resp = await fetch(new Request(BASE, { cache: 'reload' }));
      if (resp && resp.ok) {
        await cache.put(BASE, resp.clone());
        shellCached = true;
      }
    } catch (_) {}
    await Promise.allSettled(SECONDARY_ASSETS.map(async asset => {
      try {
        const resp = await fetch(asset, { cache: 'reload' });
        if (resp && resp.ok) await cache.put(asset, resp);
      } catch (_) {}
    }));
    if (!shellCached) throw new Error('DXH shell unavailable');
    await self.skipWaiting();
  })());
});

self.addEventListener('activate', event => {
  event.waitUntil(
    caches.keys()
      .then(keys => Promise.all(keys.filter(k => k.startsWith(PREFIX + 'dxh-pwa-v') && k !== CACHE_NAME).map(k => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});

self.addEventListener('fetch', event => {
  const req = event.request;
  if (req.method !== 'GET') return;

  const url = new URL(req.url);
  if (url.origin !== self.location.origin || !url.pathname.startsWith(BASE)) return;
  const path = url.pathname.slice(BASE.length - 1);

  // Never intercept WebSockets, health checks, OAuth callbacks, or host API calls.
  if (path.startsWith('/ws/') || path.startsWith('/api/') || path === '/healthz' || path === '/oauth/callback') {
    return;
  }

  // Never cache or substitute a shell for an authentication callback.
  if (url.searchParams.has('magic') || url.searchParams.has('auth_error')) return;

  // Cache-first for static icons, manifest, and bundled QR decoder.
  if (path.startsWith('/icons/') || path === '/manifest.webmanifest' || path === '/apple-touch-icon.png' || path === '/jsqr.min.js') {
    event.respondWith(
      caches.match(req, { cacheName: CACHE_NAME }).then(cached => cached || fetch(req).then(resp => {
        if (resp && resp.ok) {
          const copy = resp.clone();
          caches.open(CACHE_NAME).then(c => c.put(req, copy)).catch(() => {});
        }
        return resp;
      }))
    );
    return;
  }

  // Fast network-first for HTML navigations (/ and /r/*): if cached, race network against
  // a crisp 450ms budget so cold PWA launches open sub-second on mobile while still updating
  // the cached shell in the background. Explicit ?_r= reloads wait up to 3s for fresh HTML.
  if (path === '/' || path === '/index.html' || (BASE === '/' && path.startsWith('/r/'))) {
    const forceFresh = url.searchParams.has('_r');
    // Reload checks reachability before dropping the old cache. Never turn
    // an offline probe into a successful response from that same cache.
    if (forceFresh && req.mode !== 'navigate') return;
    event.respondWith((async () => {
      const isRootShell = path === '/' || path === '/index.html';
      const cached = await caches.match(BASE, { cacheName: CACHE_NAME });
      const networkPromise = fetch(req).then(resp => {
        // Only the root shell updates the cached BASE document so legacy /r/{id} responses
        // never overwrite an account-mode shell (or vice versa).
        if (isRootShell && resp && resp.ok) {
          const copy = resp.clone();
          caches.open(CACHE_NAME).then(c => c.put(BASE, copy)).catch(() => {});
        }
        return resp;
      }).catch(() => null);

      if (!cached) {
        const resp = await networkPromise;
        return resp || new Response('Offline — open DXH again when connected.', {
          status: 503,
          headers: { 'Content-Type': 'text/plain; charset=utf-8' },
        });
      }

      const budgetMs = forceFresh ? 3000 : 450;
      const raced = await Promise.race([
        networkPromise,
        new Promise(resolve => setTimeout(() => resolve(null), budgetMs)),
      ]);
      if (raced && raced.ok) return raced;
      return cached;
    })());
  }
});
