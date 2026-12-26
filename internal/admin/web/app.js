'use strict';
// sparekey admin UI: no framework, no build step. All data goes into the DOM
// via textContent, never innerHTML.

const $ = (s) => document.querySelector(s);
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'class') el.className = v;
    else if (k === 'value') el.value = v;
    else if (k === 'checked') el.checked = !!v;
    else if (k === 'style') el.style.cssText = v; // CSP blocks style attributes, not CSSOM
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const c of kids.flat()) if (c != null && c !== false) el.append(c instanceof Node ? c : String(c));
  return el;
}
// A hover popup that isn't clipped by scrolling tables: one fixed box, placed
// under whatever element shows it. Text only (textContent), never markup.
function hoverTip(el, lines) {
  const box = () => document.getElementById('tip') || document.body.appendChild(h('div', { id: 'tip', class: 'tip', role: 'tooltip', hidden: true }));
  const show = () => {
    const t = box(); t.replaceChildren(...lines()); t.hidden = false;
    const r = el.getBoundingClientRect(), w = Math.min(340, innerWidth - 16);
    t.style.maxWidth = w + 'px';
    t.style.left = Math.max(8, Math.min(r.left, innerWidth - w - 8)) + 'px';
    t.style.top = (r.bottom + 6 + t.offsetHeight > innerHeight ? r.top - t.offsetHeight - 6 : r.bottom + 6) + 'px';
    el.setAttribute('aria-describedby', 'tip');
  };
  const hide = () => { const t = document.getElementById('tip'); if (t) t.hidden = true; el.removeAttribute('aria-describedby'); };
  el.addEventListener('mouseenter', show); el.addEventListener('focus', show);
  el.addEventListener('mouseleave', hide); el.addEventListener('blur', hide);
  return el;
}
// On a phone, a table marked with stack() shows each row as a card: CSS
// hides the header and labels each cell with its column (data-label).
// Rows filled in later (load, render) are labelled too.
function stack(table, cls) {
  table.classList.add('stack');
  if (cls) table.classList.add(cls);
  const label = () => {
    const heads = [...table.querySelectorAll('thead th')].map((t) => t.textContent.trim());
    for (const tr of table.querySelectorAll('tbody tr')) {
      if (tr.children.length !== heads.length) continue;
      [...tr.children].forEach((td, i) => { if (heads[i] && !td.dataset.label) td.dataset.label = heads[i]; });
    }
  };
  label();
  new MutationObserver(label).observe(table, { childList: true, subtree: true });
  return table;
}
function toast(msg, ms = 2500) { const t = $('#toast'); t.textContent = msg; t.hidden = false; clearTimeout(t._t); t._t = setTimeout(() => t.hidden = true, ms); }
const fmtTime = (ms) => ms ? new Date(ms).toLocaleString() : '';
const ago = (ms) => {
  if (!ms) return 'never';
  const s = Math.max(0, (Date.now() - ms) / 1000);
  return s < 60 ? 'just now' : s < 3600 ? `${Math.floor(s / 60)} min ago` : s < 86400 ? `${Math.floor(s / 3600)} h ago` : `${Math.floor(s / 86400)} d ago`;
};
const fmtN = (n) => n >= 1e6 ? (n / 1e6).toFixed(1) + 'M' : n >= 1e4 ? Math.round(n / 1e3) + 'k' : n >= 1e3 ? (n / 1e3).toFixed(1) + 'k' : String(n);

// SVG elements (attributes only: the CSP blocks style attributes)
const SVGNS = 'http://www.w3.org/2000/svg';
function sv(tag, attrs, ...kids) {
  const el = document.createElementNS(SVGNS, tag);
  for (const [k, v] of Object.entries(attrs || {})) if (v != null) el.setAttribute(k, v);
  for (const c of kids.flat()) if (c != null && c !== false) el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  return el;
}
let gradSeq = 0;
function grad(stops, vertical) {
  const id = 'g' + (++gradSeq);
  return [id, sv('linearGradient', { id, x1: 0, y1: 0, x2: vertical ? 0 : 1, y2: 1 },
    ...stops.map(([o, c, a]) => sv('stop', { offset: o, 'stop-color': c, 'stop-opacity': a ?? 1 })))];
}
const COLOR = { cyan: ['#22d3ee', '#3b82f6'], lime: ['#bef264', '#65a30d'], orange: ['#fdba74', '#f97316'], rose: ['#fda4af', '#e11d48'], magenta: ['#f0abfc', '#a855f7'], gray: ['#5d6a92', '#3b4670'] };
// A ring gauge: frac 0..1 of the circle, a big label and a small one under it.
function ring(frac, color, label, sub, size = 74, title) {
  const r = size / 2 - 7, c = 2 * Math.PI * r, f = Math.max(0, Math.min(1, frac || 0));
  const [id, g] = grad([[0, COLOR[color][0]], [1, COLOR[color][1]]]);
  return sv('svg', { class: 'ring', width: size, height: size, viewBox: `0 0 ${size} ${size}`, role: 'img', 'aria-label': title || `${label} ${sub || ''}` },
    title ? sv('title', {}, title) : null,
    sv('defs', {}, g, sv('filter', { id: id + 'f', x: '-30%', y: '-30%', width: '160%', height: '160%' }, sv('feGaussianBlur', { stdDeviation: 2.2 }))),
    sv('circle', { class: 'track', cx: size / 2, cy: size / 2, r, fill: 'none', 'stroke-width': 7 }),
    f > 0 ? sv('circle', { cx: size / 2, cy: size / 2, r, fill: 'none', stroke: `url(#${id})`, 'stroke-width': 7, 'stroke-dasharray': `${c * f} ${c}`, 'stroke-linecap': 'round', transform: `rotate(-90 ${size / 2} ${size / 2})`, filter: `url(#${id}f)`, opacity: .7 }) : null,
    f > 0 ? sv('circle', { class: 'val', cx: size / 2, cy: size / 2, r, fill: 'none', stroke: `url(#${id})`, 'stroke-width': 5, 'stroke-dasharray': `${c * f} ${c}`, transform: `rotate(-90 ${size / 2} ${size / 2})` }) : null,
    sv('text', { x: size / 2, y: sub ? size / 2 - 6 : size / 2 }, label),
    sub ? sv('text', { class: 'sub', x: size / 2, y: size / 2 + 10 }, sub) : null);
}
// Status ring for a service from its latest connection test or call.
function statusRing(last, size = 74) {
  if (!last) return ring(0, 'gray', '—', 'untested', size, 'Not tested yet');
  const st = last.status, color = !st ? 'rose' : st < 300 ? 'lime' : st < 500 ? 'orange' : 'rose';
  const frac = st ? Math.max(.12, 1 - Math.min(last.ms, 3000) / 3000) : 1;
  const what = last.kind === 'probe' ? 'connection test' : 'last call';
  return ring(frac, color, st || '✕', st ? `${last.ms} ms` : 'failed', size,
    `${what} ${ago(last.ts)}: ${st ? 'HTTP ' + st : 'failed'}, ${last.ms} ms (fuller ring = faster)`);
}
const methClass = (m) => 'meth ' + (m === 'GET' || m === 'HEAD' ? '' : m === 'DELETE' ? 'm-del' : m === 'SUGGEST' ? 'm-sug' : 'm-write');
const fmtShort = (ms) => new Date(ms).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });

async function api(method, path, body, passkey) {
  const opt = { method, headers: {}, credentials: 'same-origin' };
  if (body !== undefined) { opt.headers['Content-Type'] = 'application/json'; opt.body = JSON.stringify(body); }
  if (passkey) opt.headers['X-Sparekey-Passkey'] = passkey;
  const r = await fetch(path, opt);
  const data = await r.json().catch(() => ({}));
  if (r.status === 401 && path !== '/api/login') { showLogin(); throw new Error('login required'); }
  // This step needs the user's passkey: ask for it, then send the request again.
  if (r.status === 403 && data.passkey && !passkey) return api(method, path, body, await passkeyAssert(method, path));
  if (!r.ok) throw new Error(data.error || ('HTTP ' + r.status));
  return data;
}

// ---------- passkeys ----------
// passkeyAssert signs a one-time challenge bound to this very request.
async function passkeyAssert(method, path) {
  if (!window.isSecureContext || !window.PublicKeyCredential) throw new Error('This step needs your passkey, and this browser can\'t use one here.');
  const c = await api('POST', '/api/passkeys/challenge', { action: method + ' ' + new URL(path, location.href).pathname });
  const cred = await navigator.credentials.get({ publicKey: {
    challenge: unb64u(c.challenge), rpId: c.rp_id, userVerification: 'required', timeout: 120000,
    allowCredentials: c.allow.map((id) => ({ type: 'public-key', id: unb64u(id) })) } });
  if (!cred) throw new Error('No passkey was used');
  const a = cred.response;
  return b64u(enc(JSON.stringify({ id: b64u(cred.rawId), client_data: b64u(a.clientDataJSON), auth_data: b64u(a.authenticatorData), sig: b64u(a.signature) })));
}

async function passkeyPanel() {
  const box = h('div', { class: 'panel', 'data-tour': 'account-passkeys' });
  const list = await api('GET', '/api/passkeys').catch(() => null);
  if (!list) return box;
  const usable = window.isSecureContext && window.PublicKeyCredential;
  const add = async () => {
    try {
      const name = prompt('Name this passkey', browserLabel());
      if (name === null) return;
      const b = await api('POST', '/api/passkeys/register/begin', {});
      const cred = await navigator.credentials.create({ publicKey: {
        challenge: unb64u(b.challenge), rp: { id: b.rp_id, name: b.rp_name },
        user: { id: unb64u(b.user_id), name: b.user_name, displayName: b.user_name },
        pubKeyCredParams: [-7, -8, -257].map((alg) => ({ type: 'public-key', alg })),
        excludeCredentials: b.exclude.map((id) => ({ type: 'public-key', id: unb64u(id) })),
        authenticatorSelection: { residentKey: 'preferred', userVerification: 'required' }, attestation: 'none', timeout: 120000 } });
      const r = cred && cred.response;
      if (!r || !r.getPublicKey || !r.getAuthenticatorData) throw new Error('This browser is too old to add a passkey here. Update it and try again.');
      const pub = r.getPublicKey();
      if (!pub) throw new Error('This passkey uses an algorithm sparekey can\'t check.');
      await api('POST', '/api/passkeys/register', { id: b64u(cred.rawId), client_data: b64u(r.clientDataJSON), auth_data: b64u(r.getAuthenticatorData()),
        public_key: b64u(pub), alg: r.getPublicKeyAlgorithm(), name });
      toast('Passkey added'); route();
    } catch (e) { toast(e.message, 6000); }
  };
  const del = async (x) => {
    if (!confirm(`Remove the passkey "${x.name}"?`)) return;
    try { await api('DELETE', `/api/passkeys/${x.id}`); toast('Passkey removed'); route(); } catch (e) { toast(e.message, 6000); }
  };
  box.replaceChildren(...[h('h3', {}, 'Confirm with a passkey'),
    h('p', { class: 'help' }, list.length
      ? 'On: approving calls and giving agents more access (rules, keys, switching a service on) need your passkey. Notifications show Review instead of Allow once.'
      : 'Add a passkey so approving calls and giving agents more access need your device, not just this signed-in browser. An agent driving your browser can\'t approve its own calls.'),
    ...list.map((x) => h('div', { class: 'row' }, h('span', {}, x.name), h('span', { class: 'mut' }, 'added ' + ago(x.created) + (x.last_used ? ', last used ' + ago(x.last_used) : '')),
      h('button', { class: 'sm danger', onclick: () => del(x) }, 'Remove'))),
    usable ? h('div', { class: 'row' }, h('button', { class: list.length ? 'sm' : '', onclick: add }, list.length ? 'Add another passkey' : 'Add a passkey'))
      : h('p', { class: 'mut' }, 'Passkeys need sparekey on https (or localhost) in a browser that supports them.'),
    list.length ? h('p', { class: 'mut' }, 'Lost them all? On the server run: sparekey-mcp reset-passkeys <user>') : null].filter(Boolean));
  return box;
}

// ---------- secret sealing in the browser (ECDH P-256 + HKDF-SHA256 + AES-GCM) ----------
const enc = (s) => new TextEncoder().encode(s);
const b64u = (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
const unb64u = (s) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));
let transportKey;
async function sealSecret(value, purpose) {
  if (!window.crypto || !crypto.subtle) return null; // not a secure context (plain http)
  transportKey = transportKey || await api('GET', '/api/transport-key');
  const P = { name: 'ECDH', namedCurve: 'P-256' };
  const server = await crypto.subtle.importKey('raw', unb64u(transportKey.public_key), P, false, []);
  const kp = await crypto.subtle.generateKey(P, true, ['deriveBits']);
  const shared = await crypto.subtle.deriveBits({ name: 'ECDH', public: server }, kp.privateKey, 256);
  const epk = new Uint8Array(await crypto.subtle.exportKey('raw', kp.publicKey));
  const info = enc('sparekey:transport:v1|' + purpose);
  const hk = await crypto.subtle.importKey('raw', shared, 'HKDF', false, ['deriveKey']);
  const key = await crypto.subtle.deriveKey({ name: 'HKDF', hash: 'SHA-256', salt: epk, info }, hk, { name: 'AES-GCM', length: 256 }, false, ['encrypt']);
  const nonce = crypto.getRandomValues(new Uint8Array(12));
  const ct = await crypto.subtle.encrypt({ name: 'AES-GCM', iv: nonce, additionalData: info }, key, enc(value));
  return { epk: b64u(epk), nonce: b64u(nonce), ct: b64u(ct) };
}

// ---------- login ----------
let me = null;
function setMe(m) {
  me = m;
  document.body.classList.remove('signin');
  $('#nav').hidden = false;
  const who = me?.user ? me.user.name + (me.user.role === 'admin' ? ' (admin)' : '') : '';
  document.querySelectorAll('.nav-users').forEach((e) => { e.hidden = me?.user?.role !== 'admin'; });
  document.querySelectorAll('.who').forEach((e) => { e.textContent = who; });
  showPending(me?.pending_approvals || 0);
  if (me) setTimeout(() => window.maybeStartTour?.(), 0);
}

