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
function toast(msg, ms = 2500) { const t = $('#toast'); t.textContent = msg; t.hidden = false; clearTimeout(t._t); t._t = setTimeout(() => t.hidden = true, ms); }
const fmtTime = (ms) => ms ? new Date(ms).toLocaleString() : '';

async function api(method, path, body) {
  const opt = { method, headers: {}, credentials: 'same-origin' };
  if (body !== undefined) { opt.headers['Content-Type'] = 'application/json'; opt.body = JSON.stringify(body); }
  const r = await fetch(path, opt);
  const data = await r.json().catch(() => ({}));
  if (r.status === 401 && path !== '/api/login') { showLogin(); throw new Error('login required'); }
  if (!r.ok) throw new Error(data.error || ('HTTP ' + r.status));
  return data;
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
function showLogin() {
  $('#nav').hidden = true;
  const user = h('input', { value: 'admin', autocomplete: 'username' });
  const pw = h('input', { type: 'password', autocomplete: 'current-password', placeholder: 'password' });
  const err = h('div', { class: 'bad' });
  const go = async (e) => {
    e.preventDefault();
    try { await api('POST', '/api/login', { user: user.value, password: pw.value }); $('#nav').hidden = false; route(); }
    catch (x) { err.textContent = x.message; }
  };
  $('#main').replaceChildren(h('form', { class: 'panel', style: 'max-width:320px', onsubmit: go },
    h('h2', {}, 'Log in'), h('div', { class: 'row' }, user), h('div', { class: 'row' }, pw),
    h('div', { class: 'row' }, h('button', { class: 'pri' }, 'Log in')), err));
  pw.focus();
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

async function route() {
  clearInterval(window._sugPoll);
  const hash = location.hash || '#/services';
  document.querySelectorAll('nav a').forEach((a) => a.classList.toggle('on', hash.startsWith(a.getAttribute('href'))));
  const [, page, id] = hash.split('/');
  try {
    if (page === 'service') await viewService(id);
    else if (page === 'keys') await viewKeys();
    else if (page === 'audit') await viewAudit();
    else await viewServices();
  } catch (e) { if (e.message !== 'login required') toast(e.message, 5000); }
}
window.addEventListener('hashchange', route);
document.addEventListener('DOMContentLoaded', () => {
  $('#logout').addEventListener('click', async () => { await api('POST', '/api/logout', {}); showLogin(); });
  api('GET', '/api/me').then(route).catch(() => {});
});

// ---------- services list ----------
async function viewServices() {
  const svcs = await api('GET', '/api/services');
  $('#main').replaceChildren(
    h('div', { class: 'row' }, h('h2', { style: 'margin:0' }, 'Services'), h('button', { class: 'pri', onclick: () => location.hash = '#/service/new' }, '+ Add service')),
    svcs.length ? null : h('p', { class: 'mut' }, 'No services yet. Add one: base URL, credential, then tick what the agent may call.'),
    ...svcs.map((s) => h('div', { class: 'card', onclick: () => location.hash = '#/service/' + s.id },
      h('b', {}, s.name), s.pending ? h('span', { class: 'badge sug', style: 'margin-left:6px' }, `${s.pending} to review`) : null, h('span', { class: 'sum mono' }, s.base_url),
      h('div', { class: 'mut' }, s.description || '',
        ` · ${s.auth_type} auth · ${s.ops_count} operations from spec · credential `,
        h('span', { class: s.secrets_set.length || s.auth_type === 'none' ? 'ok' : 'bad' }, s.secrets_set.length || s.auth_type === 'none' ? 'set' : 'missing')))));
}

// ---------- one service ----------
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
const AUTH = { bearer: ['token'], header: ['token'], query: ['token'], basic: ['username', 'password'], none: [] };

async function viewService(id) {
  const isNew = id === 'new';
  const tree = isNew ? null : await api('GET', `/api/services/${id}/tree`);
  const s = isNew ? { name: '', description: '', base_url: '', auth_type: 'bearer', auth_name: '', auth_prefix: '', extra_headers: [], max_resp_kb: 1024, timeout_s: 30, ca_pem: '', secrets_set: [] } : tree.service;
  const f = {};
  const inp = (k, attrs = {}) => (f[k] = h('input', { value: s[k] ?? '', ...attrs }));
  const chk = (k) => (f[k] = h('input', { type: 'checkbox', checked: s[k] }));
  f.auth_type = h('select', { onchange: () => syncAuth() }, ...Object.keys(AUTH).map((t) => h('option', { value: t, selected: t === s.auth_type || null }, t)));
  f.extra_headers = h('input', { value: (s.extra_headers || []).join(', '), placeholder: 'e.g. X-Request-Id' });
  f.ca_pem = h('textarea', { placeholder: '-----BEGIN CERTIFICATE----- (only for a private CA)' }, s.ca_pem || '');
  const authNameRow = h('div', { style: 'display:contents' }, h('label', {}, 'Header / param name'), inp('auth_name', { placeholder: 'X-Api-Key or api_key' }),
    h('label', {}, 'Value prefix'), inp('auth_prefix', { placeholder: 'e.g. "token " (header auth only)' }));
  const syncAuth = () => { authNameRow.style.display = ['header', 'query'].includes(f.auth_type.value) ? 'contents' : 'none'; };

  const collect = () => ({
    name: f.name.value, description: f.description.value, base_url: f.base_url.value, auth_type: f.auth_type.value,
    auth_name: f.auth_name.value, auth_prefix: f.auth_prefix.value, case_insensitive: f.case_insensitive.checked,
    allow_private: f.allow_private.checked, allow_http: f.allow_http.checked, ca_pem: f.ca_pem.value,
    extra_headers: f.extra_headers.value.split(',').map((x) => x.trim()).filter(Boolean),
    max_resp_kb: +f.max_resp_kb.value, timeout_s: +f.timeout_s.value,
  });
  const save = async () => {
    const body = collect();
    try {
      const out = await api(isNew ? 'POST' : 'PUT', isNew ? '/api/services' : `/api/services/${s.id}`, body);
      toast('Saved'); if (isNew) location.hash = '#/service/' + out.id; else route();
    } catch (e) { toast(e.message, 5000); }
  };
  const del = async () => { if (confirm(`Delete ${s.name} and its credential and rules?`)) { await api('DELETE', `/api/services/${s.id}`); location.hash = '#/services'; } };

  // New service: just a URL and a token. Name, http and private-network switches are filled in from the URL.
  let touched = new Set();
  const token = h('input', { type: 'password', autocomplete: 'new-password', placeholder: 'API token', style: 'width:100%' });
  const autoFill = () => {
    let u; try { u = new URL(f.base_url.value); } catch { return; }
    const host = u.hostname.replace(/^\[|\]$/g, '');
    if (!touched.has('name')) f.name.value = (host.split('.')[0] || '').toLowerCase().replace(/[^a-z0-9_-]/g, '-').slice(0, 40);
    if (!touched.has('allow_http')) f.allow_http.checked = u.protocol === 'http:';
    if (!touched.has('allow_private')) f.allow_private.checked = privateHost(host);
  };
  inp('name', { placeholder: 'firefly', oninput: () => touched.add('name') });
  inp('base_url', { class: 'mono', placeholder: 'https://api.example.com/v1', oninput: autoFill, style: 'width:100%' });
  chk('allow_private'); chk('allow_http'); chk('case_insensitive');
  inp('description', { placeholder: isNew ? 'e.g. Gitea, our git server (optional, helps the agent)' : 'shown to the agent', style: 'width:100%' });
  f.allow_private.addEventListener('change', () => touched.add('allow_private'));
  f.allow_http.addEventListener('change', () => touched.add('allow_http'));

  const more = h('details', { open: isNew ? null : true }, h('summary', { class: 'mut' }, isNew ? 'More options (auth type, network, limits)' : 'Auth, network and limits'),
    h('div', { class: 'grid', style: 'margin-top:8px' },
      isNew ? null : h('label', {}, 'Description'), isNew ? null : f.description,
      h('label', {}, 'Auth'), h('div', { class: 'row' }, f.auth_type, h('span', { class: 'mut' }, 'bearer = Authorization: Bearer <token>')), authNameRow,
      h('label', {}, 'Network'), h('div', { class: 'row' },
        h('label', { title: 'needed for LAN / cluster addresses; set from the URL' }, f.allow_private, ' private/LAN address'),
        h('label', {}, f.allow_http, ' allow plain http'),
        h('label', { title: 'ASP.NET / Azure DevOps route case-insensitively' }, f.case_insensitive, ' case-insensitive paths')),
      h('label', {}, 'Limits'), h('div', { class: 'row' }, inp('max_resp_kb', { type: 'number', style: 'width:80px' }), 'KB response cap', inp('timeout_s', { type: 'number', style: 'width:70px' }), 's timeout'),
      h('label', {}, 'Extra headers'), f.extra_headers,
      h('label', {}, 'Private CA'), f.ca_pem));

  const create = async () => {
    if (!f.base_url.value || !/^https?:\/\//.test(f.base_url.value)) return toast('Enter the API base URL, e.g. https://api.example.com/v1', 4000);
    if (!f.name.value) autoFill();
    const body = collect();
    let out;
    try { out = await api('POST', '/api/services', body); } catch (e) { return toast(e.message, 5000); }
    const fields = AUTH[body.auth_type];
    if (token.value && fields.length === 1) {
      try {
        const env = await sealSecret(token.value, `credential:${out.id}:${fields[0]}`);
        await api('PUT', `/api/services/${out.id}/secret/${fields[0]}`, env ? { envelope: env } : { value: token.value });
      } catch (e) { toast('Service created, but the token was not saved: ' + e.message, 6000); }
    }
    token.value = '';
    sessionStorage.setItem('kh_autoprobe', out.id);
    location.hash = '#/service/' + out.id;
  };

  const form = isNew
    ? h('div', { class: 'panel' },
      h('p', { class: 'mut', style: 'margin-top:0' }, 'All sparekey needs is where the API lives and a token. Your agent can then suggest the endpoints it needs, and you approve them.'),
      h('div', { class: 'grid' },
        h('label', {}, 'API base URL'), f.base_url,
        h('label', {}, 'Token'), h('div', {}, token, h('div', { class: 'mut', style: 'font-size:12px' }, window.crypto && crypto.subtle ? 'Encrypted in this browser before it is sent. Never shown again.' : 'Sent over this connection as is (page is not https). Never shown again.')),
        h('label', {}, 'Name'), h('div', {}, f.name, h('div', { class: 'mut', style: 'font-size:12px' }, 'what the agent calls it; filled in from the URL')),
        h('label', {}, 'What is it?'), f.description),
      more,
      h('div', { class: 'row' }, h('button', { class: 'pri', onclick: create }, 'Add service')))
    : h('details', { class: 'panel', open: s.secrets_set.length || s.auth_type === 'none' ? null : true },
      h('summary', {}, 'Settings ', h('span', { class: 'mut mono' }, s.base_url)),
      h('div', { class: 'grid', style: 'margin-top:8px' }, h('label', {}, 'Name'), f.name, h('label', {}, 'Base URL'), f.base_url),
      more,
      h('div', { class: 'row' }, h('button', { class: 'pri', onclick: save }, 'Save settings'), h('button', { onclick: del }, 'Delete service')));
  syncAuth();

  const parts = [h('div', { class: 'row' }, h('a', { href: '#/services' }, '← Services'), h('h2', { style: 'margin:0' }, isNew ? 'Add a service' : s.name)), form];
  if (!isNew) parts.push(secretPanel(s), nextStepPanel(tree), suggestPanel(tree), rulesPanel(tree), specPanel(s));
  $('#main').replaceChildren(...parts);
}

function secretPanel(s) {
  const fields = AUTH[s.auth_type];
  if (!fields.length) return h('div', { class: 'panel' }, h('h3', { style: 'margin-top:0' }, 'Connection'), probeRow(s));
  const secure = !!(window.crypto && crypto.subtle);
  return h('div', { class: 'panel' }, h('h3', { style: 'margin-top:0' }, 'Credential and connection'),
    h('p', { class: 'mut' }, 'Write-only. sparekey never shows it again. ',
      secure ? h('span', { class: 'ok' }, 'Encrypted in this browser before sending.') :
        h('span', { class: 'warn' }, 'This page is not on https, so the browser cannot encrypt it first; it is sent as plain JSON.')),
    ...fields.map((fld) => {
      const i = h('input', { type: fld === 'username' ? 'text' : 'password', autocomplete: fld === 'username' ? 'off' : 'new-password', placeholder: fld, style: 'width:360px' });
      const set = async () => {
        if (!i.value) return;
        const purpose = `credential:${s.id}:${fld}`;
        const env = await sealSecret(i.value, purpose);
        await api('PUT', `/api/services/${s.id}/secret/${fld}`, env ? { envelope: env } : { value: i.value });
        i.value = ''; toast(`${fld} saved${env ? ' (encrypted in browser)' : ''}`); route();
      };
      return h('div', { class: 'row' }, h('span', { style: 'width:80px' }, fld), i, h('button', { onclick: set }, 'Set'),
        s.secrets_set.includes(fld) ? h('span', { class: 'ok' }, '✓ stored') : h('span', { class: 'bad' }, 'not set'));
    }), probeRow(s));
}

// "Test connection": one GET from sparekey with the credential; shows status and a hint, never the body.
function probeRow(s) {
  const key = 'kh_probe_path_' + s.id;
  const path = h('input', { class: 'mono', value: localStorage.getItem(key) || '/', style: 'width:220px', title: 'a GET path below the base URL, e.g. /user or /health' });
  const out = h('div', { class: 'probe' });
  const run = async () => {
    localStorage.setItem(key, path.value || '/');
    out.replaceChildren(h('span', { class: 'mut' }, 'Testing…'));
    try {
      const r = await api('POST', `/api/services/${s.id}/probe`, { path: path.value || '/' });
      out.replaceChildren(
        h('span', { class: r.ok ? 'ok' : r.status ? 'warn' : 'bad' }, r.status ? `HTTP ${r.status}` : 'Failed'),
        h('span', { class: 'mut' }, ` · ${r.ms} ms · GET ${r.path}`),
        h('div', {}, r.hint), r.error ? h('div', { class: 'mut mono' }, r.error) : null);
    } catch (e) { out.replaceChildren(h('span', { class: 'bad' }, e.message)); }
  };
  if (sessionStorage.getItem('kh_autoprobe') === s.id) { sessionStorage.removeItem('kh_autoprobe'); setTimeout(run, 0); }
  return h('div', {}, h('div', { class: 'row' }, h('span', { style: 'width:80px' }, 'check'), path, h('button', { onclick: run }, 'Test connection')), out);
}

function specPanel(s) {
  const url = h('input', { placeholder: 'https://…/openapi.json (fetched by the server, no credential sent)', style: 'width:520px' });
  const txt = h('textarea', { placeholder: 'or paste an OpenAPI 3 / Swagger 2 document (JSON or YAML)' });
  const go = async () => {
    try {
      const r = await api('POST', `/api/services/${s.id}/spec`, url.value ? { url: url.value } : { text: txt.value });
      toast(`Imported ${r.operations} operations from ${r.title || 'spec'}` + (r.server ? ` (spec server: ${r.server})` : ''), 6000); route();
    } catch (e) { toast(e.message, 5000); }
  };
  return h('details', { class: 'panel' }, h('summary', {}, s.ops_count ? `API spec (${s.ops_count} operations)` : 'Import an API spec (optional)'),
    h('p', { class: 'mut' }, 'Optional. The spec fills the rules tree and tells the agent what each endpoint does. Paths in the spec must be relative to the base URL.'),
    h('div', { class: 'row' }, url), txt, h('div', { class: 'row' }, h('button', { onclick: go }, 'Import')));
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
    h('h3', { style: 'margin-top:0' }, 'Next: let your agent propose the endpoints'),
    h('p', {}, 'Nothing is allowed yet. Ask your agent something like this, then tick what you approve under Suggested endpoints:'),
    box,
    h('div', { class: 'row' }, h('button', { onclick: async () => { try { await navigator.clipboard.writeText(prompt); toast('Copied'); } catch { box.select(); } } }, 'Copy'),
      h('span', { class: 'mut' }, 'Or set rules yourself below, or import an OpenAPI spec at the bottom.')),
    h('p', { class: 'mut' }, 'Agent not connected yet? Create a key under ', h('a', { href: '#/keys' }, 'Agent keys'),
      ` and point your MCP client at http://${location.hostname}:8080/mcp (or wherever you expose the MCP port). This page updates when suggestions arrive.`));
}

// ---------- agent-suggested endpoints ----------
function suggestPanel(tree) {
  const items = tree.suggested || [];
  if (!items.length) return h('div');
  const svc = tree.service;
  const picked = new Set();
  const key = (x) => x.method + ' ' + x.path;
  const act = async (what, list) => {
    if (!list.length) return toast('Tick some endpoints first');
    if (what === 'approve') {
      const del = list.filter((x) => x.method === 'DELETE').length, wr = list.filter((x) => !['GET', 'DELETE'].includes(x.method)).length;
      if ((del || wr) && !confirm(`Allow ${list.length} endpoints? ${wr} can change data${del ? ` and ${del} can delete` : ''}.`)) return;
    }
    await api('POST', `/api/services/${svc.id}/suggested/${what}`, { items: list.map((x) => ({ method: x.method, path: x.path })) });
    toast(`${list.length} ${what === 'approve' ? 'allowed' : 'declined'}`); route();
  };
  const sel = () => items.filter((x) => picked.has(key(x)));
  const boxes = [];
  const rows = items.map((x) => {
    const b = h('input', { type: 'checkbox', onchange: (e) => { e.target.checked ? picked.add(key(x)) : picked.delete(key(x)); } });
    boxes.push(b);
    const path = h('td', { class: 'mono' }, ...x.path.split(/(\{[^}]*\})/).map((p) => /^\{/.test(p) ? h('span', { class: 'param', title: 'matches any value in this segment' }, p) : p));
    return h('tr', {}, h('td', {}, b), h('td', { class: 'mono ' + (x.method === 'GET' ? '' : x.method === 'DELETE' ? 'm-del' : 'm-write') }, x.method), path,
      h('td', {}, x.note || h('span', { class: 'mut' }, '(no note)')), h('td', { class: 'mut' }, x.agent));
  });
  const all = h('input', { type: 'checkbox', title: 'select all', onchange: (e) => { boxes.forEach((b, i) => { b.checked = e.target.checked; e.target.checked ? picked.add(key(items[i])) : picked.delete(key(items[i])); }); } });
  return h('div', { class: 'panel' },
    h('h3', { style: 'margin-top:0' }, `Suggested endpoints (${items.length})`),
    h('p', { class: 'mut' }, 'An agent says these endpoints exist. They stay denied until you allow them here. Check the notes: an agent can be wrong. Declined ones are reported back to the agent for 7 days.'),
    h('table', {}, h('thead', {}, h('tr', {}, h('th', {}, all), h('th', {}, 'Method'), h('th', {}, 'Path'), h('th', {}, 'Agent note'), h('th', {}, 'From'))), h('tbody', {}, ...rows)),
    h('div', { class: 'row' }, h('button', { class: 'pri', onclick: () => act('approve', sel()) }, 'Allow selected'),
      h('button', { onclick: () => act('dismiss', sel()) }, 'Decline selected'),
      h('button', { onclick: async () => { if (confirm('Decline all suggestions?')) { await api('POST', `/api/services/${svc.id}/suggested/dismiss`, { all: true }); route(); } } }, 'Decline all')));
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
function cmpSpec(a, b, am, bm) {
  for (let i = 0; i < Math.min(a.length, b.length); i++) if (a[i] !== b[i]) return a[i] - b[i];
  if (a.length !== b.length) return a.length - b.length;
  if ((am === '*') !== (bm === '*')) return am === '*' ? -1 : 1;
  return 0;
}
function decide(rules, method, path, fold) {
  const ps = segs(path); let best = null, bs = null;
  for (const r of rules) {
    if (r.method !== '*' && r.method !== method) continue;
    const sp = matchSpec(segs(r.pattern), ps, fold); if (!sp) continue;
    if (!best) { best = r; bs = sp; continue; }
    const c = cmpSpec(sp, bs, r.method, best.method);
    if (c > 0 || (c === 0 && r.effect === 'deny')) { best = r; bs = sp; }
  }
  return best;
}

// ---------- rules tree ----------
const COLS = [['GET', ['GET']], ['POST', ['POST']], ['PUT/PATCH', ['PUT', 'PATCH']], ['DELETE', ['DELETE']]];

function rulesPanel(tree) {
  const svc = tree.service;
  let rules = tree.rules.map((r) => ({ method: r.method, pattern: r.pattern, effect: r.effect }));
  let dirty = false;
  const fold = svc.case_insensitive;
  const open = new Set(['']);
  let filter = '';

  // build node map from spec ops, rule patterns and discovered paths
  const nodes = new Map();
  const node = (path) => {
    if (nodes.has(path)) return nodes.get(path);
    const n = { path, kids: new Set(), ops: {}, tried: {}, hits: 0, exact: false };
    nodes.set(path, n);
    if (path !== '') { const parent = path.slice(0, path.lastIndexOf('/')); node(parent).kids.add(path); }
    return n;
  };
  node('');
  const addPath = (p) => { const s = segs(p); return node(s.length ? '/' + s.join('/') : ''); };
  for (const op of tree.ops) { const n = addPath(op.path); n.exact = true; n.ops[op.method] = op.summary || '-'; }
  for (const x of tree.suggested || []) { const n = addPath(x.path); n.exact = true; n.sug = n.sug || {}; n.sug[x.method] = x.note || 'suggested'; }
  for (const d of tree.discovered) { const n = addPath(d.path); n.exact = true; n.tried[d.method] = true; n.hits += d.hits; n.disc = true; }
  for (const r of rules) { const s = segs(r.pattern); if (s[s.length - 1] === '**') addPath('/' + s.slice(0, -1).join('/')).folderRule = true; else addPath(r.pattern).exact = true; }

  const findRule = (m, pat) => rules.find((r) => r.method === m && r.pattern === pat);
  const setRule = (ms, pat, effect) => {
    for (const m of ms) {
      rules = rules.filter((r) => !(r.method === m && r.pattern === pat));
      if (effect) rules.push({ method: m, pattern: pat, effect });
    }
    dirty = true; render();
  };
  // a row targets either "path/**" (folder) or the exact path
  const cellState = (ms, target, probe) => {
    const explicit = ms.map((m) => findRule(m, target)?.effect || null);
    const eff = ms.map((m) => decide(rules, m, probe, fold)?.effect || 'deny');
    const same = (a) => a.every((x) => x === a[0]);
    return { explicit: same(explicit) ? explicit[0] : 'mixed', eff: same(eff) ? eff[0] : 'mixed' };
  };
  const cell = (ms, target, probe, n, isFolder) => {
    const st = cellState(ms, target, probe);
    const label = st.eff === 'allow' ? '✓' : st.eff === 'deny' ? '✕' : '~';
    const cls = ['cell', st.eff, st.explicit && st.explicit !== 'mixed' ? 'x' : '',
      !isFolder && tree.ops.length && n.exact && !ms.some((m) => n.ops[m]) && !ms.some((m) => n.tried[m]) && !(n.sug && ms.some((m) => n.sug[m])) ? 'nospec' : '',
      !isFolder && ms.some((m) => n.tried[m]) ? 'tried' : '',
      !isFolder && n.sug && ms.some((m) => n.sug[m]) ? 'sug' : ''].join(' ');
    const title = `${ms.join('/')} ${target}: ${st.explicit && st.explicit !== 'mixed' ? 'explicit ' + st.explicit : 'inherited (' + st.eff + ')'}. Click: inherit → allow → deny`;
    const next = st.explicit === 'allow' ? 'deny' : st.explicit === 'deny' ? null : 'allow';
    return h('td', { class: 'm' }, h('button', { class: cls, title, onclick: () => setRule(ms, target, next) }, label));
  };

  const body = h('tbody');
  const visible = (n) => !filter || n.path.toLowerCase().includes(filter) || [...n.kids].some((k) => visible(nodes.get(k)));
  const rowFor = (n, depth, mode) => {
    // mode: 'folder' (path/**), 'exact' (path only)
    const isFolder = mode === 'folder';
    const target = isFolder ? (n.path || '') + '/**' : n.path;
    const probe = isFolder ? (n.path || '') + '/\u0000any' : n.path;
    const name = n.path === '' ? '/ (everything)' : (mode === 'exact' && (n.kids.size || n.folderRule) ? '· this path only' : '/' + segs(n.path).pop());
    const hasKids = n.kids.size > 0;
    const summ = Object.entries(n.ops).map(([m, s]) => `${m}: ${s}`).concat(Object.entries(n.sug || {}).filter(([m]) => !n.ops[m]).map(([m, s]) => `${m}: ${s} (suggested)`)).join(' · ');
    return h('tr', {},
      h('td', { class: 'pth', style: `padding-left:${6 + depth * 16}px` },
        isFolder && hasKids ? h('span', { class: 'tog', onclick: () => { open.has(n.path) ? open.delete(n.path) : open.add(n.path); render(); } }, open.has(n.path) || filter ? '▾' : '▸') : h('span', { class: 'tog' }, ''),
        h('span', { class: 'mono', title: n.path || '/' }, name),
        n.disc && mode !== 'folder' ? h('span', { class: 'badge', title: 'an agent tried this and was denied' }, `tried ×${n.hits}`) : null,
        n.sug && mode !== 'folder' ? h('span', { class: 'badge sug', title: 'an agent says this endpoint exists; review it in Suggested endpoints' }, 'suggested') : null,
        summ && mode !== 'folder' ? h('span', { class: 'sum' }, summ.length > 90 ? summ.slice(0, 90) + '…' : summ) : null),
      ...COLS.map(([, ms]) => cell(ms, target, probe, n, isFolder)));
  };
  const walk = (path, depth) => {
    const n = nodes.get(path); if (!visible(n)) return;
    const hasKids = n.kids.size > 0;
    if (hasKids || n.folderRule || path === '') {
      body.append(rowFor(n, depth, 'folder'));
      if (hasKids && !(open.has(path) || filter)) return;
      if (n.exact && path !== '') body.append(rowFor(n, depth + 1, 'exact'));
      [...n.kids].sort().forEach((k) => walk(k, depth + 1));
    } else body.append(rowFor(n, depth, 'exact'));
  };
  const status = h('span', { class: 'mut' });
  const tester = h('span');
  const tm = h('select', {}, ...['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((m) => h('option', {}, m)));
  const tp = h('input', { placeholder: '/path/to/test', class: 'mono', style: 'width:260px', oninput: () => test() });
  tm.addEventListener('change', () => test());
  const test = () => {
    if (!tp.value) { tester.textContent = ''; return; }
    const r = decide(rules, tm.value, tp.value, fold);
    tester.className = r?.effect === 'allow' ? 'ok' : 'bad';
    tester.textContent = r ? `${r.effect} (${r.method} ${r.pattern})` : 'deny (no rule)';
  };
  const render = () => {
    body.replaceChildren(); walk('', 0);
    status.textContent = dirty ? `● unsaved changes · ${rules.length} rules` : `${rules.length} rules saved`;
    status.className = dirty ? 'warn' : 'mut'; test();
  };
  const all = (effect) => { rules = effect ? [{ method: '*', pattern: '/**', effect }] : []; dirty = true; render(); };
  const save = async () => {
    try { await api('PUT', `/api/services/${svc.id}/rules`, rules); dirty = false; render(); toast('Rules saved'); } catch (e) { toast(e.message, 5000); }
  };
  const generalise = () => {
    // turn tried paths with numeric / uuid segments into {id} templates (preview only)
    const re = /^(\d+|[0-9a-f]{8}-[0-9a-f-]{27}|[0-9a-f]{24,})$/i;
    const out = new Set(tree.discovered.map((d) => '/' + segs(d.path).map((s) => re.test(s) ? '{id}' : s).join('/')));
    alert('Suggested templates for tried paths:\n\n' + [...out].join('\n') + '\n\nAdd them by clicking cells after renaming, or use them in a rule.');
  };
  render();
  return h('div', { class: 'panel' },
    h('div', { class: 'row' }, h('h3', { style: 'margin:0' }, 'Rules'), status),
    h('p', { class: 'mut' }, 'Default is deny. Click a cell: inherit → allow → deny. Folder rows apply to everything under them; deeper and more exact rows win. Filled = explicit rule, outline = inherited. Orange = an agent tried it. Dashed purple = an agent suggested it.'),
    h('div', { class: 'row' },
      h('button', { onclick: () => all('allow') }, 'Allow all'), h('button', { onclick: () => all('deny') }, 'Deny all'),
      h('button', { onclick: () => { rules = [{ method: '*', pattern: '/**', effect: 'deny' }, { method: 'GET', pattern: '/**', effect: 'allow' }]; dirty = true; render(); } }, 'Read-only (GET)'),
      h('button', { onclick: () => all(null) }, 'Clear'),
      h('button', { onclick: () => { [...nodes.keys()].forEach((k) => open.add(k)); render(); } }, 'Expand all'),
      h('button', { onclick: () => { open.clear(); open.add(''); render(); } }, 'Collapse'),
      tree.discovered.length ? h('button', { onclick: generalise }, 'Suggest {id} templates') : null,
      tree.discovered.length ? h('button', { onclick: async () => { await api('DELETE', `/api/services/${svc.id}/discovered`); route(); } }, 'Forget tried paths') : null,
      h('input', { placeholder: 'filter paths', oninput: (e) => { filter = e.target.value.toLowerCase(); render(); } }),
      h('button', { class: 'pri', onclick: save }, 'Save rules')),
    h('table', { class: 'tree' }, h('thead', {}, h('tr', {}, h('th', {}, 'Path'), ...COLS.map(([l]) => h('th', { class: 'm' }, l)))), body),
    h('div', { class: 'row' }, 'Test:', tm, tp, tester));
}

// ---------- agent keys ----------
async function viewKeys() {
  const keys = await api('GET', '/api/keys');
  const name = h('input', { placeholder: 'e.g. metamcp-default' });
  const shown = h('div');
  const create = async () => {
    const k = await api('POST', '/api/keys', { name: name.value });
    const code = h('input', { value: k.key, readonly: true, class: 'mono', style: 'width:100%' });
    shown.replaceChildren(h('div', { class: 'panel' }, h('b', {}, 'Copy this key now. It is not shown again.'), code,
      h('div', { class: 'row' }, h('button', { onclick: () => { navigator.clipboard?.writeText(k.key); toast('Copied'); } }, 'Copy'),
        h('span', { class: 'mut' }, 'Use it as "Authorization: Bearer <key>" for the MCP endpoint (/mcp on the MCP port).'))));
    name.value = ''; refresh();
  };
  const list = h('tbody');
  const refresh = async () => {
    const ks = await api('GET', '/api/keys');
    list.replaceChildren(...ks.map((k) => h('tr', {}, h('td', {}, k.name), h('td', { class: 'mono' }, k.id), h('td', {}, fmtTime(k.created)),
      h('td', {}, fmtTime(k.last_used) || 'never'), h('td', {}, k.revoked ? h('span', { class: 'bad' }, 'revoked') :
        h('button', { onclick: async () => { if (confirm('Revoke ' + k.name + '?')) { await api('DELETE', '/api/keys/' + k.id); refresh(); } } }, 'Revoke')))));
  };
  $('#main').replaceChildren(h('h2', {}, 'Agent keys'),
    h('p', { class: 'mut' }, 'One key per MCP client (behind MetaMCP: one per MetaMCP namespace). The key name is what the audit log shows as the agent.'),
    h('div', { class: 'row' }, name, h('button', { class: 'pri', onclick: create }, 'Create key')), shown,
    h('table', {}, h('thead', {}, h('tr', {}, ...['Name', 'ID', 'Created', 'Last used', ''].map((x) => h('th', {}, x)))), list));
  refresh();
}

// ---------- audit ----------
async function viewAudit() {
  const svcs = await api('GET', '/api/services');
  const sv = h('select', {}, h('option', { value: '' }, 'all services'), ...svcs.map((s) => h('option', { value: s.name }, s.name)));
  const dv = h('select', {}, ...['', 'allow', 'deny', 'error', 'suggest', 'probe'].map((d) => h('option', { value: d }, d || 'all decisions')));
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
    const q = new URLSearchParams({ service: sv.value, decision: dv.value, limit: 300 });
    const rows = await api('GET', '/api/audit?' + q);
    body.replaceChildren(...rows.map((a) => h('tr', {},
      h('td', { class: 'mut' }, fmtTime(a.ts)), h('td', {}, a.agent), h('td', {}, a.service),
      h('td', { class: 'mono' }, a.method), h('td', { class: 'mono' }, a.path, a.query ? h('span', { class: 'mut' }, '?' + a.query) : null),
      h('td', { class: a.decision === 'allow' ? 'ok' : a.decision === 'suggest' || a.decision === 'probe' ? 'mut' : 'bad' }, a.decision), h('td', {}, a.status || ''),
      h('td', { class: 'mut' }, a.duration_ms + ' ms'), h('td', { class: 'mut mono' }, a.rule || a.error),
      h('td', {}, allowable(a) ? h('button', { onclick: () => allow(a) }, 'Allow') : null))));
  };
  sv.addEventListener('change', load); dv.addEventListener('change', load);
  $('#main').replaceChildren(h('div', { class: 'row' }, h('h2', { style: 'margin:0' }, 'Audit log'), sv, dv, h('button', { onclick: load }, 'Refresh')),
    h('p', { class: 'mut' }, 'Every call, allowed or not. Request and response bodies are never logged; secret-looking query values are masked.'),
    h('table', {}, h('thead', {}, h('tr', {}, ...['Time', 'Agent', 'Service', 'Method', 'Path', 'Decision', 'Status', 'Time', 'Rule / error', ''].map((x) => h('th', {}, x)))), body));
  load();
}
