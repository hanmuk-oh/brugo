// ---- appended to sidecar.js: the OAuth 2.0 sign-in window ----
//
// The Bruno app signs in inside a window of its own. brugo has no web view, so it opens the
// installed Edge or Chrome as an app window, with a profile of brugo's own, and drives it with
// the DevTools protocol over a pipe (the browser's fds 3 and 4), which, unlike a debugging
// port, no other process can join. Nothing here logs an address: the callback carries the code.

// $BRUGO_APP_BROWSER names the program ("none" = there is none), else the usual places.
function findSigninBrowser() {
  const set = process.env.BRUGO_APP_BROWSER;
  if (set) return set === 'none' ? null : { exe: set, name: 'sign-in' };
  const found = (name, files) => {
    const exe = files.find((f) => fs.existsSync(f));
    return exe && { exe, name };
  };
  let browsers;
  if (process.platform === 'win32') {
    const roots = [process.env['ProgramFiles(x86)'], process.env.ProgramFiles, process.env.LOCALAPPDATA].filter(Boolean);
    const under = (rel) => roots.map((root) => path.join(root, rel));
    browsers = [
      ['Microsoft Edge', under('Microsoft\\Edge\\Application\\msedge.exe')],
      ['Google Chrome', under('Google\\Chrome\\Application\\chrome.exe')],
      ['Chromium', under('Chromium\\Application\\chrome.exe')]
    ];
  } else if (process.platform === 'darwin') {
    const app = (n) => [`/Applications/${n}.app/Contents/MacOS/${n}`];
    browsers = ['Google Chrome', 'Microsoft Edge', 'Chromium'].map((n) => [n, app(n)]);
  } else {
    const onPath = (...names) =>
      names.flatMap((n) => String(process.env.PATH || '').split(':').filter(Boolean).map((dir) => path.join(dir, n)));
    browsers = [
      ['Google Chrome', onPath('google-chrome', 'google-chrome-stable')],
      ['Chromium', onPath('chromium', 'chromium-browser')],
      ['Microsoft Edge', onPath('microsoft-edge', 'microsoft-edge-stable')]
    ];
  }
  for (const [name, files] of browsers) {
    const hit = found(name, files);
    if (hit) return hit;
  }
  return null;
}

