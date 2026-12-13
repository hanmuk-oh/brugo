
// ---- appended to sidecar.js: WebSocket and gRPC requests ----
//
// bru run cannot send these, so they use the Bruno app's own clients (@usebruno/requests).
// A connection is one long command: its events are streamed as {"id":n,"event":"stream",...}
// and the reply arrives when the connection is over.
//
//   {"id":1,"op":"wsConnect","conn":"c1","path":"chat.yml","draft":{..},"send":0}
//   {"id":2,"op":"grpcStart","conn":"c2","path":"greet.yml","draft":{..}}
//   {"id":3,"op":"streamSend","conn":"c1","text":"{}","type":"json"}
//   {"id":4,"op":"streamEnd","conn":"c2"}      half-close: no more client messages (gRPC)
//   {"id":5,"op":"streamClose","conn":"c1"}    disconnect / cancel
//   {"id":6,"op":"grpcMethods","path":"greet.yml","draft":{..}}

const bruClients = cliRequire('@usebruno/requests');
const { interpolate } = cliRequire('@usebruno/common');

const STREAM_TYPES = ['ws-request', 'grpc-request'];
const MAX_EVENT_TEXT = 1 << 20;
const METHODS_TIMEOUT = 10000;
const COLLECTION_UID = 'brugo';

const clip = (text) => (text.length > MAX_EVENT_TEXT ? { text: text.slice(0, MAX_EVENT_TEXT), truncated: true } : { text });
const headerList = (obj) =>
  Object.entries(obj || {}).map(([key, value]) => ({ key, value: Buffer.isBuffer(value) ? value.toString('base64') : String(value) }));
const messageOf = (err) => err?.details || err?.message || String(err);

// Everything about a stream request that bru would work out for an HTTP one: inherited headers
// and auth, and the variables in scope. Returns {prompts} if `{{?name}}`s need answers first.
async function prepareStream(msg) {
  if (!state.root) throw new Error('no collection open');
  const collection = createCollectionJsonFromPathname(state.root);
  const [item] = getCallStack([inRoot(msg.path)], collection, { recursive: false });
  if (!item) throw new Error(`not a request: ${msg.path}`);
  const draft = msg.draft;
  if (draft) Object.assign(item, { type: draft.type ?? item.type, request: draft.request, settings: draft.settings ?? item.settings });
  if (!STREAM_TYPES.includes(item.type)) throw new Error(`not a WebSocket or gRPC request: ${msg.path}`);

  const prompts = msg.prompts || {};
  const { extractPromptVariables } = cliRequire('@usebruno/common').utils;
  const needed = new Set(await promptNames([item], collection));
  for (const name of extractPromptVariables(item.request.body || {})) needed.add(name);
  if ([...needed].some((name) => !(name in prompts))) return { prompts: [...needed] };
  const restore = needed.size ? fillPrompts([collection, item.request, state.envVars, state.globalEnvVars], prompts) : () => {};

  try {
    const clone = cloneDeep(item);
    // bru adds API keys to the URL before variables are filled in; do that here instead.
    const raw = cloneDeep(item.request);
    clone.request.url = 'http://placeholder.invalid';
    const request = await prepareRequest(clone, collection);
    const auth = clone.request.auth?.mode === 'inherit' ? collection.root?.request?.auth : clone.request.auth;
    const scoped = {
      collectionVariables: request.collectionVariables,
      folderVariables: request.folderVariables,
      requestVariables: request.requestVariables
    };

    // Variables are looked up on every use, so a message sent later sees the current ones.
    const variables = () => {
      const processEnv = { process: { env: { ...state.processEnvVars } } };
      const env = {};
      for (const [key, value] of Object.entries(state.envVars)) env[key] = interpolate(value, processEnv);
      return {
        ...state.globalEnvVars,
        ...scoped.collectionVariables,
        ...env,
        ...scoped.folderVariables,
        ...scoped.requestVariables,
        ...state.runtimeVariables,
        ...processEnv
      };
    };
    const fill = (text, options) =>
      typeof text === 'string' && text ? interpolate(text, variables(), options) : text ?? '';

    const headers = {};
    for (const [name, value] of Object.entries(request.headers || {})) {
      if (value === null || value === undefined || value === false) continue;
      headers[fill(name)] = fill(String(value));
    }
    if (request.basicAuth) {
      const { username, password } = request.basicAuth;
      headers.Authorization = 'Basic ' + Buffer.from(`${fill(username)}:${fill(password)}`).toString('base64');
    }
    let url = fill(raw.url).trim();
    const addQuery = (key, value) => {
      url += (url.includes('?') ? '&' : '?') + encodeURIComponent(key) + '=' + encodeURIComponent(value);
    };
    if (auth?.mode === 'apikey' && auth.apikey?.placement === 'queryparams' && auth.apikey.key) {
      addQuery(fill(auth.apikey.key), fill(auth.apikey.value));
    }
    if (request.oauth2) {
      const config = {};
      for (const [key, value] of Object.entries(request.oauth2)) config[key] = typeof value === 'string' ? fill(value) : value;
      const tls = tlsFor(config.accessTokenUrl || '', fill);
      const agent = new (require('https').Agent)(tls);
      const token = await getOAuth2Token(config, cliRequire('axios').create({ httpsAgent: agent }));
      if (token) {
        if ((config.tokenPlacement || 'header') === 'header') {
          headers.Authorization = `${config.tokenHeaderPrefix || ''} ${token}`.trim();
        } else addQuery(config.tokenQueryKey || 'access_token', token);
      }
    }
    if (!url) throw new Error('enter a URL first');
    return { collection, item, url, headers, fill, raw, settings: item.settings || {} };
  } finally {
    restore();
  }
}

