// brugo sidecar: a long-lived Node process that runs requests with @usebruno/cli's own
// runSingleRequest, so behaviour matches `bru run` (scripts, tests, assertions, auth) without
// paying Node start-up per request, and runtime variables (bru.setVar) survive between runs.
//
// Usage: node sidecar.js <path-to-@usebruno/cli>
// Protocol: newline-delimited JSON. stdin gets commands, stdout gets replies/events.
//   {"id":1,"op":"open","root":"/abs/collection","env":"local"}  -> {"id":1,"ok":true}
//   {"id":2,"op":"env","env":"broken"}                          -> {"id":2,"ok":true}
//   {"id":3,"op":"run","target":"users","recursive":true}       -> {"id":3,"event":"result","result":{...}}*
//                                                                 {"id":3,"ok":true,"done":true,"log":"..."}
//   Instead of target, "plan":{paths,delay,iterations,bail,parallel,concurrency} runs an explicit
//   list (sidecar_plan.js); each request is then announced with a "start" event and the final reply may say why it halted ("halt").
//   {"id":7,"op":"tags"}                                        -> {"id":7,"ok":true,"tags":{rel:[..]}}
//   {"id":4,"op":"cancel"}                                      -> {"id":4,"ok":true}
//   {"id":5,"op":"resetVars"}                                   -> {"id":5,"ok":true}
//   {"id":6,"op":"vars"}                                        -> {"id":6,"ok":true,"vars":{...}}
// Errors: {"id":n,"ok":false,"error":"..."}
'use strict';

const path = require('path');
const fs = require('fs');
const readline = require('readline');
const { createRequire } = require('module');
const { AsyncLocalStorage } = require('async_hooks');
const { setMaxListeners } = require('events');

const cliDir = process.argv[2];
if (!cliDir) {
  process.stderr.write('usage: sidecar.js <@usebruno/cli dir>\n');
  process.exit(2);
}
const cliRequire = createRequire(path.join(cliDir, 'src', 'index.js'));

// Keep stdout for the protocol; everything bru prints is captured into the current run's log.
const writeOut = process.stdout.write.bind(process.stdout);
const send = (obj) => {
  let line;
  try {
    line = JSON.stringify(obj);
  } catch (err) {
    line = JSON.stringify({ id: obj.id, ok: false, error: 'unserialisable reply: ' + err.message });
  }
  writeOut(line + '\n');
};
let logBuf = [];
// A large response leaves hundreds of megabytes of buffers and strings behind, which V8 is in
// no hurry to collect while idle. Variables, cookies and tokens stay as they are.
let release = null;
function releaseMemory() {
  clearTimeout(release);
  if (global.gc && process.memoryUsage().rss > 160 << 20) {
    release = setTimeout(() => {
      global.gc();
      global.gc();
    }, 500);
    release.unref();
  }
}
// Set while a request runs beside others: its {name, lines}, so its output can be told apart.
const branch = new AsyncLocalStorage();
const capture = (level, ...args) => {
  let text = args.map((a) => (typeof a === 'string' ? a : safeInspect(a))).join(' ');
  const mine = branch.getStore();
  if (mine && level !== 'engine') text = `[${mine.name}] ${text}`;
  (mine ? mine.lines : logBuf).push(text);
  send({ id: 0, event: 'console', level, text: text.slice(0, 16384), at: Date.now() });
};
const safeInspect = (v) => {
  try {
    return require('util').inspect(v, { depth: 4, colors: false });
  } catch {
    return String(v);
  }
};
for (const level of ['log', 'info', 'warn', 'error', 'debug']) console[level] = capture.bind(null, level);
process.stdout.write = (chunk, ...rest) => {
  capture('log', String(chunk).replace(/\n$/, ''));
  const cb = rest.find((r) => typeof r === 'function');
  if (cb) cb();
  return true;
};
// bru's helpers call process.exit on fatal input errors; turn that into a catchable error.
process.exit = (code) => {
  throw new Error(`bru tried to exit (code ${code}): ${logBuf.slice(-3).join(' | ')}`);
};

// bru keeps the response bytes off its result, so note them as they are decoded. This has to
// happen before run-single-request takes its own reference to the function.
const rawBodies = new WeakMap(); // response headers object -> Buffer
const common = cliRequire('./utils/common');
const parseData = common.parseDataFromResponse;
if (parseData) {
  common.parseDataFromResponse = (response, ...rest) => {
    const parsed = parseData(response, ...rest);
    if (response.headers && parsed.dataBuffer) rawBodies.set(response.headers, parsed.dataBuffer);
    return parsed;
  };
}
const MAX_BODY_BYTES = 32 << 20;

function attachBytes(response) {
  const buf = response?.headers && rawBodies.get(response.headers);
  if (!buf || buf.length > MAX_BODY_BYTES) return;
  // A text body already travels exactly; don't send it twice.
  if (typeof response.data === 'string' && Buffer.from(response.data).equals(buf)) response.bodyExact = true;
  else response.bodyBase64 = buf.toString('base64');
}

patchOAuth2(); // sidecar_tools.js; before anything takes a reference to what it wraps
patchVariables(); // sidecar_plan.js; likewise
const { runSingleRequest } = cliRequire('./runner/run-single-request');
const { createCollectionJsonFromPathname, findItemInCollection, getCallStack, getEffectiveTagsByPathname, FORMAT_CONFIG } = cliRequire('./utils/collection');
const { loadEnvironmentFromFile } = cliRequire('./utils/environment');
const { sanitizeResultsForReporter } = cliRequire('./utils/sanitize-results');
const { getOptions } = cliRequire('./utils/bru');
const { cloneDeep, isEqual } = cliRequire('lodash');
const prepareRequest = cliRequire('./runner/prepare-request');
const interpolateVars = cliRequire('./runner/interpolate-vars');
const filestore = cliRequire('@usebruno/filestore');
const { parseDotEnv } = filestore;
const { getEnvVars } = cliRequire('./utils/bru');
let getSystemProxy = null;
try {
  ({ getSystemProxy } = cliRequire('@usebruno/requests'));
} catch {}

