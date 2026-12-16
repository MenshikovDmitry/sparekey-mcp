// End-to-end test through the official TypeScript MCP client (the SDK family MetaMCP uses).
// Usage: KEY=kh_... node mcp-e2e.mjs   (run where @modelcontextprotocol/sdk is installed)
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';

const URL_ = process.env.MCP_URL || 'http://127.0.0.1:8080/mcp';
const results = [];
const check = (name, ok, detail = '') => { results.push(ok); console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? '  — ' + detail : ''}`); };

async function connect(key) {
  const t = new StreamableHTTPClientTransport(new URL(URL_), { requestInit: { headers: key ? { Authorization: 'Bearer ' + key } : {} } });
  const c = new Client({ name: 'e2e', version: '1' });
  await c.connect(t);
  return c;
}
const route = (a) => { const m = String(a.method || 'GET').toUpperCase(); if (m === 'GET' || m === 'HEAD') { const { method, ...rest } = a; return ['http_get', rest]; } return ['http_write', a]; };
const call = async (c, args) => {
  const [name, a] = route(args);
  const r = await c.callTool({ name, arguments: a });
  const text = r.content?.[0]?.text || '';
  return { err: !!r.isError, text, json: parse(text) };
};

// Parses sparekey's compact answer: "key: value" lines (one nested level,
// indented two spaces) up to "body:", then the body as text.
function parse(text) {
  const out = {}; const lines = text.split('\n'); let cur = null;
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    if (l === 'body:') { out.body = lines.slice(i + 1).join('\n'); break; }
    let m = l.match(/^ {2}([^:]+): (.*)$/);
    const unq = (v) => (/^".*"$/.test(v) ? JSON.parse(v) : v);
    if (m && cur) { out[cur][m[1]] = unq(m[2]); continue; }
    m = l.match(/^([^ :]+):(?: (.*))?$/);
    if (m) { if (m[2] === undefined) { cur = m[1]; out[cur] = {}; } else { cur = null; out[m[1]] = /^\d+$/.test(m[2]) ? +m[2] : m[2]; } }
  }
  return out;
}

// auth
for (const [name, key] of [['no key', null], ['wrong key', 'kh_abc_def'], ['garbage', 'hello']]) {
  try { await connect(key); check(`rejects ${name}`, false, 'connected'); }
  catch (e) { check(`rejects ${name}`, /401|nauthorized|invalid|no bearer/i.test(String(e)), String(e).slice(0, 80)); }
}
const c = await connect(process.env.KEY);
const tools = (await c.listTools()).tools.map((t) => t.name).sort();
check('lists 8 tools', JSON.stringify(tools) === '["http_get","http_request","http_write","list_services","search","suggest_paths","suggest_service","upload_url"]', tools.join(','));
{ // the deprecated alias still works
  const r = await c.callTool({ name: 'http_request', arguments: { service: 'notes', method: 'GET', path: '/notes/1' } });
  check('http_request alias works', !r.isError, r.content?.[0]?.text?.slice(0, 80));
}

const ls = (await c.callTool({ name: 'list_services', arguments: {} })).content[0].text;
check('list_services shows notes, grouped by method', /notes:/.test(ls) && /GET: \/[^\n]/.test(ls) && /DELETE: none/.test(ls), ls.slice(0, 200));
const opsTxt = (await c.callTool({ name: 'search', arguments: { service: 'notes' } })).content[0].text;
check('search lists only allowed ops', !opsTxt.includes('/admin') && !opsTxt.includes('DELETE') && /GET\t\/notes/.test(opsTxt), opsTxt.slice(0, 200));

let r = await call(c, { service: 'notes', method: 'GET', path: '/notes' });
check('GET /notes allowed, token injected', !r.err && r.json?.status === 200 && r.json.body.includes('buy milk'), `status ${r.json?.status}`);
check('Set-Cookie stripped from response', !r.text.includes('leak'));
check('rate-limit header passed through', r.json?.headers?.['X-Ratelimit-Remaining'] === '99', JSON.stringify(r.json?.headers));

r = await call(c, { service: 'notes', method: 'POST', path: '/notes', body: { text: 'from agent' } });
check('POST /notes with JSON body allowed', r.json?.status === 201, r.text.slice(0, 90));

r = await call(c, { service: 'notes', method: 'GET', path: '/admin/users' });
check('GET /admin/users denied (default deny)', r.err && /not allowed/.test(r.text), r.text.slice(0, 110));
r = await call(c, { service: 'notes', method: 'DELETE', path: '/notes/1' });
check('DELETE /notes/1 denied by explicit rule', r.err && /DELETE \/notes\/\{id\}/.test(r.text), r.text.slice(0, 110));
r = await call(c, { service: 'notes', method: 'POST', path: '/notes', headers: { 'X-HTTP-Method-Override': 'DELETE' } , body: {text: 'x'}});
check('method override header ignored (still a POST)', r.json?.status === 201);

const evil = ['/notes/../admin/users', '/notes/%2e%2e/admin/users', '/notes/%2E%2E%2Fadmin%2Fusers', '/notes//admin', '/notes\\..\\admin', '/notes;/../admin', 'notes', '/notes?x=1', '/notes/%00'];
for (const p of evil) {
  r = await call(c, { service: 'notes', method: 'GET', path: p });
  check(`traversal rejected: ${p}`, r.err && /path rejected/.test(r.text), r.text.slice(0, 70));
}
r = await call(c, { service: 'notes', method: 'TRACE', path: '/notes' });
check('TRACE method rejected', r.err);

r = await call(c, { service: 'notes', method: 'GET', path: '/echo', headers: { Authorization: 'Bearer stolen', Cookie: 'a=b', 'X-Forwarded-For': '1.2.3.4' } });
const echoed = r.json?.body || '';
check('agent Authorization/Cookie/XFF headers dropped', !echoed.includes('stolen') && !echoed.includes('a=b') && !echoed.includes('1.2.3.4'));
check('echoed token redacted in body', !echoed.includes('dummy-notes-token-123') && echoed.includes('[REDACTED]') && r.json?.redacted === 'true');
check('echoed token not anywhere in the answer', !r.text.includes('dummy-notes-token-123'));

r = await call(c, { service: 'notes', method: 'GET', path: '/redirect' });
check('redirect not followed, 302 returned to agent', r.json?.status === 302 && r.json.headers?.Location === 'http://evil.example/steal');
r = await call(c, { service: 'notes', method: 'GET', path: '/big' });
check('large response: capped upstream, cut to budget, handle to read on', r.json?.problem?.kind === 'truncated' && /response size cap/.test(r.json?.problem?.hint || '') && /^r_/.test(r.json?.handle || '') && r.json.body.length <= 6000, r.text.slice(0, 200));
const h1 = r.json?.handle;
r = await call(c, { handle: h1, offset: 6000 });
check('handle reads the next slice', !r.err && r.json.body.length > 0 && !/^status/m.test(r.text), r.text.slice(0, 100));
const other = await connect(process.env.KEY2 || process.env.KEY);
if (process.env.KEY2) { r = await call(other, { handle: h1 }); check('handle refused for another agent key', r.err && /unknown or expired handle/.test(r.text)); }
r = await call(c, { service: 'notes', method: 'POST', path: '/notes', query: { _method: 'DELETE' }, body: { text: 'x' } });
check('_method override refused', r.err && /_method/.test(r.text));
r = await call(c, { service: 'notes', method: 'GET', path: '/notes/%31' });
check('encoded unreserved character rejected', r.err && /path rejected/.test(r.text));
r = await call(c, { service: 'nope', method: 'GET', path: '/x' });
check('unknown service denied', r.err && /unknown service/.test(r.text));
r = await call(c, { service: 'notes', method: 'GET', path: '/notes', query: { access_token: 'x', limit: 5 } });
check('query params forwarded', r.json?.status === 200);

const ok = results.every(Boolean);
// structured API errors
const errCase = async (code) => call(c, { service: 'notes', method: 'GET', path: '/errors/' + code });
r = await errCase('422');
check('422: validation kind with field errors', r.err && r.json?.error?.kind === 'validation' && /amount: The amount must be positive/.test(r.json.error.fields || '') && r.json.error.retryable === 'false', r.text.slice(0, 300));
r = await errCase('429');
check('429: rate_limited, retryable, Retry-After passed on', r.json?.error?.kind === 'rate_limited' && r.json.error.retry_after === '30' && r.json.error.retryable === 'true', r.text.slice(0, 200));
r = await errCase('503');
check('503 HTML page: api_unavailable, title only, short body', r.json?.error?.kind === 'api_unavailable' && r.json.error.message === '503 Service Unavailable' && r.json.body.length <= 1500, r.text.slice(0, 300));
r = await errCase('405');
check('405: allowed methods listed', r.json?.error?.kind === 'method_not_allowed' && r.json.error.allowed_methods === 'GET, POST', r.text.slice(0, 200));
for (const [code, kind] of [['401', 'auth'], ['403', 'forbidden'], ['404', 'not_found'], ['409', 'conflict'], ['500', 'api_error']]) {
  r = await errCase(code);
  check(`${code}: ${kind}`, r.err && r.json?.error?.kind === kind, r.text.slice(0, 160));
}
r = await errCase('notjson');
check('JSON content type with HTML body: invalid_json problem', !r.err && r.json?.problem?.kind === 'invalid_json', r.text.slice(0, 200));
r = await errCase('empty');
check('JSON content type with empty body: empty_body problem', r.json?.problem?.kind === 'empty_body', r.text.slice(0, 200));
r = await call(c, { service: 'notes', method: 'GET', path: '/notes', query: { '.method': 'DELETE' } });
check('.method query refused as an override', r.err && r.json?.error?.kind === 'refused', r.text.slice(0, 160));
r = await call(c, { service: 'notes', method: 'GET', path: '/**' });
check('wildcard path refused', r.err && /must not contain/.test(r.text), r.text.slice(0, 160));
r = await call(c, { service: 'notes', method: 'GET', path: '/notes', offset: -5, handle: 'r_nope' });
check('bad handle and negative offset: clean error', r.err && /unknown or expired handle/.test(r.text), r.text.slice(0, 160));
const sr = await c.callTool({ name: 'search', arguments: { service: 'no-such-svc', wait: 5 } });
check('search wait on unknown service: clean error, no crash', sr.isError && /no service matches/.test(sr.content[0].text), sr.content[0].text.slice(0, 120));
const kw = await c.callTool({ name: 'search', arguments: { keyword: '*'.repeat(5000) } });
check('huge keyword pattern: clean error, no crash', kw.isError && /longer than/.test(kw.content[0].text), kw.content[0].text.slice(0, 120));
for (const how of ['unicode', 'cap', 'hex']) {
  r = await call(c, { service: 'notes', method: 'GET', path: '/leak/' + how, max_chars: 60000 });
  const t = r.text.replace(/\\u00([0-9a-f]{2})/gi, (_, h) => String.fromCharCode(parseInt(h, 16)));
  check(`token disguised as ${how} is redacted`, !t.includes('dummy-notes') && !t.includes('dummy-notes-token-123'.split('').map((x) => x.charCodeAt(0).toString(16)).join('').slice(0, 16)), r.text.slice(-120));
}

console.log(`\n${results.filter(Boolean).length}/${results.length} checks passed`);
process.exit(ok ? 0 : 1);
