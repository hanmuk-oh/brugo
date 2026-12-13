
// ---- appended to sidecar.js: OAuth 2.0 tokens and GraphQL introspection ----
//
// bru's CLI only knows the client_credentials and password grants. The authorization_code grant
// is added here the way the Bruno app does it: sign-in in a window (sidecar_signin.js), or in
// the system browser with a loopback callback. Tokens live in bru's in-memory store and are
// never written to disk or logged.

// Called by sidecar.js before run-single-request takes its own references.
function patchOAuth2() {
  const patch = (id, wrap) => {
    const file = cliRequire.resolve(id);
    cliRequire(file);
    cliRequire.cache[file].exports = wrap(cliRequire.cache[file].exports);
  };

  patch('./runner/prepare-request', (prepare) => async (item, collection) => {
    const out = await prepare(item, collection);
    let auth = item?.request?.auth;
    if (auth?.mode === 'inherit') auth = (collection?.draft?.root || collection?.root)?.request?.auth;
    if (auth?.mode === 'oauth2' && auth.oauth2?.grantType === 'authorization_code') {
      out.oauth2 = JSON.parse(JSON.stringify(auth.oauth2));
    }
    return out;
  });

  // Borrow the client_credentials branch, which fills in every field a send needs.
  patch('./runner/interpolate-vars', (interpolate) => (request, ...rest) => {
    const code = request?.oauth2?.grantType === 'authorization_code';
    if (code) request.oauth2.grantType = 'client_credentials';
    try {
      return interpolate(request, ...rest);
    } finally {
      if (code && request.oauth2) request.oauth2.grantType = 'authorization_code';
    }
  });

  const utils = cliRequire('./utils/oauth2');
  const getToken = utils.getOAuth2Token;
  utils.getOAuth2Token = (config, axios) => (config.grantType === 'authorization_code' ? storedToken(config, axios) : getToken(config, axios));
}

const oauthStore = () => cliRequire('./store/tokenStore');
const tokenKey = (config) => ({ url: config.accessTokenUrl, credentialsId: config.credentialsId || '' });
const tokenExpired = (c) => !!(c.expires_in && c.created_at && Date.now() > c.created_at + c.expires_in * 1000);

// Each collection has its own tokens.
const tokensByRoot = new Map();
function swapTokens(from, to) {
  if (from === to) return;
  const store = oauthStore();
  if (from) tokensByRoot.set(from, store.credentials);
  store.credentials = tokensByRoot.get(to) || {};
}

const tokenVariables = () =>
  oauthStore()
    .getAllCredentials()
    .filter((c) => c.credentials.access_token)
    .map((c) => [`$oauth2.${c.credentialsId}.access_token`, c.credentials.access_token]);

// What a send uses for an authorization_code request: never opens a browser by itself.
async function storedToken(config, axios) {
  let found = await oauthStore().getCredential(tokenKey(config));
  if (!found) {
    console.warn('OAuth2: no token for this request yet. Use "Get token" in its Auth tab.');
    return null;
  }
  if (tokenExpired(found)) {
    if (config.autoRefreshToken && found.refresh_token) {
      try {
        found = await refreshToken(config, found, axios);
      } catch (err) {
        console.warn(`OAuth2: refreshing the expired token failed: ${err.message}`);
      }
    } else console.warn('OAuth2: the token has expired. Use "Get token" in the Auth tab.');
  }
  return config.tokenSource === 'id_token' ? found.id_token : found.access_token;
}

function addParams(request, data, list) {
  for (const p of list || []) {
    if (p.enabled === false || !p.name) continue;
    if (p.sendIn === 'headers') request.headers[p.name] = p.value || '';
    else if (p.sendIn === 'body') data[p.name] = p.value || '';
    else if (p.sendIn === 'queryparams') {
      const url = new URL(request.url);
      url.searchParams.append(p.name, p.value || '');
      request.url = url.href;
    }
  }
}