const state = {
  root: null,
  envName: '',
  envVars: {},
  envFileDescriptor: null,
  runtimeVariables: {},
  processEnvVars: {},
  globalEnvVars: {},
  // Values typed for secret variables, per environment file. Bruno never writes them to disk
  // (the app keeps them in its own encrypted store), so they live as long as this process.
  secrets: new Map(),
  abort: null
};

async function open(root, envName) {
  if (!fs.existsSync(root)) throw new Error(`collection not found: ${root}`);
  swapTokens(state.root, root);
  state.root = root;
  state.runtimeVariables = {};
  loadDotEnv();
  await detectProxy();
  setEnv(envName);
}

function loadDotEnv() {
  state.processEnvVars = { ...process.env };
  const dotEnvPath = path.join(state.root, '.env');
  if (parseDotEnv && fs.existsSync(dotEnvPath)) {
    Object.assign(state.processEnvVars, parseDotEnv(fs.readFileSync(dotEnvPath, 'utf8')));
  }
}

// The session's secret values for an environment file, including those of the files it extends.
function sessionSecrets(filePath, format, seen = new Set()) {
  if (!state.secrets.size || seen.has(filePath) || !fs.existsSync(filePath)) return {};
  seen.add(filePath);
  const out = {};
  const { extends: parents } = filestore.parseEnvironment(fs.readFileSync(filePath, 'utf8').replace(/\r\n/g, '\n'), { format });
  for (const parent of [].concat(parents || [])) {
    Object.assign(out, sessionSecrets(path.join(path.dirname(filePath), parent + extOf(format)), format, seen));
  }
  return Object.assign(out, state.secrets.get(filePath));
}

function setEnv(envName) {
  state.envName = envName || '';
  state.envVars = {};
  state.envFileDescriptor = null;
  state.envSecrets = new Set();
  if (!state.envName) return;
  const collection = createCollectionJsonFromPathname(state.root);
  const ext = FORMAT_CONFIG[collection.format].ext;
  const filePath = path.join(state.root, 'environments', `${state.envName}${ext}`);
  if (!fs.existsSync(filePath)) throw new Error(`environment not found: environments/${state.envName}${ext}`);
  const { variables, inheritedVariables, ownVariables } = loadEnvironmentFromFile({ filePath, name: state.envName });
  state.envVars = { ...variables };
  state.envSecrets = new Set([...(inheritedVariables || []), ...ownVariables].filter((v) => v.secret).map((v) => v.name));
  for (const [name, value] of Object.entries(sessionSecrets(filePath, collection.format))) {
    // A plain row of the file itself wins over a secret it inherits.
    if (name in state.envVars && !ownVariables.some((v) => v.name === name && !v.secret)) state.envVars[name] = value;
    // So a script's write doesn't copy an inherited secret's row into this file.
    for (const v of inheritedVariables || []) if (v.name === name && v.secret) v.value = value;
  }
  state.envFileDescriptor = { path: filePath, format: collection.format, inheritedEnvironmentVariables: inheritedVariables, envFileVariables: [] };
}

// Global environments are workspace files: <workspace>/environments/<name>.yml.
function setGlobalEnv(workspace, name) {
  state.globalEnvVars = {};
  state.globalSecrets = new Set();
  if (!name) return;
  const file = path.join(workspace, 'environments', `${name}.yml`);
  if (!fs.existsSync(file)) throw new Error(`global environment not found: ${file}`);
  const parsed = filestore.parseEnvironment(fs.readFileSync(file, 'utf8'), { format: 'yml' });
  state.globalEnvVars = { ...getEnvVars(parsed), __name__: name };
  state.globalSecrets = new Set((parsed.variables || []).filter((v) => v.secret).map((v) => v.name));
  for (const [key, value] of Object.entries(sessionSecrets(file, 'yml'))) {
    if (key in state.globalEnvVars) state.globalEnvVars[key] = value;
  }
}

// What `{{` can refer to at `path`, strongest first, plus the built-in `{{$…}}` functions.
function completions({ path: p }) {
  const variables = [];
  const seen = new Set();
  const add = (source, name, value, secret) => {
    if (!name || name === '__name__' || seen.has(name)) return;
    seen.add(name);
    const text = typeof value === 'string' ? value : JSON.stringify(value);
    variables.push({ source, name, value: String(text ?? '').slice(0, 2000), secret: !!secret });
  };
  const addList = (source, list) => (list || []).forEach((v) => v.enabled !== false && add(source, v.name, v.value));
  Object.entries(state.runtimeVariables).forEach(([k, v]) => add('runtime', k, v));
  const format = formatOf(state.root);
  // A broken file must not take the whole list down.
  const attempt = (fn) => {
    try {
      fn();
    } catch {}
  };
  const parts = String(p || '').split('/').slice(0, -1);
  for (let i = parts.length; i > 0; i--) {
    attempt(() => addList('folder', fileOps.readFolder({ path: parts.slice(0, i).join('/') }).folder.request?.vars?.req));
  }
  // As a run merges them: an environment wins over the collection, which wins over the global one.
  Object.entries(state.envVars).forEach(([k, v]) => add('env', k, v, state.envSecrets?.has(k)));
  attempt(() => addList('collection', fileOps.readCollection().root.request?.vars?.req));
  Object.entries(state.globalEnvVars).forEach(([k, v]) => add('global', k, v, state.globalSecrets?.has(k)));
  attempt(() => {
    const dotEnv = path.join(state.root, '.env');
    Object.entries(parseDotEnv(fs.readFileSync(dotEnv, 'utf8'))).forEach(([k, v]) => add('.env', 'process.env.' + k, v));
  });
  attempt(() => tokenVariables().forEach(([k, v]) => add('oauth2', k, v, true)));
  let functions = [];
  attempt(() => {
    functions = Object.keys(cliRequire('@usebruno/common').mockDataFunctions);
  });
  return { format, variables, functions };
}

