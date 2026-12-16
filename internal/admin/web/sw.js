'use strict';
// sparekey service worker: shows push notifications for calls waiting for
// approval (and new suggestions, if chosen). It caches nothing.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('push', (e) => {
  let n = {};
  try { n = e.data ? e.data.json() : {}; } catch { n = { title: 'sparekey', body: e.data ? e.data.text() : '' }; }
  const url = typeof n.url === 'string' && n.url.startsWith('/') && !n.url.startsWith('//') ? n.url : '/';
  e.waitUntil(self.registration.showNotification(String(n.title || 'sparekey').slice(0, 120), {
    body: String(n.body || '').slice(0, 300),
    tag: String(n.tag || 'sparekey'),
    renotify: true,
    icon: 'favicon.svg',
    data: { url },
  }));
});

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const url = new URL(e.notification.data?.url || '/', self.registration.scope).href;
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    for (const w of wins) {
      if (new URL(w.url).origin === self.location.origin) {
        await w.focus();
        if ('navigate' in w) await w.navigate(url).catch(() => {});
        return;
      }
    }
    await self.clients.openWindow(url);
  })());
});