// POSTs a grant to a token endpoint. Errors name only what the server said was wrong.
async function postGrant(config, url, data, extra, axios) {
  const request = {
    method: 'POST',
    url,
    headers: { 'Content-Type': 'application/x-www-form-urlencoded', Accept: 'application/json' },
    responseType: 'arraybuffer',
    timeout: 30000
  };
  if (config.credentialsPlacement === 'basic_auth_header') {
    request.headers.Authorization = `Basic ${Buffer.from(`${config.clientId}:${config.clientSecret || ''}`).toString('base64')}`;
  } else {
    data.client_id = config.clientId;
    if (config.clientSecret) data.client_secret = config.clientSecret;
  }
  addParams(request, data, extra);
  request.data = new URLSearchParams(data).toString();
  const decode = (body) => {
    const text = Buffer.from(body || '').toString('utf8');
    try {
      return JSON.parse(text);
    } catch {
      // Some providers answer form-encoded.
      return Object.fromEntries(new URLSearchParams(text));
    }
  };
  const said = (body) => [body?.error, body?.error_description].filter((s) => typeof s === 'string').join(': ');
  let response;
  try {
    response = await axios(request);
  } catch (err) {
    if (!err.response) throw new Error(`token request failed: ${err.message}`);
    throw new Error(`token request failed with ${err.response.status} ${said(decode(err.response.data))}`.trim());
  }
  const body = decode(response.data);
  if (body.error) throw new Error(`token request refused: ${said(body)}`);
  if (!body.access_token && !body.id_token) throw new Error(`no access token in the response (status ${response.status})`);
  body.created_at = Date.now();
  if (body.expires_in) body.expires_at = body.created_at + body.expires_in * 1000;
  return body;
}

async function refreshToken(config, old, axios) {
  const token = await postGrant(
    config,
    config.refreshTokenUrl || config.accessTokenUrl,
    { grant_type: 'refresh_token', refresh_token: old.refresh_token },
    config.additionalParameters?.refresh,
    axios
  );
  token.refresh_token ||= old.refresh_token; // servers may keep the one they gave
  await oauthStore().saveCredential({ ...tokenKey(config), credentials: token });
  return token;
}

// Every variable visible at a request or folder, as a run would merge them.
function variablesAt(p, requestVars) {
  const attempt = (fn) => {
    try {
      return fn() || [];
    } catch {
      return [];
    }
  };
  const object = (list) => Object.fromEntries(list.filter((v) => v.enabled !== false && v.name).map((v) => [v.name, v.value]));
  const parts = String(p || '').split('/').filter(Boolean);
  if (parts.length && !fs.statSync(inRoot(p)).isDirectory()) parts.pop();
  const folder = {};
  for (let i = 1; i <= parts.length; i++) {
    Object.assign(folder, object(attempt(() => fileOps.readFolder({ path: parts.slice(0, i).join('/') }).folder.request?.vars?.req)));
  }
  return {
    globalEnvVars: state.globalEnvVars,
    envVars: state.envVars,
    runtimeVariables: state.runtimeVariables,
    processEnvVars: state.processEnvVars,
    collectionVariables: object(attempt(() => fileOps.readCollection().root.request?.vars?.req)),
    folderVariables: folder,
    requestVariables: object(requestVars || [])
  };
}

// The editor's auth settings with their variables filled in.
function filledConfig({ config, path: p, vars }) {
  const { interpolateString } = cliRequire('./runner/interpolate-string');
  const scope = variablesAt(p, vars);
  const fill = (v) => {
    if (typeof v === 'string') return interpolateString(v, scope);
    if (Array.isArray(v)) return v.map(fill);
    if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, fill(x)]));
    return v;
  };
  return { out: fill(config || {}), scope };
}