// ---- file operations (same parser/serialiser the Bruno app uses) ----

const formatOf = (root) => (fs.existsSync(path.join(root, 'opencollection.yml')) ? 'yml' : 'bru');
const extOf = (format) => (format === 'yml' ? '.yml' : '.bru');
const folderFileOf = (format) => (format === 'yml' ? 'folder.yml' : 'folder.bru');
const safeName = (name) =>
  String(name || '')
    .trim()
    .replace(/[\\/:*?"<>|\x00-\x1f]/g, '-')
    .replace(/\s+/g, ' ')
    .slice(0, 120) || 'untitled';

function inRoot(rel) {
  if (!state.root) throw new Error('no collection open');
  const p = path.resolve(state.root, rel || '');
  if (p !== state.root && !p.startsWith(state.root + path.sep)) throw new Error(`path escapes collection: ${rel}`);
  return p;
}

// On Windows a virus scanner or indexer can hold a just-written file for a moment.
function retryBusy(fn) {
  for (let i = 0; ; i++) {
    try {
      return fn();
    } catch (err) {
      if (i >= 10 || !['EBUSY', 'EPERM', 'EACCES'].includes(err.code)) throw err;
      Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 30 * (i + 1));
    }
  }
}
const renameRetry = (from, to) => retryBusy(() => fs.renameSync(from, to));

function writeAtomic(file, text) {
  const tmp = `${file}.tmp-${process.pid}`;
  fs.writeFileSync(tmp, text);
  renameRetry(tmp, file);
}

function uniquePath(dir, base, ext) {
  let p = path.join(dir, base + ext);
  for (let i = 2; fs.existsSync(p); i++) p = path.join(dir, `${base} ${i}${ext}`);
  return p;
}

const rel = (abs) => path.relative(state.root, abs).split(path.sep).join('/');

function nextSeq(dir, format) {
  let max = 0;
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    let seq;
    try {
      if (e.isDirectory()) {
        const ff = path.join(dir, e.name, folderFileOf(format));
        if (fs.existsSync(ff)) seq = filestore.parseFolder(fs.readFileSync(ff, 'utf8'), { format })?.meta?.seq;
      } else if (e.name.endsWith(extOf(format)) && !/^(folder|collection|opencollection)\./.test(e.name)) {
        seq = filestore.parseRequest(fs.readFileSync(path.join(dir, e.name), 'utf8'), { format })?.seq;
      }
    } catch {}
    if (Number.isFinite(Number(seq))) max = Math.max(max, Number(seq));
  }
  return max + 1;
}

// Requests and folders of dir, in the order Bruno shows them: folders first, each by seq then name.
function siblings(dir, format) {
  const out = [];
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const abs = path.join(dir, e.name);
    let seq;
    if (e.isDirectory()) {
      if (e.name.startsWith('.') || e.name === 'node_modules') continue;
      if (dir === state.root && (e.name === 'environments' || e.name === 'mocks')) continue;
      try {
        seq = filestore.parseFolder(fs.readFileSync(path.join(abs, folderFileOf(format)), 'utf8'), { format })?.meta?.seq;
      } catch {}
    } else {
      if (!e.name.endsWith(extOf(format)) || /^(folder|collection|opencollection)\./.test(e.name)) continue;
      try {
        seq = filestore.parseRequest(fs.readFileSync(abs, 'utf8'), { format })?.seq;
      } catch {}
    }
    const n = Number(seq);
    out.push({ abs, dir: e.isDirectory(), seq: Number.isFinite(n) && n > 0 ? n : Infinity, name: e.name.toLowerCase() });
  }
  out.sort((a, b) => b.dir - a.dir || (a.seq === b.seq ? a.name.localeCompare(b.name) : a.seq - b.seq));
  return out.map((s) => s.abs);
}

function setSeq(abs, seq, format) {
  if (fs.statSync(abs).isDirectory()) {
    const { folder } = fileOps.readFolder({ path: rel(abs) });
    folder.meta = { ...(folder.meta || {}), seq };
    writeAtomic(path.join(abs, folderFileOf(format)), filestore.stringifyFolder(folder, { format }));
    return;
  }
  const item = filestore.parseRequest(fs.readFileSync(abs, 'utf8'), { format });
  if (item.seq === seq) return;
  item.seq = seq;
  writeAtomic(abs, filestore.stringifyRequest(item, { format }));
}

// The request exactly as a run would send it (inherited headers and auth, variables filled in),
// without sending it. Used to generate code.
async function prepare(p) {
  const collection = createCollectionJsonFromPathname(state.root);
  const [item] = getCallStack([inRoot(p)], collection, { recursive: false });
  if (!item) throw new Error(`not a request: ${p}`);
  const request = await prepareRequest(cloneDeep(item), collection);
  interpolateVars(request, cloneDeep(state.envVars), { ...state.runtimeVariables }, state.processEnvVars);
  let { method, url, headers, data, mode } = request;
  // A binary body is a Buffer or a stream; name the file instead of dumping it.
  const file = item.request.body?.mode === 'file' && item.request.body.file?.find((f) => f.selected);
  if (file) data = `<contents of ${file.filePath}>`;
  return { method, url, headers, data, mode };
}