// ---------- expiry ----------
const DAY = 86400e3;
// A short label for an expiry (unix ms, 0 = never): warns a week ahead.
function expiryChip(at) {
  if (!at) return null;
  const left = at - Date.now();
  if (left <= 0) return h('span', { class: 'chip bad', title: 'expired ' + fmtTime(at) }, 'expired');
  const when = left < DAY ? `${Math.max(1, Math.round(left / 3600e3))} h` : `${Math.round(left / DAY)} d`;
  return h('span', { class: 'chip ' + (left < 7 * DAY ? 'warn' : ''), title: 'expires ' + fmtTime(at) }, left < 7 * DAY ? `expires in ${when}` : 'until ' + new Date(at).toLocaleDateString());
}
const dateValue = (at) => { if (!at) return ''; const d = new Date(at); return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`; };
// The end of the picked day, local time.
const endOfDay = (v) => v ? new Date(v + 'T23:59:59').getTime() : 0;
// A date picker that saves an expiry: pick a day, or clear it for never.
function expiryEditor(at, save, label) {
  const inp = h('input', { type: 'date', value: dateValue(at), 'aria-label': label, min: dateValue(Date.now()) });
  const chip = h('span');
  const show = (v) => chip.replaceChildren(expiryChip(v) || h('span', { class: 'mut' }, 'never expires'));
  show(at);
  const put = async (v) => {
    try { await save(v); at = v; inp.value = dateValue(v); show(v); toast(v ? 'Expiry set to ' + new Date(v).toLocaleDateString() : 'Expiry removed'); }
    catch (e) { inp.value = dateValue(at); toast(e.message, 5000); }
  };
  inp.addEventListener('change', () => put(endOfDay(inp.value)));
  return h('span', { class: 'expiry' }, inp, h('button', { class: 'sm ghost', title: 'Never expire', onclick: () => put(0) }, 'Never'), chip);
}

// ---------- approvals badge ----------
function showPending(n) {
  const b = $('#appr-n');
  if (!b) return;
  b.hidden = !n; b.textContent = n > 99 ? '99+' : String(n);
  document.title = n ? `(${n}) sparekey` : 'sparekey';
}
let lastPending = -1;
function pollApprovals() {
  clearInterval(window._apprPoll);
  const tick = async () => {
    if (document.hidden || !me) return;
    try {
      const a = await api('GET', '/api/approvals');
      showPending(a.pending);
      if (lastPending >= 0 && a.pending > lastPending && location.hash !== '#/approvals') toast('A call is waiting for your approval');
      if (lastPending !== a.pending && location.hash === '#/approvals' && !(document.activeElement && /INPUT|SELECT/.test(document.activeElement.tagName))) route();
      lastPending = a.pending;
    } catch { /* ignore */ }
  };
  window._apprPoll = setInterval(tick, 5000);
}
function icon(paths) {
  return sv('svg', { viewBox: '0 0 24 24', 'aria-hidden': 'true' }, paths.map((p) => sv('path', { d: p.d, fill: p.fill || 'currentColor' })));
}
// The generic sign-in mark when the provider has no known logo: a person.
const PERSON = [{ d: 'M12 12a4.5 4.5 0 1 0 0-9 4.5 4.5 0 0 0 0 9Zm0 2c-4.4 0-8 2.3-8 5.2V21h16v-1.8c0-2.9-3.6-5.2-8-5.2Z', fill: '#3b82f6' }];
function logo() {
  // The header's key mark, larger.
  const t = document.querySelector('header .logo svg').cloneNode(true);
  t.setAttribute('class', 'mark'); t.querySelector('linearGradient').id = 'lg2';
  for (const e of t.querySelectorAll('[stroke]')) e.setAttribute('stroke', 'url(#lg2)');
  return t;
}
async function showLogin() {
  $('#nav').hidden = true;
  document.body.classList.add('signin');
  // A review link an agent showed the user survives the sign-in round trip.
  if (location.hash.length > 2) sessionStorage.setItem('kh_return', location.hash);
  const cfg = await api('GET', '/api/auth-config').catch(() => ({ sso: false, local: true }));
  const err = h('div', { class: 'err', role: 'alert', hidden: true });
  const card = [h('h1', {}, 'Sign in')];
  if (cfg.sso) {
    const pv = cfg.provider || {};
    card.push(h('a', { class: 'btn sso', href: '/auth/login' },
      h('span', { class: 'badge' }, icon(pv.icon?.paths || PERSON)), h('span', {}, 'Sign in with ' + (pv.name || 'your identity provider'))));
  }
  let pw;
  if (cfg.local) {
    const user = h('input', { id: 'li-user', value: cfg.sso ? '' : 'admin', autocomplete: 'username', required: true, autocapitalize: 'off', spellcheck: 'false' });
    pw = h('input', { id: 'li-pw', type: 'password', autocomplete: 'current-password', required: true });
    const btn = h('button', { class: cfg.sso ? 'wide' : 'pri wide' }, 'Log in');
    const go = async (e) => {
      e.preventDefault();
      btn.disabled = true; btn.textContent = 'Signing in…';
      try { await api('POST', '/api/login', { user: user.value, password: pw.value }); setMe(await api('GET', '/api/me')); route(); }
      catch (x) {
        err.textContent = x.message.charAt(0).toUpperCase() + x.message.slice(1) + '.';
        err.hidden = false; pw.setAttribute('aria-invalid', 'true'); pw.select();
        btn.disabled = false; btn.textContent = 'Log in';
      }
    };
    pw.addEventListener('input', () => { pw.removeAttribute('aria-invalid'); err.hidden = true; });
    if (cfg.sso) card.push(h('div', { class: 'or' }, h('span', {}, 'or use a local account')));
    card.push(h('form', { onsubmit: go },
      h('label', { for: 'li-user' }, 'User name'), user,
      h('label', { for: 'li-pw' }, 'Password'), pw, err, btn));
  } else card.push(err);
  if (!cfg.sso && !cfg.local) card.push(h('p', { class: 'mut' }, 'No way to sign in is turned on. Set SPAREKEY_OIDC_ISSUER or SPAREKEY_LOCAL_LOGIN.'));
  $('#main').replaceChildren(h('div', { class: 'signin-wrap' },
    h('div', { class: 'brand' }, logo(), h('div', { class: 'word' }, 'sparekey'),
      h('p', {}, 'Your agents call the APIs. You keep the keys.')),
    h('div', { class: 'panel box' }, ...card),
    h('p', { class: 'foot' }, h('a', { href: 'https://github.com/MenshikovDmitry/sparekey-mcp', target: '_blank', rel: 'noopener' }, 'sparekey'), ' · open source, self-hosted')));
  if (pw && !cfg.sso) pw.focus();
}

// ---------- router ----------
// While a service page is open, reload it when an agent adds suggestions.
function watchSuggestions(id, count) {
  clearInterval(window._sugPoll);
  const at = location.hash;
  window._sugPoll = setInterval(async () => {
    if (location.hash !== at || document.hidden) return;
    if (document.activeElement && /INPUT|TEXTAREA|SELECT/.test(document.activeElement.tagName)) return;
    try {
      const t = await api('GET', `/api/services/${id}/tree`);
      if ((t.suggested || []).length !== count) { toast('New suggestions from your agent'); route(); }
    } catch { /* ignore */ }
  }, 8000);
}

// Disclosures stay open across a re-render of the same page.
const openSects = new Set();
function keepOpen(d, key) {
  if (openSects.has(key)) d.open = true;
  d.addEventListener('toggle', () => { d.open ? openSects.add(key) : openSects.delete(key); });
  return d;
}

// Re-rendering the page that is already open keeps the scroll position,
// so saving something never throws the user back to the top.
let lastHash = '';
async function route() {
  clearInterval(window._sugPoll);
  let hash = location.hash || '#/services';
  if (hash === '#/keys' || hash === '#/apps') { history.replaceState(null, '', '#/access'); hash = '#/access'; }
  const same = hash === lastHash, y = window.scrollY;
  if (!same) openSects.clear();
  lastHash = hash;
  document.querySelectorAll('nav a').forEach((a) => a.classList.toggle('on', hash.startsWith(a.getAttribute('href'))));
  // On a phone, Audit log and Users sit under More: mark More when one is open.
  const more = $('#more');
  if (more) { more.open = false; more.querySelector('summary').classList.toggle('on', !!more.querySelector('a.on')); }
  const [, page, id, sub] = hash.split('/');
  try {
    if (page === 'service' && sub === 'review') await viewReview(id);
    else if (page === 'service') await viewService(id);
    else if (page === 'proposal') await viewProposal(id);
    else if (page === 'access') await viewAccess();
    else if (page === 'approvals') await viewApprovals(id);
    else if (page === 'audit') await viewAudit();
    else if (page === 'usage') await viewUsage();
    else if (page === 'users') await viewUsers();
    else if (page === 'account') await viewAccount();
    else await viewServices();
    if (same) window.scrollTo(0, y);
  } catch (e) { if (e.message !== 'login required') toast(e.message, 5000); }
}
window.addEventListener('hashchange', route);
document.addEventListener('DOMContentLoaded', () => {
  // Pick up a new notification worker after an upgrade, not just when the
  // notification settings are opened.
  if ('serviceWorker' in navigator) navigator.serviceWorker.getRegistration().then((r) => r && r.update()).catch(() => {});
  document.querySelectorAll('.logout').forEach((b) => b.addEventListener('click', async () => { await api('POST', '/api/logout', {}); me = null; showLogin(); }));
  // Close the More menu on a tap anywhere else.
  document.addEventListener('click', (e) => { const m = $('#more'); if (m?.open && !m.contains(e.target)) m.open = false; });
  api('GET', '/api/me').then((m) => {
    setMe(m);
    pollApprovals();
    const back = sessionStorage.getItem('kh_return');
    sessionStorage.removeItem('kh_return');
    if (back && back.length < 200 && (/^#\/(service|proposal)\/[A-Za-z0-9]+(\/review)?$/.test(back) || /^#\/approvals(\/ap_[a-z0-9]+)?$/.test(back)) && location.hash.length < 3) location.hash = back; else route();
  }).catch(() => {});
});

// ---------- services list ----------
async function viewServices() {
  const [svcs, use] = await Promise.all([api('GET', '/api/services'), api('GET', '/api/usage?range=7d').catch(() => null)]);
  const card = (s) => {
    const u = use?.services?.[s.name], ok = credOK(s);
    return h('a', { class: 'card' + (s.off ? ' off' : ''), href: '#/service/' + s.id },
      statusRing(u?.last),
      h('div', { class: 'body' },
        h('div', { class: 'title' }, s.name, s.off ? h('span', { class: 'chip bad' }, 'off') : null, s.pending ? h('span', { class: 'chip sug' }, `${s.pending} to review`) : null),
        h('span', { class: 'url mono' }, s.base_url),
        h('div', { class: 'chips' },
          h('span', { class: 'chip' }, (AUTH_LABEL[s.auth_type] || s.auth_type).replace(/ \(.*\)$/, '')),
          s.auth_type === 'none' ? null : h('span', { class: 'chip ' + (ok ? 'ok' : 'bad') }, ok ? 'credential set' : 'no credential'),
          s.ops_count ? h('span', { class: 'chip c' }, `${s.ops_count} ops`) : null,
          u?.calls ? h('span', { class: 'chip' }, `${fmtN(u.calls)} calls / 7d`) : null)));
  };
  const props = await proposalsPanel();
  // First run: no services and nothing proposed yet. One calm card with two
  // ways in; connecting an agent comes first because the agent does the setup.
  const first = !svcs.length && !props;
  $('#main').replaceChildren(...[
    props,
    h('div', { class: 'head' }, h('h2', {}, 'Services'), h('span', { class: 'sp' }),
      first ? null : h('button', { class: 'pri', 'data-tour': 'add-service', onclick: () => location.hash = '#/service/new' }, '+ Add service')),
    first ? await firstRun() : null,
    svcs.length ? h('div', { class: 'cards' }, ...svcs.map(card)) : null].filter(Boolean));
}

// The first-run card. Before any key or app exists it offers "Connect an
// agent"; once one does, the next step is asking that agent for a service.
async function firstRun() {
  const [ks, gs] = await Promise.all([api('GET', '/api/keys').catch(() => []), me?.oauth ? api('GET', '/api/grants').catch(() => []) : []]);
  const agents = ks.filter((k) => !k.revoked).length + gs.length;
  const agentPath = agents
    ? h('div', { class: 'path main' }, askAgent())
    : h('div', { class: 'path main' },
      h('div', { class: 'path-h' }, h('h3', {}, 'Connect an agent'), h('span', { class: 'chip ok' }, 'recommended')),
      h('p', { class: 'mut' }, 'Your agent looks up the API and sets the service up for you. You only paste the API key and approve.'),
      h('button', { class: 'pri', 'data-tour': 'first-connect-agent', onclick: () => location.hash = '#/access/connect' }, 'Connect an agent'));
  return h('div', { class: 'panel firstrun', 'data-tour': 'first-run' },
    h('h3', {}, 'Set up your first service'),
    h('div', { class: 'paths' }, agentPath,
      h('div', { class: 'path' },
        h('h3', {}, 'Add a service yourself'),
        h('p', { class: 'mut' }, 'Enter the base URL and key, then choose what agents may call.'),
        h('button', { 'data-tour': 'first-add-service', onclick: () => location.hash = '#/service/new' }, 'Add a service'))));
}

// The step after connecting an agent: a short prompt to paste into it.
const AGENT_PROMPT = 'Using sparekey, add <the API you want> with suggest_service: look up its docs, propose the endpoints you need with a note on each, and send me the review link.';
function askAgent() {
  return h('div', { class: 'askagent', 'data-tour': 'next-step' },
    h('div', { class: 'path-h' }, h('h3', {}, 'Next: ask your agent to add a service')),
    h('p', { class: 'mut' }, 'Paste this into your agent and name the API. It sends you a link where you paste the key and approve.'),
    h('div', { class: 'prompt' }, h('p', { class: 'mono', 'aria-label': 'Prompt for your agent' }, AGENT_PROMPT),
      h('button', { class: 'sm', onclick: () => { navigator.clipboard?.writeText(AGENT_PROMPT); toast('Copied'); } }, 'Copy')));
}

// Services an agent proposed. Nothing exists until the user creates it:
// Review opens the usual form, prefilled, and the agent never sees a secret.
async function proposalsPanel() {
  const list = await api('GET', '/api/service-suggestions').catch(() => []);
  if (!list.length) return null;
  const row = (x) => {
    const review = () => { sessionStorage.setItem('kh_sug', JSON.stringify(x)); location.hash = '#/service/new'; };
    const deny = async () => { try { await api('POST', `/api/service-suggestions/${x.id}/ignore`, {}); toast(`Denied ${x.name}. The agent can propose it again.`); route(); } catch (e) { toast(e.message, 5000); } };
    return h('div', { class: 'panel inset', 'data-tour': 'proposal' },
      h('div', { class: 'row' }, h('b', {}, x.name), h('span', { class: 'url mono' }, x.base_url), h('span', { class: 'sp' }),
        h('button', { class: 'sm pri', onclick: review }, 'Review'),
        h('button', { class: 'sm ghost', onclick: deny, title: 'Drop it. Nothing is remembered: the agent can propose it again.' }, 'Deny')),
      h('div', { class: 'chips' },
        x.auth_type ? h('span', { class: 'chip' }, x.auth_type + ' auth') : null,
        x.paths.length ? h('span', { class: 'chip sug' }, `${x.paths.length} ${x.paths.length === 1 ? 'path' : 'paths'}`) : null,
        h('span', { class: 'chip' }, 'from ' + x.agent)),
      x.purpose ? h('div', { class: 'why-line' }, h('span', { class: 'mut' }, 'Wants it to: '), x.purpose, h('span', { class: 'mut' }, ' (agent\'s words, unverified)')) : null,
      x.description ? h('div', {}, h('span', { class: 'mut' }, 'Agent says: '), x.description) : null,
      x.note ? h('div', { class: 'mut' }, 'Agent note (unverified): ' + x.note) : null,
      x.docs_url ? h('div', { class: 'mut mono' }, 'Docs: ' + x.docs_url) : null);
  };
  return h('div', { class: 'panel' }, h('h3', { style: 'margin-top:0' }, 'Proposed by your agents'),
    h('p', { class: 'mut' }, 'An agent asked for these APIs. Nothing is set up until you review one and add its credential.'), ...list.map(row));
}

// A review link from an agent: open the prefilled new-service form. Opening
// it changes nothing; the service exists only once the user presses Add.
async function viewProposal(id) {
  const x = (await api('GET', '/api/service-suggestions')).find((p) => p.id === id);
  if (!x) { toast('That proposal was already reviewed, or is not yours.', 5000); location.hash = '#/services'; return; }
  sessionStorage.setItem('kh_sug', JSON.stringify(x));
  await viewService('new');
}

// Does the host look like a LAN / cluster address? Used only to pre-tick a checkbox the user can change.
function privateHost(h) {
  h = h.toLowerCase();
  if (h === 'localhost' || !h.includes('.') && !h.includes(':')) return true;
  if (/\.(local|lan|internal|home\.arpa|localdomain|svc|cluster\.local)$/.test(h)) return true;
  const m = h.match(/^(\d+)\.(\d+)\.(\d+)\.(\d+)$/);
  if (m) { const [a, b] = [+m[1], +m[2]]; return a === 10 || a === 127 || (a === 172 && b >= 16 && b < 32) || (a === 192 && b === 168) || (a === 100 && b >= 64 && b < 128); }
  return /^(fc|fd|fe80|::1$)/.test(h);
}

// ---------- one service ----------
const AUTH = { bearer: ['token'], header: ['token'], query: ['token'], basic: ['username', 'password'], oauth2: ['client_id', 'client_secret'], github_app: ['app_id', 'installation_id', 'private_key'], session: ['username', 'password'], none: [] };
const AUTH_LABEL = { bearer: 'Bearer token', header: 'API key in a header', query: 'API key in the URL', basic: 'Username and password (HTTP basic)', oauth2: 'OAuth2 client ID and secret', github_app: 'GitHub App (installation token)', session: 'Log in with username and password', none: 'No credential' };
const FIELD_LABEL = { token: 'Token', username: 'Username', password: 'Password', client_id: 'Client ID', client_secret: 'Client secret', app_id: 'App ID', installation_id: 'Installation ID', private_key: 'Private key (.pem)' };
const OPTIONAL = { session: ['username'] };
const LOGIN_DEFAULT = { method: 'POST', path: '', body_type: 'json', body: '{"username":"{{username}}","password":"{{password}}"}', headers: [], token_from: 'json', token_key: 'token', send_as: 'header', send_name: 'Authorization', send_value: 'Bearer {{token}}', renew_on: [401], renew_after_s: 0 };
const credOK = (s) => (AUTH[s.auth_type] || []).every((x) => (OPTIONAL[s.auth_type] || []).includes(x) || s.secrets_set.includes(x));
const hostOf = (u) => { try { return new URL(u).host; } catch { return ''; } };
const SECURE = !!(window.crypto && crypto.subtle);
const lockLine = () => h('p', { class: 'lockline' }, SECURE ? '🔒 Encrypted in this browser before it is sent. Write-only: never shown again.' : '⚠ This page is not on https, so secrets are sent as plain JSON. Write-only: never shown again.');

// Credential inputs for one auth type. stored: field names already set.
function credInputs(type, stored = []) {
  const ins = {};
  const rows = (AUTH[type] || []).map((fld) => {
    const plain = fld === 'username' || fld === 'client_id' || fld === 'app_id' || fld === 'installation_id';
    const has = stored.includes(fld);
    // A PEM key keeps its line breaks only in a textarea.
    ins[fld] = fld === 'private_key' ? h('textarea', { class: 'mono', autocomplete: 'off', spellcheck: 'false', 'aria-label': FIELD_LABEL[fld],
      placeholder: has ? '•••••• stored, paste to replace' : '-----BEGIN RSA PRIVATE KEY-----' }) : h('input', { type: plain ? 'text' : 'password', autocomplete: plain ? 'off' : 'new-password', 'aria-label': FIELD_LABEL[fld], style: 'width:100%;max-width:420px',
      placeholder: has ? '•••••• stored, type to replace' : (OPTIONAL[type] || []).includes(fld) ? 'optional' : '' });
    return [h('label', {}, FIELD_LABEL[fld]), ins[fld]];
  });
  return { rows, ins };
}
async function saveSecrets(id, ins) {
  const done = []; done.short = [];
  for (const [fld, i] of Object.entries(ins)) {
    if (!i.value) continue;
    const env = await sealSecret(i.value, `credential:${id}:${fld}`);
    const out = await api('PUT', `/api/services/${id}/secret/${fld}`, env ? { envelope: env } : { value: i.value });
    i.value = ''; done.push(fld);
    if (out && out.short) done.short.push(fld);
  }
  return done;
}
// Secrets under 6 characters are redacted only next to their auth label,
// not everywhere, so an API that echoes them elsewhere can leak them.
const shortNote = (done) => done.short?.length ? ` ⚠ The ${done.short.map((x) => FIELD_LABEL[x].toLowerCase()).join(' and ')} is under 6 characters, so sparekey can't reliably hide it if the API echoes it back. Use a longer one if the app allows.` : '';

async function viewService(id) {
  const isNew = id === 'new';
  const tree = isNew ? null : await api('GET', `/api/services/${id}/tree`);
  const s = isNew ? { name: '', description: '', base_url: '', auth_type: 'bearer', auth_name: '', auth_prefix: '', extra_headers: [], default_headers: [], max_resp_kb: 1024, timeout_s: 30, ca_pem: '', file_urls: false, file_types: '', token_url: '', token_scope: '', token_auth: 'basic', secrets_set: [] } : tree.service;
  // A service an agent proposed: prefill the form from it, secrets excepted.
  let sug = null;
  if (isNew) { try { sug = JSON.parse(sessionStorage.getItem('kh_sug') || 'null'); } catch { sug = null; } sessionStorage.removeItem('kh_sug'); }
  const st = sug?.settings || {};
  if (sug) Object.assign(s, { name: sug.name, description: sug.description || '', base_url: sug.base_url, auth_type: AUTH[sug.auth_type] ? sug.auth_type : 'bearer',
    auth_name: st.auth_name || '', auth_prefix: st.auth_prefix || '', token_url: st.token_url || '', token_scope: st.token_scope || '', token_auth: st.token_auth || 'basic', default_headers: st.default_headers || [] });
  const lg = { ...LOGIN_DEFAULT, ...(s.login || st.login || {}) };
  const f = {};
  const inp = (k, attrs = {}) => (f[k] = h('input', { value: s[k] ?? '', ...attrs }));
  const chk = (k) => (f[k] = h('input', { type: 'checkbox', checked: s[k] }));
  f.auth_type = h('select', { 'aria-label': 'Auth', onchange: () => syncAuth() }, ...Object.keys(AUTH).map((t) => h('option', { value: t, selected: t === s.auth_type || null }, AUTH_LABEL[t])));
  f.extra_headers = h('input', { value: (s.extra_headers || []).join(', '), placeholder: 'e.g. X-Request-Id', style: 'width:100%' });
  f.default_headers = h('textarea', { class: 'mono', placeholder: 'one per line, e.g. Accept: application/vnd.api+json', 'aria-label': 'Default headers', style: 'min-height:52px' }, (s.default_headers || []).join('\n'));
  f.file_types = h('input', { value: s.file_types || '', placeholder: 'any type; or e.g. image/*, application/pdf', style: 'width:100%' });
  f.ca_pem = h('textarea', { placeholder: '-----BEGIN CERTIFICATE----- (only for a private CA)' }, s.ca_pem || '');
  inp('auth_name', { class: 'mono', placeholder: 'X-Api-Key' });
  inp('auth_prefix', { class: 'mono', placeholder: 'none', style: 'width:120px' });
  const prefixWrap = h('span', { class: 'row', style: 'margin:0' }, h('span', { class: 'mut' }, 'value prefix'), f.auth_prefix);
  const authNameRow = h('div', { style: 'display:contents' }, h('label', { id: 'an-l' }, 'Header name'), h('div', { class: 'row', style: 'margin:0' }, f.auth_name, prefixWrap));
  f.token_auth = h('select', { 'aria-label': 'How the client authenticates' }, ...[['basic', 'ID and secret as HTTP basic (usual)'], ['body', 'ID and secret in the form body']].map(([v, t]) => h('option', { value: v, selected: v === (s.token_auth || 'basic') || null }, t)));
  const tokenRow = h('div', { style: 'display:contents' },
    h('label', {}, 'Token URL'), inp('token_url', { class: 'mono', placeholder: 'https://api.example.com/oauth/token', style: 'width:100%' }),
    h('label', {}, 'Scope'), h('div', {}, inp('token_scope', { placeholder: 'leave empty for the client\'s default scopes', style: 'width:100%' }),
      h('div', { class: 'hint' }, 'Ask for everything the API offers: sparekey\'s rules are the real limit.')));
  const sel = (k, opts, v) => (f[k] = h('select', { 'aria-label': k.replace('lg_', 'login ') }, ...opts.map(([o, t]) => h('option', { value: o, selected: o === v || null }, t))));
  const lgInp = (k, v, attrs = {}) => (f['lg_' + k] = h('input', { value: v ?? '', 'aria-label': 'login ' + k, ...attrs }));
  lgInp('path', lg.path, { class: 'mono', placeholder: '/api/auth/login', style: 'width:100%' });
  const loginPathRow = h('div', { style: 'display:contents' }, h('label', {}, 'Login path'), h('div', {}, f.lg_path, h('div', { class: 'hint' }, 'below the base URL. Agents can never call it. Body and token details are under Advanced.')));
  f.lg_body = h('textarea', { class: 'mono', 'aria-label': 'login body' }, lg.body || '');
  f.lg_headers = h('textarea', { class: 'mono', placeholder: 'optional, one per line: Name: value', 'aria-label': 'login headers', style: 'min-height:40px' }, (lg.headers || []).join('\n'));
  const loginAdv = h('div', { style: 'display:contents' },
    h('label', {}, 'Login request'), h('div', { class: 'row', style: 'margin:0' }, sel('lg_method', [['POST', 'POST'], ['GET', 'GET'], ['PUT', 'PUT']], lg.method),
      sel('lg_body_type', [['json', 'JSON body'], ['form', 'form body']], lg.body_type), lgInp('query', lg.query, { class: 'mono', placeholder: 'query, optional' })),
    h('label', {}, 'Login body'), h('div', {}, f.lg_body, h('div', { class: 'hint' }, '{{username}} and {{password}} are filled in from the credential.')),
    h('label', {}, 'Login headers'), f.lg_headers,
    h('label', {}, 'Session from'), h('div', { class: 'row', style: 'margin:0' }, sel('lg_token_from', [['json', 'answer JSON'], ['cookie', 'cookie'], ['header', 'answer header']], lg.token_from),
      lgInp('token_key', lg.token_key, { class: 'mono', placeholder: 'e.g. token, session.sid or SID' })),
    h('label', {}, 'Send it as'), h('div', { class: 'row', style: 'margin:0' }, sel('lg_send_as', [['header', 'header'], ['cookie', 'cookie'], ['query', 'query param']], lg.send_as),
      lgInp('send_name', lg.send_name, { class: 'mono', placeholder: 'Authorization' }), lgInp('send_value', lg.send_value || '{{token}}', { class: 'mono', placeholder: 'Bearer {{token}}', title: 'header value; {{token}} is the session' })),
    h('label', {}, 'Log in again'), h('div', { class: 'row', style: 'margin:0' }, 'on HTTP', lgInp('renew_on', (lg.renew_on || [401]).join(', '), { style: 'width:90px' }),
      'or after', lgInp('renew_after_s', lg.renew_after_s || '', { type: 'number', style: 'width:90px', placeholder: 'never' }), 's'));
  const tokenAuthRow = h('div', { style: 'display:contents' }, h('label', {}, 'Client auth'), f.token_auth);

  // credential inputs (new service only; an existing one uses the Credential panel)
  const credBox = h('div', { style: 'display:contents' });
  let cred = { ins: {} };
  // An agent's token URL on another host than the API: the client secret goes there.
  const foreign = h('input', { type: 'checkbox' });
  const foreignRow = h('div', { style: 'display:contents' }, h('span'), h('label', { class: 'warn' }, foreign, ' ', h('span', { id: 'fr-t' })));
  const foreignNeeded = () => !!(sug && st.token_url_foreign && f.auth_type.value === 'oauth2' && f.token_url.value === st.token_url);
  const syncForeign = () => {
    foreignRow.style.display = foreignNeeded() ? 'contents' : 'none';
    foreignRow.querySelector('#fr-t').textContent = `The agent's token URL is on ${hostOf(f.token_url.value)}, not ${hostOf(f.base_url.value)}. The client secret goes there: tick if you trust it.`;
  };
  f.token_url.addEventListener('input', syncForeign);

  const syncAuth = () => {
    const t = f.auth_type.value;
    authNameRow.style.display = ['header', 'query'].includes(t) ? 'contents' : 'none';
    authNameRow.querySelector('#an-l').textContent = t === 'query' ? 'Parameter name' : 'Header name';
    f.auth_name.placeholder = t === 'query' ? 'api_key' : 'X-Api-Key';
    prefixWrap.style.display = t === 'header' ? '' : 'none';
    tokenRow.style.display = tokenAuthRow.style.display = t === 'oauth2' ? 'contents' : 'none';
    loginPathRow.style.display = loginAdv.style.display = t === 'session' ? 'contents' : 'none';
    if (isNew) { cred = credInputs(t); credBox.replaceChildren(...cred.rows.flat()); }
    syncForeign();
  };

  const lines = (v) => v.split('\n').map((x) => x.trim()).filter(Boolean);
  const collect = () => ({
    name: f.name.value, description: f.description.value, base_url: f.base_url.value, auth_type: f.auth_type.value,
    auth_name: f.auth_name.value, auth_prefix: f.auth_prefix.value, case_insensitive: f.case_insensitive.checked,
    allow_private: f.allow_private.checked, allow_http: f.allow_http.checked, ca_pem: f.ca_pem.value,
    extra_headers: f.extra_headers.value.split(',').map((x) => x.trim()).filter(Boolean),
    default_headers: lines(f.default_headers.value),
    max_resp_kb: +f.max_resp_kb.value, timeout_s: +f.timeout_s.value,
    file_urls: f.file_urls.checked, file_types: f.file_types.value,
    token_url: f.token_url.value, token_scope: f.token_scope.value, token_auth: f.token_auth.value,
    login: f.auth_type.value !== 'session' ? null : {
      method: f.lg_method.value, path: f.lg_path.value.trim(), query: f.lg_query.value.trim(), body: f.lg_body.value.trim(), body_type: f.lg_body_type.value,
      headers: lines(f.lg_headers.value),
      token_from: f.lg_token_from.value, token_key: f.lg_token_key.value.trim(), send_as: f.lg_send_as.value, send_name: f.lg_send_name.value.trim(),
      send_value: f.lg_send_as.value === 'header' ? f.lg_send_value.value.trim() : '',
      renew_on: f.lg_renew_on.value.split(/[ ,]+/).filter(Boolean).map(Number), renew_after_s: +f.lg_renew_after_s.value || 0,
    },
  });
  const save = async () => {
    try {
      await api('PUT', `/api/services/${s.id}`, collect());
      toast('Saved'); route();
    } catch (e) { toast(e.message, 5000); }
  };
  const del = async () => { if (confirm(`Delete ${s.name} and its credential and rules?`)) { await api('DELETE', `/api/services/${s.id}`); location.hash = '#/services'; } };

  // Name, http and private-network switches are filled in from the URL.
  let touched = new Set();
  const hostLine = h('div', { class: 'hint' });
  const autoFill = () => {
    let u; try { u = new URL(f.base_url.value); } catch { hostLine.textContent = ''; return; }
    const host = u.hostname.replace(/^\[|\]$/g, '');
    hostLine.replaceChildren(...(isNew ? ['The credential will be sent to ', h('b', {}, u.host), '.']
      : ['The credential goes to ', h('b', {}, u.host), '. Only the path can change: another host needs a new service.']));
    if (!touched.has('name')) f.name.value = (host.split('.')[0] || '').toLowerCase().replace(/[^a-z0-9_-]/g, '-').slice(0, 40);
    if (!touched.has('allow_http')) f.allow_http.checked = u.protocol === 'http:';
    if (!touched.has('allow_private')) f.allow_private.checked = privateHost(host);
    syncForeign();
  };
  inp('name', { placeholder: 'firefly', oninput: () => touched.add('name') });
  inp('base_url', { class: 'mono', placeholder: 'https://api.example.com/v1', oninput: autoFill, style: 'width:100%' });
  chk('allow_private'); chk('allow_http'); chk('case_insensitive'); chk('file_urls');
  inp('description', { placeholder: 'e.g. Gitea, our git server (helps the agent)', style: 'width:100%' });
  f.allow_private.addEventListener('change', () => touched.add('allow_private'));
  f.allow_http.addEventListener('change', () => touched.add('allow_http'));
  if (sug || !isNew) { touched.add('name'); autoFill(); }

  const advanced = keepOpen(h('details', { class: 'sect' }, h('summary', {}, 'Advanced', h('span', { class: 'mut' }, 'network, limits, headers, files')),
    h('div', { class: 'grid', style: 'margin-top:12px' },
      tokenAuthRow, loginAdv,
      h('label', {}, 'Network'), h('div', { class: 'row', style: 'margin:0' },
        h('label', { title: 'needed for LAN / cluster addresses; set from the URL' }, f.allow_private, ' private/LAN address'),
        h('label', {}, f.allow_http, ' allow plain http'),
        h('label', { title: 'ASP.NET / Azure DevOps route case-insensitively' }, f.case_insensitive, ' case-insensitive paths')),
      h('label', {}, 'Limits'), h('div', { class: 'row', style: 'margin:0' }, inp('max_resp_kb', { type: 'number', style: 'width:90px' }), 'KB response cap', inp('timeout_s', { type: 'number', style: 'width:70px' }), 's timeout'),
      h('label', {}, 'Default headers'), h('div', {}, f.default_headers, h('div', { class: 'hint' }, 'sent on every call unless the agent sends its own; no credentials here')),
      h('label', {}, 'Agent headers'), h('div', {}, f.extra_headers, h('div', { class: 'hint' }, 'header names agents may set, besides Accept, If-Match and the like')),
      h('label', {}, 'Files'), h('div', {},
        h('label', { title: 'agents may name a web address as the file to send; sparekey downloads it without credentials' }, f.file_urls, ' agents may send files from URLs'),
        f.file_types),
      h('label', {}, 'Private CA'), f.ca_pem)), 'advanced');
  // Where the agent says the key comes from, next to the box it goes in.
  const keyHelp = sug && (st.key_help || st.key_url) ? h('div', { style: 'display:contents' }, h('span'),
    h('div', { class: 'keyhelp' }, h('b', {}, 'Where to get it: '), st.key_help || '',
      st.key_url ? [st.key_help ? ' ' : '', h('a', { href: st.key_url, target: '_blank', rel: 'noopener noreferrer' }, `Open it on ${hostOf(st.key_url)}`)] : null,
      h('span', { class: 'mut' }, ' (the agent\'s words: check the link goes to your app)'))) : null;
  const basics = h('div', { class: 'grid' },
    h('label', {}, 'API base URL'), h('div', {}, f.base_url, hostLine),
    h('label', {}, 'Auth'), f.auth_type,
    authNameRow, tokenRow, loginPathRow, credBox, keyHelp, foreignRow,
    h('label', {}, 'Name'), h('div', { class: 'row', style: 'margin:0' }, f.name, h('span', { class: 'mut' }, 'what the agent calls it')),
    h('label', {}, 'What is it?'), f.description);

  // A proposal with paths goes on to step 2, the review of those paths.
  const create = async () => {
    if (!f.base_url.value || !/^https?:\/\//.test(f.base_url.value)) return toast('Enter the API base URL, e.g. https://api.example.com/v1', 4000);
    if (foreignNeeded() && !foreign.checked) return toast('Tick the box if you trust the token URL\'s host with the client secret, or change the token URL.', 6000);
    if (!f.name.value) autoFill();
    let out;
    try { out = await api('POST', '/api/services', collect()); } catch (e) { return toast(e.message, 6000); }
    let warn = '';
    try { warn = shortNote(await saveSecrets(out.id, cred.ins)); if (warn) toast(warn.trim(), 10000); } catch (e) { toast('Service saved, but the credential was not: ' + e.message, 6000); }
    let review = false;
    if (sug) {
      try { review = (await api('POST', `/api/service-suggestions/${sug.id}/accept`, { service_id: out.id, grant_key: false })).paths > 0; }
      catch (e) { toast('Service saved, but the proposal was not closed: ' + e.message, 6000); }
      // The agent's spec, so search lists every endpoint. Only reads the spec; allows nothing.
      const spec = (sug.settings || {}).spec_url;
      if (spec) {
        try { await api('POST', `/api/services/${out.id}/spec`, { url: spec }); }
        catch (e) { sessionStorage.setItem('kh_specerr_' + out.id, JSON.stringify({ url: spec, error: e.message })); }
      }
    }
    const pick = who.picked();
    if (pick.keys.length || pick.grants.length) {
      try { await api('POST', `/api/services/${out.id}/access`, pick); } catch (e) { toast('Service saved, but access was not given: ' + e.message, 6000); }
    }
    sessionStorage.setItem('kh_autoprobe', out.id);
    if (review) sessionStorage.setItem('kh_step2', out.id);
    location.hash = '#/service/' + out.id + (review ? '/review' : '');
  };

  const who = isNew ? accessPicker(sug?.key_id || sug?.grant_id) : null;
  // sparekey can't vet an API, so say so once where the user approves an address.
  const trustNote = isNew && !me?.trust_note_hidden ? (() => {
    const off = h('input', { type: 'checkbox' });
    const el = h('div', { class: 'panel inset trust' },
      h('div', {}, 'sparekey sends your token to the address you approve. Only add APIs you trust; sparekey can\'t check what a service does with it.'),
      h('label', { class: 'mut' }, off, ' Don\'t show again'));
    off.addEventListener('change', async () => {
      try { await api('PUT', '/api/me/trust-note', { hidden: off.checked }); if (me) me.trust_note_hidden = off.checked; } catch (e) { toast(e.message, 5000); }
    });
    return el;
  })() : null;
  const sugBox = sug ? h('div', { class: 'panel inset' },
    h('div', { class: 'row', style: 'margin:0' }, h('b', {}, `Proposed by ${sug.agent}`),
      sug.paths.length ? h('span', { class: 'chip sug' }, `${sug.paths.length} ${sug.paths.length === 1 ? 'path' : 'paths'} to review next`) : null,
      h('span', { class: 'sp' }),
      h('button', { class: 'sm ghost', title: 'Drop it. Nothing is remembered: the agent can propose it again.', onclick: async () => {
        try { await api('POST', `/api/service-suggestions/${sug.id}/ignore`, {}); toast(`Denied ${sug.name}. The agent can propose it again.`); location.hash = '#/services'; } catch (e) { toast(e.message, 5000); }
      } }, 'Deny')),
    sug.purpose ? h('div', { class: 'why-line' }, h('span', { class: 'mut' }, 'Wants it to: '), sug.purpose, h('span', { class: 'mut' }, ' (agent\'s words, unverified)')) : null,
    sug.note ? h('div', { class: 'mut' }, 'Agent note (unverified): ' + sug.note) : null,
    sug.docs_url ? h('div', { class: 'mut mono' }, 'Docs: ', h('a', { href: sug.docs_url, target: '_blank', rel: 'noopener noreferrer' }, sug.docs_url)) : null) : null;
  syncAuth();

  if (isNew) {
    const first = Object.values(cred.ins)[0];
    $('#main').replaceChildren(
      h('div', { class: 'row' }, h('a', { href: '#/services' }, '← Services')),
      sug?.paths.length ? h('div', { class: 'eyebrow' }, 'Step 1 of 2 · Connect') : null,
      h('h2', {}, sug ? `Add ${sug.name}` : 'Add a service'),
      h('div', { class: 'panel' }, sugBox, trustNote, basics, Object.keys(cred.ins).length ? lockLine() : null, who.el, advanced,
        h('div', { class: 'row', style: 'margin-top:16px' },
          h('button', { class: 'pri', onclick: create }, 'Save and check'),
          h('a', { class: 'btn', href: '#/services' }, 'Cancel'))));
    (sug && first ? first : f.base_url).focus({ preventScroll: true });
    return;
  }
  const settings = keepOpen(h('details', { class: 'sect' }, h('summary', {}, 'Settings', h('span', { class: 'mut' }, 'URL, auth type, network, limits')),
    h('div', { style: 'margin-top:12px' }, basics, advanced,
      h('div', { class: 'row', style: 'margin-top:12px' }, h('button', { class: 'pri', onclick: save }, 'Save settings'), h('button', { class: 'danger', onclick: del }, 'Delete service')))), 'settings');
  const ok = credOK(s) || s.auth_type === 'none';
  sessionStorage.removeItem('kh_step2');
  const credential = credentialPanel(s);
  $('#main').replaceChildren(...[
    h('div', { class: 'row' }, h('a', { href: '#/services' }, '← Services')),
    h('div', { class: 'head', style: 'margin-bottom:4px' }, h('h2', {}, s.name), s.off ? h('span', { class: 'chip bad' }, 'off') : null, h('span', { class: 'url mono mut' }, s.base_url),
      h('span', { class: 'sp' }), s.off ? null : h('button', { class: 'sm ghost', title: 'Agents can\'t call it until you switch it on. Rules, credential and access stay as they are.', onclick: () => switchService(s, true) }, 'Switch off')),
    s.off ? h('div', { class: 'panel off-note' }, h('div', { class: 'row', style: 'margin:0' },
      h('div', {}, h('b', {}, 'Switched off'), h('div', { class: 'mut' }, `Since ${new Date(s.off).toLocaleString()}. Agents see it as off and no call goes through. Rules, credential and access are kept.`)),
      h('span', { class: 'sp' }), h('button', { class: 'pri', onclick: () => switchService(s, false) }, 'Switch on'))) : null,
    reviewBanner(tree), ok ? null : credential, specErrorPanel(s), nextStepPanel(tree), rulesPanel(tree), ok ? credential : null,
    h('div', { class: 'sects' }, settings, keyPanel(s), specPanel(s))].filter(Boolean));
}

// Off: no agent call goes through; nothing else changes, so on is instant.
async function switchService(s, off) {
  try { await api('PUT', `/api/services/${s.id}/off`, { off }); toast(off ? `${s.name} is off: agents can't call it` : `${s.name} is on again`); route(); }
  catch (e) { toast(e.message, 5000); }
}

// ---------- credential and connection ----------
// One form: type what changed, press Save and check. The page is not
// reloaded, so nothing jumps; the check runs right after saving.
function credentialPanel(s) {
  const probe = probeRow(s);
  if (!(AUTH[s.auth_type] || []).length) return h('div', { class: 'panel' }, h('h3', {}, 'Connection'), probe);
  const stored = [...s.secrets_set];
  const { rows, ins } = credInputs(s.auth_type, stored);
  const state = h('span');
  const showState = () => state.replaceChildren(credOK({ ...s, secrets_set: stored }) ? h('span', { class: 'ok' }, '✓ credential stored') : h('span', { class: 'bad' }, 'credential not set'));
  showState();
  const btn = h('button', { class: 'pri' }, 'Save and check');
  btn.onclick = async () => {
    btn.disabled = true;
    try {
      const done = await saveSecrets(s.id, ins);
      done.forEach((x) => { if (!stored.includes(x)) stored.push(x); ins[x].placeholder = '•••••• stored, type to replace'; });
      s.secrets_set = stored; showState();
      const warn = shortNote(done);
      if (done.length) toast(`Saved ${done.map((x) => FIELD_LABEL[x].toLowerCase()).join(' and ')}.${warn}`, warn ? 10000 : 2500);
    } catch (e) { btn.disabled = false; return toast(e.message, 6000); }
    btn.disabled = false;
    probe.run();
  };
  const form = h('div', {}, h('div', { class: 'grid', style: 'margin-top:8px' }, ...rows.flat()), lockLine(), h('div', { class: 'row' }, btn));
  const body = credOK(s) ? h('details', {}, h('summary', { class: 'mut' }, 'Replace credential'), form) : form;
  const exp = h('div', { class: 'row' }, h('span', { class: 'mut' }, 'Stop using it after'),
    expiryEditor(s.cred_expires, async (v) => { await api('PUT', `/api/services/${s.id}/expiry`, { expires: v }); s.cred_expires = v; }, 'Credential expiry'),
    h('span', { class: 'mut', style: 'font-size:var(--fs-xs)' }, 'sparekey stops using it then; the key itself stays valid at the API until you revoke it there.'));
  return h('div', { class: 'panel' }, h('div', { class: 'status-line' }, h('h3', { style: 'margin:0' }, 'Credential and connection'), state, expiryChip(s.cred_expires)), body, exp, probe);
}

// ---------- per-key limits on one service ----------
// A key's own rules only narrow the service rules: a key deny blocks, and
// once a key has an allow rule here, only its allows (that the service also
// allows) get through.
// accessPicker lists agent keys and connected apps for a new service. Ones
// that see every service are shown ticked and greyed; the rest start
// unticked, except the key or connected app that proposed it.
function accessPicker(proposer) {
  const keys = [], grants = [];
  const list = h('div', { class: 'who-list' }, h('span', { class: 'mut' }, 'Loading…'));
  const line = h('div', { class: 'hint' });
  const sync = () => {
    const off = [...keys, ...grants].filter((x) => !x.box.disabled && !x.box.checked).map((x) => x.name);
    line.textContent = off.length ? `Won't see it: ${off.join(', ')}. You can change this later on Access.` : '';
  };
  const row = (x, all, kind, ticked) => {
    x.box = h('input', { type: 'checkbox', checked: all || ticked, disabled: all || null, onchange: sync });
    return h('label', { class: all ? 'who mut' : 'who', title: all ? 'Sees every service, new ones included' : '' }, x.box, ' ', x.name,
      h('span', { class: 'mut' }, ` ${kind}${all ? ', already sees every service' : ''}${x.read_only ? ', read only' : ''}${x.id === proposer ? ', proposed it' : ''}`));
  };
  (async () => {
    const [ks, gs] = await Promise.all([api('GET', '/api/keys'), me?.oauth ? api('GET', '/api/grants').catch(() => []) : []]);
    for (const k of ks.filter((k) => !k.revoked)) keys.push({ id: k.id, name: k.name, read_only: k.read_only, all: k.all_services });
    for (const g of gs) grants.push({ id: g.id, name: g.name || g.client_name, read_only: g.read_only, all: !g.services });
    const rows = [...keys.map((k) => row(k, k.all, 'agent key', k.id === proposer)), ...grants.map((g) => row(g, g.all, 'connected app', g.id === proposer))];
    list.replaceChildren(...(rows.length ? rows : [h('span', { class: 'mut' }, 'No agent keys or connected apps yet.')]));
    sync();
  })().catch((e) => list.replaceChildren(h('span', { class: 'bad' }, 'Could not load keys: ' + e.message)));
  const el = h('div', { class: 'grid', style: 'margin-top:8px' }, h('label', {}, 'Who can use it'), h('div', {}, list, line));
  const picked = () => ({
    keys: keys.filter((x) => !x.all && x.box?.checked).map((x) => x.id),
    grants: grants.filter((x) => !x.all && x.box?.checked).map((x) => x.id),
  });
  return { el, picked };
}

function keyPanel(s) {
  const box = h('div');
  const panel = keepOpen(h('details', { class: 'sect' }, h('summary', {}, 'Who can use this', h('span', { class: 'mut' }, 'agent keys and apps; narrow one key further')), box), 'who');
  const load = async () => {
    const [ks, keys] = await Promise.all([api('GET', `/api/services/${s.id}/keys`), api('GET', '/api/keys')]);
    const live = ks.filter((k) => !k.revoked);
    const apps = (await api('GET', '/api/grants').catch(() => [])).filter((g) => !g.services || g.services.includes(s.id));
    const appLine = apps.length ? h('p', { class: 'help' }, 'Connected apps that can use it: ', apps.map((g) => g.client_name + (g.read_only ? ' (read only)' : '')).join(', '), '. ', h('a', { href: '#/access' }, 'Edit on Access')) : null;
    if (!live.length) return box.replaceChildren(...[appLine, h('p', { class: 'help' }, 'No agent keys yet. ', h('a', { href: '#/access/connect' }, 'Create one on Access'))].filter(Boolean));
    const byId = Object.fromEntries(keys.map((k) => [k.id, k]));
    if (ks.some((k) => k.rules.length)) panel.open = true;
    box.replaceChildren(...[appLine, h('p', { class: 'help' }, 'The service rules are the ceiling. A key without rules here gets everything they allow. Ask makes this key wait for your OK on each call.')].filter(Boolean),
      ...live.map((k) => {
        const rows = h('div', { class: 'krules' });
        const addRow = (r) => {
          const m = h('select', { 'aria-label': 'Method' }, ...['*', 'GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((x) => h('option', { value: x, selected: x === r.method || null }, x)));
          const p = h('input', { class: 'mono', value: r.pattern, placeholder: '/items/*', 'aria-label': 'Path pattern' });
          const e = h('select', { 'aria-label': 'Effect' }, ...['allow', 'ask', 'deny'].map((x) => h('option', { value: x, selected: r.effect === x || null }, x)));
          const rm = h('button', { class: 'sm', 'aria-label': 'Remove rule', onclick: () => { [m, p, e, rm].forEach((x) => x.remove()); } }, '✕');
          rows.append(m, p, e, rm);
        };
        k.rules.forEach(addRow);
        const collect = () => {
          const out = [], el = [...rows.children];
          for (let i = 0; i + 3 < el.length; i += 4) if (el[i + 1]?.value) out.push({ method: el[i].value, pattern: el[i + 1].value.trim(), effect: el[i + 2].value });
          return out;
        };
        const save = async () => { try { await api('PUT', `/api/services/${s.id}/keys/${k.id}/rules`, collect()); toast('Saved'); load(); } catch (x) { toast(x.message, 5000); } };
        const sees = h('input', { type: 'checkbox', checked: k.sees, onchange: async (ev) => {
          const kk = byId[k.id] || { all_services: true, services: [] };
          let list;
          if (ev.target.checked) list = [...new Set([...(kk.services || []), s.id])];
          else list = kk.all_services ? (await api('GET', '/api/services')).map((x) => x.id).filter((x) => x !== s.id) : (kk.services || []).filter((x) => x !== s.id);
          const all = ev.target.checked && kk.all_services;
          try { await api('PUT', `/api/keys/${k.id}/services`, { all, services: list }); toast(ev.target.checked ? 'Key can use this service' : 'Service hidden from this key'); load(); }
          catch (x) { toast(x.message, 5000); }
        } });
        return h('div', { class: 'panel inset' },
          h('div', { class: 'row' }, h('b', {}, k.name), h('label', {}, sees, ' can use this service'),
            k.sees ? h('span', { class: 'mut' }, k.rules.some((r) => r.effect === 'allow') ? 'only its allowed paths' : k.rules.length ? 'everything but its denies and asks' : 'everything the service allows') : h('span', { class: 'mut' }, 'hidden from this key')),
          k.sees ? rows : null,
          k.sees ? h('div', { class: 'row' }, h('button', { class: 'sm', onclick: () => addRow({ method: 'GET', pattern: '', effect: 'allow' }) }, 'Add rule'), h('button', { class: 'sm pri', onclick: save }, 'Save')) : null);
      }));
  };
  panel.addEventListener('toggle', () => { if (panel.open && !box.childNodes.length) load().catch((e) => toast(e.message, 5000)); });
  load().catch(() => {});
  return panel;
}

// "Check connection": a few GETs from sparekey with the credential, one a
// second, stopping at the first clear answer. Shows the outcome, never a body.
const PROBE_DONE = { ok: 1, reachable: 1, denied: 1, fail: 1, limited: 1 };
function probeRow(s) {
  const key = 'kh_probe_path_' + s.id;
  const path = h('input', { class: 'mono', value: localStorage.getItem(key) || '', placeholder: 'optional, e.g. /user', style: 'width:200px', title: 'a GET path you know works below the base URL; sparekey also tries a few common ones',
    onkeydown: (e) => { if (e.key === 'Enter' && !btn.disabled) { e.preventDefault(); run(); } } });
  const out = h('div', { class: 'probe' });
  const btn = h('button', {}, 'Check connection');
  let stop = false;
  const tried = [];
  const details = () => tried.length ? h('details', { class: 'mut' }, h('summary', {}, `details (${tried.length} ${tried.length === 1 ? 'request' : 'requests'})`),
    h('div', { class: 'mono', style: 'font-size:12px' }, ...tried.map((r) => h('div', {}, `GET ${new URL(r.base).pathname.replace(/\/$/, '')}${r.path} · ${r.status || r.error || 'failed'}`)))) : null;
  const say = (cls, title, hint, r, ...extra) => out.replaceChildren(
    r ? statusRing({ kind: 'probe', status: r.status, ms: r.ms, ts: Date.now() }, 58) : null,
    h('div', {}, h('div', {}, h('b', { class: cls }, title)), hint ? h('div', {}, hint) : null, ...extra, details()));
  const run = async () => {
    stop = false; tried.length = 0;
    const check = path.value.trim();
    localStorage.setItem(key, check);
    const cancel = h('button', { onclick: () => { stop = true; } }, 'Cancel');
    out.replaceChildren(h('span', { class: 'mut' }, 'Checking connection… '), cancel);
    btn.disabled = true;
    try {
      const plan = await api('GET', `/api/services/${s.id}/probe-plan?path=${encodeURIComponent(check)}`);
      let r = null;
      for (let i = 0; i < plan.steps.length && !stop; i++) {
        if (plan.steps[i].kind === 'spec') break;
        r = await api('POST', `/api/services/${s.id}/probe`, { path: check, step: i });
        tried.push(r);
        if (PROBE_DONE[r.verdict]) break;
      }
      if (stop) return say('mut', 'Cancelled', '', null);
      const v = r?.verdict;
      const fix = r?.suggest_base ? h('div', { class: 'row' }, h('button', {
        onclick: async () => {
          const cur = await api('GET', `/api/services/${s.id}`);
          cur.base_url = r.suggest_base;
          try { await api('PUT', `/api/services/${s.id}`, cur); } catch (e) { return toast(e.message, 5000); }
          localStorage.setItem(key, r.path); toast('Base URL updated'); route();
        },
      }, `Use ${r.suggest_base} as the base URL`)) : null;
      if (v === 'ok' && !r.suggest_base) { path.value = r.path; localStorage.setItem(key, r.path); }
      const extra = [fix];
      if ((v === 'ok' || v === 'reachable') && !plan.has_spec && !r.suggest_base) {
        for (let i = 0; i < plan.steps.length && !stop; i++) {
          if (plan.steps[i].kind !== 'spec') continue;
          const sp = await api('POST', `/api/services/${s.id}/probe`, { path: check, step: i });
          tried.push(sp);
          if (sp.verdict === 'spec') {
            extra.push(h('div', { class: 'row' }, h('span', {}, `Found an API description at ${new URL(sp.base).pathname.replace(/\/$/, '')}${sp.path}.`),
              h('button', {
                onclick: async () => {
                  try {
                    const x = await api('POST', `/api/services/${s.id}/spec`, { probe_step: i, probe_path: check });
                    toast(`Imported ${x.operations} operations`); route();
                  } catch (e) { toast(e.message, 5000); }
                },
              }, 'Import it')));
            break;
          }
          if (sp.verdict === 'fail' || sp.verdict === 'limited') break;
        }
      }
      const at = (u) => new URL(u).pathname.replace(/\/$/, '') || '/';
      if (v === 'ok' && r.suggest_base) say('ok', 'Found the API', `It answers below ${at(r.suggest_base)}, not ${at(plan.base)}.`, r, ...extra);
      else if (v === 'ok') say('ok', 'Connected', 'The API answered and accepted the token.', r, ...extra);
      else if (v === 'reachable') say('ok', 'Server reached', r.no_token ? 'No token is set yet, so the token is not checked.' : 'The server answers; none of the paths tried needs a token, so the token is not checked yet.', r, ...extra);
      else if (v === 'denied') say('warn', r.no_token ? 'Token needed' : 'Token refused', r.no_token ? 'The API wants a token. Set it above.' : 'The API is there but refused the token. Check the token, its scopes and the auth type.', r, ...extra);
      else if (v === 'fail') say('bad', 'Can\'t connect', r.hint, r);
      else if (v === 'limited') say('warn', 'The API is rate limiting', 'Stopped checking. Try again in a minute.', r);
      else say('warn', 'Server reached, but couldn\'t find the API', 'Check the base URL (does it need a prefix such as /api/v1?), or enter a path you know above.', r);
    } catch (e) { out.replaceChildren(h('span', { class: 'bad' }, e.message)); } finally { btn.disabled = false; }
  };
  btn.onclick = run;
  if (sessionStorage.getItem('kh_autoprobe') === s.id) { sessionStorage.removeItem('kh_autoprobe'); setTimeout(run, 0); }
  const el = h('div', {}, h('div', { class: 'row' }, h('span', { class: 'mut' }, 'Check with GET'), path, btn), out);
  el.run = run;
  return el;
}

// The agent's spec_url that failed to import when the service was saved.
function specError(s) {
  let e = null;
  try { e = JSON.parse(sessionStorage.getItem('kh_specerr_' + s.id) || 'null'); } catch { e = null; }
  return e;
}
function specErrorPanel(s) {
  const e = specError(s);
  if (!e) return null;
  const drop = () => { sessionStorage.removeItem('kh_specerr_' + s.id); };
  const retry = async () => {
    try {
      const r = await api('POST', `/api/services/${s.id}/spec`, { url: e.url });
      drop(); toast(`Imported ${r.operations} operations from ${r.title || 'spec'}`, 5000); route();
    } catch (x) { sessionStorage.setItem('kh_specerr_' + s.id, JSON.stringify({ url: e.url, error: x.message })); toast(x.message, 6000); route(); }
  };
  return h('div', { class: 'panel warnbox', role: 'alert' },
    h('div', {}, h('b', {}, 'The API spec the agent gave was not imported. '), 'Search will only show allowed paths until a spec is in.'),
    h('div', { class: 'mut mono', style: 'margin-top:4px;overflow-wrap:anywhere' }, e.url),
    h('div', { class: 'bad', style: 'margin-top:4px' }, e.error),
    h('div', { class: 'row', style: 'margin-top:8px' }, h('button', { class: 'sm pri', onclick: retry }, 'Try again'),
      h('button', { class: 'sm', onclick: () => { drop(); route(); } }, 'Dismiss'),
      h('span', { class: 'mut' }, 'or import another under API spec below')));
}

function specPanel(s) {
  const url = h('input', { value: specError(s)?.url || '', placeholder: 'https://…/openapi.json (fetched without the credential)', style: 'width:100%;max-width:520px' });
  const txt = h('textarea', { placeholder: 'or paste an OpenAPI 3 / Swagger 2 document (JSON or YAML)' });
  const go = async () => {
    try {
      const r = await api('POST', `/api/services/${s.id}/spec`, url.value ? { url: url.value } : { text: txt.value });
      sessionStorage.removeItem('kh_specerr_' + s.id);
      toast(`Imported ${r.operations} operations from ${r.title || 'spec'}` + (r.server ? ` (spec server: ${r.server})` : ''), 6000); route();
    } catch (e) { toast(e.message, 5000); }
  };
  return keepOpen(h('details', { class: 'sect' }, h('summary', {}, 'API spec', h('span', { class: 'mut' }, s.ops_count ? `${s.ops_count} operations` : 'optional: lists every endpoint for you and the agent')),
    h('p', { class: 'help', style: 'margin-top:10px' }, 'Paths in the spec must be relative to the base URL.'),
    h('div', { class: 'row' }, url), txt, h('div', { class: 'row' }, h('button', { onclick: go }, 'Import'))), 'spec');
}

// ---------- empty service: point the user at their agent ----------
function nextStepPanel(tree) {
  const s = tree.service;
  watchSuggestions(s.id, (tree.suggested || []).length);
  const empty = !tree.ops.length && !tree.rules.length && !(tree.suggested || []).length;
  if (!empty) return h('div');
  const prompt = `Using sparekey, call suggest_paths for the service "${s.name}" with the API endpoints you need for <your task>. Work them out from the API docs, the source code or what you know, and give each a short note on what it does.`;
  const box = h('textarea', { class: 'mono', readonly: true, style: 'min-height:58px' }, prompt);
  return h('div', { class: 'panel next' },
    h('h3', {}, 'Next: ask your agent for the endpoints'),
    h('p', { class: 'help' }, 'Nothing is allowed yet. Paste this to your agent; its suggestions appear here for you to allow.'),
    box,
    h('div', { class: 'row' }, h('button', { onclick: async () => { try { await navigator.clipboard.writeText(prompt); toast('Copied'); } catch { box.select(); } } }, 'Copy'),
      h('details', {}, h('summary', { class: 'mut' }, 'Agent not connected?'),
        h('p', { class: 'help', style: 'margin-top:8px' }, 'Create a key or connect an app on ', h('a', { href: '#/access' }, 'Access'), `. The MCP address is ${me?.mcp_url || `http://${location.hostname}:8080/mcp`}. You can also set rules yourself below.`))));
}

// ---------- agent-suggested endpoints ----------
// On the service page the review list is only a banner; the review itself
// is its own step (#/service/<id>/review).
function reviewBanner(tree) {
  const n = (tree.suggested || []).length;
  if (!n) return null;
  return h('div', { class: 'panel banner', 'data-tour': 'review-banner' },
    h('span', { class: 'dot sug' }), h('b', {}, `${n} new ${n === 1 ? 'path' : 'paths'} waiting for you`),
    h('span', { class: 'sp' }), h('a', { class: 'btn pri', href: `#/service/${tree.service.id}/review` }, 'Review'));
}

const isRead = (m) => m === 'GET' || m === 'HEAD';
// What a path is preset to: reads go through, changes ask each time.
const presetFor = (x) => isRead(x.method) ? 'allow' : 'ask';
const pathParts = (p) => p.split(/(\{[^}]*\})/).filter(Boolean).map((x) => /^\{/.test(x) ? h('span', { class: 'param', title: 'matches any value in this segment' }, x) : x);
let reviewSeq = 0;

// Review what an agent asked for: only its paths, each with one choice.
// Allow and Ask go to the server in one call (one passkey prompt); Deny
// drops the path and nothing is remembered. Leaving allows nothing.
async function viewReview(id) {
  const tree = await api('GET', `/api/services/${id}/tree`);
  const s = tree.service, items = tree.suggested || [];
  if (!items.length) { sessionStorage.removeItem('kh_step2'); location.replace('#/service/' + id); return; }
  const fresh = sessionStorage.getItem('kh_step2') === id;
  const k = (x) => x.method + ' ' + x.path;
  const pick = new Map(items.map((x) => [k(x), presetFor(x)]));
  const askers = [...new Set(items.map((x) => x.key_name || x.agent || 'an agent'))];
  const asker = askers.length === 1 ? askers[0] : 'your agents';

  const summary = h('span', { class: 'rv-sum', 'data-tour': 'review-summary', 'aria-live': 'polite' });
  const save = h('button', { class: 'pri', 'data-tour': 'review-save' });
  const counts = () => {
    const c = { allow: 0, ask: 0, deny: 0, key: 0 };
    for (const v of pick.values()) c[v]++;
    return c;
  };
  const sumText = () => {
    const c = counts();
    return [c.allow && `${c.allow} allowed`, c.ask && `${c.ask} ask you each time`, c.key && `${c.key} for one key only`, c.deny && `${c.deny} denied`].filter(Boolean).join(', ');
  };
  const refresh = () => {
    summary.textContent = sumText();
    const changed = items.some((x) => pick.get(k(x)) !== presetFor(x));
    save.textContent = changed ? 'Save rules' : 'Approve as suggested';
  };

  const row = (x) => {
    const name = 'rv' + (++reviewSeq);
    const keyChip = h('span', { class: 'chip c', hidden: true }, `for ${x.key_name} only`);
    const radios = [['allow', 'Allow', 'Calls go through'], ['ask', 'Ask', 'Each call waits for your OK'], ['deny', 'Deny', 'Dropped from the list; the agent can ask again']].map(([v, t, tip]) => {
      const r = h('input', { type: 'radio', name, value: v, checked: pick.get(k(x)) === v, onchange: () => { pick.set(k(x), v); keyChip.hidden = true; refresh(); } });
      return h('label', { title: tip, class: 'c-' + v }, r, h('span', {}, t));
    });
    const choice = h('div', { class: 'choice', role: 'radiogroup', 'aria-label': `${x.method} ${x.path}` }, ...radios);
    let menu = null;
    if (x.key_only) {
      menu = h('details', { class: 'rv-menu' }, h('summary', { 'aria-label': `More for ${x.method} ${x.path}`, title: 'More' }, '…'),
        h('div', { class: 'menu' }, h('button', { title: 'The service rules already allow it; add it to this key\'s own list only', onclick: () => {
          pick.set(k(x), 'key'); radios.forEach((l) => { l.querySelector('input').checked = false; }); keyChip.hidden = false; menu.open = false; refresh();
        } }, `For ${x.key_name} only`)));
    }
    const why = x.purpose || x.note;
    return h('div', { class: 'rv-row' },
      h('div', { class: 'rv-what' },
        h('div', { class: 'rv-line' }, h('span', { class: methClass(x.method) }, x.method), h('span', { class: 'mono rv-path' }, ...pathParts(x.path)),
          x.method === 'DELETE' ? h('span', { class: 'chip bad' }, 'deletes data') : null, keyChip),
        why ? h('div', { class: 'rv-why', title: why }, h('span', { class: 'mut' }, 'Agent says: '), why) : h('div', { class: 'rv-why mut' }, 'No reason given'),
        askers.length > 1 ? h('div', { class: 'rv-who mut' }, 'from ' + (x.key_name || x.agent || 'an agent')) : null),
      h('div', { class: 'rv-pick' }, choice, menu));
  };
  const group = (title, hint, list) => list.length ? h('section', { class: 'rv-group' },
    h('h3', {}, title, h('span', { class: 'chip' }, String(list.length)), h('span', { class: 'mut rv-hint' }, hint)), ...list.map(row)) : null;
  const reads = items.filter((x) => isRead(x.method)), changes = items.filter((x) => !isRead(x.method));

  const done = (msg) => { sessionStorage.removeItem('kh_step2'); toast(msg, 5000); location.hash = '#/service/' + id; };
  save.onclick = async () => {
    const by = { allow: [], ask: [], deny: [], key: [] };
    for (const x of items) by[pick.get(k(x))].push({ method: x.method, path: x.path });
    const msg = 'Saved: ' + sumText() + '.';
    save.disabled = true;
    try {
      const keep = [...by.allow.map((x) => ({ ...x, effect: 'allow' })), ...by.ask.map((x) => ({ ...x, effect: 'ask' }))];
      if (keep.length) await api('POST', `/api/services/${id}/suggested/approve`, { items: keep });
      if (by.key.length) await api('POST', `/api/services/${id}/suggested/approve`, { items: by.key, key_only: true });
      if (by.deny.length) await api('POST', `/api/services/${id}/suggested/ignore`, { items: by.deny });
    } catch (e) { save.disabled = false; return toast(e.message, 6000); }
    done(msg);
  };
  const denyAll = h('button', { class: 'ghost', onclick: async () => {
    try { await api('POST', `/api/services/${id}/suggested/ignore`, { items: items.map((x) => ({ method: x.method, path: x.path })) }); }
    catch (e) { return toast(e.message, 6000); }
    done(`Denied ${items.length} ${items.length === 1 ? 'path' : 'paths'}. The agent can ask again.`);
  } }, 'Deny all');
  refresh();

  $('#main').replaceChildren(h('div', { class: 'review', 'data-tour': 'review' },
    h('div', { class: 'row' }, h('a', { href: '#/service/' + id }, '← ' + s.name)),
    fresh ? h('div', { class: 'eyebrow' }, 'Step 2 of 2 · Review rules') : null,
    h('h2', {}, fresh ? `What ${asker} may do on ${s.name}` : `Review what ${asker} asked for`),
    h('p', { class: 'help' }, 'Allow: calls go through. Ask: each call waits for your OK. Deny: dropped, the agent can ask again. Nothing changes until you save.'),
    group('Reads', 'look at data, change nothing', reads),
    group('Changes', 'create, edit or delete data', changes),
    h('div', { class: 'rv-bar' }, summary, h('span', { class: 'sp' }), denyAll, save)));
}

// ---------- rules: matching (same algorithm as the server) ----------
const segs = (p) => p.replace(/^\/+|\/+$/g, '').split('/').filter(Boolean);
const kind = (s) => s === '**' ? 1 : (s === '*' || /^\{.*\}$/.test(s)) ? 2 : 3;
function matchSpec(pat, path, fold) {
  const spec = [];
  for (let i = 0; i < pat.length; i++) {
    const k = kind(pat[i]);
    if (k === 1) { spec.push(1); return spec; }
    if (i >= path.length) return null;
    if (k === 3 && (fold ? pat[i].toLowerCase() !== path[i].toLowerCase() : pat[i] !== path[i])) return null;
    spec.push(k);
  }
  return pat.length === path.length ? spec : null;
}
function cmpSpec(a, b, am, bm, ac = 0, bc = 0) {
  for (let i = 0; i < Math.min(a.length, b.length); i++) if (a[i] !== b[i]) return a[i] - b[i];
  if (a.length !== b.length) return a.length - b.length;
  if (ac !== bc) return ac - bc;
  if ((am === '*') !== (bm === '*')) return am === '*' ? -1 : 1;
  return 0;
}
// Query conditions: "/entry.cgi?api=X&method=list" needs each name sent
// exactly once with that value (* = any value).
const splitQ = (p) => { const i = p.indexOf('?'); return i < 0 ? [p, ''] : [p.slice(0, i), p.slice(i + 1)]; };
const condWeight = (cs) => cs.length * 9 + cs.filter(([, v]) => v !== '*').length;
const conds = (pat) => { const q = splitQ(pat)[1]; return q ? q.split('&').map((kv) => { const i = kv.indexOf('='); return [kv.slice(0, i), kv.slice(i + 1)]; }) : []; };
function condsMatch(cs, q) {
  for (const [k, v] of cs) {
    const vs = q.getAll(k);
    if (vs.length !== 1 || (v !== '*' && vs[0] !== v)) return false;
    for (const name of q.keys()) if (name !== k && name.toLowerCase() === k.toLowerCase()) return false;
  }
  return true;
}
const STRICT = { allow: 0, ask: 1, deny: 2 };
function decide(rules, method, path, fold) {
  const [pp, rawQ] = splitQ(path);
  const ps = segs(pp), q = new URLSearchParams(rawQ); let best = null, bs = null, bc = 0;
  for (const r of rules) {
    if (r.method !== '*' && r.method !== method) continue;
    const sp = matchSpec(segs(splitQ(r.pattern)[0]), ps, fold); if (!sp) continue;
    const cs = conds(r.pattern); if (cs.length && !condsMatch(cs, q)) continue;
    const cw = condWeight(cs);
    if (!best) { best = r; bs = sp; bc = cw; continue; }
    const c = cmpSpec(sp, bs, r.method, best.method, cw, bc);
    if (c > 0 || (c === 0 && STRICT[r.effect] > STRICT[best.effect])) { best = r; bs = sp; bc = cw; }
  }
  return best;
}

// ---------- rules tree ----------
// One switch per row and method column. Three effects, each set on the row
// (solid knob) or inherited from a folder above (hollow knob); a folder row
// sums up every path under it and shows "mixed" when they differ. A click
// cycles inherit -> allow -> ask -> deny; on a folder it sets the whole
// folder (replacing the rules below) and comes back round to how it was.
const COLS = [['GET', ['GET']], ['POST', ['POST']], ['PUT/PATCH', ['PUT', 'PATCH']], ['DELETE', ['DELETE']]];
const ALL_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'];
const GLYPH = { allow: '✓', ask: '?', deny: '✕' };
const EFF_ORDER = ['allow', 'ask', 'deny'];
const COUNT_WORD = { allow: 'allowed', ask: 'ask', deny: 'denied' };
const STEP_NAME = (e) => e === 'restore' ? 'back to mixed' : e || 'inherit';

// A switch's face: solid (set here), hollow (inherited), mixed (glyphs of what
// is below) or a quiet dot (the API spec has no such method there).
function ruleSwitch(st) {
  if (st.none) return h('span', { class: 'sw none' + (st.chg ? ' chg' : '') }, '·');
  if (st.mixed) return h('span', { class: 'sw mix' + (st.chg ? ' chg' : '') }, ...EFF_ORDER.filter((e) => st.mixed.has(e)).map((e) => h('i', { class: 'g-' + e }, GLYPH[e])));
  return h('span', { class: `sw ${st.set ? 'x' : 'i'} ${st.eff}` + (st.chg ? ' chg' : '') }, h('span', { class: 'k' }, GLYPH[st.eff]));
}
const legendLine = () => h('div', { class: 'keyline' },
  h('span', {}, ruleSwitch({ eff: 'allow', set: true }), 'Allow'),
  h('span', {}, ruleSwitch({ eff: 'ask', set: true }), 'Ask'),
  h('span', {}, ruleSwitch({ eff: 'deny', set: true }), 'Deny'),
  h('span', { class: 'sep' }),
  h('span', {}, ruleSwitch({ eff: 'allow' }), 'from the folder above'),
  h('span', {}, ruleSwitch({ mixed: new Set(['allow', 'deny']) }), 'mixed below'));

function rulesPanel(tree) {
  const svc = tree.service;
  const copy = (rs) => rs.map((r) => ({ method: r.method, pattern: r.pattern, effect: r.effect, purpose: r.purpose || '', purpose_by: r.purpose_by || '' }));
  let base = copy(tree.rules); // what is saved
  let rules = copy(base);
  const fold = svc.case_insensitive;
  const open = new Set(['']);
  let filter = '';
  const viewKey = `sk_rules_view:${svc.id}`;
  let view = localStorage.getItem(viewKey) || 'use';
  const history = []; // undo stack, until Save rules
  let cyc = null; // a folder switch's round: { key, snap, list, pos }

  // build node map from spec ops, rule patterns, tried paths and notes
  const nodes = new Map();
  const node = (path) => {
    if (nodes.has(path)) return nodes.get(path);
    const n = { path, kids: new Set(), ops: {}, tried: {}, hits: 0, exact: false, used: false };
    nodes.set(path, n);
    if (path !== '') { const parent = path.slice(0, path.lastIndexOf('/')); node(parent).kids.add(path); }
    return n;
  };
  node('');
  const addPath = (p) => { const s = segs(splitQ(p)[0]); return node(s.length ? '/' + s.join('/') : ''); };
  // a rule with query conditions gets its own row under its path
  const addQuery = (pat) => {
    if (nodes.has(pat)) return nodes.get(pat);
    const parent = addPath(pat);
    const n = { path: pat, kids: new Set(), ops: {}, tried: {}, hits: 0, exact: true, used: false, query: true };
    nodes.set(pat, n); parent.kids.add(pat);
    return n;
  };
  for (const op of tree.ops) { const n = addPath(op.path); n.exact = true; n.ops[op.method] = op.summary || '-'; }
  for (const x of tree.notes || []) { const n = addPath(x.path); n.exact = true; n.noted = true; }
  for (const d of tree.discovered) { const n = addPath(d.path); n.exact = true; n.tried[d.method] = true; n.hits += d.hits; n.disc = true; }
  // in use: a rule, a note or a blocked call (counted as rules stand). A row
  // once shown stays (seen) until the page reloads, so it doesn't vanish
  // while you change it.
  const markRules = () => {
    for (const n of nodes.values()) n.used = !!(n.noted || n.disc);
    for (const r of rules) {
      const s = segs(splitQ(r.pattern)[0]);
      if (s[s.length - 1] === '**') { const n = addPath('/' + s.slice(0, -1).join('/')); n.folderRule = true; n.used = true; }
      else if (splitQ(r.pattern)[1]) addQuery(r.pattern).used = true;
      else { const n = addPath(r.pattern); n.exact = true; n.used = true; }
    }
    for (const n of nodes.values()) if (n.used) n.seen = true;
  };
  markRules();
  const hasSpec = tree.ops.length > 0;

  // ---- rule lookups ----
  const under = (pat, path) => { const p = splitQ(pat)[0]; return path === '' ? p.startsWith('/') : p === path || p.startsWith(path + '/'); };
  const explicitIn = (rs, m, pat) => rs.find((r) => r.method === m && r.pattern === pat) || rs.find((r) => r.method === '*' && r.pattern === pat);
  const explicit = (ms, pat, rs = rules) => { const e = ms.map((m) => explicitIn(rs, m, pat)?.effect || null); return e.every((x) => x === e[0]) ? e[0] : 'mixed'; };
  let effMemo = new Map();
  const eff = (m, probe) => {
    const key = m + '\u0001' + probe;
    if (!effMemo.has(key)) effMemo.set(key, decide(rules, m, probe, fold)?.effect || 'deny');
    return effMemo.get(key);
  };
  // a '*' rule on these patterns becomes one rule per method, so one method can change alone
  const splitStar = (ms, test) => {
    const out = [];
    for (const r of rules) {
      if (r.method !== '*' || !test(r.pattern)) { out.push(r); continue; }
      for (const m of ALL_METHODS) if (!ms.includes(m) && !rules.some((x) => x.method === m && x.pattern === r.pattern)) out.push({ ...r, method: m });
    }
    rules = out;
  };
  const changed = () => {
    const k = (rs) => JSON.stringify(rs.map((r) => [r.method, r.pattern, r.effect, r.purpose]).sort());
    return k(rules) !== k(base);
  };
  const changeCount = () => {
    const m = (rs) => new Map(rs.map((r) => [r.method + ' ' + r.pattern, r.effect + '|' + r.purpose]));
    const a = m(base), b = m(rules); let n = 0;
    for (const [k, v] of b) if (a.get(k) !== v) n++;
    for (const k of a.keys()) if (!b.has(k)) n++;
    return n;
  };
  const cellChanged = (ms, pat) => ms.some((m) => (explicitIn(rules, m, pat)?.effect || null) !== (explicitIn(base, m, pat)?.effect || null));
  const changedBelow = (ms, path) => {
    const pick = (rs) => rs.filter((r) => (ms.includes(r.method) || r.method === '*') && under(r.pattern, path)).map((r) => r.method + r.pattern + r.effect).sort().join();
    return pick(rules) !== pick(base);
  };
  const remember = () => { history.push(JSON.stringify(rules)); if (history.length > 200) history.shift(); };

  // Does this cell stand for a real endpoint? Without a spec, every cell does.
  const real = (n, m) => !hasSpec || !!n.ops[m] || !!n.tried[m] || !!explicitIn(rules, m, n.path);
  const isFolder = (n) => n.path === '' || n.kids.size > 0 || n.folderRule;
  // What applies under a folder, per method, for every real endpoint and for
  // anything not listed. Memoised per render.
  let memo = new Map();
  const below = (n, m) => {
    const key = n.path + '\u0000' + m;
    if (memo.has(key)) return memo.get(key);
    const c = { allow: 0, ask: 0, deny: 0 };
    if (isFolder(n)) c[eff(m, (n.path || '') + '/\u0000any')]++;
    if (n.exact && n.path !== '' && real(n, m)) c[eff(m, n.path)]++;
    for (const k of n.kids) { const s = below(nodes.get(k), m); for (const e of EFF_ORDER) c[e] += s[e]; }
    memo.set(key, c);
    return c;
  };
  // paths (endpoints) and paths in use under a node
  let pathsMemo = new Map(), usedMemo = new Map();
  const countPaths = (n) => {
    if (pathsMemo.has(n.path)) return pathsMemo.get(n.path);
    const ep = n.exact && n.path !== '' && !n.query; // a query rule is not a path of its own
    let t = ep ? 1 : 0, u = ep && n.used ? 1 : 0;
    for (const k of n.kids) { const [a, b] = countPaths(nodes.get(k)); t += a; u += b; }
    pathsMemo.set(n.path, [t, u]);
    return [t, u];
  };
  const usedBelow = (n) => {
    if (!usedMemo.has(n.path)) usedMemo.set(n.path, n.seen || [...n.kids].some((k) => usedBelow(nodes.get(k))));
    return usedMemo.get(n.path);
  };

  // ---- changes ----
  const commit = () => { winners = null; markRules(); render(); };
  const setRule = (ms, pat, effect) => {
    remember(); cyc = null;
    const star = rules.find((r) => r.method === '*' && r.pattern === pat);
    splitStar(ms, (p) => p === pat);
    for (const m of ms) {
      const old = rules.find((r) => r.method === m && r.pattern === pat) || star;
      rules = rules.filter((r) => r !== old);
      // A changed effect keeps what the rule is for; inherit drops the rule.
      if (effect) rules.push({ method: m, pattern: pat, effect, purpose: old?.purpose || '', purpose_by: old?.purpose_by || '' });
    }
    commit();
  };
  const PATH_CYCLE = [null, 'allow', 'ask', 'deny'];
  const nextOf = (cur, back) => PATH_CYCLE[(PATH_CYCLE.indexOf(cur === 'mixed' ? null : cur) + (back ? 3 : 1)) % 4];
  // A folder switch: allow all / ask all / deny all / reset, then back to how it was if it was mixed.
  const FOLDER_LIST = ['allow', 'ask', 'deny', null, 'restore'];
  const folderStep = (ms, n, st, back) => {
    const key = ms.join() + '|' + n.path;
    const target = (n.path || '') + '/**';
    if (!cyc || cyc.key !== key) cyc = { key, snap: JSON.stringify(rules), list: FOLDER_LIST, pos: 4, mixed: !!st.mixed };
    const c = cyc;
    c.pos = (c.pos + (back ? c.list.length - 1 : 1)) % c.list.length;
    remember();
    rules = JSON.parse(c.snap);
    const step = c.list[c.pos];
    if (step !== 'restore') {
      splitStar(ms, (p) => under(p, n.path));
      rules = rules.filter((r) => !(ms.includes(r.method) && under(r.pattern, n.path)));
      const keep = JSON.parse(c.snap).find((r) => r.pattern === target && (r.method === '*' || ms.includes(r.method)) && r.purpose);
      if (step) for (const m of ms) rules.push({ method: m, pattern: target, effect: step, purpose: keep?.purpose || '', purpose_by: keep?.purpose_by || '' });
    }
    cyc = c; // remember() and setRule cleared nothing here; keep the round going
    commit();
    return step;
  };
  const replacedBelow = (ms, n, rs = rules) => rs.filter((r) => (ms.includes(r.method) || r.method === '*') && under(r.pattern, n.path) && r.pattern !== (n.path || '') + '/**').length;
  const undo = () => { if (!history.length) return; rules = JSON.parse(history.pop()); cyc = null; commit(); };
  const discard = () => { history.length = 0; rules = copy(base); cyc = null; commit(); };
  const narrow = () => matchMedia('(max-width:700px)').matches;

  // ---- cells ----
  const plainCell = (ms, col, target, probe, n, quiet) => {
    const ex = explicit(ms, target);
    const effs = ms.map((m) => eff(m, probe));
    const e = effs.every((x) => x === effs[0]) ? effs[0] : null;
    const chg = cellChanged(ms, target);
    const st = quiet && !ex ? { none: true, chg } : e ? { eff: e, set: !!ex && ex !== 'mixed', chg } : { mixed: new Set(effs), chg };
    const shown = target.endsWith('/**') ? (target === '/**' ? 'anything not listed' : `anything else under ${target.slice(0, -3)}`) : target;
    const from = ex && ex !== 'mixed' ? 'set here' : quiet ? 'not in the API spec' : 'from the folder above';
    const title = `${col} ${shown}: ${st.none ? 'denied' : e || 'mixed'} · ${from}. Click: ${STEP_NAME(nextOf(ex))} · Shift-click: ${STEP_NAME(nextOf(ex, true))}`;
    const go = (back) => { const nx = nextOf(ex, back); setRule(ms, target, nx); if (narrow()) toast(`${col} ${shown}: ${STEP_NAME(nx)}`); };
    return h('td', { class: 'm' }, h('button', { class: 'swb', title, 'aria-label': title, onclick: (ev) => go(ev.shiftKey),
      onkeydown: (ev) => { if (ev.key === ' ' && ev.shiftKey) { ev.preventDefault(); go(true); } } }, ruleSwitch(st)));
  };
  const folderCell = (ms, col, n) => {
    const target = (n.path || '') + '/**';
    const c = { allow: 0, ask: 0, deny: 0 };
    for (const m of ms) { const s = below(n, m); for (const e of EFF_ORDER) c[e] += s[e]; }
    const present = EFF_ORDER.filter((e) => c[e]);
    const ex = explicit(ms, target);
    const st = present.length > 1 ? { mixed: new Set(present) } : { eff: present[0] || 'deny', set: !!ex && ex !== 'mixed' };
    st.chg = changedBelow(ms, n.path);
    const key = ms.join() + '|' + n.path;
    const live = cyc && cyc.key === key;
    const list = FOLDER_LIST, pos = live ? cyc.pos : 4;
    const nx = list[(pos + 1) % list.length], pv = list[(pos + list.length - 1) % list.length];
    const wasMixed = live ? cyc.mixed : !!st.mixed;
    const word = (s) => s === 'restore' ? (wasMixed ? 'back to mixed' : 'back as it was') : s ? s + ' all' : 'reset';
    const k = replacedBelow(ms, n, live ? JSON.parse(cyc.snap) : rules);
    const shown = n.path || '/';
    const title = `${col} on ${shown}: ${st.mixed ? 'mixed · ' + present.map((e) => `${c[e]} ${COUNT_WORD[e]}`).join(', ') : st.eff + (st.set ? ' · set here' : ' · from the folder above')}. Click: ${word(nx)}${nx !== 'restore' && k ? ` (replaces ${k} ${k === 1 ? 'rule' : 'rules'} below)` : ''} · Shift-click: ${word(pv)}`;
    const go = (back) => { const s = folderStep(ms, n, st, back); if (narrow()) toast(`${col} on ${shown}: ${word(s)}`); };
    return h('td', { class: 'm' }, h('button', { class: 'swb', title, 'aria-label': title, onclick: (ev) => go(ev.shiftKey),
      onkeydown: (ev) => { if (ev.key === ' ' && ev.shiftKey) { ev.preventDefault(); go(true); } } }, ruleSwitch(st)));
  };

  // What each rule on a row is for: a hover popup on ⓘ, and ✎ to write or
  // change it (it's then yours, no longer the agent's words).
  const whyChip = (target) => {
    const here = rules.filter((r) => r.pattern === target);
    if (!here.length) return null;
    const said = here.filter((r) => r.purpose);
    const edit = h('button', { class: 'why-edit', title: 'Say what this rule is for', 'aria-label': `Say what the rules on ${target} are for`, onclick: () => {
      const v = prompt(`What are the rules on ${target} for? (shown on hover; blank to clear)`, said[0]?.purpose || '');
      if (v === null) return;
      remember(); cyc = null;
      for (const r of here) { if (r.purpose !== v.trim()) { r.purpose = v.trim().slice(0, 200); r.purpose_by = ''; } }
      commit();
    } }, '✎');
    if (!said.length) return edit;
    const lines = () => said.map((r) => h('div', {}, h('b', {}, r.method === '*' ? 'Any method' : r.method), ': ', r.purpose,
      h('div', { class: 'mut' }, r.purpose_by ? `${r.purpose_by}'s words, unverified` : 'your words')));
    return h('span', { class: 'why-wrap' }, hoverTip(h('span', { class: 'why', tabindex: '0', role: 'note', 'aria-label': 'What this rule is for' }, 'ⓘ'), lines), edit);
  };
  // Notes on how to call a path (agents write them without review; they
  // never change access). Hover to read, click to edit or clear: saved at once.
  let notes = tree.notes || [];
  const noteChip = (path) => {
    const here = notes.filter((x) => x.path === path);
    if (!here.length) return null;
    const stale = here.some((x) => x.fails >= 3);
    const lines = () => here.map((x) => h('div', {}, h('b', {}, x.method), ': ', x.note,
      h('div', { class: 'mut' }, `${x.by ? x.by + "'s words, unverified" : 'your words'} · ${fmtTime(x.edited)}`),
      x.fails >= 3 ? h('div', { class: 'warn' }, 'May be out of date: calls that worked now keep failing.') : null));
    const edit = async () => {
      for (const x of here) {
        const v = prompt(`Note on ${x.method} ${path} (blank to clear)`, x.note);
        if (v === null || v.trim() === x.note) continue;
        try {
          await api('PUT', `/api/services/${svc.id}/notes`, { method: x.method, path, note: v.trim() });
          notes = notes.filter((n) => n !== x);
          if (v.trim()) notes.push({ ...x, note: v.trim().slice(0, 400), by: '', edited: Date.now(), fails: 0 });
          toast(v.trim() ? 'Note saved' : 'Note cleared');
        } catch (e) { toast(e.message, 5000); }
      }
      render();
    };
    return hoverTip(h('button', { class: 'badge note' + (stale ? ' stale' : ''), 'aria-label': `Notes on ${path}${stale ? ', may be out of date' : ''}`, onclick: edit }, stale ? 'note ⚠' : 'note'), lines);
  };
  // Which spec endpoints the wildcard rules on a row decide, so "/repos/**"
  // isn't a guess. Only endpoints where this exact rule is the one that wins.
  let winners = null; // the rule that decides each spec op, until the rules change
  const coverChip = (target) => {
    const wild = rules.filter((r) => r.pattern === target && /[*{]/.test(r.pattern));
    if (!wild.length || !hasSpec) return null;
    if (!winners) winners = tree.ops.map((op) => ({ op, r: decide(rules, op.method, op.path, fold) }));
    const hits = winners.filter(({ op, r }) => r && wild.includes(r) && op.path !== target);
    if (!hits.length) return null;
    const lines = () => [h('div', { class: 'mut' }, `Spec endpoints these rules decide (${hits.length}):`),
      ...hits.slice(0, 40).map(({ op, r }) => h('div', { class: 'mono' }, h('span', { class: r.effect === 'allow' ? 'ok' : r.effect === 'ask' ? 'warn' : 'bad' }, r.effect.padEnd(5)), ' ', op.method.padEnd(6), ' ', op.path)),
      hits.length > 40 ? h('div', { class: 'mut' }, `…and ${hits.length - 40} more`) : null].filter(Boolean);
    return hoverTip(h('span', { class: 'badge cover', tabindex: '0', role: 'note', 'aria-label': `Covers ${hits.length} spec endpoints` }, `covers ${hits.length}`), lines);
  };
  const blockedChip = (n) => n.disc ? h('span', { class: 'blk', title: `An agent called this (${Object.keys(n.tried).join(', ')}) and was blocked. Allow it here if that's fine.` }, `⊘ blocked ×${n.hits}`) : null;

  // ---- check a path: a concrete path in the filter box ----
  const checkPath = () => (filter.startsWith('/') && !/[*\s{}]/.test(filter)) ? filter : null;
  const tmplPrefix = (nodePath, path) => {
    const a = segs(nodePath), b = segs(path);
    if (a.length > b.length) return false;
    return a.every((s, i) => /^\{.*\}$/.test(s) || (fold ? s.toLowerCase() === b[i].toLowerCase() : s === b[i]));
  };
  const checkRow = (path) => {
    const parts = new Map();
    for (const m of ALL_METHODS) {
      const r = decide(rules, m, path, fold);
      const k = (r?.effect || 'deny') + '|' + (r ? r.pattern : '');
      if (!parts.has(k)) parts.set(k, []);
      parts.get(k).push(m);
    }
    const line = h('span', { class: 'verdict' }, ...[...parts].flatMap(([k, ms], i) => {
      const [e, pat] = k.split('|');
      return [i ? ' · ' : '', h('b', { class: e === 'allow' ? 'ok' : e === 'ask' ? 'warn' : 'bad' }, `${ms.join(', ')} ${e === 'ask' ? 'asks you' : e === 'allow' ? 'allowed' : 'denied'}`), pat ? ` by ${pat}` : ', nothing listed'];
    }));
    return h('tr', { class: 'check' },
      h('td', { class: 'pth' }, h('span', { class: 'tog' }, ''), h('span', { class: 'mono' }, path), line),
      ...COLS.map(([, ms]) => {
        const effs = ms.map((m) => eff(m, path));
        const e = effs.every((x) => x === effs[0]) ? effs[0] : null;
        return h('td', { class: 'm' }, h('span', { class: 'swb ro' }, ruleSwitch(e ? { eff: e } : { mixed: new Set(effs) })));
      }));
  };

  // ---- rows ----
  const body = h('tbody');
  const showAll = () => view === 'all' || !hasSpec || !!filter;
  const visible = (n) => {
    const cp = checkPath();
    if (cp) return tmplPrefix(n.path, cp);
    if (filter) return n.path.toLowerCase().includes(filter.toLowerCase()) || [...n.kids].some((k) => visible(nodes.get(k)));
    return showAll() || n.path === '' || usedBelow(n);
  };
  const countLabel = (n) => {
    const [t, u] = countPaths(n);
    if (!t) return null;
    const txt = !hasSpec ? `${t} ${t === 1 ? 'path' : 'paths'}` : view === 'use' && !filter ? `${u} of ${t} in use` : `${t} ${t === 1 ? 'path' : 'paths'}${u ? ` · ${u} in use` : ''}`;
    return h('span', { class: 'cnt' }, txt);
  };
  const pathCells = (n, name, depth, opts = {}) => {
    const summ = Object.entries(n.ops).map(([m, s]) => `${m}: ${s}`).join(' · ');
    return h('tr', {},
      h('td', { class: 'pth', style: `padding-left:${6 + depth * 16}px` }, h('span', { class: 'tog' }, ''),
        h('span', { class: 'mono' + (opts.rest ? ' rest' : ''), title: n.path || '/' }, name),
        opts.rest ? null : blockedChip(n), whyChip(opts.target), coverChip(opts.target), opts.rest ? null : noteChip(n.path),
        summ && !opts.rest ? h('span', { class: 'sum' }, summ.length > 90 ? summ.slice(0, 90) + '…' : summ) : null),
      ...COLS.map(([col, ms]) => plainCell(ms, col, opts.target, opts.probe, n, !opts.rest && !ms.some((m) => real(n, m)))));
  };
  const walk = (path, depth, prefix = '') => {
    let n = nodes.get(path);
    // compact chains: a folder with one child and nothing of its own shares its row
    while (n.path !== '' && n.kids.size === 1 && !n.exact && !n.folderRule) {
      prefix += '/' + segs(n.path).pop();
      n = nodes.get([...n.kids][0]);
    }
    if (!visible(n)) return;
    const name = n.path === '' ? '/ (everything)' : n.query ? '?' + splitQ(n.path)[1] : prefix + '/' + segs(n.path).pop();
    if (!isFolder(n)) { body.append(pathCells(n, name, depth, { target: n.path, probe: n.path })); return; }
    const canOpen = n.kids.size > 0 || (n.exact && n.path !== '');
    const opened = canOpen && (open.has(n.path) || !!filter);
    body.append(h('tr', { class: 'fold' },
      h('td', { class: 'pth', style: `padding-left:${6 + depth * 16}px` },
        canOpen ? h('button', { class: 'tog', 'aria-expanded': opened ? 'true' : 'false', 'aria-label': (opened ? 'Collapse ' : 'Expand ') + (n.path || '/'),
          onclick: () => { open.has(n.path) ? open.delete(n.path) : open.add(n.path); render(); } }, opened ? '▾' : '▸') : h('span', { class: 'tog' }, ''),
        h('span', { class: 'mono', title: n.path || '/' }, name), countLabel(n),
        canOpen ? null : whyChip((n.path || '') + '/**')),
      ...COLS.map(([col, ms]) => folderCell(ms, col, n))));
    if (!opened) return;
    body.append(pathCells(n, n.path === '' ? '· anything not listed' : `· anything else under ${name}`, depth + 1,
      { rest: true, target: (n.path || '') + '/**', probe: (n.path || '') + '/\u0000any' }));
    if (n.exact && n.path !== '') body.append(pathCells(n, '· this path only', depth + 1, { target: n.path, probe: n.path }));
    [...n.kids].sort().forEach((k) => walk(k, depth + 1));
  };

  // ---- toolbar ----
  const status = h('span', { class: 'mut' });
  const undoBtn = h('button', { class: 'ghost', title: 'Undo the last change (Ctrl+Z)', onclick: () => undo() }, '↶ Undo');
  const discardBtn = h('button', { class: 'ghost', onclick: () => discard() }, 'Discard');
  const saveBtn = h('button', { class: 'pri', onclick: () => save() }, 'Save rules');
  const bar = h('div', { class: 'zone' }, status, undoBtn, discardBtn, saveBtn);
  const expandBtn = h('button', { class: 'ghost', onclick: () => {
    const allOpen = [...nodes.values()].every((n) => !n.kids.size || open.has(n.path));
    if (allOpen) { open.clear(); open.add(''); } else [...nodes.keys()].forEach((k) => open.add(k));
    render();
  } }, 'Expand all');
  let typing = 0;
  const segBtn = (v, label) => h('button', { 'aria-pressed': String(view === v), onclick: () => { view = v; localStorage.setItem(viewKey, v); render(); } }, label);
  const seg = h('span', { class: 'seg', role: 'group', 'aria-label': 'Which paths to show' });
  const render = () => {
    memo = new Map(); effMemo = new Map(); pathsMemo = new Map(); usedMemo = new Map();
    body.replaceChildren();
    const cp = checkPath();
    if (cp) body.append(checkRow(cp));
    walk('', 0);
    const [total, used] = countPaths(nodes.get(''));
    seg.hidden = !hasSpec || total === used;
    seg.replaceChildren(segBtn('use', `In use ${used}`), segBtn('all', `Full API ${total}`));
    if (!showAll() && total > used) {
      // endpoints the In use view leaves out: nothing in use at or below them
      const hidden = [...nodes.values()].filter((n) => n.exact && n.path !== '' && !n.query && !usedBelow(n));
      const allDenied = hidden.every((n) => ALL_METHODS.every((m) => !real(n, m) || eff(m, n.path) === 'deny'));
      body.append(h('tr', { class: 'more' }, h('td', { colspan: 5 },
        `${hidden.length} more ${hidden.length === 1 ? 'path' : 'paths'} in the spec${allDenied ? ', all denied by default' : ''}. `,
        h('button', { class: 'link', onclick: () => { view = 'all'; localStorage.setItem(viewKey, 'all'); render(); } }, 'Show full API'))));
    }
    const dirty = changed(), n = changeCount();
    status.textContent = dirty ? `● ${n || 1} unsaved ${n === 1 ? 'change' : 'changes'}` : `${rules.length} ${rules.length === 1 ? 'rule' : 'rules'} saved`;
    status.className = dirty ? 'unsaved' : 'mut';
    saveBtn.disabled = !dirty; undoBtn.hidden = !history.length; discardBtn.hidden = !dirty;
    bar.className = dirty ? 'savebar' : 'zone';
    expandBtn.textContent = [...nodes.values()].every((x) => !x.kids.size || open.has(x.path)) ? 'Collapse all' : 'Expand all';
  };
  const preset = (name) => {
    const next = { allow: [{ method: '*', pattern: '/**', effect: 'allow' }], deny: [{ method: '*', pattern: '/**', effect: 'deny' }],
      read: [{ method: '*', pattern: '/**', effect: 'deny' }, { method: 'GET', pattern: '/**', effect: 'allow' }], clear: [] }[name];
    if (!next) return;
    if (rules.length && !confirm(`Replace ${rules.length} ${rules.length === 1 ? 'rule' : 'rules'}? Nothing is saved until you press Save rules.`)) return;
    remember(); cyc = null;
    rules = copy(next); commit();
  };
  const save = async () => {
    try {
      const now = (await api('GET', `/api/services/${svc.id}/tree`)).rules;
      const k = (rs) => JSON.stringify(rs.map((r) => [r.method, r.pattern, r.effect, r.purpose || '']).sort());
      if (k(now) !== k(base) && !confirm('The rules changed elsewhere since this page opened (for example, approved in Review). Save yours over them?')) return;
    } catch { /* check is best effort; the save below reports errors */ }
    try { await api('PUT', `/api/services/${svc.id}/rules`, rules); base = copy(rules); history.length = 0; cyc = null; render(); toast('Rules saved'); } catch (e) { toast(e.message, 5000); }
  };
  const templates = h('div');
  const generalise = () => {
    // turn tried paths with numeric / uuid segments into {id} templates (preview only)
    const re = /^(\d+|[0-9a-f]{8}-[0-9a-f-]{27}|[0-9a-f]{24,})$/i;
    const out = new Set(tree.discovered.map((d) => '/' + segs(d.path).map((s) => re.test(s) ? '{id}' : s).join('/')));
    templates.replaceChildren(h('div', { class: 'panel inset' }, h('div', { class: 'mut' }, 'Templates for the tried paths (use them as patterns):'),
      h('pre', { class: 'mono', style: 'margin:6px 0' }, [...out].join('\n')), h('button', { class: 'sm ghost', onclick: () => templates.replaceChildren() }, 'Close')));
  };
  const menu = (label, opts, onpick) => {
    const m = h('select', { 'aria-label': label, onchange: () => { const v = m.value; m.value = ''; onpick(v); } }, h('option', { value: '' }, label + ' ▾'), ...opts.map(([v, t]) => h('option', { value: v }, t)));
    return m;
  };
  const panel = h('div', { class: 'panel rules' },
    h('h3', { title: 'Default is deny. Click a switch: inherit → allow → ask → deny; Shift-click steps back. Ask holds each call until you approve it. Folder rows sum up everything under them; deeper, more exact rows win.' }, 'Rules'),
    h('p', { class: 'help' }, 'Anything not listed is denied. Click a switch to change it.'),
    legendLine(),
    h('div', { class: 'toolbar' },
      h('div', { class: 'zone' }, seg,
        h('input', { placeholder: '🔍 filter or check a path', 'aria-label': 'Filter paths, or type a path to check it', class: 'mono', style: 'width:240px', oninput: (e) => { clearTimeout(typing); typing = setTimeout(() => { filter = e.target.value.trim(); render(); }, 120); } }),
        expandBtn),
      h('div', { class: 'zone' },
        menu('Presets', [['allow', 'Allow everything'], ['read', 'Read-only (GET)'], ['deny', 'Deny everything'], ['clear', 'Clear all rules']], preset),
        tree.discovered.length ? menu('Tried paths', [['tpl', 'Show {id} templates'], ['forget', 'Forget tried paths']], async (v) => {
          if (v === 'tpl') generalise();
          if (v === 'forget') {
            if (changed() && !confirm('Forget tried paths? This reloads the page and drops your unsaved rule changes.')) return;
            await api('DELETE', `/api/services/${svc.id}/discovered`); route();
          }
        }) : null),
      bar),
    templates,
    h('div', { class: 'scroll' }, h('table', { class: 'tree' }, h('thead', {}, h('tr', {}, h('th', { class: 'pth' }, 'Path'), ...COLS.map(([l]) => h('th', { class: 'm' }, l)))), body)));
  // Ctrl+Z undoes while the rules are on the page and focus is not in a field
  const onKey = (e) => {
    if (!panel.isConnected) { removeEventListener('keydown', onKey); return; }
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === 'z' && !/^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || '') && history.length) { e.preventDefault(); undo(); }
  };
  addEventListener('keydown', onKey);
  render();
  return panel;
}

// ---------- access: agent keys and connected apps ----------
// Both are "something that can call your services", so they share one list
// and one editor: name, services (all or some, read only) and expiry, saved
// together. Only the parts that changed are sent, so a rename alone never
// asks for a passkey. Revoke sits here too, away from the list.
function accessEdit(r, all, done) {
  const name = h('input', { value: r.rawName, placeholder: r.defaultName || 'name', maxlength: 60, 'aria-label': 'Name' });
  const allBox = h('input', { type: 'checkbox', checked: r.all });
  const roBox = h('input', { type: 'checkbox', checked: !!r.read_only });
  const boxes = all.map((x) => h('input', { type: 'checkbox', value: x.id, checked: r.all || r.services.includes(x.id) }));
  const sync = () => boxes.forEach((b) => { b.disabled = allBox.checked; });
  allBox.addEventListener('change', sync); sync();
  const exp = h('input', { type: 'date', value: dateValue(r.expires), 'aria-label': 'Access expiry', min: dateValue(Date.now()) });
  const never = h('button', { class: 'sm ghost', title: 'Never expire', onclick: () => { exp.value = ''; } }, 'Never');
  const saveBtn = h('button', { class: 'pri sm' }, 'Save');
  const save = async () => {
    const nm = name.value.trim();
    const acc = { all: allBox.checked, services: boxes.filter((b) => b.checked).map((b) => b.value), read_only: roBox.checked };
    const before = r.all ? [] : [...r.services].sort(), after = acc.all ? [] : [...acc.services].sort();
    const accChanged = acc.all !== r.all || acc.read_only !== !!r.read_only || before.join() !== after.join();
    // An unchanged day keeps the exact time already stored.
    const ex = exp.value === dateValue(r.expires) ? r.expires : endOfDay(exp.value);
    saveBtn.disabled = true;
    try {
      if (nm !== (r.rawName || '')) await r.rename(nm);
      if (accChanged) await r.save(acc);
      if (ex !== r.expires) await r.setExpiry(ex);
      toast('Saved'); done();
    } catch (x) { toast(x.message, 5000); saveBtn.disabled = false; }
  };
  saveBtn.addEventListener('click', save);
  name.addEventListener('keydown', (e) => { if (e.key === 'Enter') save(); });
  return h('div', { class: 'editor', 'data-tour': 'access-edit' },
    h('label', { class: 'field' }, h('span', { class: 'mut' }, 'Name'), name,
      r.defaultName ? h('span', { class: 'mut hint' }, `Empty: the app's own name, ${r.defaultName}.`) : null),
    h('label', {}, allBox, ' All services, including new ones'),
    all.length ? h('div', { class: 'svcs' }, ...all.map((x, i) => h('label', {}, boxes[i], ' ' + x.name))) : h('span', { class: 'mut' }, 'No services yet.'),
    h('label', {}, roBox, ' Read only: GET and HEAD calls; the agent gets no write tools'),
    h('div', { class: 'row', style: 'margin:0' }, h('span', { class: 'mut' }, 'Access ends after'), exp, never),
    h('div', { class: 'row actions', style: 'margin:0' }, saveBtn, h('button', { class: 'sm ghost', onclick: () => done() }, 'Cancel'),
      h('span', { class: 'sp' }), h('button', { class: 'sm danger', onclick: r.remove }, r.removeLabel)));
}

// An app's icon: a CC0 brand mark when the client is a known one, otherwise
// its first letter.
const ICONS = new Set(['claude', 'cursor', 'gemini', 'perplexity', 'windsurf', 'cline']);
const APP_LABEL = { claude: 'Claude', chatgpt: 'ChatGPT', cursor: 'Cursor', gemini: 'Gemini', perplexity: 'Perplexity', windsurf: 'Windsurf', cline: 'Cline', vscode: 'VS Code' };
function appIcon(app, name) {
  if (ICONS.has(app)) return h('img', { class: 'appicon', src: `icons/${app}.svg`, alt: '', 'aria-hidden': 'true' });
  const letter = app === 'chatgpt' ? 'G' : ([...(name || '?').trim()][0] || '?').toUpperCase();
  return h('span', { class: 'appicon letter' + (app ? ' ' + app : ''), 'aria-hidden': 'true' }, letter);
}

// One "+ Connect" opens a chooser above the list: three apps that sign in
// with OAuth, an agent key for anything else, and chips for coding tools.
// With nothing connected yet the chooser is simply open.
const SIGNIN_APPS = [
  { id: 'claude', name: 'Claude', icon: 'claude', open: ['https://claude.ai/customize/connectors', 'Open Claude connectors'],
    steps: ['Press + Add, then Add custom connector.', 'Paste the URL.', 'Choose OAuth, then sign in and approve.'] },
  { id: 'chatgpt', name: 'ChatGPT', open: ['https://chatgpt.com/plugins', 'Open ChatGPT plugins'],
    steps: ['On chatgpt.com open Plugins, press +, then Add custom MCP server.', 'Paste the URL.', 'Choose OAuth, then sign in and approve.'] },
  { id: 'other', name: 'Other OAuth app', who: 'your app', line: 'Add a remote MCP server with this URL and choose OAuth.' },
];
const clean = (t) => (t || '').replaceAll('`', '').replaceAll('**', '');
const copyBtn = (text, label = 'Copy') => h('button', { class: 'sm', onclick: () => { navigator.clipboard?.writeText(text); toast('Copied'); } }, label);

// Why apps can't sign in here, or '' when they can.
async function signInBlock() {
  if (!me?.oauth) return 'App sign-in is off on this server. An agent key still works.';
  const o = await api('GET', '/api/oauth').catch(() => null);
  if (o?.paused) return 'New app sign-ins are paused. An agent key still works.';
  return '';
}
const publicHttps = (u) => /^https:\/\//.test(u) && !/^https:\/\/(localhost|127\.|\[::1\])/.test(u);

let clientList, signInTimer;
async function viewAccess() {
  clientList = clientList || await api('GET', '/api/clients');
  // block: no app can sign in here. hostedOff: claude.ai and ChatGPT can't
  // reach this address (they connect from the cloud); local apps still can.
  const block = await signInBlock();
  const appUrl = me?.mcp_url || '';
  const hostedOff = block || (publicHttps(appUrl) ? '' : 'Claude and ChatGPT need sparekey on a public https address.');
  const coding = clientList.clients.filter((c) => c.kind === 'local' && c.panel !== false && c.auth.includes('oauth'));
  const keyClients = clientList.clients.filter((c) => c.panel !== false && c.auth.includes('key'));
  let rows = [], grantIds = [], editing = null, open = /^#\/access\/(connect|new)$/.test(location.hash), cur = null;
  if (open) { history.replaceState(null, '', '#/access'); lastHash = '#/access'; }

  const shown = h('div');
  const body = h('tbody');
  const signin = h('div');
  const table = h('div', { class: 'panel scroll' }, stack(h('table', { class: 'access' }, h('thead', {}, h('tr', {}, ...['Name', 'Kind', 'Can use', 'Last used', 'Expires', ''].map((x) => h('th', {}, x)))), body)));
  const connectBtn = h('button', { class: 'pri', 'data-tour': 'connect', 'aria-controls': 'chooser', onclick: () => setOpen(!open) }, '+ Connect');
  const panel = h('div', { id: 'cpanel', class: 'cpanel connect', hidden: true });
  const why = h('p', { class: 'mut signin-off' }, hostedOff);
  const tiles = h('div', { class: 'tiles', role: 'group', 'aria-label': 'Connect' });
  const chips = h('div', { class: 'chips coding' });
  const chooser = h('div', { id: 'chooser', class: 'panel chooser', 'data-tour': 'connect-chooser' }, tiles, hostedOff ? why : null, chips, panel);

  const setOpen = (on) => {
    open = on || !rows.length;
    chooser.hidden = !open;
    connectBtn.hidden = !rows.length;
    connectBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (!open) pick(null);
  };
  // One panel at a time; pressing the open tile again closes it.
  const pick = (c) => {
    clearInterval(signInTimer);
    cur = c && cur?.id === c.id ? null : c;
    for (const b of chooser.querySelectorAll('[data-pick]')) b.setAttribute('aria-pressed', cur && b.dataset.pick === cur.id ? 'true' : 'false');
    panel.hidden = !cur;
    panel.replaceChildren(...(cur ? cur.draw() : []));
  };

  const urlRow = (u) => h('div', { class: 'row url' }, h('input', { class: 'mono', value: u, readonly: true, 'aria-label': 'MCP server URL' }), copyBtn(u));
  const waitLine = (who) => h('p', { class: 'wait', 'aria-live': 'polite' }, h('span', { class: 'pulse', 'aria-hidden': 'true' }), `Waiting for ${who} to sign in…`);
  // Polls the connected apps while a sign-in panel is open; a new one ends it.
  const watch = (who) => {
    const known = new Set(grantIds);
    clearInterval(signInTimer);
    signInTimer = setInterval(async () => {
      if (!panel.isConnected || panel.hidden) return clearInterval(signInTimer);
      if (document.hidden) return;
      const gs = await api('GET', '/api/grants').catch(() => null);
      const g = gs?.find((x) => !known.has(x.id));
      if (!g) return;
      clearInterval(signInTimer);
      done(`${APP_LABEL[g.app] || g.name || g.client_name || who} connected`, g.id);
    }, 3000);
  };
  const done = async (title, id, extra) => {
    shown.replaceChildren(h('div', { class: 'panel newkey', 'data-tour': extra ? 'key-reveal' : 'connected' }, h('h3', {}, title), ...(extra || []), askAgent()));
    await load();
    setOpen(false);
    const tr = body.querySelector(`tr[data-id="${CSS.escape(id)}"]`);
    if (tr) { tr.classList.add('fresh'); setTimeout(() => tr.classList.remove('fresh'), 2600); }
    shown.scrollIntoView({ block: 'nearest' });
  };

  const appPanel = (a) => () => {
    watch(a.who || a.name);
    return [urlRow(appUrl),
      a.open ? h('a', { class: 'btn', href: a.open[0], target: '_blank', rel: 'noopener noreferrer' }, a.open[1]) : null,
      a.line ? h('p', { class: 'mut' }, a.line) : h('ol', { class: 'steps' }, ...a.steps.map((s) => h('li', {}, s))),
      waitLine(a.who || a.name)].filter(Boolean);
  };
  const fill = (code, u) => code.split('{{URL}}').join(JSON.stringify(u).slice(1, -1));
  // Coding tools sign in with OAuth from their own config; without app
  // sign-in on the server the chip goes straight to the key flow.
  const codingPanel = (c) => () => {
    if (block) return keyForm(c);
    const sn = c.snippets.find((x) => x.auth === 'oauth');
    watch(c.name);
    return [h('div', { class: 'snip-h' }, h('span', { class: 'mut' }, clean(sn.text)), copyBtn(fill(sn.code, appUrl))),
      h('pre', { class: 'snip mono' }, fill(sn.code, appUrl)),
      install(c, sn),
      c.check ? h('p', { class: 'mut' }, 'Check: ', h('code', {}, c.check)) : null,
      waitLine(c.name),
      h('p', { class: 'mut' }, h('button', { class: 'link inline', onclick: () => { cur = null; pick({ id: 'key', draw: () => keyForm(c) }); } }, 'Use an agent key instead'))].filter(Boolean);
  };
  const install = (c, sn) => {
    // only the OAuth config goes in a link, never a key
    if (c.install !== 'cursor') return null;
    let cfg; try { cfg = JSON.parse(fill(sn.code, appUrl)).mcpServers.sparekey; } catch { return null; }
    const link = 'cursor://anysphere.cursor-deeplink/mcp/install?name=sparekey&config=' + encodeURIComponent(btoa(JSON.stringify(cfg)));
    return h('p', { class: 'mut' }, h('a', { href: link }, `Add to ${c.name}`), ' opens it on this computer.');
  };

  // The key flow: pick the client, a name follows from it, optional expiry.
  const keyForm = (pre) => {
    const sel = h('select', { id: 'nk-for', 'aria-label': 'Client' }, ...keyClients.map((c) => h('option', { value: c.id, selected: pre && c.id === pre.id }, c.name)));
    const taken = new Set(rows.filter((r) => r.kind === 'Agent key').map((r) => r.name));
    const free = (n) => { let x = n, i = 2; while (taken.has(x)) x = `${n}-${i++}`; return x; };
    const client = () => keyClients.find((c) => c.id === sel.value) || keyClients[0];
    const name = h('input', { id: 'nk-name', value: free(client()?.key_name || 'my-agent'), 'aria-label': 'Key name', maxlength: 60 });
    let typed = false;
    name.addEventListener('input', () => { typed = true; });
    sel.addEventListener('change', () => { if (!typed) name.value = free(client()?.key_name || 'my-agent'); });
    const exp = h('input', { id: 'nk-exp', type: 'date', 'aria-label': 'Key expires on (optional)', min: dateValue(Date.now()) });
    const go = h('button', { class: 'pri', type: 'submit' }, 'Create key');
    const form = h('form', { class: 'keyform', onsubmit: async (e) => {
      e.preventDefault(); go.disabled = true;
      let k;
      try { k = await api('POST', '/api/keys', { name: name.value, expires: endOfDay(exp.value) }); } catch (x) { go.disabled = false; return toast(x.message, 5000); }
      done('Copy this key now. It is not shown again.', k.id, keyReveal(k, client()));
    } },
      h('div', { class: 'grid' },
        h('label', { for: 'nk-for' }, 'For'), sel,
        h('label', { for: 'nk-name' }, 'Name'), name,
        h('label', { for: 'nk-exp' }, 'Expires'), h('div', {}, exp, h('span', { class: 'mut hint' }, ' optional'))),
      h('div', { class: 'row' }, go));
    setTimeout(() => name.focus());
    return [form];
  };

  const tile = (id, label, draw, x = {}) => h('button', { class: 'tile' + (x.alt ? ' alt' : ''), 'data-pick': id, 'data-tour': 'tile-' + id, 'aria-pressed': 'false', 'aria-controls': 'cpanel',
    disabled: !!x.off, title: x.off || null, onclick: () => pick({ id, draw }) }, x.icon ? h('img', { src: `icons/${x.icon}.svg`, alt: '', 'aria-hidden': 'true' }) : null, label);
  tiles.replaceChildren(...SIGNIN_APPS.map((a) => tile(a.id, a.name, appPanel(a), { icon: a.icon, off: a.id === 'other' ? block : hostedOff })),
    tile('key', 'Use an agent key', () => keyForm(), { alt: true }));
  chips.replaceChildren(h('span', { class: 'mut' }, 'Coding tools'),
    ...coding.map((c) => h('button', { class: 'chip', 'data-pick': c.id, 'data-tour': 'chip-' + c.id, 'aria-pressed': 'false', onclick: () => pick({ id: c.id, draw: codingPanel(c) }) }, c.name)));

  const load = async () => {
    const [ks, gs, all] = await Promise.all([api('GET', '/api/keys'), me?.oauth ? api('GET', '/api/grants') : [], api('GET', '/api/services')]);
    grantIds = gs.map((g) => g.id);
    const svcName = Object.fromEntries(all.map((x) => [x.id, x.name]));
    const chipsOf = (allSvcs, ids, ro) => h('div', { class: 'chips' },
      allSvcs ? h('span', { class: 'chip c' }, 'all services') : ids.length ? [...ids.slice(0, 3).map((id) => h('span', { class: 'chip c' }, svcName[id] || 'removed')), ids.length > 3 ? h('span', { class: 'chip' }, `+${ids.length - 3}`) : null] : h('span', { class: 'chip bad' }, 'no services'),
      ro ? h('span', { class: 'chip' }, 'read only') : h('span', { class: 'chip' }, 'full'));
    const closed = () => { editing = null; load(); };
    rows = [
      ...ks.filter((k) => !k.revoked).map((k) => ({ id: k.id, kind: 'Agent key', name: k.name, rawName: k.name, icon: h('span', { class: 'appicon letter key', 'aria-hidden': 'true' }, '⚿'), title: 'key id ' + k.id,
        rename: (v) => api('PUT', `/api/keys/${k.id}/name`, { name: v }), all: k.all_services, services: k.services || [], read_only: k.read_only, used: k.last_used, created: k.created, expires: k.expires,
        setExpiry: (v) => api('PUT', `/api/keys/${k.id}/expiry`, { expires: v }),
        save: (v) => api('PUT', `/api/keys/${k.id}/services`, v),
        remove: async () => { if (confirm(`Revoke ${k.name}? Clients using it stop working at once.`)) { try { await api('DELETE', '/api/keys/' + k.id); toast('Revoked ' + k.name); closed(); } catch (e) { toast(e.message, 5000); } } }, removeLabel: 'Revoke' })),
      ...gs.map((g) => ({ id: g.id, kind: APP_LABEL[g.app] ? 'App · ' + APP_LABEL[g.app] : 'App', name: g.name || g.client_name || 'MCP client', rawName: g.name, defaultName: g.client_name || 'MCP client',
        icon: appIcon(g.app, g.client_name), title: `signed in as ${g.client_name || 'MCP client'}, ${fmtTime(g.created)}`,
        rename: (v) => api('PUT', `/api/grants/${g.id}/name`, { name: v }), all: !g.services, services: g.services || [], read_only: g.read_only, used: g.last_used, created: g.created, expires: g.expires,
        setExpiry: (v) => api('PUT', `/api/grants/${g.id}/expiry`, { expires: v }),
        save: (v) => api('PUT', `/api/grants/${g.id}/access`, v),
        remove: async () => { if (confirm(`Disconnect ${g.name || g.client_name || 'this app'}? Its tokens stop working at once.`)) { try { await api('DELETE', '/api/grants/' + g.id); toast('Disconnected'); closed(); } catch (e) { toast(e.message, 5000); } } }, removeLabel: 'Disconnect' }))];
    const revoked = ks.filter((k) => k.revoked);
    body.replaceChildren(...rows.flatMap((r) => {
      const isOpen = editing === r.id;
      const tr = h('tr', { class: isOpen ? 'editing' : null, 'data-id': r.id },
        h('td', { title: r.title }, h('span', { class: 'dot ' + (r.used && Date.now() - r.used < 86400e3 ? 'ok' : '') }), r.icon, h('b', {}, r.name)),
        h('td', { class: 'mut nw' }, r.kind),
        h('td', {}, chipsOf(r.all, r.services, r.read_only)),
        h('td', { class: 'mut nw', title: r.used ? fmtTime(r.used) : '' }, ago(r.used)),
        h('td', { class: 'nw' }, expiryChip(r.expires) || h('span', { class: 'mut' }, 'never')),
        h('td', { class: 'acts' }, h('button', { class: 'sm', 'aria-expanded': isOpen ? 'true' : 'false', onclick: () => { editing = isOpen ? null : r.id; load(); } }, 'Edit')));
      return isOpen ? [tr, h('tr', { class: 'edit' }, h('td', { colspan: 6 }, accessEdit(r, all, closed)))] : [tr];
    }));
    if (revoked.length) body.append(h('tr', {}, h('td', { colspan: 6, class: 'dim', style: 'font-size:var(--fs-xs)' }, `Revoked: ${revoked.map((k) => k.name).join(', ')}`)));
    // nothing connected yet: no empty table, the chooser stays open
    table.hidden = !rows.length;
    setOpen(open);
  };

  $('#main').replaceChildren(
    h('div', { class: 'head' }, h('h2', {}, 'Access'), h('span', { class: 'sp' }), connectBtn),
    h('p', { class: 'help' }, 'Apps and agents that can use your services.'),
    shown, chooser, table, signin);
  await load();
  if (open && rows.length) chooser.scrollIntoView({ block: 'nearest' });
  if (me?.user?.role === 'admin') signin.replaceChildren(await appSignInPanel());
}

// The new key and the setup for the one client it is for. The raw key
// never goes into a snippet; they read it from SPAREKEY_KEY.
function keyReveal(k, c) {
  const code = h('input', { value: k.key, readonly: true, class: 'mono', 'aria-label': 'New agent key' });
  const pub = me?.mcp_url || '';
  const addrs = [pub && ['Public address', pub], ['This computer (Docker port)', 'http://localhost:8080/mcp'], ['Same Docker network or cluster', 'http://sparekey:8080/mcp']].filter(Boolean);
  const pickA = h('select', { 'aria-label': 'Where the client reaches sparekey' }, ...addrs.map(([t, u]) => h('option', { value: u }, `${t}: ${u}`)));
  const url = h('input', { class: 'mono', value: addrs[0][1], 'aria-label': 'MCP URL' });
  const setup = h('div', { class: 'connect' });
  const draw = () => {
    const sn = c?.snippets.find((x) => x.auth === 'key');
    const fill = (s) => s.split('{{URL}}').join(JSON.stringify(url.value).slice(1, -1));
    setup.replaceChildren(...(sn ? [
      h('div', { class: 'snip-h' }, h('strong', {}, c.name), h('span', { class: 'mut' }, clean(sn.text)), copyBtn(fill(sn.code))),
      h('pre', { class: 'snip mono' }, fill(sn.code)),
      c.check ? h('p', { class: 'mut' }, 'Check: ', h('code', {}, c.check)) : null] : []).filter(Boolean));
  };
  pickA.addEventListener('change', () => { url.value = pickA.value; draw(); });
  url.addEventListener('input', draw);
  draw();
  return [code,
    h('div', { class: 'row' }, h('button', { class: 'pri', onclick: () => { navigator.clipboard?.writeText(k.key); toast('Copied'); } }, 'Copy'),
      copyBtn(`export SPAREKEY_KEY='${k.key}'`, 'Copy as export line')),
    h('div', { class: 'row addr' }, pickA, url),
    setup];
}

// App sign-in (OAuth for MCP clients): read-only status from the server's
// settings, plus two switches that can only make it safer.
async function appSignInPanel() {
  const o = await api('GET', '/api/oauth').catch(() => null);
  if (!o) return h('div');
  const box = h('details', { class: 'sect' }, h('summary', {}, 'App sign-in', h('span', { class: 'mut' }, !o.enabled ? 'off' : o.paused ? 'paused' : 'on')));
  if (!o.enabled) { box.append(h('p', { class: 'help', style: 'margin-top:10px' }, `Off: ${o.reason}.`)); return box; }
  const pause = async () => {
    try { await api('PUT', '/api/oauth/paused', { paused: !o.paused }); toast(o.paused ? 'App sign-ins resumed' : 'New app sign-ins paused'); route(); } catch (e) { toast(e.message, 5000); }
  };
  const kill = async () => {
    if (!confirm('Disconnect every app of every user? They must sign in again.')) return;
    try { const r = await api('POST', '/api/oauth/disconnect-all', {}); toast(`Disconnected ${r.disconnected} apps`); route(); } catch (e) { toast(e.message, 5000); }
  };
  box.append(h('div', { class: 'grid', style: 'margin-top:12px' },
    h('label', {}, 'Issuer'), h('span', { class: 'mono' }, o.issuer),
    h('label', {}, 'claude.ai / ChatGPT'), h('span', {}, o.client_metadata ? 'accepted (client metadata documents)' : 'off (SPAREKEY_OAUTH_CLIENT_METADATA=off)'),
    h('label', {}, 'New sign-ins'), h('div', { class: 'row', style: 'margin:0' }, h('span', { class: o.paused ? 'warn' : 'ok' }, o.paused ? 'paused' : 'allowed'),
      h('button', { class: 'sm', onclick: pause }, o.paused ? 'Resume' : 'Pause new sign-ins')),
    h('label', {}, 'Emergency'), h('div', {}, h('button', { class: 'sm danger', onclick: kill }, 'Disconnect all apps'))),
    h('p', { class: 'help', style: 'margin-top:10px' }, 'To turn app sign-in off for good, set SPAREKEY_OAUTH=off and restart.'));
  return box;
}

// ---------- users (admins only) ----------
async function viewUsers() {
  const cfg = await api('GET', '/api/auth-config').catch(() => ({}));
  const invites = cfg.signup === 'invite';
  const list = h('tbody');
  const invBox = h('div');
  let names = {};
  const load = async () => {
    const us = await api('GET', '/api/users');
    names = Object.fromEntries(us.map((u) => [u.id, u.name]));
    list.replaceChildren(...us.map((u) => {
      const self = u.id === me?.user?.id;
      const act = async (what) => {
        if (what === 'delete' && !confirm(`Delete ${u.name}? Their services, credentials, rules and keys go too.`)) return;
        try { await api(what === 'delete' ? 'DELETE' : 'POST', `/api/users/${u.id}` + (what === 'delete' ? '' : '/' + what), what === 'delete' ? undefined : {}); load(); }
        catch (x) { toast(x.message, 5000); }
      };
      const state = u.disabled ? 'disabled' : 'active';
      return h('tr', {}, h('td', {}, u.name, self ? h('span', { class: 'mut' }, ' (you)') : null), h('td', { class: 'mut' }, u.email || ''),
        h('td', {}, u.role), h('td', { class: 'mut' }, u.sso ? 'single sign-on' : 'password'),
        h('td', { class: 'mut', title: fmtTime(u.last_login) }, u.last_login ? ago(u.last_login) : 'never'),
        h('td', { class: state === 'active' ? 'ok' : 'bad' }, state),
        h('td', { class: 'acts' }, self ? null : [
          h('button', { class: 'sm', title: 'End their sign-ins here and in connected apps. Agent keys keep working; Disable stops those too.', onclick: async () => {
            if (!confirm(`Sign ${u.name} out everywhere? They can sign in again if your identity provider still lets them.`)) return;
            try { await api('POST', `/api/users/${u.id}/signout`, {}); toast(`${u.name} is signed out`); } catch (x) { toast(x.message, 5000); }
          } }, 'Sign out'),
          u.disabled ? h('button', { class: 'sm', onclick: () => act('enable') }, 'Enable') : h('button', { class: 'sm', onclick: () => act('disable') }, 'Disable'),
          h('button', { class: 'sm danger', onclick: () => act('delete') }, 'Delete')]));
    }));
    if (invites) await loadInvites();
  };
  const shown = h('div');
  const loadInvites = async () => {
    const xs = await api('GET', '/api/invites').catch(() => []);
    const now = Date.now();
    invBox.replaceChildren(...xs.map((x) => h('div', { class: 'row' },
      h('span', {}, x.used_at ? `Used by ${names[x.used_by] || 'a removed user'} ${ago(x.used_at)}` : x.expires < now ? 'Expired' : `Open, works until ${fmtTime(x.expires)}`),
      h('span', { class: 'mut' }, `made by ${x.created_by} ${ago(x.created)}`),
      !x.used_at && x.expires > now ? h('button', { class: 'sm danger', onclick: async () => { await api('DELETE', `/api/invites/${x.id}`).catch((e) => toast(e.message)); loadInvites(); } }, 'Remove') : null)));
  };
  const make = async () => {
    let r;
    try { r = await api('POST', '/api/invites', {}); } catch (e) { return toast(e.message, 5000); }
    const code = h('input', { value: r.url, readonly: true, class: 'mono', style: 'width:100%', 'aria-label': 'Invite link' });
    shown.replaceChildren(h('div', { class: 'panel newkey' }, h('h3', {}, 'Send this link to the person you invite. It is not shown again.'), code,
      h('div', { class: 'row' }, h('button', { class: 'pri', onclick: () => { navigator.clipboard?.writeText(r.url); toast('Copied'); } }, 'Copy'),
        h('span', { class: 'mut' }, 'It works once, for 7 days.'))));
    loadInvites();
  };
  const how = { groups: 'People join by signing in through your identity provider; its groups decide who gets in and who is an admin.',
    invite: 'People join with an invite link from an admin, then sign in through your identity provider.',
    open: 'Anyone who signs in through your identity provider gets their own space.' }[cfg.signup || 'groups'];
  $('#main').replaceChildren(h('div', { class: 'head' }, h('h2', {}, 'Users')),
    h('p', { class: 'mut' }, how + ' Each user has their own services, keys, rules and audit log; admins can\'t see them, only manage accounts here.'),
    h('div', { class: 'panel scroll' }, h('table', {}, h('thead', {}, h('tr', {}, ...['Name', 'Email', 'Role', 'Signs in with', 'Last sign-in', 'State', ''].map((x) => h('th', {}, x)))), list)),
    ...(invites ? [h('div', { class: 'panel' }, h('h3', {}, 'Invite links'), h('div', { class: 'row' }, h('button', { class: 'pri', onclick: make }, 'Make an invite link')), shown, invBox)] : []));
  await load();
}

// ---------- usage ----------
// Smooth path through points (Catmull-Rom as cubic Béziers), kept inside [top, bottom].
function smooth(pts, top, bottom) {
  if (pts.length < 2) return pts.length ? `M${pts[0][0]},${pts[0][1]}` : '';
  const cl = (y) => Math.max(top, Math.min(bottom, y));
  let d = `M${pts[0][0]},${pts[0][1]}`;
  for (let i = 0; i < pts.length - 1; i++) {
    const p0 = pts[i - 1] || pts[i], p1 = pts[i], p2 = pts[i + 1], p3 = pts[i + 2] || p2;
    d += ` C${(p1[0] + (p2[0] - p0[0]) / 6).toFixed(1)},${cl(p1[1] + (p2[1] - p0[1]) / 6).toFixed(1)} ${(p2[0] - (p3[0] - p1[0]) / 6).toFixed(1)},${cl(p2[1] - (p3[1] - p1[1]) / 6).toFixed(1)} ${p2[0].toFixed(1)},${p2[1].toFixed(1)}`;
  }
  return d;
}
function areaChart(u, range) {
  const W = 760, H = 250, L = 38, R = 12, T = 14, B = 28, n = u.buckets.length;
  const allow = u.buckets.map((b) => b.allow), denied = u.buckets.map((b) => b.deny + b.error);
  const max = Math.max(4, ...allow, ...denied), step = Math.pow(10, Math.floor(Math.log10(max))), top = Math.ceil(max / step) * step;
  const x = (i) => L + (W - L - R) * (n === 1 ? .5 : i / (n - 1)), y = (v) => T + (H - T - B) * (1 - v / top);
  const line = (vals) => smooth(vals.map((v, i) => [x(i), y(v)]), T, H - B);
  const area = (vals) => line(vals) + ` L${x(n - 1)},${H - B} L${x(0)},${H - B} Z`;
  const [ga, gA] = grad([[0, '#22d3ee', .45], [1, '#3b82f6', 0]], true), [gd, gD] = grad([[0, '#e879f9', .35], [1, '#a855f7', 0]], true);
  const label = (t) => { const d = new Date(t); return range === '24h' ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : range === '7d' ? d.toLocaleDateString([], { weekday: 'short' }) : d.toLocaleDateString([], { month: 'short', day: 'numeric' }); };
  const ticks = [0, .25, .5, .75, 1].map((f) => Math.round(f * (n - 1)));
  return sv('svg', { class: 'chart', viewBox: `0 0 ${W} ${H}`, role: 'img', 'aria-label': `Calls over time: ${u.allow} allowed, ${u.deny + u.error} denied or failed` },
    sv('defs', {}, gA, gD),
    ...[0, .25, .5, .75, 1].map((f) => [sv('line', { class: 'grid-l', x1: L, x2: W - R, y1: y(top * f), y2: y(top * f) }), sv('text', { x: L - 8, y: y(top * f) + 4, 'text-anchor': 'end' }, fmtN(Math.round(top * f)))]).flat(),
    ...[...new Set(ticks)].map((i) => sv('text', { x: x(i), y: H - 8, 'text-anchor': i === 0 ? 'start' : i === n - 1 ? 'end' : 'middle' }, label(u.buckets[i].t + (range === '24h' ? 0 : u.bucket_ms / 2)))),
    sv('path', { d: area(allow), fill: `url(#${ga})` }), sv('path', { d: area(denied), fill: `url(#${gd})` }),
    sv('path', { class: 'a-line', d: line(allow) }), sv('path', { class: 'd-line', d: line(denied) }),
    ...u.buckets.map((b, i) => sv('rect', { class: 'hit', x: x(i) - (W - L - R) / (2 * Math.max(1, n - 1)), y: T, width: (W - L - R) / Math.max(1, n - 1), height: H - T - B },
      sv('title', {}, `${new Date(b.t).toLocaleString()}: ${b.allow} allowed, ${b.deny} denied, ${b.error} failed`))));
}
async function viewUsage(range) {
  range = range || sessionStorage.getItem('kh_range') || '7d';
  sessionStorage.setItem('kh_range', range);
  const [u, list] = await Promise.all([api('GET', '/api/usage?range=' + range), api('GET', '/api/services')]);
  const names = new Set(list.map((x) => x.name));
  const total = u.allow + u.deny + u.error;
  const saved = u.raw_bytes > 0 ? Math.max(0, 1 - u.out_bytes / u.raw_bytes) : 0;
  const tokensSaved = Math.max(0, Math.round((u.raw_bytes - u.out_bytes) / 4));
  const seg = h('div', { class: 'seg', role: 'group', 'aria-label': 'Time range' }, ...['24h', '7d', '30d'].map((r) =>
    h('button', { 'aria-pressed': r === range ? 'true' : 'false', onclick: () => viewUsage(r) }, r)));
  const svcs = Object.entries(u.services).filter(([n, x]) => x.calls && names.has(n)).sort((a, b) => b[1].calls - a[1].calls).slice(0, 8);
  const top = Math.max(1, ...svcs.map(([, x]) => x.calls));
  const bar = (n, x) => { const b = h('div', { class: 'f' }); b.style.width = (100 * x.calls / top).toFixed(1) + '%'; return h('div', { class: 'bar' }, h('span', { class: 'mono', title: n }, n), h('div', { class: 't' }, b), h('span', { class: 'mut' }, fmtN(x.calls))); };
  $('#main').replaceChildren(
    h('div', { class: 'head' }, h('h2', {}, 'Usage'), h('span', { class: 'sp' }), seg),
    h('div', { class: 'stats' },
      h('div', { class: 'stat' }, h('div', { class: 'n' + (u.allow ? ' ok' : '') }, fmtN(u.allow)), h('div', { class: 'l' }, 'calls allowed')),
      h('div', { class: 'stat' }, h('div', { class: 'n' + (u.deny ? ' bad' : '') }, fmtN(u.deny)), h('div', { class: 'l' }, 'calls denied by rules')),
      h('div', { class: 'stat' }, h('div', { class: 'n' + (u.error ? ' warn' : '') }, fmtN(u.error)), h('div', { class: 'l' }, 'calls that failed upstream')),
      h('div', { class: 'stat hero' + (tokensSaved ? '' : ' zero') }, h('div', { class: 'n' }, tokensSaved ? '≈ ' + fmtN(tokensSaved) : '0'), h('div', { class: 'l' }, 'tokens saved by compact output'))),
    h('div', { class: 'usage' },
      h('div', { class: 'panel', style: 'margin:0' }, h('h3', {}, 'Calls over time'),
        total ? areaChart(u, range) : h('p', { class: 'mut empty' }, 'No agent calls in this range yet.'),
        total ? h('div', { class: 'legend' }, h('span', {}, h('i', { class: 'lg-a' }), 'allowed'), h('span', {}, h('i', { class: 'lg-d' }), 'denied or failed')) : null),
      h('div', { class: 'panel', style: 'margin:0' }, h('h3', {}, 'Compact output'),
        h('div', { class: 'row', style: 'justify-content:center;margin:6px 0 10px' },
          ring(saved, 'magenta', Math.round(saved * 100) + '%', 'smaller', 150, `Agents were sent ${Math.round(saved * 100)}% fewer bytes than the APIs returned`)),
        h('p', { class: 'mut', style: 'font-size:12.5px;margin:0' }, u.raw_bytes
          ? `APIs returned ${fmtN(u.raw_bytes)} bytes; agents were sent ${fmtN(u.out_bytes)}, thanks to compact output and to paging where an agent did not read the rest. Tokens are estimated at 4 bytes each.`
          : 'Shows how much smaller compact output is than the raw API responses, once agents make calls.'))),
    h('div', { class: 'panel' }, h('h3', {}, 'Busiest services'),
      svcs.length ? h('div', { class: 'bars' }, ...svcs.map(([n, x]) => bar(n, x))) : h('p', { class: 'mut' }, 'Nothing yet.')));
  document.querySelectorAll('.legend .lg-a').forEach((e) => e.style.background = '#22d3ee');
  document.querySelectorAll('.legend .lg-d').forEach((e) => e.style.background = '#e879f9');
}

// ---------- audit ----------
async function viewAudit() {
  const svcs = await api('GET', '/api/services');
  const svSel = h('select', { 'aria-label': 'Service' }, h('option', { value: '' }, 'all services'), ...svcs.map((s) => h('option', { value: s.name }, s.name)));
  const dv = h('select', { 'aria-label': 'Decision' }, ...['', 'allow', 'deny', 'ask', 'approve', 'reject', 'error', 'suggest', 'probe'].map((d) => h('option', { value: d }, d || 'all decisions')));
  const body = h('tbody');
  // Offer Allow only for a concrete call the rules turned down: a fixed
  // method and a path without wildcards or templates, never a planted one.
  const allowable = (a) => a.decision === 'deny' && ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(a.method) &&
    /^\/[^*{}\s]*$/.test(a.path) && !a.path.includes('//') && /not allowed yet/.test(a.error || '');
  const allow = async (a) => {
    if (!allowable(a)) return;
    const s = svcs.find((x) => x.name === a.service); if (!s) return;
    if (!confirm(`Allow ${a.method} ${a.path} on ${a.service}?`)) return;
    const t = await api('GET', `/api/services/${s.id}/tree`);
    await api('PUT', `/api/services/${s.id}/rules`, [...t.rules, { method: a.method === 'HEAD' ? 'GET' : a.method, pattern: a.path, effect: 'allow' }]);
    toast('Allowed. Edit the rule in the service tree to widen it.');
  };
  const load = async () => {
    const q = new URLSearchParams({ service: svSel.value, decision: dv.value, limit: 300 });
    const rows = await api('GET', '/api/audit?' + q);
    body.replaceChildren(...rows.map((a) => {
      const text = a.rule || a.error || '';
      const tr = h('tr', { class: 'call', title: text ? 'click for the full text' : null },
        h('td', { class: 'mut nw', title: fmtTime(a.ts) }, fmtShort(a.ts)), h('td', { class: 'nw' }, a.agent), h('td', { class: 'nw' }, a.service),
        h('td', { class: 'nw' }, a.method === 'SUGGEST' ? '' : h('span', { class: methClass(a.method) }, a.method)), h('td', { class: 'mono clip' }, a.path, a.query ? h('span', { class: 'mut' }, '?' + a.query) : null),
        h('td', { class: 'nw dec ' + (a.decision === 'allow' || a.decision === 'approve' ? 'ok' : a.decision === 'suggest' || a.decision === 'probe' ? 'mut' : a.decision === 'error' || a.decision === 'ask' ? 'warn' : 'bad') }, a.decision), h('td', { class: 'nw' }, a.status || ''),
        h('td', { class: 'mut nw' }, a.duration_ms + ' ms'), h('td', { class: 'mut mono clip' }, text),
        h('td', {}, allowable(a) ? h('button', { class: 'sm good', onclick: (e) => { e.stopPropagation(); allow(a); } }, 'Allow') : null));
      tr.addEventListener('click', () => {
        if (tr.nextSibling?.classList?.contains('more')) return tr.nextSibling.remove();
        if (text || a.query) tr.after(h('tr', { class: 'more' }, h('td', { colspan: 10, class: 'mono' }, a.path + (a.query ? '?' + a.query : '') + (text ? '\n' + text : ''))));
      });
      return tr;
    }));
  };
  svSel.addEventListener('change', load); dv.addEventListener('change', load);
  $('#main').replaceChildren(h('div', { class: 'head' }, h('h2', {}, 'Audit log'), h('span', { class: 'sp' }), svSel, dv, h('button', { onclick: load }, 'Refresh')),
    h('p', { class: 'help' }, 'Every call, allowed or not. Bodies are never logged; secret-looking query values are masked.'),
    h('div', { class: 'panel scroll' }, h('table', { class: 'audit' }, h('thead', {}, h('tr', {}, ...['Time', 'Agent', 'Service', 'Method', 'Path', 'Decision', 'Status', 'Took', 'Rule / error', ''].map((x) => h('th', {}, x)))), body)));
  load();
}

// ---------- approvals ----------
const until = (at) => { const s = Math.round((at - Date.now()) / 1000); return s <= 0 ? 'now' : s < 90 ? `${s} s` : `${Math.round(s / 60)} min`; };

async function viewApprovals(focus) {
  const [{ approvals: list, pending, timed = [], timed_max: tmax = 50 }, nudge] = await Promise.all([api('GET', '/api/approvals'), pushNudge()]);
  showPending(pending); lastPending = pending;
  const said = { approve: 'Allowed: the agent can send that exact call once.', deny: 'Denied', always: 'Allowed, and from now on this call needs no approval.' };
  const mins = (m) => m >= 60 ? `${m / 60} h` : `${m} min`;
  const decide = async (x, what, btns, m) => {
    btns.forEach((b) => { b.disabled = true; });
    try {
      await api('POST', `/api/approvals/${x.id}/${what}`, {});
      toast(m ? `Allowed: ${x.agent}'s ${x.method} calls under ${x.rule.split(' ').slice(1).join(' ')} go through for ${mins(m)}.` : said[what]);
    } catch (e) { toast(e.message, 5000); }
    if (focus) history.replaceState(null, '', '#/approvals');
    route();
  };
  const size = (n) => n < 1024 ? `${n} B` : `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB`;
  // The body sits behind a disclosure, with its start on the summary line so
  // nothing is fully out of sight. Short bodies start open.
  const bodyView = (x) => {
    if (!x.body) return null;
    const text = x.body_full || x.body;
    const pre = h('pre', { class: 'mono', 'aria-label': 'Request body' }, x.body);
    let full = false;
    const more = x.truncated && x.body_full ? h('button', { class: 'sm', onclick: () => {
      full = !full; pre.textContent = full ? x.body_full : x.body; more.textContent = full ? 'Show less' : 'Show all';
    } }, 'Show all') : null;
    const note = x.full_cut ? 'Very long body: showing the first 4000 bytes.' : '';
    const peek = x.body.replace(/\s+/g, ' ').slice(0, 60);
    return h('details', { class: 'body', open: x.body.length <= 160 },
      h('summary', {}, 'Request body', h('span', { class: 'mut' }, ' · ' + (x.truncated ? 'over ' : '') + size(new Blob([text]).size)),
        h('span', { class: 'peek mono' }, peek)),
      x.truncated ? h('div', { class: 'row' }, h('span', { class: 'chip warn', title: 'The body is longer than shown here' }, 'truncated'), more,
        note ? h('span', { class: 'mut', style: 'font-size:var(--fs-xs)' }, note) : null) : null,
      pre);
  };
  const methodCls = { DELETE: 'bad', PUT: 'warn', PATCH: 'warn', POST: 'c' };
  const fromWord = { api_docs: 'the API docs', path: 'the path' };
  // What the call does leads; who described it is always said, and the
  // real call is always on screen, so an agent's words can't hide what it does.
  const meaning = (x) => {
    const said = x.summary
      ? h('p', { class: 'said' }, h('span', { class: 'chip sug', title: 'Written by the agent. sparekey does not check it: compare it with the call below.' }, `${x.agent}'s words`),
        ' sparekey reads the call as ', h('b', {}, x.action), ` (from ${fromWord[x.action_from] || 'the path'}).`)
      : h('p', { class: 'said' }, `sparekey's reading, from ${fromWord[x.action_from] || 'the path'}. ${x.agent} gave no description.`);
    return [h('div', { class: 'eyebrow' }, `${x.agent} wants to`), h('h3', { class: 'headline' }, x.summary || x.action), said];
  };
  const callLine = (x) => h('div', { class: 'call', 'aria-label': 'The exact call' },
    h('span', { class: 'chip m ' + (methodCls[x.method] || '') }, x.method),
    h('code', { class: 'mono' }, x.path, x.query ? h('span', { class: 'mut' }, '?' + x.query) : null));
  const card = (x) => {
    const yes = h('button', { class: 'pri', 'data-tour': 'approval-allow-once' }, 'Allow once');
    const no = h('button', { class: 'danger deny', 'data-tour': 'approval-deny' }, 'Deny');
    // One split button for every wider allow: the menu picks how long, only
    // the button approves. "Always" is the same idea with no end, so it lives
    // in the same menu, and the scope line says what the pick covers.
    const pat = x.rule.split(' ').slice(1).join(' ');
    const pick = h('select', { 'aria-label': 'For how long' }, h('option', { value: '10' }, '10 min'), h('option', { value: '60' }, '1 h'),
      x.can_always ? h('option', { value: 'always' }, 'Always') : null);
    const like = h('button', { 'data-tour': 'approval-allow-like' });
    const split = h('span', { class: 'split' + (x.like ? ' pri' : ''), 'data-tour': 'approval-allow-for' }, like, h('span', { class: 'pick' }, h('span', { 'aria-hidden': 'true' }, '\u25be'), pick));
    const scope = h('p', { class: 'scope' });
    const sync = () => {
      const ever = pick.value === 'always';
      like.className = x.like ? 'pri' : '';
      like.textContent = ever ? 'Always allow' : `Allow like this for ${mins(+pick.value)}`;
      like.title = ever ? `Allow and add a rule: ${x.method} ${x.path} goes through without asking from now on, for every agent`
        : `Allow this call, and ${x.agent}'s other ${x.method} calls under ${pat} on ${x.service}, for ${mins(+pick.value)} (up to ${tmax} calls). Other agents still ask.`;
      scope.textContent = ever ? `Covers: every agent \u00b7 ${x.method} ${x.path} \u00b7 no end (adds a rule)`
        : `Covers: ${x.agent} \u00b7 ${x.method} ${pat} \u00b7 up to ${tmax} calls` + (x.like ? ` \u00b7 and ${x.like} waiting` : '');
    };
    sync();
    pick.addEventListener('change', sync);
    if (x.like) yes.className = '';
    const btns = [yes, no, like, pick];
    yes.addEventListener('click', () => decide(x, 'approve', btns));
    no.addEventListener('click', () => decide(x, 'deny', btns));
    like.addEventListener('click', () => pick.value === 'always' ? decide(x, 'always', btns) : decide(x, 'for/' + pick.value, btns, +pick.value));
    return h('div', { class: 'panel appr' + (x.id === focus ? ' focus' : ''), id: 'appr-' + x.id, role: 'group', 'aria-label': x.summary || x.action },
      h('div', { class: 'top' }, h('span', { class: 'svc' }, x.service), h('span', { class: 'sp' }),
        h('span', { class: 'mut', title: fmtTime(x.expires) }, until(x.expires) + ' left')),
      ...meaning(x),
      callLine(x),
      bodyView(x),
      h('details', { class: 'reason' }, h('summary', { class: 'mut' }, 'Why am I asked?'),
        h('p', {}, 'The rule ', h('code', { class: 'mono' }, x.rule), ' asks you each time.', x.purpose ? ` It was added for: ${x.purpose}` : ''),
        h('p', { class: 'mut' }, 'Allow once lets this exact call through once; the agent sends it again within 10 minutes.' +
          ` Allow like this lets ${x.agent}'s ${x.method} calls under ${pat} through for the time you pick in its menu, up to ${tmax} calls; it ends early if you change the rules or deny one of its calls.` +
          (x.can_always ? ` Always, the last choice in that menu, also adds a rule, so ${x.method} ${x.path} stops asking, for every agent.` : ''))),
      h('div', { class: 'acts-appr' }, yes, split, no, scope));
  };
  // A link to one request (from a notification or an agent) puts it first.
  const open = list.filter((x) => x.state === 'pending').sort((a, b) => (b.id === focus) - (a.id === focus));
  const done = list.filter((x) => x.state !== 'pending');
  const stateCls = { approved: 'ok', used: 'ok', denied: 'bad', expired: 'mut' };
  const gone = focus && !open.some((x) => x.id === focus) ? list.find((x) => x.id === focus) : null;
  const live = timed.filter((g) => !g.ended && g.expires > Date.now() && g.used < g.max);
  const endNow = async (g) => { try { await api('POST', `/api/timed/${g.id}/end`, {}); toast('Ended: those calls ask you again'); } catch (e) { toast(e.message, 5000); } route(); };
  clearInterval(window._cdTick);
  const cds = [];
  const timedPanel = live.length ? h('div', { class: 'panel timed' }, h('h3', {}, 'Allowed for a while'),
    ...live.map((g) => {
      const cd = h('span', { class: 'chip' }, until(g.expires) + ' left');
      cds.push([cd, g.expires]);
      return h('div', { class: 'row' },
        h('div', { class: 'grow' }, h('div', {}, h('b', {}, g.agent), ` · ${g.service} · `, h('code', { class: 'mono' }, g.rule)),
          h('div', { class: 'mut sm' }, `${g.used} of ${g.max} calls used`)),
        cd, h('button', { class: 'sm danger', onclick: () => endNow(g) }, 'End now'));
    })) : null;
  if (cds.length) window._cdTick = setInterval(() => {
    if (!document.body.contains(cds[0][0])) return clearInterval(window._cdTick);
    for (const [el, at] of cds) { el.textContent = until(at) + ' left'; if (at <= Date.now()) { clearInterval(window._cdTick); route(); return; } }
  }, 1000);
  const goneSaid = { approved: 'was already allowed', used: 'was already allowed and sent', denied: 'was already denied', expired: 'expired before anyone answered' };
  $('#main').replaceChildren(...[
    h('div', { class: 'head' }, h('h2', {}, 'Approvals'), h('span', { class: 'sp' }), h('button', { onclick: route }, 'Refresh')),
    h('p', { class: 'help' }, 'Calls that match an "ask" rule wait here for you. Nothing is sent until you approve, and a call nobody answers expires after 15 minutes.'),
    nudge ? h('p', { class: 'nudge' }, h('a', { href: '#/account', 'data-tour': 'approvals-notify' }, 'Turn on notifications'),
      h('span', { class: 'mut' }, ' to hear about waiting calls with this tab closed.')) : null,
    focus && !open.some((x) => x.id === focus) ? h('div', { class: 'panel' }, h('p', { class: 'mut', style: 'margin:0' },
      gone ? `That request (${gone.summary || gone.action}: ${gone.method} ${gone.path}) ${goneSaid[gone.state] || gone.state}.` : 'That request is no longer here: it was answered or it expired.')) : null,
    timedPanel,
    ...(open.length ? open.map(card) : [h('div', { class: 'panel' }, h('p', { class: 'mut', style: 'margin:0' }, 'Nothing is waiting for you.'))]),
    done.length ? h('div', { class: 'panel scroll' }, h('h3', {}, 'Recent'),
      stack(h('table', {}, h('thead', {}, h('tr', {}, ...['When', 'Call', 'Service', 'Agent', 'Outcome'].map((x) => h('th', {}, x)))),
        h('tbody', {}, ...done.map((x) => h('tr', {},
          h('td', { class: 'mut nw', title: fmtTime(x.created) }, ago(x.created)),
          h('td', {}, h('div', {}, x.summary || x.action), h('div', { class: 'mono mut sm' }, x.method + ' ' + x.path)),
          h('td', {}, x.service), h('td', {}, x.agent),
          h('td', { class: stateCls[x.state] || '' }, x.state === 'used' ? 'approved, sent' : x.state))))))) : null].filter(Boolean));
  if (focus) document.getElementById('appr-' + focus)?.scrollIntoView({ block: 'center' });
}

// ---------- browser notifications ----------
function browserLabel() {
  const ua = navigator.userAgent;
  const b = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : 'Browser';
  const os = /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : '';
  return os ? `${b} on ${os}` : b;
}

// The server lists subscriptions by a hash of their endpoint.
const epHash = async (endpoint) => [...new Uint8Array(await crypto.subtle.digest('SHA-256', enc(endpoint)))].map((b) => b.toString(16).padStart(2, '0')).join('');
const pushSupported = () => 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;

// True while the server sends notifications, this browser can take them and
// they aren't on here yet. A browser that blocked them gets no nudge.
async function pushNudge() {
  if (!pushSupported() || !window.isSecureContext || Notification.permission === 'denied') return false;
  const st = await api('GET', '/api/push').catch(() => null);
  if (!st?.enabled) return false;
  const reg = await navigator.serviceWorker.getRegistration().catch(() => null);
  const mine = reg ? await reg.pushManager.getSubscription().catch(() => null) : null;
  if (!mine) return true;
  const ep = await epHash(mine.endpoint);
  return !(st.subs || []).some((x) => x.ep === ep);
}

async function viewAccount() {
  const u = me?.user;
  $('#main').replaceChildren(...[
    h('div', { class: 'head' }, h('h2', {}, 'Account')),
    u ? h('p', { class: 'help' }, 'Signed in as ', h('b', {}, u.name), u.email && u.email !== u.name ? ` (${u.email})` : '', u.role === 'admin' && u.name !== 'admin' ? ', admin' : '') : null,
    await pushPanel(),
    await passkeyPanel()].filter(Boolean));
}

async function pushPanel() {
  const box = h('div', { class: 'panel', 'data-tour': 'account-notifications' });
  const st = await api('GET', '/api/push').catch(() => ({ enabled: false }));
  const head = h('h3', {}, 'Notifications');
  if (!st.enabled) return box.replaceChildren(head, h('p', { class: 'mut' }, 'Notifications are turned off on this server.')), box;
  const supported = pushSupported();
  const reg = supported && window.isSecureContext ? await navigator.serviceWorker.register('sw.js').catch(() => null) : null;
  const mine = reg ? await reg.pushManager.getSubscription() : null;
  const ep = mine ? await epHash(mine.endpoint) : '';
  const here = mine && st.subs.find((x) => x.ep === ep);
  const sugBox = h('input', { type: 'checkbox', checked: here ? here.suggestions : false });
  const status = h('span', { class: 'mut' });
  const turnOn = async () => {
    try {
      if (await Notification.requestPermission() !== 'granted') return toast('Notifications are blocked for this site. Allow them in the browser settings.', 6000);
      const sub = (await reg.pushManager.getSubscription()) || await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: unb64u(st.public_key) });
      const j = sub.toJSON();
      await api('POST', '/api/push/subscribe', { endpoint: j.endpoint, keys: j.keys, label: browserLabel(), approvals: true, suggestions: sugBox.checked });
      toast('Notifications on for this browser');
    } catch (e) { return toast(e.message, 6000); }
    route();
  };
  const turnOff = async () => {
    const sub = await reg.pushManager.getSubscription();
    if (sub) { await api('POST', '/api/push/unsubscribe', { endpoint: sub.endpoint }).catch(() => {}); await sub.unsubscribe().catch(() => {}); }
    toast('Notifications off for this browser'); route();
  };
  const test = async (id) => { try { const r = await api('POST', '/api/push/test', { id }); toast(r.sent ? 'Sent. It should show in a few seconds.' : 'Nothing was sent.'); } catch (e) { toast(e.message, 6000); } };
  sugBox.addEventListener('change', () => { if (here) turnOn(); });
  const noButtons = supported && reg && Notification.maxActions === 0
    ? h('p', { class: 'mut' }, 'This browser shows no buttons on notifications: tap one to open the request.') : null;
  let ctl;
  if (!supported) ctl = h('p', { class: 'mut' }, 'This browser can\'t get push notifications. On iPhone, add sparekey to the Home Screen first.');
  else if (!window.isSecureContext) ctl = h('p', { class: 'mut' }, 'Notifications need sparekey on https (or localhost).');
  else if (!reg) ctl = h('p', { class: 'bad' }, 'Could not start the notification worker.');
  else if (here) ctl = h('div', { class: 'row' }, h('span', { class: 'ok' }, '✓ On for this browser'), h('button', { class: 'sm', onclick: () => test(here.id) }, 'Send a test'), h('button', { class: 'sm ghost', onclick: turnOff }, 'Turn off'));
  else ctl = h('div', { class: 'row' }, h('button', { class: 'pri', onclick: turnOn }, 'Notify me in this browser'), status);
  const others = st.subs.filter((x) => !here || x.id !== here.id);
  box.replaceChildren(...[head,
    h('p', { class: 'help' }, 'Get a notification when a call waits for you, even with this tab closed. Your browser vendor delivers it (Google for Chrome), end-to-end encrypted.'),
    ctl,
    noButtons,
    supported && reg ? h('label', { class: 'row mut check' }, sugBox, h('span', {}, 'Also when an agent suggests new paths or a new service')) : null,
    others.length ? h('div', {}, h('p', { class: 'mut', style: 'margin:10px 0 4px' }, 'Other browsers getting notifications:'),
      ...others.map((x) => h('div', { class: 'row' }, h('span', {}, x.label || x.host), h('span', { class: 'mut' }, x.host + (x.last_ok ? ', last sent ' + ago(x.last_ok) : '')),
        h('button', { class: 'sm ghost', onclick: () => test(x.id) }, 'Test'),
        h('button', { class: 'sm danger', onclick: async () => { await api('POST', '/api/push/unsubscribe', { id: x.id }); route(); } }, 'Remove')))) : null].filter(Boolean));
  return box;
}