const getOAuth2Token = (config, axiosInstance) => cliRequire('./utils/oauth2').getOAuth2Token(config, axiosInstance);

// Certificates and verification as bru run applies them to HTTP: preferences, then the
// collection's client certificate for the host.
function tlsFor(url, fill) {
  const options = getOptions();
  const tls = { rejectUnauthorized: !options.insecure };
  if (!options.insecure && options.cacert) {
    const { caCertificates } = bruClients.getCACertificates({
      caCertFilePath: options.cacert,
      shouldKeepDefaultCerts: !options.ignoreTruststore
    });
    if (caCertificates?.length) tls.ca = [].concat(caCertificates).join('\n');
  }
  let certs = [];
  try {
    certs = fileOps.readCollection().config.clientCertificates?.certs || [];
  } catch {}
  const secure = url.replace(/^(wss|grpcs):/i, 'https:');
  const file = (p) => fs.readFileSync(path.resolve(state.root, fill(p)));
  for (const cert of certs) {
    const domain = fill(cert?.domain);
    if (cert?.disabled || !domain) continue;
    if (!secure.match('^https:\\/\\/' + domain.replaceAll('.', '\\.').replaceAll('*', '.*'))) continue;
    try {
      if ((cert.type || 'cert') === 'pfx') tls.pfx = file(cert.pfxFilePath);
      else Object.assign(tls, { cert: file(cert.certFilePath), key: file(cert.keyFilePath) });
    } catch (err) {
      console.warn(`client certificate: ${err.message}`);
    }
    if (cert.passphrase) tls.passphrase = fill(cert.passphrase);
    break;
  }
  return tls;
}

// ---- connections ----

const streams = new Map(); // conn key from the UI -> connection
let streamSeq = 0;

// The bookkeeping both protocols share. `done` settles the command that opened the connection.
function openStream(msg, resolve) {
  streams.get(msg.conn)?.close();
  const conn = {
    uid: `${msg.conn}#${++streamSeq}`,
    over: false,
    closed: false,
    emit(event) {
      if (!conn.over) send({ id: msg.id, event: 'stream', result: { at: Date.now(), ...event } });
    },
    done() {
      if (conn.over) return;
      conn.over = true;
      if (streams.get(msg.conn) === conn) streams.delete(msg.conn);
      resolve({});
    },
    send() {
      throw new Error('not connected');
    },
    end() {},
    close() {
      conn.closed = true;
      conn.done();
    }
  };
  streams.set(msg.conn, conn);
  return conn;
}

// ---- WebSocket ----

const wsHandlers = new Map(); // uid -> handler
let wsClient = null;

function getWsClient() {
  wsClient ??= new bruClients.WsClient((name, uid, _collection, data) => wsHandlers.get(uid)?.(name, data));
  return wsClient;
}

