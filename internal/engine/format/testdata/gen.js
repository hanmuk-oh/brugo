// Golden files from Bruno's own library. File names start with the kind: request_, folder_,
// collection_ or env_.
//   node gen.js           rewrite testdata/*.{yml,bru,json}
//   node gen.js parse DIR print {file: parsed} for the files in DIR
const fs = require('fs');
const path = require('path');

const root = process.env.BRUNO_FILESTORE
  || require('os').homedir() + '/.local/share/pnpm/global/5/.pnpm/@usebruno+filestore@0.15.0/node_modules/@usebruno/filestore';
const fsStore = require(root);
console.log = console.warn = () => {};

const parse = (file, text) => {
  const format = path.extname(file).slice(1);
  const kind = path.basename(file).split('_')[0];
  if (kind === 'folder') return fsStore.parseFolder(text, { format });
  if (kind === 'env') return fsStore.parseEnvironment(text, { format });
  if (kind === 'collection') {
    const r = fsStore.parseCollection(text, { format });
    return format === 'yml' ? { config: r.brunoConfig, root: r.collectionRoot } : { root: r };
  }
  return fsStore.parseRequest(text, { format });
};

if (process.argv[2] === 'parse') {
  const dir = process.argv[3];
  const out = {};
  for (const f of fs.readdirSync(dir)) out[f] = parse(f, fs.readFileSync(path.join(dir, f), 'utf8'));
  process.stdout.write(JSON.stringify(out));
  process.exit(0);
}

const kv = (name, value, extra) => ({ name, value, enabled: true, ...extra });
const auth = (mode, cfg) => (cfg ? { mode, [mode]: cfg } : { mode });
const body = (mode, extra) => ({ mode, ...extra });
const request = (name, req, extra) => ({
  type: 'http-request', name, seq: 2, tags: ['smoke', 'a-b'],
  settings: { encodeUrl: false, timeout: 500, followRedirects: false, maxRedirects: 3, forwardAuthorizationHeader: false },
  request: { method: 'POST', url: 'https://{{host}}/a/:id?q=1', headers: [], params: [], auth: auth('none'), body: body('none'), ...req },
  ...extra
});

const script = { req: 'const a = 1;\n\nif (a) {\n  bru.setVar("x", a);\n}', res: 'console.log(res.body);' };
const tests = 'test("ok", function () {\n  expect(res.status).to.equal(200);\n});';
const docs = '# Title\n\nSome *docs*: with `code`\n- item';

const example = {
  name: 'Created', description: 'made one', type: 'http-request',
  request: { url: 'https://{{host}}/a', method: 'post', headers: [kv('A', 'b'), kv('C: d', 'e', { enabled: false })], params: [kv('q', '1', { type: 'query' })], body: body('json', { json: '{\n  "a": 1\n}' }) },
  response: { status: 201, statusText: 'Created', headers: [{ name: 'content-type', value: 'application/json' }], body: { type: 'json', content: '{\n  "id": 1,\n\n  "ok": true\n}' } }
};

const oauth = (grantType, more) => ({
  grantType, accessTokenUrl: 'https://x/token', refreshTokenUrl: 'https://x/refresh', clientId: 'id', clientSecret: 's', scope: 'a b',
  credentialsPlacement: 'basic_auth_header', credentialsId: 'cred', tokenPlacement: 'header', tokenHeaderPrefix: 'Bearer', tokenSource: 'access_token',
  autoFetchToken: false, autoRefreshToken: true, ...more
});

