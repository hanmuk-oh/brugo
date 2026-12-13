// A stand-in for Edge or Chrome in tests: it speaks the DevTools protocol on fds 3 and 4 and
// is just enough of a browser for the test providers. It follows redirects, submits the first
// POST form pressing "allow", runs `location.href=`, `window.open()` and `<iframe src=>`, and
// closes its window at <!--fake:close-->. What happened goes to fake.log in the profile.
'use strict';

const fs = require('fs');
const net = require('net');
const path = require('path');

const profile = process.argv.find((a) => a.startsWith('--user-data-dir=')).split('=')[1];
const log = (event, detail) => fs.appendFileSync(path.join(profile, 'fake.log'), `${event} ${detail ?? ''}\n`);
log('start', `${process.pid} ${process.argv.slice(2).join(' ')}`);

// Sockets, not file streams: a file stream's blocked read would keep the process from exiting.
const out = new net.Socket({ fd: 4, readable: false, writable: true });
const send = (msg) => out.write(JSON.stringify(msg) + '\0');
const event = (method, params, sessionId) => send({ method, params, sessionId });

const paused = new Map(); // requestId -> resolve(allowed)
let requests = 0;
const pause = (session, frameId, url, response) =>
  new Promise((resolve) => {
    const requestId = `R${++requests}`;
    paused.set(requestId, resolve);
    event('Fetch.requestPaused', { requestId, frameId, request: { url }, ...response }, session);
  });

let pages = 1;
async function browse(address, { session = 'S1', frame = 'T1', method = 'GET', body } = {}) {
  const at = { session, frame };
  if (!/^https?:/i.test(address)) return event('Page.frameRequestedNavigation', { frameId: frame, url: address }, session);
  if (!(await pause(session, frame, address))) return log('blocked', address);
  log('requested', address);
  let res;
  try {
    const headers = body ? { 'Content-Type': 'application/x-www-form-urlencoded' } : {};
    res = await fetch(address, { method, body, headers, redirect: 'manual' });
  } catch {
    return log('unreachable', address);
  }
  if (res.status >= 300 && res.status < 400) {
    const location = res.headers.get('location');
    const response = { responseStatusCode: res.status, responseHeaders: [{ name: 'Location', value: location }] };
    if (!(await pause(session, frame, address, response))) return log('blocked', new URL(location, address).href);
    return browse(new URL(location, address).href, at);
  }
  const page = await res.text();
  const go = (link) => new URL(link.replace(/&amp;/g, '&'), address).href;
  if (page.includes('<!--fake:close-->')) return event('Target.detachedFromTarget', { sessionId: 'S1', targetId: 'T1' });
  const iframe = page.match(/<iframe src="([^"]*)"/);
  if (iframe) await browse(go(iframe[1]), { session, frame: 'child' });
  const popup = page.match(/window\.open\("([^"]*)"\)/);
  if (popup) {
    const id = ++pages;
    event('Target.attachedToTarget', {
      sessionId: `S${id}`,
      targetInfo: { type: 'page', targetId: `T${id}` },
      waitingForDebugger: true
    });
    popups.set(`S${id}`, () => browse(go(popup[1]), { session: `S${id}`, frame: `T${id}` }));
    return;
  }
  const script = page.match(/location\.href *= *"([^"]*)"/);
  if (script) return browse(go(script[1]), at);
  const form = page.match(/<form method="post" action="([^"]*)">/);
  if (form) {
    const fields = new URLSearchParams();
    for (const [, name, value] of page.matchAll(/<input[^>]*name="([^"]*)"[^>]*value="([^"]*)"/g)) {
      fields.set(name, value.replace(/&quot;/g, '"').replace(/&amp;/g, '&'));
    }
    fields.set('decision', 'allow');
    return browse(go(form[1]), { ...at, method: 'POST', body: fields.toString() });
  }
}

const popups = new Map(); // session -> what it does once let run
const enabled = new Set();

function handle({ id, method, params, sessionId }) {
  const reply = (result = {}) => send({ id, result, sessionId });
  log('command', method);
  switch (method) {
    case 'Target.setAutoAttach':
      reply();
      return event('Target.attachedToTarget', {
        sessionId: 'S1',
        targetInfo: { type: 'page', targetId: 'T1' },
        waitingForDebugger: false
      });
    case 'Fetch.enable':
      enabled.add(sessionId);
      return reply();
    case 'Runtime.runIfWaitingForDebugger':
      reply();
      if (!enabled.has(sessionId)) log('unwatched', sessionId);
      return popups.get(sessionId)?.();
    case 'Security.setIgnoreCertificateErrors':
      process.env.NODE_TLS_REJECT_UNAUTHORIZED = '0';
      return reply();
    case 'Page.navigate':
      reply({ frameId: 'T1' });
      return browse(params.url);
    case 'Fetch.continueRequest':
    case 'Fetch.failRequest':
      reply();
      return paused.get(params.requestId)?.(method === 'Fetch.continueRequest');
    case 'Browser.close':
      reply();
      log('closed');
      return out.end(() => process.exit(0));
    default:
      return reply();
  }
}

let buffer = '';
const input = new net.Socket({ fd: 3, readable: true, writable: false });
input.setEncoding('utf8');
input.on('data', (chunk) => {
  buffer += chunk;
  for (let at; (at = buffer.indexOf('\0')) >= 0; ) {
    const text = buffer.slice(0, at);
    buffer = buffer.slice(at + 1);
    handle(JSON.parse(text));
  }
});
const leave = () => process.exit(0); // as a browser does when its pipe breaks
input.on('end', leave);
input.on('error', leave);
out.on('error', leave);