async function wsConnect(msg) {
  await stateSettled;
  let conn;
  const finished = new Promise((resolve) => (conn = openStream(msg, resolve)));
  try {
    const prepared = await prepareStream(msg);
    if (conn.closed) return finished;
    if (prepared.prompts) {
      conn.done();
      return { prompts: prepared.prompts };
    }
    const { url, headers, fill, raw, settings } = prepared;
    const client = getWsClient();
    const uid = conn.uid;
    const messages = raw.body?.ws || [];
    const answers = msg.prompts || {};
    const answered = (text) => String(text).replace(/\{\{\?([^{}]+)\}\}/g, (m, name) => answers[name] ?? m);

    conn.send = (text, type) => {
      if (client.connectionStatus(uid) !== 'connected') throw new Error('not connected yet');
      let json = false;
      try {
        JSON.parse(text);
        json = true;
      } catch {}
      client.sendMessage(uid, COLLECTION_UID, fill(answered(text), { escapeJSONStrings: json }), type === 'json' ? 'json' : 'raw');
    };
    conn.close = () => {
      conn.closed = true;
      if (client.connectionStatus(uid) === 'disconnected') return conn.done();
      conn.emit({ type: 'info', text: 'Disconnecting' });
      client.close(uid, 1000, 'Client initiated close');
      // A server that never answers the close frame must not leave the command hanging.
      setTimeout(() => conn.done(), 3000).unref();
    };

    const sshProtocols = Object.entries(headers).find(([k]) => k.toLowerCase() === 'sec-websocket-protocol');
    if (sshProtocols) {
      delete headers[sshProtocols[0]];
      headers['Sec-WebSocket-Protocol'] = sshProtocols[1];
    }
    conn.emit({ type: 'connecting', text: `Connecting to ${url}`, headers: headerList(headers) });

    wsHandlers.set(uid, (name, data) => {
      if (name === 'main:ws:open') {
        conn.emit({ type: 'open', text: `Connected to ${data.url}` });
        if (msg.send !== undefined && messages[msg.send]) {
          try {
            conn.send(messages[msg.send].content || '', messages[msg.send].type);
          } catch (err) {
            conn.emit({ type: 'error', text: messageOf(err) });
          }
        }
      } else if (name === 'main:ws:upgrade') conn.emit({ type: 'upgrade', text: 'Handshake complete', headers: headerList(data.headers) });
      else if (name === 'main:ws:redirect') conn.emit({ type: 'info', text: data.message });
      else if (name === 'main:ws:message' && data.type === 'outgoing') {
        conn.emit({ type: 'out', ...clip(data.message), size: Buffer.byteLength(data.message) });
      } else if (name === 'main:ws:error') {
        if (!conn.closed) conn.emit({ type: 'error', text: messageOf(data.error?.message ? data.error : { message: data.error }) });
      } else if (name === 'main:ws:close') {
        conn.emit({ type: 'close', code: data.code, text: data.reason || '' });
        wsHandlers.delete(uid);
        conn.done();
      }
    });

    const timeout = Number(settings.timeout) || 0;
    const keepAliveInterval = Number(settings.keepAliveInterval) || 0;
    const socket = await client.startConnection({
      request: { uid, url, headers },
      collection: { uid: COLLECTION_UID },
      options: { timeout, keepAlive: keepAliveInterval > 0, keepAliveInterval, sslOptions: tlsFor(url, fill) }
    });
    // The client parses incoming JSON, which loses long integers: take the frames as they came.
    socket.on('message', (data, isBinary) => {
      const text = isBinary ? data.subarray(0, 4096).toString('hex').replace(/(..)/g, '$1 ').trim() : data.toString();
      conn.emit({ type: 'in', ...clip(text), binary: isBinary, size: data.length, ...(isBinary && data.length > 4096 && { truncated: true }) });
    });
  } catch (err) {
    conn.done();
    throw err;
  }
  return finished;
}

// ---- gRPC ----

const withTimeout = (promise, ms, what) => {
  let timer;
  return Promise.race([
    promise,
    new Promise((_, reject) => (timer = setTimeout(() => reject(new Error(`${what} timed out`)), ms)))
  ]).finally(() => clearTimeout(timer));
};

const grpcStatus = () => createRequire(cliRequire.resolve('@usebruno/requests'))('@grpc/grpc-js').status;

function protobufConfig() {
  try {
    return fileOps.readCollection().config.protobuf || {};
  } catch {
    return {};
  }
}