// The keys of opencollection.yml that filestore reads and writes. Everything else in the file
// (authors, environments, other tools' extensions, comments) has to survive a settings save.
const collectionKeys = [
  ['opencollection'],
  ['info', 'name'],
  ['info', 'version'],
  ...['protobuf', 'proxy', 'clientCertificates'].map((k) => ['config', k]),
  ...['headers', 'auth', 'variables', 'actions', 'scripts'].map((k) => ['request', k]),
  ['docs'],
  ['bundled'],
  ...['ignore', 'presets', 'scripts', 'openapi'].map((k) => ['extensions', 'bruno', k])
];

function patchCollectionYml(oldText, newText) {
  const YAML = createRequire(cliRequire.resolve('@usebruno/filestore'))('yaml');
  const doc = YAML.parseDocument(oldText);
  const fresh = YAML.parseDocument(newText);
  const plain = (d, p) => {
    const node = d.getIn(p, true);
    return node === undefined ? undefined : node.toJSON();
  };
  for (const p of collectionKeys) {
    // An empty `config:` or the like can't take children.
    for (let i = 1; i < p.length; i++) {
      const parent = p.slice(0, i);
      if (doc.hasIn(parent) && !YAML.isMap(doc.getIn(parent, true))) doc.deleteIn(parent);
    }
    if (fresh.hasIn(p)) {
      if (!isEqual(plain(doc, p), plain(fresh, p))) doc.setIn(p, fresh.getIn(p, true));
    } else if (doc.hasIn(p)) {
      doc.deleteIn(p);
      for (let i = p.length - 1; i > 0; i--) {
        const parent = doc.getIn(p.slice(0, i), true);
        if (YAML.isMap(parent) && !parent.items.length) doc.deleteIn(p.slice(0, i));
      }
    }
  }
  const out = doc.toString({ lineWidth: 0 });
  return oldText.includes('\r\n') ? out.replace(/\r?\n/g, '\r\n') : out;
}

const requestTemplate = (format, method) =>
  format === 'yml'
    ? `info:\n  name: x\n  type: http\n  seq: 1\n\nhttp:\n  method: ${method}\n  url: ""\n`
    : `meta {\n  name: x\n  type: http\n  seq: 1\n}\n\n${method.toLowerCase()} {\n  url: \n  body: none\n  auth: inherit\n}\n`;
const folderTemplate = (format) =>
  format === 'yml' ? 'info:\n  name: x\n  type: folder\n' : 'meta {\n  name: x\n}\n';