const samples = {
  request_full: request('Full request', {
    headers: [kv('Content-Type', 'application/json'), kv('X: odd "name"', 'v', { enabled: false }), kv('X-Desc', '{{a}}', { description: "it's a header" })],
    params: [kv('q', '1', { type: 'query' }), kv('off', 'yes: #no', { type: 'query', enabled: false }), kv('id', '42', { type: 'path' })],
    auth: auth('bearer', { token: '{{token}}' }),
    body: body('json', { json: '{\n  "name": "a",\n  "list": [\n    1\n  ]\n}' }),
    script, tests, docs,
    vars: { req: [kv('a', 'multi\nline'), kv('n', '5', { local: false }), kv('l', 'x', { local: true, enabled: false })], res: [kv('token', 'res.body.token', { local: false })] },
    assertions: [kv('res.status', 'eq 200'), kv('res.body.name', 'isString', { enabled: false }), kv('res.body.n', 'between 1, 2')]
  }, { examples: [example, { name: 'Empty', request: { url: 'u', method: 'get' }, response: { status: 204, statusText: 'No Content' } }] }),
  request_text: request('Text', { body: body('text', { text: 'plain\n  indented\n}' }), auth: auth('basic', { username: 'u', password: 'p' }) }),
  request_xml: request('Xml', { body: body('xml', { xml: '<a>\n  <b/>\n</a>' }), auth: auth('apikey', { key: 'k', value: 'v', placement: 'queryparams' }) }),
  request_sparql: request('Sparql', { body: body('sparql', { sparql: 'SELECT ?s' }), auth: auth('inherit') }, { app: { enabled: true, code: '<div>\n  hi\n</div>' } }),
  request_form: request('Form', { body: body('formUrlEncoded', { formUrlEncoded: [kv('a', '1'), kv('b c', '2', { enabled: false, description: 'd' })] }), auth: auth('digest', { username: 'u', password: 'p' }) }),
  request_multipart: request('Multipart', {
    body: body('multipartForm', { multipartForm: [kv('t', 'v', { type: 'text', contentType: 'text/plain' }), kv('f', ['/tmp/a.png', 'b.txt'], { type: 'file' }), kv('m', 'a\nb', { type: 'text', enabled: false })] }),
    auth: auth('awsv4', { accessKeyId: 'a', secretAccessKey: 'b', sessionToken: 'c', service: 'd', region: 'e', profileName: 'f' })
  }),
  request_file: request('File', {
    body: body('file', { file: [{ filePath: '/tmp/x.bin', contentType: 'application/octet-stream', selected: true }, { filePath: 'y', contentType: '', selected: false }] }),
    auth: auth('ntlm', { username: 'u', password: 'p', domain: 'd' })
  }),
  request_graphql: { ...request('Query', { body: body('graphql', { graphql: { query: 'query {\n  me { id }\n}', variables: '{\n  "a": 1\n}' } }), auth: auth('wsse', { username: 'u', password: 'p' }) }), type: 'graphql-request' },
  request_oauth_code: request('Code', { auth: auth('oauth2', oauth('authorization_code', {
    callbackUrl: 'http://localhost/cb', authorizationUrl: 'https://x/auth', state: 'st', pkce: true,
    additionalParameters: {
      authorization: [{ name: 'prompt', value: 'login', sendIn: 'queryparams', enabled: true }],
      token: [{ name: 'aud', value: 'me', sendIn: 'body', enabled: true }],
      refresh: [{ name: 'X-R', value: '1', sendIn: 'headers', enabled: true }]
    }
  })) }),
  request_oauth_password: request('Password', { auth: auth('oauth2', oauth('password', { username: 'u', password: 'p', tokenPlacement: 'url', tokenQueryKey: 'at' })) }),
  request_oauth_client: request('Client', { auth: auth('oauth2', oauth('client_credentials')) }),
  request_oauth_implicit: request('Implicit', { auth: auth('oauth2', oauth('implicit', { callbackUrl: 'c', authorizationUrl: 'a', state: 's' })) }),
  request_oauth1: request('OAuth1', { auth: auth('oauth1', { consumerKey: 'k', consumerSecret: 's', accessToken: 't', accessTokenSecret: 'ts', signatureMethod: 'HMAC-SHA1', privateKey: 'key.pem', privateKeyType: 'file', version: '1.0', placement: 'header', includeBodyHash: true }) }),
  request_edgegrid: request('Edge', { auth: { mode: 'akamai-edgegrid', akamaiEdgegrid: { accessToken: 'a', clientToken: 'b', clientSecret: 'c', baseURL: 'd', maxBodySize: 10 } } }),
  request_custom: request('Custom: method #1', { method: 'PROPFIND', url: 'http://x' }),
  request_ws: {
    type: 'ws-request', name: 'Socket', seq: 3, tags: [], settings: { timeout: 1000, keepAliveInterval: 30 },
    request: { url: 'ws://{{host}}', headers: [kv('A', 'b')], auth: auth('inherit'), docs, body: { mode: 'ws', ws: [{ name: 'one', type: 'json', content: '{\n  "a": 1\n}', selected: true }, { name: 'two', type: 'text', content: 'hi', selected: false }] } }
  },
  request_grpc: {
    type: 'grpc-request', name: 'Rpc', seq: 4, tags: [], settings: {},
    request: { url: 'grpc://x', method: '/a.B/C', methodType: 'unary', protoPath: 'a.proto', headers: [kv('m', 'v')], auth: auth('none'), script: {}, assertions: [], body: { mode: 'grpc', grpc: [{ name: 'message 1', content: '{\n  "a": 1\n}' }, { name: 'message 2', content: '{}' }] } }
  }
};

// Values that a YAML writer has to decide how to quote, and text in other scripts.
const tricky = ['true', 'null', '123', '1.5', '0x1A', '1:30', '2026-01-02', '~', '-', '- a', '? a', 'a: b', 'a #b', '#b', '{a}', '[a]', '*a', '&a', '!a', '|a', '>a', '%a', '@a', '`a', '"a"', "'a'", 'a "b" c', "it's \"both\"", ' lead', 'trail ', 'back\\slash', '', 'yes', 'no', 'on', 'off', '=', '<<', '한글 값', 'emoji 🚀', '한글: "따옴표"', 'x'.repeat(200) + ' ' + 'y'.repeat(40), 'a\nb', 'a\nb\n', 'nbsp\u00a0end'];
samples.request_strings = request('한글 "요청": #1', { headers: tricky.map((v, i) => kv(`h${i}`, v)), params: [kv('q: x', 'true', { type: 'query' })] }, { tags: ['true', '1', '태그'] });