function grpcOptions(prepared) {
  const tls = tlsFor(prepared.url, prepared.fill);
  const includeDirs = (protobufConfig().importPaths || [])
    .filter((p) => p.enabled !== false && p.path)
    .map((p) => path.resolve(state.root, p.path));
  const { proxyMode } = prefs;
  return {
    certificates: {
      rootCertificate: tls.ca,
      certificateChain: tls.cert,
      privateKey: tls.key,
      pfx: tls.pfx,
      passphrase: tls.passphrase,
      verifyOptions: { rejectUnauthorized: tls.rejectUnauthorized }
    },
    includeDirs,
    proxyConfig: proxyMode === 'off' ? { proxyUrl: null } : proxyMode === 'manual' && prefs.proxyUrl ? { proxyUrl: prefs.proxyUrl } : undefined
  };
}

// Metadata as the Bruno app sends it: a key ending in -bin carries base64.
function grpcMetadata(headers) {
  const out = {};
  for (const [key, value] of Object.entries(headers)) {
    out[key] = key.toLowerCase().endsWith('-bin') ? Buffer.from(value, 'base64') : value;
  }
  return out;
}

async function loadMethods(client, prepared, options) {
  const { url, headers, fill, raw } = prepared;
  if (raw.protoPath) {
    const file = path.resolve(state.root, fill(raw.protoPath));
    if (!fs.existsSync(file)) throw new Error(`proto file not found: ${file}`);
    return client.loadMethodsFromProtoFile(file, options.includeDirs);
  }
  return withTimeout(
    client.loadMethodsFromReflection({
      request: { uid: 'methods', url, headers: grpcMetadata(headers) },
      collectionUid: COLLECTION_UID,
      ...options.certificates,
      sendEvent: () => {},
      proxyConfig: options.proxyConfig
    }),
    METHODS_TIMEOUT,
    'server reflection'
  );
}

async function grpcMethods(msg) {
  await stateSettled;
  const protoFiles = (protobufConfig().protoFiles || []).map((p) => p.path).filter(Boolean);
  const prepared = await prepareStream(msg);
  if (prepared.prompts) return { prompts: prepared.prompts, protoFiles };
  const client = new bruClients.GrpcClient(() => {});
  let list;
  try {
    list = await loadMethods(client, prepared, grpcOptions(prepared));
  } catch (err) {
    return { error: messageOf(err), protoFiles };
  }
  const methods = list.map((method) => {
    let sample = '{}';
    const made = client.generateSampleMessage(method.path, { methodMetadata: method });
    if (made.success) sample = typeof made.message === 'string' ? made.message : JSON.stringify(made.message, null, 2);
    return { path: method.path, type: method.type, sample };
  });
  methods.sort((a, b) => a.path.localeCompare(b.path));
  return { methods, protoFiles };
}

