// The collection conversions brugo runs in its own JavaScript engine: Bruno's converters, and
// what @usebruno/cli's import and export do around them. Go does the files.
import 'core-js/web/url';
import 'core-js/web/url-search-params';
import yaml from 'js-yaml';
import * as converters from '@usebruno/converters';
import { sanitizeName } from '@usebruno/common/utils';
import { inlineFileRefs } from './openapi-refs';

const HTTP_TYPES = ['http-request', 'graphql-request'];
const REQUEST_TYPES = [...HTTP_TYPES, 'grpc-request', 'ws-request'];

function readSource(input) {
  const text = input.replace(/^﻿/, '');
  if (text.trimStart().startsWith('<')) return { text, data: null };
  try {
    return { text, data: JSON.parse(text) };
  } catch {}
  try {
    return { text, data: yaml.load(text) };
  } catch (err) {
    throw new Error('not JSON, YAML or WSDL: ' + err.message.split('\n')[0]);
  }
}

function detect({ text, data }) {
  if (data === null) {
    if (/<(\w+:)?(definitions|description)[\s>]/.test(text)) return 'wsdl';
  } else if (data && typeof data === 'object') {
    if (data.info && (String(data.info.schema || '').includes('getpostman.com') || data.item)) return 'postman';
    if (data.values && data._postman_variable_scope) {
      throw new Error('this is a Postman environment, not a collection');
    }
    if ((data._type === 'export' && data.resources) || String(data.type || '').startsWith('collection.insomnia.rest')) {
      return 'insomnia';
    }
    if (data.openapi || data.swagger) return 'openapi';
    if (data.opencollection && data.items) return 'opencollection';
    if (Array.isArray(data.items) && data.name && data.version) return 'bruno';
  }
  throw new Error('unrecognised file: expected a Postman, Insomnia, OpenAPI, WSDL or Bruno export');
}

async function convert(kind, file, source, host) {
  const issues = [];
  const note = (list) => {
    for (const i of list || []) issues.push(typeof i === 'string' ? i : [i.path, i.message].filter(Boolean).join(': '));
  };
  let collection;
  switch (kind) {
    case 'postman': {
      const out = await converters.postmanToBruno(source.data, { logTranslationFailures: false });
      collection = out.collection || out;
      note(out.issues);
      break;
    }
    case 'insomnia':
      collection = converters.insomniaToBruno(source.data);
      if (source.data._type === 'export') dropRepeats(collection.items);
      break;
    case 'openapi': {
      const inlined = inlineFileRefs(source.data, file, host);
      note(inlined.issues);
      collection = converters.openApiToBruno(inlined.spec);
      break;
    }
    case 'wsdl':
      collection = await converters.wsdlToBruno(source.text, {
        uri: file,
        resolve: async (base, ref) => host.resolveSchema(base, ref)
      });
      break;
    case 'opencollection':
      collection = converters.openCollectionToBruno(source.data);
      break;
    default:
      collection = source.data;
  }
  if (!collection || typeof collection !== 'object') throw new Error('the converter returned nothing');
  return { collection, issues };
}

// insomniaToBruno lists a folder's requests twice for v4 exports: the second half of the
// folder's requests repeats the first.
function dropRepeats(items) {
  const key = (i) => JSON.stringify([i.name, i.request], (k, v) => (k === 'uid' ? undefined : v));
  for (const folder of items.filter((i) => i.type === 'folder')) {
    dropRepeats(folder.items || []);
    const requests = (folder.items || []).filter((i) => i.type !== 'folder');
    const half = requests.length / 2;
    if (Number.isInteger(half) && half > 0 && requests.slice(0, half).every((r, n) => key(r) === key(requests[half + n]))) {
      const extra = new Set(requests.slice(half));
      folder.items = folder.items.filter((i) => !extra.has(i));
    }
  }
}

// Files are named after items, so two requests called the same would overwrite each other (or
// the folder's own file). Give every item its own name.
function uniqueNamer(reserved) {
  const taken = new Set(reserved.map((n) => n.toLowerCase()));
  return (wanted, ext = '') => {
    const base = sanitizeName(String(wanted || '')) || 'untitled';
    let name = base;
    for (let i = 2; taken.has((name + ext).toLowerCase()); i++) name = `${base} ${i}`;
    taken.add((name + ext).toLowerCase());
    return name + ext;
  };
}