async function oauthAxios(url, scope) {
  const { getHttpHttpsAgents, makeAxiosInstance } = cliRequire('@usebruno/requests');
  const { interpolateObject } = cliRequire('./runner/interpolate-string');
  const options = getOptions();
  const { brunoConfig } = createCollectionJsonFromPathname(state.root);
  const fill = (v) => (v ? interpolateObject(v, scope) : undefined);
  const { httpAgent, httpsAgent } = await getHttpHttpsAgents({
    requestUrl: url,
    collectionPath: state.root,
    options: {
      noproxy: options.noproxy,
      shouldVerifyTls: !options.insecure,
      shouldUseCustomCaCertificate: !!options.cacert,
      customCaCertificateFilePath: options.cacert,
      shouldKeepDefaultCaCertificates: !options.ignoreTruststore
    },
    clientCertificates: fill(brunoConfig?.clientCertificates),
    collectionLevelProxy: fill(brunoConfig?.proxy),
    systemProxyConfig: options.cachedSystemProxy
  });
  return makeAxiosInstance({ requestMaxRedirects: 5, httpAgent, httpsAgent });
}

const loopbackHosts = ['localhost', '127.0.0.1', '[::1]'];
let cancelAuthorize = null;

// Waits for the authorization server to send the browser back to us.
async function listenForCode(callbackUrl, wantState, otherwise) {
  const http = require('http');
  const url = new URL(callbackUrl || 'http://127.0.0.1:0/callback');
  if (url.protocol !== 'http:' || !loopbackHosts.includes(url.hostname)) {
    throw new Error(`the callback URL must be http://localhost or http://127.0.0.1 (with a port), so brugo can receive the code. ${otherwise}`);
  }
  let done;
  const code = new Promise((resolve, reject) => (done = { resolve, reject }));
  code.catch(() => {}); // awaited later
  const page = (res, status, text) => {
    res.writeHead(status, { 'Content-Type': 'text/html; charset=utf-8', Connection: 'close' });
    res.end(`<!doctype html><meta charset="utf-8"><title>brugo</title><body style="font:16px sans-serif;padding:3em"><p>${text}</p>`);
  };
  const handler = (req, res) => {
    const got = new URL(req.url, 'http://localhost');
    if (got.pathname !== url.pathname) return page(res, 404, 'Not the callback path.');
    // A request without our state is not the answer to our question.
    if (got.searchParams.get('state') !== wantState) return page(res, 400, 'State mismatch; this response was ignored.');
    const error = got.searchParams.get('error');
    if (error) {
      page(res, 200, 'Authorization failed. You can close this window and return to brugo.');
      const why = got.searchParams.get('error_description');
      return done.reject(new Error(`authorization refused: ${error}${why ? `: ${why}` : ''}`));
    }
    const value = got.searchParams.get('code');
    if (!value) return page(res, 400, 'No authorization code in this response.');
    page(res, 200, 'Signed in. You can close this window and return to brugo.');
    done.resolve(value);
  };
  const servers = [];
  const listen = (port, host) =>
    new Promise((resolve, reject) => {
      const server = http.createServer(handler);
      server.once('error', reject);
      server.listen(port, host, () => {
        servers.push(server);
        resolve(server.address().port);
      });
    });
  const host = url.hostname === '[::1]' ? '::1' : '127.0.0.1';
  let port;
  try {
    port = await listen(url.port === '' && callbackUrl ? 80 : Number(url.port), host);
  } catch (err) {
    throw new Error(`can't listen for the callback: ${err.message}`);
  }
  if (url.hostname === 'localhost') await listen(port, '::1').catch(() => {}); // a browser may try either
  if (!callbackUrl) url.port = String(port);
  const timer = setTimeout(() => done.reject(new Error('gave up waiting for the browser after 5 minutes')), 5 * 60 * 1000);
  const cancel = () => done.reject(new Error('cancelled'));
  cancelAuthorize = cancel;
  const close = () => {
    clearTimeout(timer);
    if (cancelAuthorize === cancel) cancelAuthorize = null;
    // Let the closing page leave first.
    for (const s of servers) {
      s.close();
      setTimeout(() => s.closeAllConnections?.(), 500).unref();
    }
  };
  return { redirect: callbackUrl || url.href, code, close };
}