const fileOps = {
  readItem({ path: p }) {
    const format = formatOf(state.root);
    return { item: filestore.parseRequest(fs.readFileSync(inRoot(p), 'utf8'), { format }) };
  },
  writeItem({ path: p, item }) {
    const format = formatOf(state.root);
    writeAtomic(inRoot(p), filestore.stringifyRequest(item, { format }));
    return {};
  },
  readFolder({ path: p }) {
    const format = formatOf(state.root);
    const ff = path.join(inRoot(p), folderFileOf(format));
    const text = fs.existsSync(ff) ? fs.readFileSync(ff, 'utf8') : folderTemplate(format);
    const folder = filestore.parseFolder(text, { format });
    if (!fs.existsSync(ff)) folder.meta = { ...(folder.meta || {}), name: path.basename(inRoot(p)) };
    return { folder };
  },
  writeFolder({ path: p, folder }) {
    const format = formatOf(state.root);
    writeAtomic(path.join(inRoot(p), folderFileOf(format)), filestore.stringifyFolder(folder, { format }));
    return {};
  },
  readCollection() {
    const format = formatOf(state.root);
    if (format !== 'yml') {
      const f = path.join(state.root, 'collection.bru');
      const root = fs.existsSync(f) ? filestore.parseCollection(fs.readFileSync(f, 'utf8'), { format }) : {};
      const config = JSON.parse(fs.readFileSync(path.join(state.root, 'bruno.json'), 'utf8'));
      return { root, config };
    }
    const parsed = filestore.parseCollection(fs.readFileSync(path.join(state.root, 'opencollection.yml'), 'utf8'), { format });
    return { root: parsed.collectionRoot, config: parsed.brunoConfig };
  },
  writeCollection({ root, config }) {
    const format = formatOf(state.root);
    if (format !== 'yml') {
      writeAtomic(path.join(state.root, 'collection.bru'), filestore.stringifyCollection(root, config, { format }));
      writeAtomic(path.join(state.root, 'bruno.json'), JSON.stringify(config, null, 2) + '\n');
      return {};
    }
    const file = path.join(state.root, 'opencollection.yml');
    writeAtomic(file, patchCollectionYml(fs.readFileSync(file, 'utf8'), filestore.stringifyCollection(root, config, { format })));
    return {};
  },
  newRequest({ dir, name, method, type, typeChosen }) {
    const format = formatOf(state.root);
    const d = inRoot(dir);
    let presets = {};
    try {
      presets = fileOps.readCollection().config.presets || {};
    } catch {}
    // The collection's preset type applies unless one was picked in the dialog.
    if (!typeChosen && ['http', 'graphql'].includes(presets.requestType)) {
      const preset = `${presets.requestType}-request`;
      if (preset !== type) [type, method] = [preset, preset === 'graphql-request' ? 'POST' : 'GET'];
    }
    const item = filestore.parseRequest(requestTemplate(format, (method || 'GET').toUpperCase()), { format });
    item.name = String(name || 'New Request').trim();
    if (presets.requestUrl) item.request.url = presets.requestUrl;
    if (type === 'graphql-request') {
      item.type = type;
      item.request.body = { ...(item.request.body || {}), mode: 'graphql', graphql: { query: '', variables: '' } };
    }
    item.seq = nextSeq(d, format);
    item.settings = newRequestSettings();
    const file = uniquePath(d, safeName(item.name), extOf(format));
    writeAtomic(file, filestore.stringifyRequest(item, { format }));
    return { path: rel(file) };
  },
  newFolder({ dir, name }) {
    const format = formatOf(state.root);
    const d = inRoot(dir);
    const folderDir = uniquePath(d, safeName(name), '');
    const folder = filestore.parseFolder(folderTemplate(format), { format });
    folder.meta = { ...(folder.meta || {}), name: String(name || 'New Folder').trim(), seq: nextSeq(d, format) };
    fs.mkdirSync(folderDir);
    writeAtomic(path.join(folderDir, folderFileOf(format)), filestore.stringifyFolder(folder, { format }));
    return { path: rel(folderDir) };
  },
  rename({ path: p, name }) {
    const format = formatOf(state.root);
    const abs = inRoot(p);
    name = String(name || '').trim();
    if (!name) throw new Error('name is empty');
    if (fs.statSync(abs).isDirectory()) {
      const { folder } = fileOps.readFolder({ path: p });
      folder.meta = { ...(folder.meta || {}), name };
      fs.writeFileSync(path.join(abs, folderFileOf(format)), filestore.stringifyFolder(folder, { format }));
      let dest = abs;
      if (path.basename(abs) !== safeName(name)) {
        dest = uniquePath(path.dirname(abs), safeName(name), '');
        renameRetry(abs, dest);
      }
      return { path: rel(dest) };
    }
    const item = filestore.parseRequest(fs.readFileSync(abs, 'utf8'), { format });
    item.name = name;
    writeAtomic(abs, filestore.stringifyRequest(item, { format }));
    let dest = abs;
    if (path.basename(abs) !== safeName(name) + extOf(format)) {
      dest = uniquePath(path.dirname(abs), safeName(name), extOf(format));
      renameRetry(abs, dest);
    }
    return { path: rel(dest) };
  },
  clone({ path: p }) {
    const format = formatOf(state.root);
    const abs = inRoot(p);
    const dir = path.dirname(abs);
    if (fs.statSync(abs).isDirectory()) {
      const { folder } = fileOps.readFolder({ path: p });
      const name = `${folder.meta?.name || path.basename(abs)} copy`;
      const dest = uniquePath(dir, safeName(name), '');
      fs.cpSync(abs, dest, { recursive: true });
      folder.meta = { ...(folder.meta || {}), name, seq: nextSeq(dir, format) };
      writeAtomic(path.join(dest, folderFileOf(format)), filestore.stringifyFolder(folder, { format }));
      return { path: rel(dest) };
    }
    const item = filestore.parseRequest(fs.readFileSync(abs, 'utf8'), { format });
    item.name = `${item.name} copy`;
    item.seq = nextSeq(dir, format);
    const dest = uniquePath(dir, safeName(item.name), extOf(format));
    writeAtomic(dest, filestore.stringifyRequest(item, { format }));
    return { path: rel(dest) };
  },
  // Move p into dir, placing it before `before` ("" = at the end), and renumber that folder.
  move({ path: p, dir, before }) {
    const format = formatOf(state.root);
    const abs = inRoot(p);
    const target = inRoot(dir);
    if (abs === state.root) throw new Error('cannot move the collection root');
    if (target === abs || target.startsWith(abs + path.sep)) throw new Error('cannot move a folder into itself');
    const beforeAbs = before ? inRoot(before) : '';
    let dest = abs;
    if (path.dirname(abs) !== target) {
      const ext = fs.statSync(abs).isDirectory() ? '' : extOf(format);
      dest = uniquePath(target, path.basename(abs, ext), ext);
      renameRetry(abs, dest);
    }
    // Like Bruno, folders and requests are numbered separately.
    const isDir = fs.statSync(dest).isDirectory();
    const order = siblings(target, format).filter((s) => s !== dest && fs.statSync(s).isDirectory() === isDir);
    const at = order.indexOf(beforeAbs);
    order.splice(at < 0 ? order.length : at, 0, dest);
    order.forEach((file, i) => setSeq(file, i + 1, format));
    return { path: rel(dest) };
  },
  // Append a response to the request file as a saved example. `request` is the unsaved editor
  // state, if any; only its shape goes into the example, the file's request is left alone.
  saveExample({ path: p, name, request, response }) {
    const format = formatOf(state.root);
    const abs = inRoot(p);
    const item = filestore.parseRequest(fs.readFileSync(abs, 'utf8'), { format });
    const { url, method, headers, params, body } = request || item.request;
    // .bru indents blank lines and normalises line endings, as in the Bruno app; that's fine.
    const same = (s) => String(s ?? '').replace(/\r\n/g, '\n').replace(/^[ \t]+$/gm, '');
    const summary = (list) =>
      JSON.stringify((list || []).map((e) => [e.name, e.response?.status, same(e.response?.body?.content)]));
    item.examples = [
      ...(item.examples || []),
      { name, type: item.type, request: { url, method, headers, params, body }, response }
    ];
    const text = filestore.stringifyRequest(item, { format });
    // Check what would be read back: GraphQL in .yml drops examples silently, and .bru can't
    // hold a body containing ''' (it would garble it).
    const examples = filestore.parseRequest(text, { format }).examples || [];
    if (examples.length !== item.examples.length) throw new Error('this request type cannot store examples');
    if (summary(examples) !== summary(item.examples)) {
      throw new Error(`the .${format} format cannot store this response body unchanged`);
    }
    writeAtomic(abs, text);
    return { examples };
  },
  delete({ path: p }) {
    const abs = inRoot(p);
    if (abs === state.root) throw new Error('refusing to delete the collection root');
    retryBusy(() => fs.rmSync(abs, { recursive: true, force: true }));
    return {};
  },
  newCollection({ parent, name }) {
    name = String(name || '').trim();
    if (!name) throw new Error('name is empty');
    const parentDir = path.resolve(parent || '.');
    if (!fs.existsSync(parentDir)) throw new Error(`folder not found: ${parentDir}`);
    const dir = uniquePath(parentDir, safeName(name), '');
    const parsed = filestore.parseCollection(`opencollection: 1.0.0\n\ninfo:\n  name: x\n`, { format: 'yml' });
    const config = { ...(parsed.brunoConfig || {}), opencollection: '1.0.0', name, type: 'collection', ignore: ['node_modules', '.git'] };
    fs.mkdirSync(path.join(dir, 'environments'), { recursive: true });
    fs.writeFileSync(path.join(dir, 'opencollection.yml'), filestore.stringifyCollection(parsed.collectionRoot || {}, config, { format: 'yml' }));
    return { root: dir };
  }
};