// Opens url in an app window. Every address a page is about to go to, by navigation or server
// redirect, is put to matches(); one that matches goes to answer() and is never requested.
// fail() hears why no answer can come any more. `exited` settles once the browser has gone.
function openSigninWindow({ exe, url, profile, headless, matches, answer, fail }) {
  const { spawn } = require('child_process');
  const temporary = !profile;
  const dir = temporary ? fs.mkdtempSync(path.join(require('os').tmpdir(), 'brugo-signin-')) : path.resolve(profile);
  fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  const flags = [
    '--remote-debugging-pipe',
    `--user-data-dir=${dir}`,
    '--no-first-run',
    '--no-default-browser-check',
    '--disable-background-mode',
    '--disable-sync',
    // Tests only; with no one there to click, popups must not need a click.
    ...(headless ? ['--headless=new', '--disable-popup-blocking'] : []),
    // The sign-in address follows once it is being watched, so no redirect can be missed.
    '--app=data:text/html,<title>Sign in</title>'
  ];
  const script = /\.js$/i.test(exe); // the tests' stand-in for a browser
  const child = spawn(script ? process.execPath : exe, script ? [exe, ...flags] : flags, {
    stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe']
  });
  const [, , , input, output] = child.stdio;
  const waiting = new Map(); // command id -> its promise
  const pages = new Map(); // session -> target id, which is also the id of its main frame
  let seq = 0;
  let main = ''; // the app window; closing it ends the sign-in
  let gone = false;
  let closing = false;

  const exited = new Promise((resolve) => {
    const end = () => {
      if (gone) return;
      gone = true;
      clearTimeout(watchdog);
      for (const w of waiting.values()) w.reject(new Error('the browser has gone'));
      waiting.clear();
      if (temporary) {
        try {
          fs.rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
        } catch {}
      }
      fail(main ? 'the sign-in window was closed' : 'the sign-in window did not open; is another brugo sign-in window still open?');
      resolve();
    };
    child.once('exit', end);
    child.once('error', (err) => {
      fail(`can't start the browser: ${err.message}`);
      if (child.pid === undefined) end();
    });
  });

  const call = (method, params = {}, sessionId) =>
    new Promise((resolve, reject) => {
      if (gone) return reject(new Error('the browser has gone'));
      const id = ++seq;
      waiting.set(id, { resolve, reject });
      input.write(JSON.stringify({ id, method, params, sessionId }) + '\0');
    });

  const kill = () => {
    if (gone) return;
    if (process.platform !== 'win32') return child.kill('SIGKILL');
    spawn('taskkill', ['/T', '/F', '/PID', String(child.pid)], { stdio: 'ignore', windowsHide: true }).on('error', () => child.kill());
  };
  const close = () => {
    if (!closing && !gone) {
      closing = true;
      call('Browser.close').catch(() => {});
      const timer = setTimeout(kill, 5000);
      exited.then(() => clearTimeout(timer));
    }
    return exited;
  };
  const giveUp = (why) => {
    fail(why);
    close();
  };
  const watchdog = setTimeout(() => !main && giveUp('the sign-in window did not open'), 30000);

  async function attached({ sessionId, targetInfo, waitingForDebugger }) {
    const resume = () => waitingForDebugger && call('Runtime.runIfWaitingForDebugger', {}, sessionId);
    if (targetInfo.type !== 'page') return Promise.resolve(resume()).catch(() => {});
    pages.set(sessionId, targetInfo.targetId);
    const first = !main;
    if (first) main = targetInfo.targetId;
    try {
      const patterns = ['Request', 'Response'].map((requestStage) => ({ urlPattern: '*', resourceType: 'Document', requestStage }));
      // All queued before a new page (a popup) is let run, so its first request is watched too.
      const ready = [call('Fetch.enable', { patterns }, sessionId), call('Page.enable', {}, sessionId)];
      // "Verify SSL certificates" off. A CA file in Preferences is not known to the browser.
      if (prefs.insecure) ready.push(call('Security.setIgnoreCertificateErrors', { ignore: true }, sessionId));
      ready.push(resume());
      await Promise.all(ready);
      if (first) await call('Page.navigate', { url }, sessionId);
    } catch (err) {
      if (first) giveUp(`the sign-in window failed: ${err.message}`);
    }
  }

  // Document requests are paused twice: before they are sent (scripts, links, forms) and when
  // answered, where a server's redirect is still only a Location header.
  async function paused({ requestId, request, frameId, responseStatusCode, responseHeaders }, sessionId) {
    let address = request.url;
    if (responseStatusCode !== undefined) {
      address = '';
      const location =
        [301, 302, 303, 307, 308].includes(responseStatusCode) &&
        responseHeaders?.find((h) => h.name.toLowerCase() === 'location')?.value;
      try {
        if (location) address = new URL(location, request.url).href;
      } catch {}
    }
    const hit = pages.get(sessionId) === frameId && matches(address);
    try {
      if (hit) await call('Fetch.failRequest', { requestId, errorReason: 'Aborted' }, sessionId);
      else await call('Fetch.continueRequest', { requestId }, sessionId);
    } catch {} // the page moved on
    if (hit) answer(address);
  }

  function receive({ id, result, error, method, params, sessionId }) {
    if (id) {
      const w = waiting.get(id);
      waiting.delete(id);
      if (!w) return;
      return error ? w.reject(new Error(error.message)) : w.resolve(result);
    }
    switch (method) {
      case 'Target.attachedToTarget':
        return attached(params);
      case 'Target.detachedFromTarget': {
        const target = pages.get(params.sessionId);
        pages.delete(params.sessionId);
        if (target && target === main) giveUp('the sign-in window was closed');
        return;
      }
      case 'Fetch.requestPaused':
        return paused(params, sessionId);
      case 'Page.frameRequestedNavigation':
        // A script going to an app's own scheme (com.example:/cb) makes no request to pause.
        if (pages.get(sessionId) === params.frameId && !/^(https?|data|about):/i.test(params.url) && matches(params.url)) {
          answer(params.url);
        }
    }
  }

  let buffer = '';
  input.on('error', () => {});
  output.on('error', () => {});
  output.setEncoding('utf8');
  output.on('data', (chunk) => {
    buffer += chunk;
    for (let at; (at = buffer.indexOf('\0')) >= 0; ) {
      const text = buffer.slice(0, at);
      buffer = buffer.slice(at + 1);
      try {
        receive(JSON.parse(text));
      } catch {}
    }
  });

  (async () => {
    await call('Target.setAutoAttach', { autoAttach: true, waitForDebuggerOnStart: true, flatten: true });
    // The app window is normally there at once.
    await new Promise((resolve) => setTimeout(resolve, 3000));
    if (!main && !gone && !closing) await call('Target.createTarget', { url: 'about:blank' });
  })().catch(() => {});

  // brugo going away takes the window with it (the browser also quits when its pipe breaks).
  process.stdin.prependOnceListener('end', kill);
  exited.then(() => process.stdin.removeListener('end', kill));

  return { close, exited };
}

