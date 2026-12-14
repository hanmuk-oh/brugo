// The bru, req, res, test and console APIs of Bruno's safe sandbox, over the host object h.
(function (h) {
  'use strict';
  const G = globalThis;
  const { JSON, Object, Array, String, Promise, Error, RegExp } = G;
  const define = (name, value) => Object.defineProperty(G, name, { value, writable: true, configurable: true });
  const lazy = (name, make) =>
    Object.defineProperty(G, name, {
      configurable: true,
      get() {
        const v = make();
        define(name, v);
        return v;
      },
      set(v) {
        define(name, v);
      }
    });
  // What quickjs's dump does to a value that leaves the sandbox.
  const plain = (v) => (typeof v === 'object' && v !== null ? JSON.parse(JSON.stringify(v)) : v);

  // ---- libraries ----
  const libs = {};
  const load = (name) => {
    if (!(name in libs)) {
      libs[name] = h.lib(name);
      if (name === 'chai') brunoPlugins(libs[name]);
    }
    return libs[name];
  };

  function parsePath(path) {
    const keys = [];
    let i = 0;
    while (i < path.length) {
      if (path[i] === '.') {
        i++;
      } else if (path[i] === '[') {
        i++;
        let key = '';
        if (path[i] === "'" || path[i] === '"') {
          const quote = path[i++];
          while (i < path.length && path[i] !== quote) {
            if (path[i] === '\\' && path[i + 1] === quote) {
              key += quote;
              i += 2;
            } else key += path[i++];
          }
          i += 2;
        } else {
          while (i < path.length && path[i] !== ']') key += path[i++];
          i++;
        }
        keys.push(key);
      } else {
        let key = '';
        while (i < path.length && path[i] !== '.' && path[i] !== '[') key += path[i++];
        keys.push(key);
      }
    }
    return keys;
  }

  function brunoPlugins(chai) {
    chai.use(function (c, utils) {
      c.Assertion.addProperty('json', function () {
        const o = this._obj;
        const ok = typeof o === 'object' && o !== null && (Array.isArray(o) || Object.prototype.toString.call(o) === '[object Object]');
        this.assert(ok, 'expected #{this} to be JSON', 'expected #{this} not to be JSON');
      });
      c.Assertion.addMethod('jsonSchema', function (schema) {
        const why = h.jsonSchema(JSON.stringify(this._obj) ?? 'null', JSON.stringify(schema) ?? 'null');
        this.assert(why === '', 'expected value to match the JSON schema: ' + why, 'expected value not to match the JSON schema');
      });
      c.Assertion.addMethod('jsonBody', function (...args) {
        const obj = this._obj;
        if (args.length === 0) {
          this.assert(typeof obj === 'object' && obj !== null, 'expected value to be a JSON body (object or array)', 'expected value not to be a JSON body');
        } else if (args.length === 1 && typeof args[0] === 'object' && args[0] !== null) {
          this.assert(utils.eql(obj, args[0]), 'expected body to deeply equal given object', 'expected body to not deeply equal given object');
        } else {
          let found = true;
          let cur = obj;
          for (const key of parsePath(String(args[0]))) {
            if (cur === null || cur === undefined || !Object.prototype.hasOwnProperty.call(Object(cur), key)) {
              found = false;
              break;
            }
            cur = cur[key];
          }
          const p = "expected body to have nested property '" + args[0] + "'";
          const n = "expected body to not have nested property '" + args[0] + "'";
          if (args.length === 1) this.assert(found, p, n);
          else this.assert(found && utils.eql(cur, args[1]), p + ' equal to given value', n + ' equal to given value');
        }
      });
    });
  }

  // ---- expect ----
  // expect() as chai has it, without loading chai for what plainly passes: that load is most of
  // what a short test costs. The steps of a chain are judged as they come; the first one that
  // fails, or that is not known here, is handed to chai with the steps before it, so that chai
  // words every failure and does everything unusual.
  const chainWords = ['to', 'be', 'been', 'is', 'that', 'which', 'and', 'has', 'have', 'with', 'at', 'of', 'same', 'but', 'does', 'still', 'also'];
  const silentKeys = ['then', 'catch', 'inspect', 'toJSON']; // chai's proxyExcludedKeys
  const isStr = (v) => typeof v === 'string';
  const isNum = (v) => typeof v === 'number';
  const isList = (v) => Array.isArray(v) && !(Symbol.toStringTag in v);
  const isPrimitive = (v) => v === null || (typeof v !== 'object' && typeof v !== 'function');
  // What chai's type detection says, where that is certain.
  const typeName = (v) => (v === null ? 'null' : typeof v !== 'object' ? typeof v : isList(v) ? 'array' : undefined);
  // Each answers true or false where chai's verdict is certain, else undefined.
  const quickProperty = {
    true: (o) => o === true,
    false: (o) => o === false,
    null: (o) => o === null,
    undefined: (o) => o === undefined,
    ok: (o) => !!o,
    exist: (o) => o !== null && o !== undefined,
    empty: (o) => (isStr(o) || isList(o) ? o.length === 0 : undefined)
  };
  const compare = (f) => (o, n) => (isNum(o) && isNum(n) ? f(o, n) : undefined);
  const equal = (o, v) => o === v;
  const eql = (o, v) => (isPrimitive(o) && isPrimitive(v) ? Object.is(o, v) : undefined);
  const includes = (o, v) => {
    if (isStr(o) && isStr(v)) return o.indexOf(v) !== -1;
    if (isList(o) && isPrimitive(v) && v === v) return o.indexOf(v) !== -1;
  };
  const type = (o, t) => {
    const name = typeName(o);
    if (isStr(t) && name !== undefined) return t.toLowerCase() === name;
  };
  const length = (o, n) => ((isStr(o) || isList(o)) && isNum(n) ? o.length === n : undefined);
  const match = (o, re) => (isStr(o) && re instanceof RegExp && !re.global && !re.sticky ? re.exec(o) !== null : undefined);
  const above = compare((o, n) => o > n);
  const least = compare((o, n) => o >= n);
  const below = compare((o, n) => o < n);
  const most = compare((o, n) => o <= n);
  const quickMethod = {
    equal, equals: equal, eq: equal, eql, eqls: eql,
    a: type, an: type,
    above, gt: above, greaterThan: above, least, gte: least, greaterThanOrEqual: least,
    below, lt: below, lessThan: below, most, lte: most, lessThanOrEqual: most,
    within: (o, a, b) => (isNum(o) && isNum(a) && isNum(b) ? o >= a && o <= b : undefined),
    include: includes, includes, contain: includes, contains: includes,
    lengthOf: length, length,
    match, matches: match,
    oneOf: (o, list) => (isList(list) ? list.indexOf(o) > -1 : undefined)
  };
  const has = (table, key) => typeof key === 'string' && Object.prototype.hasOwnProperty.call(table, key);
  // The chai assertion a chain has come to: its steps taken again, on chai.
  const real = (s) => {
    let e = load('chai').expect(s.subject);
    for (const [key, args] of s.steps) e = args ? Reflect.apply(e[key], e, args) : e[key];
    return e;
  };
  // What chai gives for a key, callable from the chain's own object.
  const handOver = (s, key) => {
    const e = real(s);
    const v = e[key];
    if (typeof v !== 'function') return v;
    return new Proxy(v, { apply: (f, _, args) => Reflect.apply(f, e, args) });
  };
  const call = (s, key, args) => {
    const e = real(s);
    return Reflect.apply(e[key], e, args);
  };
  // As in chai, a word or a flag changes the assertion it is read from, and a judgement gives
  // a new one that starts as that one was.
  const next = (s, key, args) => chain({ ...s, steps: s.steps.concat([[key, args && args.slice()]]) });
  const chain = (s) => {
    const self = new Proxy(function () {}, {
      get(_, key) {
        if (typeof key === 'symbol' || silentKeys.indexOf(key) !== -1) return undefined;
        if (chainWords.indexOf(key) !== -1) return self;
        if (key === 'not') {
          s.steps.push([key]);
          s.not = true;
          return self;
        }
        if (has(quickProperty, key)) {
          const verdict = quickProperty[key](s.value);
          return verdict !== undefined && verdict !== s.not ? next(s, key) : handOver(s, key);
        }
        if (has(quickMethod, key) || key === 'property') return method(s, key, self);
        return handOver(s, key);
      },
      apply(_, me, args) {
        return Reflect.apply(real(s), me, args);
      }
    });
    return self;
  };
  // A step that is called: expect(x).to.equal(1). Read without a call it is chai's.
  const method = (s, key, self) =>
    new Proxy(function () {}, {
      apply(_, __, args) {
        const o = s.value;
        if (key === 'property') {
          const [name, value] = args;
          const known = !s.not && o !== null && o !== undefined && (isStr(name) || isNum(name)) && args.length <= 2;
          if (!known || !(name in Object(o)) || (args.length === 2 && o[name] !== value)) return call(s, key, args);
          return chain({ ...s, steps: s.steps.concat([[key, args.slice()]]), value: o[name] });
        }
        const judge = quickMethod[key];
        const unsure = !args.length || (s.contains && key === 'oneOf');
        const verdict = unsure ? undefined : judge(o, ...args);
        if (verdict === undefined || verdict === s.not) return call(s, key, args);
        // Called, this leaves a flag behind that changes what oneOf means.
        if (judge === includes) s.contains = true;
        return next(s, key, args);
      },
      get(_, word) {
        if (typeof word === 'symbol') return undefined;
        // .a and .an are also words of a chain: expect(x).to.be.a.something
        if ((key === 'a' || key === 'an') && silentKeys.indexOf(word) === -1) return self[word];
        return handOver(s, key)[word];
      }
    });
  const quickExpect = new Proxy(
    function (value) {
      if (arguments.length !== 1 || (libs.chai && h.quickExpect !== 2)) return load('chai').expect.apply(undefined, arguments);
      return chain({ subject: value, value, steps: [], not: false, contains: false });
    },
    {
      get: (f, key) => (typeof key === 'symbol' || key in f ? f[key] : load('chai').expect[key]),
      has: (f, key) => key in f || key in load('chai').expect
    }
  );
  lazy('expect', () => (h.quickExpect ? quickExpect : load('chai').expect));
  lazy('assert', () => load('chai').assert);
  lazy('moment', () => load('moment'));
  lazy('atob', () => h.atob);
  lazy('btoa', () => h.btoa);
  define('crypto', {
    getRandomValues(a) {
      new Uint8Array(a.buffer, a.byteOffset, a.byteLength).set(new Uint8Array(h.random(a.byteLength)));
      return a;
    }
  });

  // ---- require ----
  const modules = { chai: 1, lodash: 1, 'crypto-js': 1, uuid: 1, moment: 1, atob: 1, btoa: 1 };
  const local = {};
  const requireFrom = (dir) => (mod) => {
    mod = String(mod);
    if (Object.prototype.hasOwnProperty.call(modules, mod)) {
      if (mod === 'atob') return h.atob;
      if (mod === 'btoa') return h.btoa;
      return load(mod);
    }
    if (mod.startsWith('.') || (h.cwd && mod.startsWith(h.cwd))) {
      const file = h.resolve(dir, mod);
      if (!(file in local)) {
        const module = { exports: {} };
        const fn = new Function('module', 'exports', 'require', h.read(file));
        local[file] = module;
        fn(module, module.exports, requireFrom(h.dirname(file)));
      }
      return local[file].exports;
    }
    throw new Error('Cannot find module ' + mod + " (brugo's script engine has only " + Object.keys(modules).join(', ') + ' and local files; Node and other npm modules are not available)');
  };
  define('require', requireFrom(''));

  // ---- console ----
  const clean = (args) => {
    const seen = new WeakSet();
    try {
      return JSON.parse(
        JSON.stringify(args, (k, v) => {
          if (typeof v === 'object' && v !== null) {
            if (seen.has(v)) return '[Circular Reference]';
            seen.add(v);
          }
          return v;
        })
      );
    } catch (e) {
      return args.map(String);
    }
  };
  const quote = (s) => "'" + JSON.stringify(s).slice(1, -1).replace(/\\"/g, '"').replace(/'/g, "\\'") + "'";
  const inspect = (v, depth, indent) => {
    if (typeof v === 'string') return quote(v);
    if (typeof v !== 'object' || v === null) return String(v);
    const arr = Array.isArray(v);
    const keys = Object.keys(v);
    if (!keys.length) return arr ? '[]' : '{}';
    if (depth > 4) return arr ? '[Array]' : '[Object]';
    const parts = arr
      ? v.slice(0, 100).map((x) => inspect(x, depth + 1, indent + 2))
      : keys.map((k) => (/^[A-Za-z_$][\w$]*$/.test(k) ? k : quote(k)) + ': ' + inspect(v[k], depth + 1, indent + 2));
    if (arr && v.length > 100) parts.push('... ' + (v.length - 100) + ' more items');
    const [open, close] = arr ? ['[', ']'] : ['{', '}'];
    const length = parts.reduce((n, p) => n + p.length + 2, 0);
    if (length + indent <= 74 && !parts.some((p) => p.includes('\n'))) return open + ' ' + parts.join(', ') + ' ' + close;
    const pad = ' '.repeat(indent + 2);
    return open + '\n' + pad + parts.join(',\n' + pad) + '\n' + ' '.repeat(indent) + close;
  };
  const printable = (a) => {
    if (typeof a === 'function') return 'function ' + (a.name || 'anonymous') + '() {\n    [native code]\n}';
    if (a instanceof G.Error || a instanceof G.Date || a instanceof RegExp) return String(a);
    if (a instanceof G.Map) return { __brunoType: 'Map', __brunoValue: Array.from(a) };
    if (a instanceof G.Set) return { __brunoType: 'Set', __brunoValue: Array.from(a) };
    return a;
  };
  const console = {};
  for (const level of ['log', 'debug', 'info', 'warn', 'error']) {
    console[level] = (...args) => {
      const text = clean(args.map(printable))
        .map((a) => (typeof a === 'string' ? a : inspect(a, 0, 0)))
        .join(' ');
      h.log(level, text);
    };
  }
  define('console', console);

  // ---- timers ----
  const sleep = (ms) => new Promise((resolve) => h.timer(Number(ms) || 0, () => resolve('slept')));
  // Bruno's wrapper gives scripts this setTimeout and no other timer.
  define('setTimeout', async (fn, ms) => {
    await sleep(ms);
    fn.apply();
  });

  // ---- variables ----
  const validName = (key) => {
    if (!/^[\w-.]*$/.test(key)) {
      throw new Error('Variable name: "' + key + '" contains invalid characters! Names must only contain alpha-numeric characters, "-", "_", "."');
    }
  };
  const getter = (scope) => (key) => h.interpolate(h.get(scope, String(key)));
  const setter = (scope, what) => (key, value, options) => {
    if (!key) throw new Error('Creating a ' + what + ' without specifying a name is not allowed.');
    validName(key);
    h.set(scope, String(key), plain(value));
    if (options && options.persist) h.persist(scope, String(key));
  };

  const runner = {
    skipRequest: () => h.skip(),
    stopExecution: () => h.stop(),
    setNextRequest: (name) => {
      if (name !== undefined) h.next(name === null ? '' : String(name));
    }
  };

  const bru = {
    cwd: () => h.cwd,
    getEnvName: () => h.envName || undefined,
    getCollectionName: () => h.collectionName,
    isSafeMode: () => true,
    getProcessEnv: (key) => h.get('process', String(key)),
    interpolate: (v) => h.interpolate(plain(v)),

    hasEnvVar: (key) => h.has('env', String(key)),
    getEnvVar: getter('env'),
    setEnvVar: setter('env', 'env variable'),
    deleteEnvVar: (key) => h.del('env', String(key)),
    getAllEnvVars: () => h.all('env'),
    deleteAllEnvVars: () => h.clear('env'),

    hasGlobalEnvVar: (key) => h.has('global', String(key)),
    getGlobalEnvVar: getter('global'),
    setGlobalEnvVar: setter('global', 'env variable'),
    deleteGlobalEnvVar: (key) => h.del('global', String(key)),
    getAllGlobalEnvVars: () => h.all('global'),
    deleteAllGlobalEnvVars: () => h.clear('global'),

    hasVar: (key) => h.has('runtime', String(key)),
    getVar: (key) => {
      validName(key);
      return getter('runtime')(key);
    },
    setVar: setter('runtime', 'variable'),
    deleteVar: (key) => h.del('runtime', String(key)),
    deleteAllVars: () => h.clear('runtime'),
    getAllVars: () => h.all('runtime'),

    hasCollectionVar: (key) => h.has('collection', String(key)),
    getCollectionVar: getter('collection'),
    setCollectionVar: setter('collection', 'variable'),
    deleteCollectionVar: (key) => h.del('collection', String(key)),
    deleteAllCollectionVars: () => h.clear('collection'),
    getAllCollectionVars: () => h.all('collection'),

    getFolderVar: getter('folder'),
    getRequestVar: getter('request'),
    getSecretVar: () => undefined,
    getOauth2CredentialVar: () => undefined,
    resetOauth2Credential: () => {},
    visualize: () => {},
    clearVisualizations: () => {},

    setNextRequest: runner.setNextRequest,
    runner,
    sleep
  };

  const iteration = h.iteration;
  runner.iterationIndex = iteration.index;
  runner.totalIterations = iteration.total || undefined;
  runner.iterationData = {
    get: (key) => (key ? h.get('iteration', String(key)) : h.all('iteration')),
    set: (key, value) => h.set('iteration', String(key), plain(value)),
    has: (key) => h.has('iteration', String(key)),
    unset: (key) => h.del('iteration', String(key)),
    stringify: () => JSON.stringify(h.all('iteration'))
  };

  // ---- test() ----
  const results = [];
  const record = (description, status, error) => {
    results.push({ status, description, error });
    h.result(String(description), status, error);
  };
  define('test', async (description, callback) => {
    try {
      await callback();
      record(description, 'pass');
    } catch (error) {
      record(description, 'fail', String((error && error.message) || 'An unexpected error occurred.'));
    }
  });
  const summary = (list) => ({
    total: list.length,
    passed: list.filter((r) => r.status === 'pass').length,
    failed: list.filter((r) => r.status === 'fail').length,
    skipped: list.filter((r) => r.status !== 'pass' && r.status !== 'fail').length
  });
  bru.getTestResults = async () => ({ summary: summary(results), results: results.map((r) => Object.assign({}, r)) });
  bru.getAssertionResults = async () => {
    const list = h.assertions();
    return { summary: summary(list), results: list };
  };

  // ---- requests ----
  bru.sendRequest = async (config, callback) => {
    const send = () => new Promise((resolve, reject) => h.send(plain(config), resolve, reject));
    if (!callback) return send();
    let response;
    try {
      response = await send();
    } catch (error) {
      if (error && error.response) error.status = error.response.status;
      await callback(error, null);
      return;
    }
    await callback(null, response);
    return response;
  };
  bru.runRequest = (path) => new Promise((resolve) => h.run(String(path), resolve));

  // ---- cookies ----
  const cookies = () => h.cookiesFor();
  const settle = (fn, callback) => {
    const p = new Promise((resolve) => resolve(fn()));
    if (typeof callback !== 'function') return p;
    return p.then(
      (v) => callback(null, v),
      (e) => callback(e, null)
    );
  };
  const byName = (list, name) => list.filter((c) => c.key === name).pop();
  const toObject = (list) => list.reduce((o, c) => ((o[c.key] = c.value), o), {});
  bru.cookies = {
    get: (name) => (byName(cookies(), name) || {}).value,
    one: (name) => byName(cookies(), name),
    has: (name, value) => cookies().some((c) => c.key === name && (value === undefined || c.value === value)),
    all: () => cookies(),
    count: () => cookies().length,
    idx: (i) => cookies()[i],
    toObject: () => toObject(cookies()),
    toJSON: () => cookies(),
    each: (fn) => cookies().forEach(fn),
    forEach: (fn) => cookies().forEach(fn),
    map: (fn) => cookies().map(fn),
    filter: (fn) => cookies().filter(fn),
    find: (fn) => cookies().find(fn),
    add: (cookie, cb) => settle(() => h.cookieSet(null, plain(cookie)), cb),
    upsert: (cookie, cb) => settle(() => h.cookieSet(null, plain(cookie)), cb),
    remove: (name, cb) => settle(() => h.cookieDelete(null, String(name)), cb),
    delete: (name, cb) => settle(() => h.cookieDelete(null, String(name)), cb),
    clear: (cb) => settle(() => cookies().forEach((c) => h.cookieDelete(null, c.key)), cb),
    jar: () => ({
      getCookie: (url, name, cb) => settle(() => byName(h.cookiesFor(url), name) || null, cb),
      getCookies: (url, cb) => settle(() => h.cookiesFor(url), cb),
      hasCookie: (url, name, cb) => settle(() => !!byName(h.cookiesFor(url), name), cb),
      setCookie: (url, nameOrCookie, value, cb) => {
        const object = typeof nameOrCookie === 'object' && nameOrCookie !== null;
        const callback = typeof value === 'function' ? value : cb;
        const cookie = object ? plain(nameOrCookie) : { key: nameOrCookie, value: typeof value === 'string' ? value : '' };
        return settle(() => h.cookieSet(url, cookie), callback);
      },
      setCookies: (url, list, cb) => settle(() => list.forEach((c) => h.cookieSet(url, plain(c))), cb),
      deleteCookie: (url, name, cb) => settle(() => h.cookieDelete(url, String(name)), cb),
      deleteCookies: (url, cb) => settle(() => h.cookiesFor(url).forEach((c) => h.cookieDelete(url, c.key)), cb),
      clear: (cb) => settle(() => h.cookieClear(), cb)
    })
  };
  define('bru', bru);

  // A header list over [{key, value, disabled}], looked up by name in any case.
  const headerList = (read, write) => {
    const lower = (s) => String(s).toLowerCase();
    const find = (name) => read().filter((e) => lower(e.key) === lower(name)).pop();
    const list = {
      get: (name) => (find(name) || {}).value,
      one: find,
      has: (name, value) => read().some((e) => lower(e.key) === lower(name) && (value === undefined || e.value === value)),
      all: () => read(),
      idx: (i) => read()[i],
      count: () => read().length,
      indexOf: (item) => read().findIndex((e) => lower(e.key) === lower(typeof item === 'string' ? item : item.key)),
      toObject: () => toObject(read().filter((e) => !e.disabled)),
      toJSON: () => read(),
      toString: () => read().filter((e) => !e.disabled).map((e) => e.key + ': ' + e.value).join('\n'),
      each: (fn) => read().forEach(fn),
      forEach: (fn) => read().forEach(fn),
      map: (fn) => read().map(fn),
      filter: (fn) => read().filter(fn),
      find: (fn) => read().find(fn),
      reduce: (fn, init) => read().reduce(fn, init)
    };
    const readOnly = () => {
      throw new Error('Response headers are read-only');
    };
    for (const name of ['add', 'upsert', 'remove', 'clear']) list[name] = write ? write[name] : readOnly;
    return list;
  };

  // ---- @usebruno/query ----
  const normalize = (value) => {
    if (!Array.isArray(value)) return value;
    const values = [];
    value.forEach((item) => {
      const v = normalize(item);
      if (v != null) values.push(...(Array.isArray(v) ? v : [v]));
    });
    return values.length ? values : undefined;
  };
  const getValue = (source, prop, deep) => {
    if (typeof source !== 'object') return;
    let value;
    if (Array.isArray(source)) value = source.map((item) => getValue(item, prop, deep));
    else {
      value = source[prop];
      if (deep) {
        value = [value];
        for (const [key, item] of Object.entries(source)) {
          if (key !== prop && typeof item === 'object') value.push(getValue(source[key], prop, deep));
        }
      }
    }
    return normalize(value);
  };
  const filterOrMap = (source, funOrObj) => {
    const fun = typeof funOrObj === 'object' ? (item) => Object.entries(funOrObj).every(([k, v]) => item[k] === v) : funOrObj;
    const isArray = Array.isArray(source);
    const result = [];
    for (const item of isArray ? source : [source]) {
      if (item == null) continue;
      const value = fun(item);
      if (value === true) result.push(item);
      else if (value != null && value !== false) result.push(value);
    }
    return normalize(isArray ? result : result[0]);
  };
  const query = (source, path, ...fns) => {
    const paths = path
      .replace(/\s+/g, '')
      .split(/(\.{1,2}|\[\?\]|\[\d+\])/g)
      .filter((s) => s.length > 0)
      .map((s) => {
        s = s.replace(/\[|\]/g, '');
        const i = parseInt(s);
        return isNaN(i) ? s : i;
      });
    let index = 0;
    let lookbehind = '';
    let used = 0;
    while (source != null && index < paths.length) {
      const token = paths[index++];
      if (token === '..' || token === '.') {
      } else if (token === '?') {
        const fun = fns[used++];
        if (fun == null) throw new Error('missing function for ' + lookbehind);
        source = filterOrMap(source, fun);
      } else if (typeof token === 'number') source = normalize(source[token]);
      else source = getValue(source, token, lookbehind === '..');
      lookbehind = token;
    }
    return source;
  };

  // ---- req ----
  const parseJSON = (s) => {
    try {
      return JSON.parse(s);
    } catch (e) {
      return s;
    }
  };
  const info = h.request();
  if (info) {
    const isJSON = () => {
      const headers = h.headers();
      const type = String(headers['Content-Type'] || headers['content-type'] || '').split(';')[0];
      return type.toLowerCase().includes('json');
    };
    const getBody = (options) => {
      const data = h.reqBody();
      if (data === undefined || (options && options.raw)) return data;
      return isJSON() ? parseJSON(data) : data;
    };
    const parts = () => {
      const url = h.url();
      const m = /^(?:[A-Za-z][\w+.-]*:\/\/)?([^\/?#]*)([^?#]*)(?:\?([^#]*))?/.exec(url) || [];
      return { host: (m[1] || '').replace(/^.*@/, ''), path: m[2] || '/', query: m[3] || '' };
    };
    const req = {
      url: h.url(),
      method: h.method(),
      name: info.name,
      tags: info.tags,
      pathParams: info.pathParams,
      timeout: info.timeout || undefined,
      headers: h.headers(),
      body: undefined,
      getUrl: () => h.url(),
      setUrl: (v) => h.setUrl(String(v)),
      getHost: () => (h.url() ? parts().host : ''),
      getPath: () => {
        if (!h.url()) return '';
        return parts()
          .path.split('/')
          .map((segment) => {
            if (!segment.startsWith(':')) return segment;
            const p = info.pathParams.find((x) => x.name === segment.slice(1));
            return p && String(p.value).trim() !== '' ? p.value : segment;
          })
          .join('/');
      },
      getQueryString: () => (h.url() ? parts().query : ''),
      getMethod: () => h.method(),
      setMethod: (v) => h.setMethod(String(v)),
      getName: () => info.name,
      getTags: () => info.tags,
      getPathParams: () => info.pathParams.map((p) => Object.assign({}, p)),
      getExecutionMode: () => 'cli',
      getAuthMode: () => {
        const headers = h.headers();
        const auth = String(headers['Authorization'] || '');
        if (auth.startsWith('Bearer')) return 'bearer';
        if (auth.startsWith('Basic')) return 'basic';
        return headers['X-WSSE'] ? 'wsse' : 'none';
      },
      getHeaders: () => h.headers(),
      getHeader: (name) => h.headers()[name],
      setHeader: (name, value) => h.setHeader(String(name), value === undefined || value === null ? null : String(value)),
      setHeaders: (headers) => h.setHeaders(Object.entries(plain(headers) || {}).map(([k, v]) => [k, String(v)])),
      deleteHeader: (name) => h.deleteHeader(String(name)),
      deleteHeaders: (names) => names.forEach((n) => h.deleteHeader(String(n))),
      getBody,
      setBody: (data, options) => {
        if (data instanceof G.ArrayBuffer || G.ArrayBuffer.isView(data)) return h.setBodyBytes(data.buffer || data, data.byteOffset || 0, data.byteLength);
        if (data === undefined || data === null) return h.setBody(null, false);
        if (typeof data === 'object') return h.setBody(JSON.stringify(data), !(options && options.raw));
        h.setBody(String(data), false);
      },
      getTimeout: () => h.timeout() || undefined,
      setTimeout: (ms) => h.setTimeout(Number(ms) || 0),
      setMaxRedirects: (n) => h.setMaxRedirects(Number(n) || 0),
      disableParsingResponseJson: () => h.noParse(),
      onFail: (callback) => {
        if (callback && typeof callback !== 'function') throw new Error(callback + ' is not a function');
      },
      headerList: headerList(() => h.headerEntries(), {
        add: (item) => h.setHeader(String(item.key), String(item.value)),
        upsert: (item) => {
          h.removeHeaderAnyCase(String(item.key));
          h.setHeader(String(item.key), String(item.value));
        },
        remove: (name) => h.removeHeaderAnyCase(String(typeof name === 'string' ? name : name.key)),
        clear: () => h.setHeaders([])
      })
    };
    // Snapshot of the body as the script started; parsed only if read.
    let body;
    let read = false;
    const original = isJSON() ? h.reqBody() : undefined;
    Object.defineProperty(req, 'body', {
      enumerable: true,
      configurable: true,
      get: () => {
        if (!read && original !== undefined) body = parseJSON(original);
        read = true;
        return body;
      },
      set: (v) => {
        read = true;
        body = v;
      }
    });
    define('req', req);
  }

  // ---- res ----
  const response = h.response();
  if (response) {
    const data = () => {
      const text = h.resBody();
      if (!response.parse) return text;
      return parseJSON(text);
    };
    const headers = () => JSON.parse(response.headers);
    const res = (expr, ...fns) => query(data(), expr, ...fns);
    const size = () => {
      let head = 'HTTP/1.1 ' + response.status + ' ' + response.statusText + '\r\n';
      for (const [k, v] of Object.entries(headers())) for (const x of [].concat(v)) head += k + ': ' + x + '\r\n';
      const n = h.byteLength(head + '\r\n');
      const b = h.resSize();
      return { header: n, body: b, total: n + b };
    };
    const snapshot = data;
    let body;
    let read = false;
    let initial = h.resBody();
    Object.defineProperty(res, 'body', {
      enumerable: true,
      configurable: true,
      get: () => {
        if (!read) body = response.parse ? parseJSON(initial) : initial;
        read = true;
        initial = undefined;
        return body;
      },
      set: (v) => {
        read = true;
        body = v;
      }
    });
    Object.assign(res, {
      status: response.status,
      statusText: response.statusText,
      headers: headers(),
      responseTime: response.responseTime,
      url: response.url,
      getStatus: () => response.status,
      getStatusText: () => response.statusText,
      getResponseTime: () => response.responseTime,
      getUrl: () => response.url,
      getHeader: (name) => (typeof name !== 'string' ? null : headers()[name.toLowerCase()]),
      getHeaders: headers,
      getBody: snapshot,
      getSize: size,
      setBody: (v) => {
        res.body; // keeps the old body, as in Bruno's safe mode
        h.setResBody(v === undefined || v === null ? '' : typeof v === 'string' ? v : JSON.stringify(v));
      },
      headerList: headerList(() => h.resHeaderEntries())
    });
    define('res', res);
  }

  // ---- assertions: Bruno runs these with chai-string and its own match ----
  // passes is true only where chai would pass too: the common case, at a fraction of what
  // loading chai costs. Anything it is unsure of, and every failure, is left for chai to word.
  const passes = (lhs, operator, rhs) => {
    const str = (v) => typeof v === 'string';
    const num = (v) => typeof v === 'number';
    const list = (v) => Array.isArray(v) && !(Symbol.toStringTag in v);
    switch (operator) {
      case 'eq': return lhs === rhs;
      case 'neq': return lhs !== rhs;
      case 'gt': return num(lhs) && num(rhs) && lhs > rhs;
      case 'gte': return num(lhs) && num(rhs) && lhs >= rhs;
      case 'lt': return num(lhs) && num(rhs) && lhs < rhs;
      case 'lte': return num(lhs) && num(rhs) && lhs <= rhs;
      case 'between': return num(lhs) && num(rhs[0]) && num(rhs[1]) && lhs >= rhs[0] && lhs <= rhs[1];
      case 'in': return rhs.indexOf(lhs) > -1;
      case 'notIn': return rhs.indexOf(lhs) === -1;
      case 'contains': return str(lhs) && str(rhs) && lhs.indexOf(rhs) !== -1;
      case 'notContains': return str(lhs) && str(rhs) && lhs.indexOf(rhs) === -1;
      case 'startsWith': return str(lhs) && str(rhs) && lhs.indexOf(rhs) === 0;
      case 'endsWith': return str(lhs) && str(rhs) && lhs.indexOf(rhs, lhs.length - rhs.length) !== -1;
      case 'matches': return str(lhs) && new RegExp(rhs).test(lhs);
      case 'notMatches': return str(lhs) && !new RegExp(rhs).test(lhs);
      case 'length': return (str(lhs) || list(lhs)) && num(rhs) && lhs.length === rhs;
      case 'isEmpty': return (str(lhs) || list(lhs)) && lhs.length === 0;
      case 'isNotEmpty': return (str(lhs) || list(lhs)) && lhs.length > 0;
      case 'isNull': return lhs === null;
      case 'isUndefined': return lhs === undefined;
      case 'isDefined': return lhs !== undefined;
      case 'isTruthy': return lhs === true;
      case 'isFalsy': return lhs === false;
      case 'isNumber': return num(lhs);
      case 'isString': return str(lhs);
      case 'isBoolean': return typeof lhs === 'boolean';
      case 'isArray': return list(lhs);
    }
    return false;
  };
  let judged;
  const judge = (lhs, operator, rhs) => {
    if (h.quick) {
      let sure = false;
      try {
        sure = passes(lhs, operator, rhs);
      } catch (e) {}
      if (sure) return;
    }
    const chai = load('chai');
    if (!judged) {
      judged = true;
      chai.use(function (c, utils) {
        const text = (s) => typeof s === 'string' || s instanceof String;
        c.Assertion.addMethod('startWith', function (x) {
          const o = this._obj;
          this.assert(text(o) && text(x) && o.indexOf(x) === 0, 'expected ' + o + ' to start with ' + x, 'expected ' + o + ' not to start with ' + x);
        });
        c.Assertion.addMethod('endWith', function (x) {
          const o = this._obj;
          this.assert(text(o) && text(x) && o.indexOf(x, o.length - x.length) !== -1, 'expected ' + o + ' to end with ' + x, 'expected ' + o + ' not to end with ' + x);
        });
        c.Assertion.addMethod('match', function (re) {
          const o = this._obj;
          this.assert(o !== undefined && re.test(o), 'expected ' + utils.inspect(o) + ' to match ' + re, 'expected ' + utils.inspect(o) + ' not to match ' + re);
        });
      });
    }
    const e = chai.expect(lhs);
    switch (operator) {
      case 'neq': e.to.not.equal(rhs); break;
      case 'gt': e.to.be.greaterThan(rhs); break;
      case 'gte': e.to.be.greaterThanOrEqual(rhs); break;
      case 'lt': e.to.be.lessThan(rhs); break;
      case 'lte': e.to.be.lessThanOrEqual(rhs); break;
      case 'in': e.to.be.oneOf(rhs); break;
      case 'notIn': e.to.not.be.oneOf(rhs); break;
      case 'contains': e.to.include(rhs); break;
      case 'notContains': e.to.not.include(rhs); break;
      case 'length': e.to.have.lengthOf(rhs); break;
      case 'matches': e.to.match(new RegExp(rhs)); break;
      case 'notMatches': e.to.not.match(new RegExp(rhs)); break;
      case 'startsWith': e.to.startWith(rhs); break;
      case 'endsWith': e.to.endWith(rhs); break;
      case 'between': e.to.be.within(rhs[0], rhs[1]); break;
      case 'isEmpty': e.to.be.empty; break;
      case 'isNotEmpty': e.to.not.be.empty; break;
      case 'isNull': e.to.be.null; break;
      case 'isUndefined': e.to.be.undefined; break;
      case 'isDefined': e.to.not.be.undefined; break;
      case 'isTruthy': e.to.be.true; break;
      case 'isFalsy': e.to.be.false; break;
      case 'isJson': e.to.be.json; break;
      case 'isNumber': e.to.be.a('number'); break;
      case 'isString': e.to.be.a('string'); break;
      case 'isBoolean': e.to.be.a('boolean'); break;
      case 'isArray': e.to.be.a('array'); break;
      default: e.to.equal(rhs);
    }
  };

  // Evaluates an expression the way Bruno's sandbox does: a thrown error becomes the value.
  const evaluate = (src) => {
    try {
      return plain((0, G.eval)(src));
    } catch (e) {
      return { name: e && e.name, message: e && e.message, stack: e && e.stack };
    }
  };
  // Bruno's reading of an assertion's operand.
  const literal = (s) => {
    if (typeof s !== 'string' || !s.length) return s;
    s = s.trim();
    const n = Number(s);
    if (!isNaN(n)) {
      if (n > Number.MAX_SAFE_INTEGER) return s;
      return Number.isInteger(n) ? parseInt(s, 10) : parseFloat(s);
    }
    if (s === 'true') return true;
    if (s === 'false') return false;
    if (s === 'null') return null;
    if (s === 'undefined') return undefined;
    if ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'"))) s = s.slice(1, -1);
    return evaluate('`' + s + '`');
  };
  const operand = (s, operator) => {
    const value = (v) => literal(h.interpolate(v.trim()));
    if (operator === 'in' || operator === 'notIn') {
      if (s.startsWith('[') && s.endsWith(']')) s = s.slice(1, -1);
      return s.split(',').map(value);
    }
    if (operator === 'between') return s.split(',').map(value);
    if (operator === 'matches' || operator === 'notMatches') {
      if (s.startsWith('/') && s.endsWith('/')) s = s.slice(1, -1);
      return h.interpolate(s);
    }
    return literal(h.interpolate(s));
  };
  return {
    check(expr, operator, text, unary) {
      const lhs = expr.trim() ? evaluate(expr.trim()) : expr;
      judge(lhs, operator, unary ? undefined : operand(text, operator));
    },
    evaluate: (src) => plain((0, G.eval)(src))
  };
});