// ---- environment files ----

// yml files can hold keys filestore doesn't know about, so they are patched rather than rewritten.
function rewriteYmlEnv(text, variables, originals) {
  const YAML = createRequire(cliRequire.resolve('@usebruno/filestore'))('yaml');
  const doc = YAML.parseDocument(text);
  const oldNodes = doc.get('variables')?.items || [];
  const fresh = YAML.parseDocument(filestore.stringifyEnvironment({ name: 'x', variables }, { format: 'yml' })).get('variables');
  const items = variables.map((v, i) => {
    const at = originals.indexOfMatch[i];
    if (at < 0) return fresh.items[i];
    const o = originals.list[at];
    // An untouched entry keeps its node, with its comments and anything written by hand.
    if (o.name === v.name && isEqual(o.value, v.value) && o.enabled === v.enabled && !!o.secret === v.secret) return oldNodes[at];
    const node = fresh.items[i];
    const managed = ['name', 'value', 'secret', 'disabled', 'description', 'type'];
    for (const pair of oldNodes[at]?.items || []) {
      if (!managed.includes(String(pair.key))) node.items.push(pair);
    }
    return node;
  });
  if (!items.length) doc.delete('variables');
  else if (YAML.isSeq(doc.get('variables'))) Object.assign(doc.get('variables'), { items, flow: false });
  else {
    fresh.items = items;
    doc.set('variables', fresh);
  }
  return doc.toString({ lineWidth: 0 });
}

function withEnvName(text, name) {
  const YAML = createRequire(cliRequire.resolve('@usebruno/filestore'))('yaml');
  const doc = YAML.parseDocument(text);
  doc.set('name', name);
  return doc.toString({ lineWidth: 0 });
}

function envLocation({ scope, workspace, name }) {
  const global = scope === 'global';
  if (global && !workspace) throw new Error('no workspace');
  const format = global ? 'yml' : formatOf(state.root);
  const dir = path.join(global ? workspace : state.root, 'environments');
  if (/[\\/]/.test(name || '') || name === '..') throw new Error(`bad environment name: ${name}`);
  return { format, dir, file: path.join(dir, `${name}${extOf(format)}`) };
}

// The file of a new environment called name; it must not take the place of another one.
function newEnvFile(msg, name, current) {
  name = String(name || '').trim();
  if (!name || name.startsWith('.') || name.endsWith('.') || safeName(name) !== name) {
    throw new Error(`not usable as a file name: "${name}"`);
  }
  const { file, format } = envLocation({ ...msg, name });
  const sameFile = current && file.toLowerCase() === current.toLowerCase();
  if (!sameFile && fs.existsSync(file)) throw new Error(`environment "${name}" already exists`);
  return { name, file, format };
}

const hashOf = (text) => require('crypto').createHash('sha256').update(text).digest('hex');

const envOps = {
  dotenv() {
    if (state.root) loadDotEnv();
    return {};
  },
  envRead(msg) {
    const { file, format } = envLocation(msg);
    const text = fs.readFileSync(file, 'utf8');
    const env = filestore.parseEnvironment(text.replace(/\r\n/g, '\n'), { format });
    const secrets = state.secrets.get(file) || {};
    const variables = (env.variables || []).map((v) => ({
      name: v.name,
      value: v.secret ? secrets[v.name] ?? '' : v.value,
      enabled: v.enabled !== false,
      secret: !!v.secret
    }));
    return { variables, hash: hashOf(text) };
  },
  // variables are the edited rows; "was" is the name a row had when read ("" = new row).
  envWrite(msg) {
    const { file, format } = envLocation(msg);
    const text = fs.readFileSync(file, 'utf8');
    if (!msg.force && hashOf(text) !== msg.hash) return { conflict: true };
    const env = filestore.parseEnvironment(text.replace(/\r\n/g, '\n'), { format });
    const originals = { list: env.variables || [], indexOfMatch: [] };
    const used = new Set();
    const secrets = {};
    const variables = msg.variables.map((e) => {
      const at = originals.list.findIndex((o, i) => !used.has(i) && e.was && o.name === e.was);
      used.add(at);
      originals.indexOfMatch.push(at);
      const shadowed = !e.enabled && msg.variables.some((o) => o.name === e.name && o.enabled && !o.secret);
      if (e.secret && e.value !== '' && !shadowed) secrets[e.name] = e.value;
      return {
        type: 'text',
        ...originals.list[at],
        name: e.name,
        value: e.secret ? '' : e.value,
        enabled: e.enabled,
        secret: e.secret
      };
    });
    let out = format === 'yml'
      ? rewriteYmlEnv(text, variables, originals)
      : filestore.stringifyEnvironment({ ...env, variables }, { format });
    if (text.includes('\r\n')) out = out.replace(/\r?\n/g, '\r\n');
    writeAtomic(file, out);
    state.secrets.set(file, secrets);
    return envOps.envRead(msg);
  },
  envCreate(msg) {
    const { name, file, format } = newEnvFile(msg, msg.name);
    fs.mkdirSync(path.dirname(file), { recursive: true });
    writeAtomic(file, filestore.stringifyEnvironment({ name, variables: [] }, { format }));
    return { name };
  },
  envClone(msg) {
    const source = envLocation(msg).file;
    const { name, file, format } = newEnvFile(msg, msg.to);
    const text = fs.readFileSync(source, 'utf8');
    writeAtomic(file, format === 'yml' ? withEnvName(text, name) : text);
    if (state.secrets.has(source)) state.secrets.set(file, { ...state.secrets.get(source) });
    return { name };
  },
  envRename(msg) {
    const source = envLocation(msg).file;
    const { name, file, format } = newEnvFile(msg, msg.to, source);
    const text = fs.readFileSync(source, 'utf8');
    const out = format === 'yml' ? withEnvName(text, name) : text;
    fs.renameSync(source, file);
    if (out !== text) writeAtomic(file, out);
    const secrets = state.secrets.get(source);
    state.secrets.delete(source);
    if (secrets) state.secrets.set(file, secrets);
    return { name };
  },
  envDelete(msg) {
    const { file } = envLocation(msg);
    fs.rmSync(file, { force: true });
    state.secrets.delete(file);
    return {};
  }
};