// signin says how to sign in: {window, envBrowser, profile, headless, timeoutMs}.
async function authorizationCodeToken(config, scope, announce, signin) {
  const crypto = require('crypto');
  if (!config.authorizationUrl) throw new Error('Authorization URL is required');
  const authorize = new URL(config.authorizationUrl);
  if (!/^https?:$/.test(authorize.protocol)) throw new Error('the Authorization URL must be http or https');
  cancelAuthorize?.(); // one sign-in at a time
  const nonce = crypto.randomBytes(16).toString('hex');
  const wantState = config.state ? `${config.state}.${nonce}` : nonce;
  const browser = signin.window ? findSigninBrowser() : null;
  let otherwise = 'For other callback URLs, set OAuth sign-in to "In-app window" in Preferences.';
  if (signin.window) otherwise = 'Other callback URLs need Edge or Chrome for the in-app window, and neither was found.';
  else if (signin.envBrowser) otherwise = 'For other callback URLs, unset BRUGO_BROWSER to use the in-app window.';
  const listener = browser
    ? await windowForCode(config.callbackUrl, wantState, browser, signin)
    : await listenForCode(config.callbackUrl, wantState, otherwise);
  try {
    const set = (k, v) => v && authorize.searchParams.set(k, v);
    set('response_type', 'code');
    set('client_id', config.clientId);
    set('redirect_uri', listener.redirect);
    set('scope', config.scope);
    set('state', wantState);
    let verifier = '';
    if (config.pkce) {
      verifier = crypto.randomBytes(32).toString('base64url');
      set('code_challenge', crypto.createHash('sha256').update(verifier).digest('base64url'));
      set('code_challenge_method', 'S256');
    }
    for (const p of config.additionalParameters?.authorization || []) {
      if (p.enabled !== false && p.name && p.sendIn === 'queryparams') authorize.searchParams.append(p.name, p.value || '');
    }
    if (browser) {
      announce({ window: browser.name });
      listener.open(authorize.href); // failures arrive through listener.code
    } else {
      const note = signin.window ? 'No Edge or Chrome was found, so the system browser is used.' : '';
      announce({ url: authorize.href, redirect: listener.redirect, note });
    }
    const code = await listener.code;
    const data = { grant_type: 'authorization_code', code, redirect_uri: listener.redirect };
    if (verifier) data.code_verifier = verifier;
    const axios = await oauthAxios(config.accessTokenUrl, scope);
    return await postGrant(config, config.accessTokenUrl, data, config.additionalParameters?.token, axios);
  } finally {
    await listener.close(); // a window: until its browser has gone
  }
}

async function tokenStatus(config) {
  const c = config.accessTokenUrl ? await oauthStore().getCredential(tokenKey(config)) : null;
  if (!c) return { has: false };
  return {
    has: true,
    accessToken: String((config.tokenSource === 'id_token' ? c.id_token : c.access_token) || ''),
    tokenType: String(c.token_type || ''),
    scope: String(c.scope || ''),
    obtainedAt: c.created_at || 0,
    expiresAt: c.expires_at || 0,
    refreshable: !!c.refresh_token
  };
}

// The standard introspection query.
const introspectionQuery = `query IntrospectionQuery {
  __schema {
    queryType { name }
    mutationType { name }
    subscriptionType { name }
    types { ...FullType }
    directives { name description locations args { ...InputValue } }
  }
}
fragment FullType on __Type {
  kind
  name
  description
  fields(includeDeprecated: true) {
    name
    description
    args { ...InputValue }
    type { ...TypeRef }
    isDeprecated
    deprecationReason
  }
  inputFields { ...InputValue }
  interfaces { ...TypeRef }
  enumValues(includeDeprecated: true) { name description isDeprecated deprecationReason }
  possibleTypes { ...TypeRef }
}
fragment InputValue on __InputValue { name description type { ...TypeRef } defaultValue }
fragment TypeRef on __Type {
  kind name
  ofType { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name } } } } } } }
}`;

