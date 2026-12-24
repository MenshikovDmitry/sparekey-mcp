'use strict';
// sparekey service worker: shows push notifications for calls waiting for
// approval (and new suggestions, if chosen). It caches nothing.
//
// A "needs approval" notification has buttons where the browser supports
// them (Chrome, Edge, Firefox 152+; Safari shows a plain notification):
// Allow once and Deny answer on the spot with this browser's sign-in, Review
// opens that request's page. Allow once is offered only when the notification
// shows the whole call (no query or body, path not cut off); otherwise it is
// Review and Deny. Browsers show two buttons at most.
//
// The title says what the call does (the agent's summary, or sparekey's own
// reading); the body says who asks on which service and carries the real
// method and path.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

const APPROVAL = /^ap_[a-z0-9]+$/;

self.addEventListener('push', (e) => {
  let n = {};
  try { n = e.data ? e.data.json() : {}; } catch { n = { title: 'sparekey', body: e.data ? e.data.text() : '' }; }
  const url = typeof n.url === 'string' && n.url.startsWith('/') && !n.url.startsWith('//') ? n.url : '/';
  const approval = typeof n.approval === 'string' && APPROVAL.test(n.approval) ? n.approval : '';
  const opts = {
    body: String(n.body || '').slice(0, 300),
    tag: String(n.tag || 'sparekey'),
    renotify: true,
    icon: 'favicon.svg',
    data: { url, approval },
  };
  if (approval) {
    // Stay on screen until answered (Chrome and Edge; Firefox on Windows).
    opts.requireInteraction = true;
    opts.actions = n.whole === true
      ? [{ action: 'allow', title: 'Allow once' }, { action: 'deny', title: 'Deny' }]
      : [{ action: 'open', title: 'Review' }, { action: 'deny', title: 'Deny' }];
  } else if (opts.tag === 'test') {
    // The test shows a button too, so the user can see whether this
    // browser draws them (Android shows them once the notification is
    // expanded).
    opts.actions = [{ action: 'open', title: 'Open sparekey' }];
  }
  e.waitUntil(self.registration.showNotification(String(n.title || 'sparekey').slice(0, 120), opts));
});

// openPage shows url in a sparekey window. It reuses a window this worker
// controls (navigate only works on those), and otherwise opens a new one:
// on Android an old tab can be uncontrolled or discarded, and focusing or
// navigating it fails, which used to leave the user on the old page.
async function openPage(url) {
  const href = new URL(url || '/', self.registration.scope).href;
  const wins = await self.clients.matchAll({ type: 'window' });
  for (const w of wins) {
    if (new URL(w.url).origin !== self.location.origin) continue;
    try {
      const nw = w.url === href ? w : await w.navigate(href);
      if (nw) { await nw.focus(); return; }
    } catch { /* try the next window, then a new one */ }
  }
  await self.clients.openWindow(href);
}

// decide allows or denies the call with this browser's sign-in. If that
// fails (signed out, session expired, already decided, offline), it opens
// the request's page instead, where the user sees why.
async function decide(note, approve) {
  const { approval, url } = note.data || {};
  try {
    const r = await fetch(new URL(`/api/approvals/${approval}/${approve ? 'approve' : 'deny'}`, self.registration.scope), {
      method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: '{}',
    });
    if (r.ok) {
      const what = String(note.title || '').replace(/\?$/, '');
      await self.registration.showNotification((approve ? 'Allowed: ' : 'Denied: ') + what, {
        body: note.body, tag: note.tag, icon: 'favicon.svg', data: { url: '/#/approvals' },
      });
      return;
    }
  } catch { /* fall through and open the page */ }
  await openPage(url);
}

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const d = e.notification.data || {};
  if ((e.action === 'allow' || e.action === 'deny') && d.approval) e.waitUntil(decide(e.notification, e.action === 'allow'));
  else e.waitUntil(openPage(d.url));
});