// The `{{?name}}` questions of items, found the way bru finds them (it skips such requests).
async function promptNames(items, collection) {
  const { extractPromptVariables } = cliRequire('@usebruno/common').utils;
  const names = new Set();
  for (const item of items) {
    try {
      const request = await prepareRequest(cloneDeep(item), collection);
      const { vars, collectionVariables, folderVariables, requestVariables, globalEnvironmentVariables, ...rest } = request;
      const all = { ...state.globalEnvVars, ...state.envVars, ...collectionVariables, ...folderVariables, ...requestVariables, ...state.runtimeVariables };
      [...extractPromptVariables(rest), ...extractPromptVariables(all)].forEach((n) => names.add(n));
    } catch {} // the run itself will report what is wrong with it
  }
  return [...names];
}

// Puts the answers in place of the questions; returns a function that undoes it.
function fillPrompts(roots, prompts) {
  const undo = [];
  const seen = new Set();
  const walk = (obj) => {
    if (!obj || typeof obj !== 'object' || seen.has(obj)) return;
    seen.add(obj);
    for (const [key, value] of Object.entries(obj)) {
      if (typeof value !== 'string') {
        walk(value);
        continue;
      }
      const filled = value.replace(/\{\{\?([^{}\s](?:[^{}]*[^{}\s])?)\}\}/g, (m, name) => (name in prompts ? prompts[name] : m));
      if (filled !== value) {
        obj[key] = filled;
        undo.push(() => obj[key] === filled && (obj[key] = value));
      }
    }
  };
  roots.forEach(walk);
  return () => undo.forEach((fn) => fn());
}

async function run(id, target, recursive, draft, plan, prompts) {
  if (!state.root) throw new Error('no collection open');
  // Re-read the collection each run so edits made in an editor are picked up.
  const collection = createCollectionJsonFromPathname(state.root);
  const { root: collectionRoot, brunoConfig } = collection;
  const ext = FORMAT_CONFIG[collection.format].ext;
  const rootFile = collection.format === 'yml' ? 'opencollection.yml' : 'collection.bru';
  const persistPaths = {
    envFile: state.envFileDescriptor,
    globalEnvFile: null,
    collectionRootPath: path.join(state.root, rootFile),
    envVarOverrides: new Map(),
    globalEnvVarOverrides: new Map()
  };
  const resolved = [target ? path.resolve(state.root, target) : state.root];
  let items = plan
    ? getCallStack(plan.paths.map(inRoot), collection, { recursive: false })
    : getCallStack(resolved, collection, { recursive: !!recursive });
  // bru can't send these; brugo does it itself, one connection at a time (sidecar_stream.js).
  items = items.filter((it) => it.type !== 'ws-request' && it.type !== 'grpc-request');
  if (draft && items.length === 1) {
    // Run the unsaved editor state (like the Bruno app) but keep the item's place in the tree,
    // so folder/collection headers, auth and scripts still apply.
    // In place: inherited headers and vars are merged by walking the tree to this very object.
    Object.assign(items[0], {
      type: draft.type ?? items[0].type,
      name: draft.name ?? items[0].name,
      request: draft.request,
      settings: draft.settings ?? items[0].settings
    });
  }

  const needed = await promptNames(items, collection);
  if (needed.some((name) => !(name in (prompts || {})))) return { prompts: needed };
  const restore = needed.length ? fillPrompts([collection, brunoConfig, state.envVars, state.globalEnvVars, state.runtimeVariables], prompts) : () => {};

  const abort = new AbortController();
  state.abort = abort;
  setMaxListeners(0, abort.signal); // every request in flight listens to it
  const runtime = 'quickjs'; // bru's default "safe" sandbox

  await cookiesReady;
  const exec = (item) =>
    runSingleRequest(
      withDefaults(item),
      state.root,
      state.runtimeVariables,
      state.envVars,
      state.processEnvVars,
      brunoConfig,
      collectionRoot,
      {},
      runtime,
      collection,
      runByPathname,
      state.globalEnvVars,
      persistPaths,
      abort.signal
    );
  // Backs bru.runRequest('folder/req') inside scripts.
  const runByPathname = async (rel) => {
    let p = path.join(state.root, rel);
    if (!p.endsWith(ext)) p += ext;
    const item = findItemInCollection(collection, p);
    if (!item) throw new Error(`bru.runRequest: invalid request path - ${p}`);
    const res = await exec(cloneDeep(item));
    return res?.response;
  };

  // Runs one item and returns its result in the shape of a report entry.
  const runItem = async (item) => {
    capture('engine', `→ ${item.name}`);
    const t0 = process.hrtime.bigint();
    const startedAt = Date.now();
    let result;
    try {
      result = await exec(cloneDeep(item));
    } catch (err) {
      result = { status: 'error', error: err?.message || String(err), request: {}, response: {} };
    }
    const rel = path.relative(state.root, item.pathname);
    result = {
      ...result,
      test: { filename: rel },
      name: item.name,
      path: rel,
      startedAt,
      runDuration: Number(process.hrtime.bigint() - t0) / 1e9
    };
    attachBytes(result.response);
    await saveCookieJar();
    sanitizeResultsForReporter([result], {});
    return result;
  };

  let halt = '';
  try {
    if (plan) {
      planSignal = abort.signal;
      halt = await runPlan(id, plan, collection, items, runItem, abort.signal);
    }
    else {
      for (const item of items) {
        if (abort.signal.aborted) break;
        send({ id, event: 'result', result: await runItem(item) });
      }
    }
  } finally {
    state.abort = null;
    planSignal = null;
    restore();
  }
  return { cancelled: abort.signal.aborted, halt };
}

