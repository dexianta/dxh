// dxh remote PWA Service Worker
// Network-first for app shell pages with offline fallback; never caches WebSockets or APIs.
const CACHE_NAME = 'dxh-pwa-v29';
const SHELL_ASSETS = [
  '/',
  '/manifest.webmanifest',
  '/jsqr.min.js',
  '/icons/icon-180.png',
  '/icons/icon-192.png',
  '/icons/icon-512.png',
  '/icons/icon.svg',
];

self.addEventListener('install', event => {
  event.waitUntil(
    caches.open(CACHE_NAME)
      .then(cache => cache.addAll(SHELL_ASSETS))
      .catch(() => {})
      .then(() => self.skipWaiting())
  );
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

  // Network-first for HTML navigations (/ and /r/*) with cached app-shell fallback when offline.
  if (req.mode === 'navigate' || url.pathname === '/' || url.pathname.startsWith('/r/')) {
    event.respondWith(
      fetch(req)
        .then(resp => {
          if (resp && resp.ok && url.pathname === '/') {
            const copy = resp.clone();
            caches.open(CACHE_NAME).then(c => c.put('/', copy)).catch(() => {});
          }
          return resp;
        })
        .catch(() => caches.match('/'))
    );
  }
});