const defaults = {
  headers: [kv('X-A', '1'), kv('X-B', '2', { enabled: false })], auth: auth('basic', { username: 'u', password: 'p' }),
  script, tests, vars: { req: [kv('base', 'http://x', { local: false })], res: [kv('id', 'res.body.id', { local: false })] }
};
samples.folder_full = { meta: { name: 'Users', seq: 3, tags: ['x'] }, request: defaults, docs };
samples.folder_plain = { meta: { name: 'Plain' }, request: { auth: auth('inherit') } };
samples.collection_full = { request: defaults, docs };
samples.env_full = {
  name: 'local', color: '#ff0000',
  variables: [
    kv('host', 'localhost:8765', { secret: false }), kv('cert', 'line1\nline2', { secret: false, enabled: false }),
    kv('n', 5, { secret: false, dataType: 'number' }), kv('o', { a: 1 }, { secret: false, dataType: 'object' }),
    kv('d', 'x', { secret: false, description: 'what it is' }), kv('token', '', { secret: true }), kv('other', '', { secret: true, enabled: false })
  ]
};
samples.env_extends = { name: 'child', extends: ['base', 'other one'], variables: [] };

const config = {
  name: 'Sample', version: '1', ignore: ['node_modules', '.git'], presets: { requestType: 'http', requestUrl: 'http://x', defaultEnvironment: 'local' },
  proxy: { inherit: false, config: { protocol: 'http', hostname: 'p', port: 8080, auth: { username: 'u', password: 'p' }, bypassProxy: 'localhost' } },
  clientCertificates: { certs: [{ domain: 'a', type: 'cert', certFilePath: 'c', keyFilePath: 'k', passphrase: 'pp' }, { domain: 'b', type: 'pfx', pfxFilePath: 'f', passphrase: '' }] },
  protobuf: { protoFiles: [{ path: 'a.proto' }], importPaths: [{ path: 'i', enabled: false }] },
  scripts: { flow: 'sequential' }
};

for (const f of fs.readdirSync(__dirname)) {
  if (/^(request|folder|collection|env)_.*\.(yml|bru|json|saved)$/.test(f) && !f.includes('_hand')) fs.unlinkSync(path.join(__dirname, f));
}
for (const [name, sample] of Object.entries(samples)) {
  const kind = name.split('_')[0];
  for (const format of ['yml', 'bru']) {
    const s = structuredClone(sample);
    const o = { format };
    const text = kind === 'folder' ? fsStore.stringifyFolder(s, o)
      : kind === 'env' ? fsStore.stringifyEnvironment(s, o)
      : kind === 'collection' ? fsStore.stringifyCollection(s, structuredClone(config), o)
      : fsStore.stringifyRequest(s, o);
    fs.writeFileSync(path.join(__dirname, `${name}.${format}`), text);
  }
}
for (const f of fs.readdirSync(__dirname)) {
  if (!/\.(yml|bru)$/.test(f)) continue;
  fs.writeFileSync(path.join(__dirname, `${f}.json`), JSON.stringify(parse(f, fs.readFileSync(path.join(__dirname, f), 'utf8')), null, 1) + '\n');
}
// What Bruno writes when it saves each file again, where that differs from the file.
const resave = (file, text) => {
  const o = { format: path.extname(file).slice(1) };
  const kind = file.split('_')[0];
  if (kind === 'folder') return fsStore.stringifyFolder(fsStore.parseFolder(text, o), o);
  if (kind === 'env') return fsStore.stringifyEnvironment(fsStore.parseEnvironment(text, o), o);
  if (kind === 'collection') {
    const r = fsStore.parseCollection(text, o);
    return fsStore.stringifyCollection(r.collectionRoot || r, r.brunoConfig, o);
  }
  return fsStore.stringifyRequest(fsStore.parseRequest(text, o), o);
};
for (const f of fs.readdirSync(__dirname)) {
  if (!/\.(yml|bru)$/.test(f)) continue;
  const saved = path.join(__dirname, `${f}.saved`);
  fs.rmSync(saved, { force: true });
  const text = fs.readFileSync(path.join(__dirname, f), 'utf8');
  const out = resave(f, text);
  if (out !== text) fs.writeFileSync(saved, out);
}
// The repository's sample collection, parsed in place.
const api = path.join(__dirname, '../../../../examples/sample-api');
const expected = {};
for (const f of fs.readdirSync(api, { recursive: true })) {
  if (!f.endsWith('.yml')) continue;
  const base = path.basename(f);
  const kind = base === 'folder.yml' ? 'folder' : base === 'opencollection.yml' ? 'collection' : f.startsWith('environments') ? 'env' : 'request';
  try {
    expected[f] = { kind, parsed: parse(`${kind}_x.yml`, fs.readFileSync(path.join(api, f), 'utf8')) };
  } catch (e) { /* broken on purpose */ }
}
fs.writeFileSync(path.join(__dirname, 'sample-api.json'), JSON.stringify(expected, null, 1) + '\n');