const freePort = () =>
  new Promise((resolve, reject) => {
    const server = require('net').createServer();
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const { port } = server.address();
      server.close(() => resolve(port));
    });
  });

// The profile takes one browser at a time; this settles when the last one has gone.
let signinGone = Promise.resolve();

// listenForCode's counterpart for the sign-in window: any callback URL will do, as nothing has
// to receive it. open() shows the sign-in page.
async function windowForCode(callbackUrl, wantState, browser, { profile, headless, timeoutMs }) {
  let settled = false;
  let done;
  const code = new Promise((resolve, reject) => {
    done = {
      resolve: (v) => ((settled = true), resolve(v)),
      reject: (e) => ((settled = true), reject(e))
    };
  });
  code.catch(() => {}); // awaited later
  const cancel = () => done.reject(new Error('cancelled'));
  cancelAuthorize = cancel;
  const redirect = callbackUrl || `http://127.0.0.1:${await freePort()}/callback`;
  let callback;
  try {
    callback = new URL(redirect);
  } catch {
    throw new Error('the callback URL is not a URL');
  }
  const matches = (address) => {
    let got;
    try {
      got = new URL(address);
    } catch {
      return false;
    }
    return (
      got.protocol === callback.protocol &&
      got.hostname.toLowerCase() === callback.hostname.toLowerCase() &&
      got.port === callback.port &&
      got.pathname === callback.pathname &&
      (got.searchParams.has('code') || got.searchParams.has('error'))
    );
  };
  let win;
  const answer = (address) => {
    const q = new URL(address).searchParams;
    const error = q.get('error');
    const why = q.get('error_description');
    // Some providers leave the state off a refusal; a code is only taken with it.
    if (q.get('state') !== wantState && !(error && !q.has('state'))) {
      done.reject(new Error('the callback did not carry the expected state, so the sign-in was stopped'));
    } else if (error) done.reject(new Error(`authorization refused: ${error}${why ? `: ${why}` : ''}`));
    else if (q.get('code')) done.resolve(q.get('code'));
    else done.reject(new Error('the callback carried no authorization code'));
    win.close();
  };
  const timer = setTimeout(() => done.reject(new Error('gave up waiting for the sign-in')), timeoutMs || 5 * 60 * 1000);
  return {
    redirect,
    code,
    async open(url) {
      await signinGone;
      if (settled) return; // cancelled before it began
      try {
        win = openSigninWindow({ ...browser, url, profile, headless, matches, answer, fail: (m) => done.reject(new Error(m)) });
        signinGone = win.exited;
      } catch (err) {
        done.reject(new Error(`can't start the browser: ${err.message}`));
      }
    },
    async close() {
      clearTimeout(timer);
      settled = true;
      if (cancelAuthorize === cancel) cancelAuthorize = null;
      await win?.close();
    }
  };
}
