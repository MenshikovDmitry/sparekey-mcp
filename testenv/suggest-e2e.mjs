import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';
const c = new Client({ name: 'sug', version: '1' });
await c.connect(new StreamableHTTPClientTransport(new URL('http://127.0.0.1:8080/mcp'), { requestInit: { headers: { Authorization: 'Bearer ' + process.env.KEY } } }));
const route = (a) => { const m = String(a.method || 'GET').toUpperCase(); if (m === 'GET' || m === 'HEAD') { const { method, ...rest } = a; return ['http_get', rest]; } return ['http_write', a]; };
const call = async (name, a) => { const r = await c.callTool({ name, arguments: a }); return { err: !!r.isError, t: r.content[0].text }; };
let pass = 0, fail = 0; const ok = (n, b, extra='') => { b ? pass++ : fail++; console.log((b ? 'PASS ' : 'FAIL ') + n, b ? '' : extra); };
const phase = process.argv[2];
if (phase === 'suggest') {
  const tools = (await c.listTools()).tools.map(t => t.name);
  ok('suggest_paths tool listed', tools.includes('suggest_paths'));
  let r = await call('suggest_paths', { service: 'notes-nospec', paths: [
    { method: 'GET', path: '/notes', note: 'List notes' },
    { method: 'POST', path: '/notes', note: 'Create a note\u0007 with \n control chars ' + 'x'.repeat(300) },
    { method: 'get', path: '/notes/{id}', note: 'Get one note' },
    { method: 'DELETE', path: '/notes/{id}' },
    { method: 'GET', path: '/notes/**', note: 'everything' },
    { method: 'TRACE', path: '/notes' },
    { method: 'GET', path: '/a/../admin/users' },
    { method: 'GET', path: '/echo', note: 'already allowed' },
    { method: 'GET', path: '/notes', note: 'dup' } ] });
  console.log(r.t);
  ok('4 added', /^added: 4$/m.test(r.t), r.t);
  ok('wildcard rejected', r.t.includes('/notes/**'));
  ok('TRACE rejected', /TRACE\t/.test(r.t));
  ok('traversal rejected', r.t.includes('/a/../admin/users'));
  ok('already-allowed skipped', r.t.includes('already allowed'));
  r = await call(...route({ service: 'notes-nospec', method: 'GET', path: '/notes' }));
  ok('suggested path still denied', r.err && /not allowed/.test(r.t), r.t);
  r = await call('suggest_paths', { service: 'notes-nospec', paths: [{ method: 'GET', path: '/notes', note: 'rewritten note' }] });
  ok('resubmit does not add or rewrite', /^added: 0$/m.test(r.t), r.t);
  r = await call('suggest_paths', { service: 'notes-nospec', paths: Array.from({ length: 51 }, (_, i) => ({ method: 'GET', path: '/x' + i })) });
  ok('51 per call rejected', r.err && /at most 50/.test(r.t), r.t);
  r = await call('suggest_paths', { service: 'nope', paths: [{ method: 'GET', path: '/x' }] });
  ok('unknown service rejected', r.err, r.t);
  r = await call('search', { service: 'notes-nospec' });
  ok('search shows only /echo before approval', /^allowed_total: 1$/m.test(r.t) && /pending_user_review/.test(r.t), r.t);
} else {
  let r = await call('search', { service: 'notes-nospec' });
  // operations come as rows; take the path column
  const ops = r.t.split('\n').map(l => l.trim().split('\t').find(x => x.startsWith('/'))).filter(Boolean);
  ok('approved endpoints now listed', ops.includes('/notes') && ops.includes('/notes/{id}') && /method=GET/.test(r.t), JSON.stringify(ops));
  ok('unapproved POST not listed', !r.t.split('\n').some(l => /^\s*POST\t\/notes/.test(l)) && /declined_by_user: \[[^\]]*"POST \/notes"/.test(r.t), r.t);
  r = await call(...route({ service: 'notes-nospec', method: 'GET', path: '/notes/1' }));
  ok('approved template path works', !r.err && /^status: 200$/m.test(r.t), r.t.slice(0, 200));
  r = await call(...route({ service: 'notes-nospec', method: 'POST', path: '/notes', body: { text: 'x' } }));
  ok('dismissed suggestion still denied', r.err, r.t);
}
console.log(`${pass} passed, ${fail} failed`);
await c.close();
