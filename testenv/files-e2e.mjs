// End-to-end test of files and images through the MCP TypeScript client.
// Usage: KEY=kh_... node files-e2e.mjs   (after setup.sh; see README)
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';

const URL_ = process.env.MCP_URL || 'http://127.0.0.1:8080/mcp';
const results = [];
const check = (name, ok, detail = '') => { results.push(ok); console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail && !ok ? '  — ' + detail : ''}`); };

const c = new Client({ name: 'files-e2e', version: '1' });
await c.connect(new StreamableHTTPClientTransport(new URL(URL_), { requestInit: { headers: { Authorization: 'Bearer ' + process.env.KEY } } }));
const tool = async (name, args) => {
  const r = await c.callTool({ name, arguments: args });
  return { err: !!r.isError, text: r.content?.[0]?.text || '', content: r.content || [] };
};
const route = (a) => { const m = String(a.method || 'GET').toUpperCase(); if (m === 'GET' || m === 'HEAD') { const { method, ...rest } = a; return ['http_get', rest]; } return ['http_write', a]; };
const http = (args) => tool(...route({ service: 'notes', ...args }));
const fileId = (t) => (t.match(/f_[0-9a-f]{24}/) || [])[0];
// The body in sparekey's compact form: "key: value" lines, one nested level.
const body = (t) => {
  const out = {}; let cur = null;
  for (const l of (t.split('body:\n')[1] || '').split('\n')) {
    const val = (v) => (/^".*"$/.test(v) ? JSON.parse(v) : /^\d+$/.test(v) ? +v : v === 'true' ? true : v === 'false' ? false : v);
    let m = l.match(/^ {2}([^:]+): (.*)$/);
    if (m && cur) { out[cur][m[1]] = val(m[2]); continue; }
    m = l.match(/^([^ :]+):(?: (.*))?$/);
    if (m) { if (m[2] === undefined) { cur = m[1]; out[cur] = {}; } else { cur = null; out[m[1]] = val(m[2]); } }
  }
  return out;
};
const info = async (id) => body((await http({ method: 'GET', path: `/files/${id}/info`, max_chars: 2000 })).text);

const tools = (await c.listTools()).tools.map((t) => t.name);
check('upload_url tool listed', tools.includes('upload_url'));

// Image: shown inline, and kept as a file.
let r = await http({ method: 'GET', path: '/images/1' });
const img = r.content.find((x) => x.type === 'image');
check('image comes back as MCP image content', !r.err && img?.mimeType === 'image/png' && Buffer.from(img.data, 'base64').subarray(1, 4).toString() === 'PNG', r.text);
check('image also has a file id', !!fileId(r.text), r.text);

// Binary download: metadata only, no bytes in the answer.
r = await http({ method: 'GET', path: '/files/1' });
const stl = fileId(r.text);
check('binary download gives a file id', !r.err && !!stl, r.text);
check('file metadata: name and type', r.text.includes('cube.stl') && r.text.includes('model/stl'), r.text);
check('no file bytes in the answer', !r.text.includes('solid cube') && r.content.length === 1 && r.text.length < 600, `${r.text.length} chars`);

// Download one service file, upload it again (raw body): same bytes arrive.
const want = await info('1');
r = await http({ method: 'POST', path: '/files', body_file: stl });
const up1 = body(r.text).id;
const got1 = up1 && await info(up1);
check('body_file sends the file as the raw body', !r.err && got1?.sha256 === want.sha256 && got1.type === 'model/stl', r.text);

// Multipart: text fields plus the file.
r = await http({ method: 'POST', path: '/files', form: { title: 'Cube', collection: 'tests' }, form_files: { file: stl } });
const up2 = body(r.text).id;
const got2 = up2 && await info(up2);
check('form_files sends multipart with the file name', got2?.sha256 === want.sha256 && got2.name === 'cube.stl' && got2.fields?.title === 'Cube', JSON.stringify(got2));

// A file that carries the token comes back redacted, even when sent on.
r = await http({ method: 'GET', path: '/files/leaky' });
const leak = fileId(r.text);
check('a binary carrying the token is marked redacted', r.text.includes('redacted: true'), r.text);
r = await http({ method: 'POST', path: '/files', body_file: leak });
const up3 = body(r.text).id;
check('the token never leaves in a forwarded file', up3 && (await info(up3)).has_token === false);

// File from a URL that sparekey downloads.
r = await http({ method: 'POST', path: '/files', body_file: 'http://notes-api:9000/public/part.stl' });
const up4 = body(r.text).id;
const got4 = up4 && await info(up4);
check('body_file from a URL', got4?.size === 11 + 256 * 8 && got4.type === 'model/stl', r.text);
r = await http({ method: 'POST', path: '/files', body_file: 'http://169.254.169.254/latest/meta-data' });
check('URL to the metadata address refused', r.err && /blocked address|refused/.test(r.text), r.text);

// Upload URL: the "shell" PUTs a local file, then the agent sends it on.
r = await tool('upload_url', {});
const url = (r.text.match(/http:\/\/\S+\/upload\/u_[A-Za-z0-9_-]+\//) || [])[0];
check('upload_url gives a URL', !r.err && !!url, r.text);
const local = Buffer.concat([Buffer.from('solid local\n'), Buffer.alloc(3 << 20, 7)]); // 3 MB, over the MCP body cap
let res = await fetch(url + 'local.stl', { method: 'PUT', body: local });
const upj = await res.json();
check('upload accepted (3 MB)', res.status === 200 && !!fileId(upj.file || '') && upj.name === 'local.stl' && upj.bytes === local.length, JSON.stringify(upj));
{
  const fd = new FormData();
  fd.append('f', new Blob(['solid a']), 'a.stl');
  fd.append('f', new Blob(['solid b']), 'b.stl');
  res = await fetch(url, { method: 'POST', body: fd });
  const j = await res.json();
  check('same URL takes a multipart batch', res.status === 200 && j.files?.length === 2 && j.files[1].name === 'b.stl' && j.uses_left === 47, JSON.stringify(j));
}
r = await http({ method: 'POST', path: '/files', form_files: { file: upj.file } });
const up5 = body(r.text).id;
const got5 = up5 && await info(up5);
check('uploaded file sent on as multipart', got5?.size === local.length && got5.name === 'local.stl', r.text);

// An executable dressed as an image is refused at the upload.
r = await tool('upload_url', {});
const url2 = (r.text.match(/http:\/\/\S+\/upload\/u_[A-Za-z0-9_-]+\//) || [])[0];
res = await fetch(url2 + 'photo.png', { method: 'PUT', body: Buffer.from('MZ\x90\x00\x03\x00\x00\x00', 'latin1') });
check('upload whose bytes contradict its type refused', res.status === 415 && res.headers.get('cache-control') === 'no-store', `${res.status}`);

// Rules still apply to the call that sends the file.
r = await http({ method: 'PUT', path: '/files/1', body_file: stl });
check('sending a file to a path the rules do not allow is denied', r.err && r.text.includes('not allowed'), r.text);
r = await http({ method: 'POST', path: '/files', body_file: 'f_000000000000000000000000' });
check('unknown file id refused', r.err && r.text.includes('unknown_file'), r.text);

const failed = results.filter((x) => !x).length;
console.log(`\n${results.length - failed}/${results.length} passed`);
process.exit(failed ? 1 : 0);
