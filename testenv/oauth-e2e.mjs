// A real MCP client signing in to sparekey with OAuth (dynamic client
// registration, PKCE), the way a Claude connector does. Two steps, so a
// browser can do the sign-in in between:
//   node oauth-e2e.mjs start          prints the sign-in URL to open
//   node oauth-e2e.mjs finish <code>  trades the code and calls tools
// State is kept in $STATE (default /tmp/sparekey-oauth-state.json).
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';
import { readFileSync, writeFileSync, existsSync } from 'node:fs';

const MCP = process.env.MCP || 'http://127.0.0.1:8080/mcp';
const STATE = process.env.STATE || '/tmp/sparekey-oauth-state.json';
const REDIRECT = 'http://127.0.0.1:8976/callback';
const st = existsSync(STATE) ? JSON.parse(readFileSync(STATE, 'utf8')) : {};
const save = () => writeFileSync(STATE, JSON.stringify(st));

const provider = {
  get redirectUrl() { return REDIRECT; },
  get clientMetadata() { return { client_name: 'sparekey e2e client', redirect_uris: [REDIRECT], grant_types: ['authorization_code', 'refresh_token'], response_types: ['code'], token_endpoint_auth_method: 'none' }; },
  clientInformation: () => st.client,
  saveClientInformation: (c) => { st.client = c; save(); },
  tokens: () => st.tokens,
  saveTokens: (t) => { st.tokens = t; save(); },
  redirectToAuthorization: (u) => { st.authURL = u.toString(); save(); },
  saveCodeVerifier: (v) => { st.verifier = v; save(); },
  codeVerifier: () => st.verifier,
};

let ok = 0, bad = 0;
const check = (name, cond, extra) => { if (cond) ok++; else { bad++; console.log('FAIL', name, extra ?? ''); } };
const text = (r) => (r.content || []).map((c) => c.text).join('\n');

const [, , step, code] = process.argv;
const transport = () => new StreamableHTTPClientTransport(new URL(MCP), { authProvider: provider });

if (step === 'start') {
  const c = new Client({ name: 'e2e', version: '1' });
  try { await c.connect(transport()); console.log('connected without sign-in?'); process.exit(1); }
  catch (e) { check('asks to sign in', /Unauthorized/i.test(e.name + e.message), e.message); }
  check('registered a client', !!st.client?.client_id);
  check('has a sign-in URL', !!st.authURL);
  console.log(st.authURL);
} else if (step === 'finish') {
  const t = transport();
  await t.finishAuth(code);
  check('got tokens', st.tokens?.access_token?.startsWith('skt_') && st.tokens?.refresh_token?.startsWith('skr_'));
  const c = new Client({ name: 'e2e', version: '1' });
  await c.connect(transport());
  const tools = (await c.listTools()).tools.map((x) => x.name);
  check('lists tools', tools.includes('http_request') && tools.includes('list_services'), tools);
  const svcs = text(await c.callTool({ name: 'list_services', arguments: {} }));
  check('sees its user\'s services', /notes/.test(svcs), svcs);
  const r = await c.callTool({ name: 'http_request', arguments: { service: 'notes', method: 'GET', path: '/notes/2' } });
  check('per-key limits do not apply to OAuth', !r.isError, text(r));
  await c.close();
  // a refreshed token works and the old refresh token is spent
  const old = st.tokens.refresh_token;
  const meta = await (await fetch(new URL('/.well-known/oauth-authorization-server', MCP))).json();
  const rf = await fetch(meta.token_endpoint, { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: new URLSearchParams({ grant_type: 'refresh_token', refresh_token: old, client_id: st.client.client_id }) });
  const nt = await rf.json();
  check('refresh works', rf.ok && nt.refresh_token && nt.refresh_token !== old, nt);
  const again = await fetch(meta.token_endpoint, { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: new URLSearchParams({ grant_type: 'refresh_token', refresh_token: old, client_id: st.client.client_id }) });
  check('old refresh token refused', again.status === 400);
  st.tokens = nt; save();
  const c2 = new Client({ name: 'e2e', version: '1' });
  await c2.connect(transport());
  check('new access token works', /notes/.test(text(await c2.callTool({ name: 'list_services', arguments: {} }))));
  await c2.close();
} else if (step === 'key') {
  // the agent key, limited to GET /notes/1 on notes by the UI test
  const c = new Client({ name: 'e2e', version: '1' });
  await c.connect(new StreamableHTTPClientTransport(new URL(MCP), { requestInit: { headers: { Authorization: 'Bearer ' + process.env.KEY } } }));
  const r1 = await c.callTool({ name: 'http_request', arguments: { service: 'notes', method: 'GET', path: '/notes/1' } });
  check('key allow passes', !r1.isError, text(r1));
  const r2 = await c.callTool({ name: 'http_request', arguments: { service: 'notes', method: 'GET', path: '/notes/2' } });
  check('key limit blocks', r2.isError && /agent key/.test(text(r2)), text(r2));
  await c.close();
} else {
  console.log('usage: oauth-e2e.mjs start | finish <code> | key'); process.exit(2);
}
console.log(`${ok}/${ok + bad} checks passed`);
process.exit(bad ? 1 : 0);