async function grpcStart(msg) {
  await stateSettled;
  let conn;
  const finished = new Promise((resolve) => (conn = openStream(msg, resolve)));
  try {
    const prepared = await prepareStream(msg);
    if (conn.closed) return finished;
    if (prepared.prompts) {
      conn.done();
      return { prompts: prepared.prompts };
    }
    const { url, headers, fill, raw } = prepared;
    const answers = msg.prompts || {};
    const answered = (text) => String(text).replace(/\{\{\?([^{}]+)\}\}/g, (m, name) => answers[name] ?? m);
    // Returns the message ready to send, or throws if it isn't JSON.
    const render = (text) => {
      const filled = fill(answered(text || '{}'), { escapeJSONStrings: true });
      try {
        JSON.parse(filled);
      } catch (err) {
        throw new Error(`the message is not valid JSON: ${err.message}`);
      }
      return filled;
    };

    const status = grpcStatus();
    let client;
    client = new bruClients.GrpcClient((name, uid, _collection, data) => {
      switch (name) {
        case 'grpc:response':
          if (!data.error && data.res !== undefined) {
            const text = JSON.stringify(data.res, null, 2);
            conn.emit({ type: 'in', ...clip(text), size: text.length });
          }
          break;
        case 'grpc:metadata':
          conn.emit({ type: 'metadata', text: 'Response metadata received', headers: data.metadata.map((m) => ({ key: m.name, value: m.value })) });
          break;
        case 'grpc:error':
          conn.emit({ type: 'error', code: data.error.code, text: messageOf(data.error) });
          break;
        case 'grpc:status': {
          const { code, details, metadata } = data.status;
          conn.emit({ type: 'status', code, name: status[code] || String(code), text: details || '', headers: metadata.map((m) => ({ key: m.name, value: m.value })) });
          // The unary reply callback may still be queued behind the status.
          setImmediate(() => conn.done());
          break;
        }
        case 'grpc:connections-changed': // this one has its payload where the id usually is
          if (!uid.activeConnectionIds.length) setTimeout(() => conn.done(), 500).unref();
          break;
      }
    });

    conn.close = () => {
      conn.closed = true;
      if (!client.isConnectionActive(conn.uid)) return conn.done();
      conn.emit({ type: 'info', text: 'Cancelling' });
      client.cancel(conn.uid);
    };

    const options = grpcOptions(prepared);
    const methods = await loadMethods(client, prepared, options);
    if (conn.closed) return finished;
    const method = methods.find((m) => m.path === raw.method);
    if (!method) throw new Error(raw.method ? `method ${raw.method} not found` : 'choose a method first');
    const clientStreams = method.type === 'client-streaming' || method.type === 'bidi-streaming';
    const first = clientStreams ? null : render((raw.body?.grpc || [])[msg.send || 0]?.content);

    conn.send = (text) => {
      if (!clientStreams) throw new Error(`a ${method.type} call takes only its first message`);
      if (!client.isConnectionActive(conn.uid)) throw new Error('the call is over');
      const message = render(text);
      client.sendMessage(conn.uid, COLLECTION_UID, message);
      conn.emit({ type: 'out', ...clip(message), size: message.length });
    };
    conn.end = () => {
      if (!clientStreams) return;
      client.end(conn.uid);
      conn.emit({ type: 'info', text: 'Client stream ended' });
    };

    conn.emit({ type: 'open', name: method.type, text: `${method.type} ${raw.method} on ${url}`, headers: headerList(headers) });
    if (first !== null) conn.emit({ type: 'out', ...clip(first), size: first.length });
    await client.startConnection({
      request: {
        uid: conn.uid,
        url,
        method: method.path,
        headers: grpcMetadata(headers),
        body: { mode: 'grpc', grpc: first === null ? [] : [{ content: first }] },
        protoPath: raw.protoPath
      },
      collection: { uid: COLLECTION_UID, pathname: state.root },
      ...options.certificates,
      includeDirs: options.includeDirs,
      proxyConfig: options.proxyConfig
    });
  } catch (err) {
    conn.done();
    throw err;
  }
  return finished;
}

// ---- new WebSocket and gRPC requests ----

const newHttpRequest = fileOps.newRequest;
fileOps.newRequest = (msg) => {
  let { type, typeChosen, dir, name } = msg;
  let presets = {};
  try {
    presets = fileOps.readCollection().config.presets || {};
  } catch {}
  if (!typeChosen && ['grpc', 'ws'].includes(presets.requestType)) type = `${presets.requestType}-request`;
  if (!STREAM_TYPES.includes(type)) return newHttpRequest(msg);

  const format = formatOf(state.root);
  const d = inRoot(dir);
  const ws = type === 'ws-request';
  const request = {
    url: presets.requestUrl || '',
    headers: [],
    auth: { mode: 'inherit' },
    body: ws
      ? { mode: 'ws', ws: [{ name: 'message 1', type: 'json', content: '{}', selected: true }] }
      : { mode: 'grpc', grpc: [{ name: 'message 1', content: '{}' }] },
    script: { req: null, res: null },
    vars: { req: [], res: [] },
    assertions: [],
    tests: null,
    docs: null
  };
  if (!ws) Object.assign(request, { method: '', methodType: '' });
  const item = {
    type,
    name: String(name || 'New Request').trim(),
    seq: nextSeq(d, format),
    settings: ws ? { timeout: 0, keepAliveInterval: 0 } : {},
    tags: [],
    request
  };
  const file = uniquePath(d, safeName(item.name), extOf(format));
  writeAtomic(file, filestore.stringifyRequest(item, { format }));
  return { path: rel(file) };
};

Object.assign(extraOps, {
  wsConnect,
  grpcStart,
  grpcMethods,
  streamSend({ conn, text, type }) {
    const c = streams.get(conn);
    if (!c) throw new Error('not connected');
    try {
      c.send(text, type);
    } catch (err) {
      c.emit({ type: 'error', text: messageOf(err) });
    }
    return {};
  },
  streamEnd({ conn }) {
    streams.get(conn)?.end();
    return {};
  },
  streamClose({ conn }) {
    streams.get(conn)?.close();
    return {};
  }
});