// Items as the files want them: named, numbered and with what Bruno's writer fills in.
function prepareItems(items, depth, issues) {
  const reserved = ['folder.yml', 'opencollection.yml', 'collection.yml'];
  if (depth === 0) reserved.push('environments', 'mocks', 'node_modules');
  const unique = uniqueNamer(reserved);
  const out = [];
  let folders = 0;
  let requests = 0;
  for (const item of items || []) {
    if (item.type === 'http' || item.type === 'graphql') {
      // Bruno's export format: short types, query params under "query".
      item.type += '-request';
      if (item.request?.query) {
        item.request.params = item.request.query.map((q) => ({ ...q, type: 'query' }));
        delete item.request.query;
      }
    } else if (item.type === 'grpc' || item.type === 'ws') {
      item.type += '-request';
    }
    if (item.type === 'folder') {
      item.filename = unique(item.name);
      item.root = { ...(item.root || {}), meta: { ...(item.root?.meta || {}), name: item.name || item.filename } };
      folders++;
      if (!Number.isFinite(item.seq)) item.seq = item.root.meta.seq || folders;
      item.root.meta.seq = item.seq;
      item.items = prepareItems(item.items, depth + 1, issues);
    } else if (REQUEST_TYPES.includes(item.type)) {
      item.filename = unique(String(item.name || '').replace(/\.(bru|ya?ml)$/i, ''), '.yml');
      requests++;
      if (!Number.isFinite(item.seq)) item.seq = requests;
      const request = item.request || {};
      item.tags = item.tags || [];
      item.settings = item.settings || {};
      item.examples = item.examples || [];
      item.request = {
        ...request,
        ...(HTTP_TYPES.includes(item.type) && { method: request.method || 'GET' }),
        url: request.url || '',
        headers: request.headers || [],
        params: request.params || [],
        auth: request.auth || {},
        body: request.body || {},
        script: request.script || {},
        vars: request.vars || { req: [], res: [] },
        assertions: request.assertions || [],
        tests: request.tests || '',
        docs: request.docs || ''
      };
    } else {
      issues.push(`${item.name}: skipped, "${item.type}" items are not supported`);
      continue;
    }
    out.push(item);
  }
  return out;
}

async function importCollection({ text, file, name, fallbackName }, host) {
  const source = readSource(text);
  const kind = detect(source);
  const { collection, issues } = await convert(kind, file, source, host);
  if (name) collection.name = name;
  collection.name = String(collection.name || '').trim() || fallbackName;
  collection.items = prepareItems(collection.items, 0, issues);
  const envName = uniqueNamer([]);
  for (const env of collection.environments || []) {
    env.name = envName(env.name);
    env.filename = sanitizeName(`${env.name}.yml`);
  }
  return { kind, issues, collection, folder: sanitizeName(collection.name) || 'collection' };
}

// collection is the tree as the Bruno app holds it.
function exportCollection({ collection, format }) {
  const issues = [];
  const count = (items) => items.reduce((n, i) => n + (i.items ? count(i.items) : REQUEST_TYPES.indexOf(i.type) > 1 ? 1 : 0), 0);
  let out;
  if (format === 'postman') {
    const skipped = count(collection.items);
    if (skipped) issues.push(`${skipped} gRPC/WebSocket request(s) left out: Postman collections cannot hold them`);
    if (collection.environments.length) issues.push('environments are not part of a Postman collection');
    out = converters.brunoToPostman(collection);
  } else {
    const strip = (items) => {
      for (const item of items) {
        if (HTTP_TYPES.includes(item.type)) item.type = item.type.replace('-request', '');
        if (item.items) strip(item.items);
      }
    };
    strip(collection.items);
    // Secret values stay on this machine.
    for (const env of collection.environments) {
      env.variables = (env.variables || []).map((v) => (v.secret ? { ...v, value: '' } : v));
    }
    out = collection;
  }
  return { issues, text: JSON.stringify(out, null, 2) + '\n' };
}

const ops = { import: importCollection, export: exportCollection };

// The reply is a JSON string, so that Go gets plain data.
globalThis.brugoConvert = async (op, message, host) => JSON.stringify(await ops[op](JSON.parse(message), host));