// Sends the introspection query the way the request itself would be sent (URL, headers, auth,
// variables), but runs none of its scripts and keeps nothing they might set.
async function introspect(p, draft) {
  const collection = createCollectionJsonFromPathname(state.root);
  const [item] = getCallStack([inRoot(p)], collection, { recursive: false });
  if (!item) throw new Error(`not a request: ${p}`);
  if (draft) Object.assign(item, { request: draft.request, settings: draft.settings ?? item.settings });
  const quiet = (request) => {
    if (!request) return;
    request.script = {};
    request.tests = '';
    request.assertions = [];
    if (request.vars) request.vars.res = [];
  };
  const walk = (items) =>
    (items || []).forEach((it) => {
      if (it.type !== 'folder') return;
      quiet(it.root?.request);
      walk(it.items);
    });
  walk(collection.items);
  quiet(collection.root?.request);
  quiet(item.request);
  item.request.method = 'POST';
  item.request.body = { mode: 'graphql', graphql: { query: introspectionQuery, variables: '' } };
  item.settings = { ...item.settings, timeout: Number(item.settings?.timeout) || 30000 };
  await cookiesReady;
  const persist = { envFile: null, globalEnvFile: null, envVarOverrides: new Map(), globalEnvVarOverrides: new Map() };
  const result = await runSingleRequest(
    item,
    state.root,
    { ...state.runtimeVariables },
    { ...state.envVars },
    state.processEnvVars,
    collection.brunoConfig,
    collection.root,
    {},
    'quickjs',
    collection,
    async () => undefined,
    { ...state.globalEnvVars },
    persist,
    new AbortController().signal
  );
  let data = result.response?.data;
  if (typeof data === 'string' || Buffer.isBuffer(data)) {
    try {
      data = JSON.parse(String(data));
    } catch {}
  }
  const schema = data?.data?.__schema;
  if (!schema) {
    const why = data?.errors?.map((e) => e.message).join('; ') || result.error || 'the response is not a GraphQL schema';
    const status = Number(result.response?.status) ? `${result.response.status} ` : '';
    throw new Error(`${status}${why}`.slice(0, 500));
  }
  return { schema, url: String(result.request?.url || '') };
}

// These bypass the command queue: a sign-in can wait minutes, and saving must not wait with it.
Object.assign(extraOps, {
  async gqlSchema(msg) {
    return introspect(msg.path, msg.draft);
  },
  async oauthStatus(msg) {
    return tokenStatus(filledConfig(msg).out);
  },
  async oauthToken(msg) {
    const { out: config, scope } = filledConfig(msg);
    if (!config.accessTokenUrl) throw new Error('Access Token URL is required');
    if (!config.clientId) throw new Error('Client ID is required');
    let token;
    if (config.grantType === 'authorization_code') {
      token = await authorizationCodeToken(config, scope, (result) => send({ id: msg.id, event: 'authorize', result }), msg);
    } else {
      const data = { grant_type: config.grantType };
      if (config.grantType === 'password') Object.assign(data, { username: config.username || '', password: config.password || '' });
      else if (config.grantType !== 'client_credentials') throw new Error(`unsupported grant type: ${config.grantType}`);
      if (config.scope) data.scope = config.scope;
      const axios = await oauthAxios(config.accessTokenUrl, scope);
      token = await postGrant(config, config.accessTokenUrl, data, config.additionalParameters?.token, axios);
    }
    await oauthStore().saveCredential({ ...tokenKey(config), credentials: token });
    return tokenStatus(config);
  },
  async oauthRefresh(msg) {
    const { out: config, scope } = filledConfig(msg);
    const old = await oauthStore().getCredential(tokenKey(config));
    if (!old?.refresh_token) throw new Error('there is no refresh token');
    await refreshToken(config, old, await oauthAxios(config.refreshTokenUrl || config.accessTokenUrl, scope));
    return tokenStatus(config);
  },
  async oauthClear(msg) {
    const { out: config } = filledConfig(msg);
    await oauthStore().deleteCredential(tokenKey(config));
    return { has: false };
  },
  async oauthCancel() {
    cancelAuthorize?.();
    return {};
  }
});
