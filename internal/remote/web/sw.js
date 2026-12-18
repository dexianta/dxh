// dxh remote PWA Service Worker
// Network-first for app shell pages with bounded timeout + 5xx/offline fallback so Tailscale-direct
// sessions still boot cleanly when the relay is temporarily unreachable.
const CACHE_NAME = 'dxh-pwa-v53';
const SECONDARY_ASSETS = [
  // Match the version in the page so even the previous cache-first worker
  // fetches the new launcher artwork on the first navigation after an update.
  '/manifest.webmanifest?v=2',
  '/jsqr.min.js',
  '/icons/icon-180.png?v=2',
  '/icons/icon-192.png?v=2',
  '/icons/icon-512.png?v=2',
  '/icons/icon-maskable-512.png?v=2',
  '/icons/icon.svg?v=2',
];

self.addEventListener('install', event => {
  event.waitUntil((async () => {
    const cache = await caches.open(CACHE_NAME);
    let shellCached = false;
    try {
      const resp = await fetch(new Request('/', { cache: 'reload' }));
      if (resp && resp.ok) {
        await cache.put('/', resp.clone());
        shellCached = true;
      }
    } catch (_) {}
    await Promise.allSettled(SECONDARY_ASSETS.map(async asset => {
      try {
        const resp = await fetch(asset, { cache: 'reload' });
        if (resp && resp.ok) await cache.put(asset, resp);
      } catch (_) {}
    }));
    if (shellCached) {
      await self.skipWaiting();
    }
  })());
});

self.addEventListener('activate', event => {
  event.waitUntil(
    caches.keys()
      .then(keys => Promise.all(keys.filter(k => k !== CACHE_NAME).map(k => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});

self.addEventListener('fetch', event => {
  const req = event.request;
  if (req.method !== 'GET') return;

  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;

  // Never intercept WebSockets, health checks, or host API calls.
  if (url.pathname.startsWith('/ws/') || url.pathname.startsWith('/api/') || url.pathname === '/healthz') {
    return;
  }

  // Cache-first for static icons, manifest, and bundled QR decoder.
  if (url.pathname.startsWith('/icons/') || url.pathname === '/manifest.webmanifest' || url.pathname === '/apple-touch-icon.png' || url.pathname === '/jsqr.min.js') {
    event.respondWith(
      caches.match(req).then(cached => cached || fetch(req).then(resp => {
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
  if (req.mode === 'navigate' || url.pathname === '/' || url.pathname.startsWith('/r/')) {
    const forceFresh = url.searchParams.has('_r');
    event.respondWith((async () => {
      const cached = await caches.match('/');
      const networkPromise = fetch(req).then(resp => {
        if (resp && resp.ok) {
          const copy = resp.clone();
          caches.open(CACHE_NAME).then(c => c.put('/', copy)).catch(() => {});
        }
        return resp;
      }).catch(() => null);

      if (!cached) {
        const resp = await networkPromise;
        return resp || new Response('Offline — open again when connected to relay.', {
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