// ---- the Runner screen ----

// Set while a Runner run is in flight. Those can take minutes (delays, iterations), so file
// operations don't wait for them: browsing and saving keep working.
let planSignal = null;
const meanwhile = (op) =>
  !!planSignal && !planSignal.aborted && (Object.hasOwn(fileOps, op) || op === 'tags' || op === 'completions');

const pause = (ms, signal) =>
  new Promise((resolve) => {
    const done = () => {
      clearTimeout(timer);
      signal.removeEventListener('abort', done);
      resolve();
    };
    const timer = setTimeout(done, ms);
    signal.addEventListener('abort', done);
  });

// What `bru run --bail` counts as a failure.
const failed = (result) =>
  !result.skipped &&
  (!!result.error ||
    ['testResults', 'assertionResults', 'preRequestTestResults', 'postResponseTestResults'].some((k) =>
      result[k]?.some((t) => t.status === 'fail')
    ));

// Tags per request as bru filters on them: its own plus its folders'.
function tagsByPath() {
  const collection = createCollectionJsonFromPathname(state.root);
  const effective = getEffectiveTagsByPathname?.(collection);
  const tags = {};
  for (const item of getCallStack([state.root], collection, { recursive: true })) {
    const list = effective ? effective.get(item.pathname) : item.tags;
    if (list?.length) tags[rel(item.pathname)] = list;
  }
  return tags;
}

async function handle(msg) {
  const { id, op } = msg;
  logBuf = op === 'run' ? [] : logBuf;
  try {
    // .env may have been edited outside brugo since the collection was opened.
    if (state.root && op !== 'open' && op !== 'cancel') loadDotEnv();
    switch (op) {
      case 'open':
        await open(msg.root, msg.env);
        return send({ id, ok: true });
      case 'globalEnv':
        setGlobalEnv(msg.workspace, msg.env);
        return send({ id, ok: true });
      case 'prepare':
        return send({ id, ok: true, request: await prepare(msg.path) });
      case 'clone':
      case 'move':
        return send({ id, ok: true, ...fileOps[op](msg) });
      case 'env':
        setEnv(msg.env);
        return send({ id, ok: true });
      case 'run': {
        const { cancelled, halt, prompts } = await run(id, msg.target || '', msg.recursive, msg.draft, msg.plan, msg.prompts);
        send({ id, ok: true, done: true, cancelled, halt, prompts, log: logBuf.join('\n'), vars: state.runtimeVariables });
        return releaseMemory();
      }
      case 'tags':
        return send({ id, ok: true, tags: tagsByPath() });
      case 'cancel':
        state.abort?.abort('cancelled');
        return send({ id, ok: true });
      case 'resetVars':
        state.runtimeVariables = {};
        return send({ id, ok: true });
      case 'vars':
        return send({ id, ok: true, vars: state.runtimeVariables });
      case 'completions':
        return send({ id, ok: true, ...completions(msg) });
      case 'readItem':
      case 'writeItem':
      case 'readFolder':
      case 'writeFolder':
      case 'readCollection':
      case 'writeCollection':
      case 'newRequest':
      case 'newFolder':
      case 'rename':
      case 'delete':
      case 'newCollection':
      case 'saveExample':
        return send({ id, ok: true, ...fileOps[op](msg) });
      case 'ping':
        return send({ id, ok: true, version: cliRequire('../package.json').version, nodeVersion: process.version, nodePath: process.execPath });
      default:
        if (Object.hasOwn(envOps, op)) return send({ id, ok: true, ...envOps[op](msg) });
        if (Object.hasOwn(extraOps, op)) return send({ id, ok: true, ...(await extraOps[op](msg)) });
        return send({ id, ok: false, error: `unknown op ${op}` });
    }
  } catch (err) {
    return send({ id, ok: false, done: op === 'run', error: err?.message || String(err), log: logBuf.join('\n') });
  }
}

process.on('unhandledRejection', (err) => capture('error', 'unhandled rejection:', err));
process.on('uncaughtException', (err) => capture('error', 'uncaught exception:', err));

// Commands run strictly in order (open before run, etc.); only "cancel" jumps the queue so it
// can reach an in-flight "run".
let chain = Promise.resolve();
// Settles when the latest change of collection or environment has been applied.
let stateSettled = chain;
readline.createInterface({ input: process.stdin }).on('line', (line) => {
  if (!line.trim()) return;
  let msg;
  try {
    msg = JSON.parse(line);
  } catch {
    return send({ id: 0, ok: false, error: 'bad json' });
  }
  if (msg.op === 'cancel' || Object.hasOwn(extraOps, msg.op) || meanwhile(msg.op)) handle(msg);
  else chain = chain.then(() => handle(msg));
  if (msg.op === 'open' || msg.op === 'env' || msg.op === 'globalEnv') stateSettled = chain;
}).on('close', () => {
  // Parent went away: really exit (we replaced process.exit above).
  process.kill(process.pid, 'SIGTERM');
});

send({ id: 0, event: 'ready' });
