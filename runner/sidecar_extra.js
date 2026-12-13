
// ---- appended to sidecar.js: preferences, the cookie jar, memory figures ----

// The jar run-single-request sends from and stores into (cli/src/utils/cookies re-exports it).
const jarModule = cliRequire('@usebruno/requests').cookies;

const prefs = {};
let systemProxy = null;

// bru's options object is what `bru run` fills from --insecure, --cacert and friends; the
// system proxy is what a collection that inherits its proxy setting goes through.
function applyPrefs() {
  const options = getOptions();
  options.insecure = !!prefs.insecure;
  options.cacert = prefs.cacert || undefined;
  options.ignoreTruststore = !!(prefs.cacert && prefs.caOnly);
  if (prefs.proxyMode === 'off') options.cachedSystemProxy = {};
  else if (prefs.proxyMode === 'manual') {
    const url = prefs.proxyUrl || '';
    options.cachedSystemProxy = { http_proxy: url, https_proxy: url, no_proxy: prefs.proxyBypass || '' };
  } else options.cachedSystemProxy = systemProxy;
}

async function detectProxy() {
  if (getSystemProxy && !systemProxy) {
    try {
      systemProxy = await getSystemProxy();
    } catch {}
  }
  applyPrefs();
}

// Preferences apply to requests that don't say otherwise, as in the Bruno app.
function withDefaults(item) {
  const settings = { ...(item.settings || {}) };
  if (prefs.timeout > 0 && (settings.timeout === undefined || settings.timeout === null || settings.timeout === 'inherit')) {
    settings.timeout = prefs.timeout;
  }
  if (settings.followRedirects === undefined && prefs.noFollow) settings.followRedirects = false;
  item.settings = settings;
  return item;
}

const newRequestSettings = () => ({ encodeUrl: true, timeout: 'inherit', followRedirects: !prefs.noFollow, maxRedirects: 5 });

// ---- cookies ----

let cookieFile = '';
let cookieSaved = '';
let cookiesReady = Promise.resolve();

const allCookies = () =>
  new Promise((resolve, reject) => jarModule.cookieJar.store.getAllCookies((err, list) => (err ? reject(err) : resolve(list))));
const liveCookies = async () => (await allCookies()).filter((c) => c.domain && !(c.expiryTime() <= Date.now()));

async function loadCookies(file) {
  cookieFile = file;
  if (!fs.existsSync(file)) return;
  try {
    for (const c of JSON.parse(fs.readFileSync(file, 'utf8'))) await jarModule.addCookieForDomain(c.domain, c);
  } catch (err) {
    console.warn(`cookies: could not read ${file}: ${err.message}`);
    try {
      fs.renameSync(file, file + '.bad');
    } catch {}
  }
}

// Like the Bruno app, session cookies are kept across restarts too.
async function saveCookieJar() {
  if (!cookieFile) return;
  try {
    const text = JSON.stringify((await liveCookies()).map((c) => c.toJSON()));
    if (text === cookieSaved) return;
    fs.mkdirSync(path.dirname(cookieFile), { recursive: true });
    const tmp = `${cookieFile}.tmp-${process.pid}`;
    fs.writeFileSync(tmp, text, { mode: 0o600 });
    renameRetry(tmp, cookieFile);
    cookieSaved = text;
  } catch (err) {
    console.warn(`cookies: could not save: ${err.message}`);
  }
}

const cookieOf = (c) => {
  const expires = c.expiryTime();
  return {
    key: c.key,
    value: c.value,
    domain: c.domain,
    path: c.path || '/',
    expires: Number.isFinite(expires) ? new Date(expires).toISOString() : '',
    secure: !!c.secure,
    httpOnly: !!c.httpOnly,
    hostOnly: !!c.hostOnly
  };
};

// Operations that must answer while a run is in flight, so they skip the command queue.
const extraOps = {
  async prefs(msg) {
    Object.assign(prefs, msg.prefs);
    applyPrefs();
    if (prefs.cookieFile && prefs.cookieFile !== cookieFile) cookiesReady = loadCookies(prefs.cookieFile);
    await cookiesReady;
    return {};
  },
  async cookieList() {
    await cookiesReady;
    return { cookies: (await liveCookies()).map(cookieOf) };
  },
  // old names the cookie being edited, if any.
  async cookieSave({ cookie, old }) {
    await cookiesReady;
    const domain = String(cookie.domain || '').trim().replace(/^\./, '').toLowerCase();
    if (!domain || /[\s/]/.test(domain)) throw new Error('a cookie needs a domain such as example.com');
    if (!cookie.key) throw new Error('a cookie needs a name');
    if (cookie.expires && Number.isNaN(Date.parse(cookie.expires))) throw new Error(`not a date: ${cookie.expires}`);
    if (old) await jarModule.deleteCookie(old.domain, old.path, old.key);
    await jarModule.addCookieForDomain(domain, {
      key: cookie.key,
      value: cookie.value || '',
      domain,
      path: cookie.path || '/',
      expires: cookie.expires || null,
      secure: !!cookie.secure,
      httpOnly: !!cookie.httpOnly,
      hostOnly: !!cookie.hostOnly
    });
    await saveCookieJar();
    return {};
  },
  async cookieDelete({ cookie }) {
    await cookiesReady;
    await jarModule.deleteCookie(cookie.domain, cookie.path, cookie.key);
    await saveCookieJar();
    return {};
  },
  async cookieClear({ domain }) {
    await cookiesReady;
    if (domain) await jarModule.deleteCookiesForDomain(domain);
    else await new Promise((resolve) => jarModule.cookieJar.store.removeAllCookies(resolve));
    await saveCookieJar();
    return {};
  },
  async stats() {
    const m = process.memoryUsage();
    const c = process.cpuUsage();
    return { rss: m.rss, heapUsed: m.heapUsed, heapTotal: m.heapTotal, pid: process.pid, cpu: c.user + c.system };
  }
};
