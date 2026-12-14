// dxh remote PWA Service Worker
// Network-first for app shell pages with bounded timeout + 5xx/offline fallback so Tailscale-direct
// sessions still boot cleanly when the relay is temporarily unreachable.
const CACHE_NAME = 'dxh-pwa-v43';
const SECONDARY_ASSETS = [
  '/manifest.webmanifest',
  '/jsqr.min.js',
  '/icons/icon-180.png',
  '/icons/icon-192.png',
  '/icons/icon-512.png',
  '/icons/icon.svg',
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
        const resp = await fetch(asset);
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

  // Network-first for HTML navigations (/ and /r/*) with a 2.5s timeout and cached fallback on
  // network errors OR HTTP 5xx (e.g. relay 502/503 while Tailscale-direct is still online).
  if (req.mode === 'navigate' || url.pathname === '/' || url.pathname.startsWith('/r/')) {
    event.respondWith((async () => {
      const cached = await caches.match('/');
      const ctrl = typeof AbortController !== 'undefined' ? new AbortController() : null;
      const timer = (ctrl && cached) ? setTimeout(() => ctrl.abort(), 2500) : null;
      try {
        const resp = await fetch(req, ctrl && cached ? { signal: ctrl.signal } : undefined);
        if (timer) clearTimeout(timer);
        if (resp && resp.ok) {
          const copy = resp.clone();
          caches.open(CACHE_NAME).then(c => c.put('/', copy)).catch(() => {});
          return resp;
        }
        if (cached) return cached;
        return resp;
      } catch (_) {
        if (timer) clearTimeout(timer);
        if (cached) return cached;
        return new Response('Offline — open again when connected to relay.', {
          status: 503,
          headers: { 'Content-Type': 'text/plain; charset=utf-8' },
        });
      }
    })());
  }
});
