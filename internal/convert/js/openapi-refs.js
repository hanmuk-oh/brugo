// Inlines the local files an OpenAPI spec points at with $ref, as openApiToBruno only follows
// pointers within the document. Follows the rules of @usebruno/cli's openapi-file-refs: nothing
// remote, and nothing outside the spec's folder.
import path from 'path-browserify';
import yaml from 'js-yaml';

const SCHEME = /^[a-z][a-z\d+\-.]+:/i;

const pointer = (doc, hash) =>
  hash
    .replace(/^\//, '')
    .split('/')
    .filter(Boolean)
    .reduce((node, key) => node?.[decodeURIComponent(key.replace(/~1/g, '/').replace(/~0/g, '~'))], doc);

export function inlineFileRefs(spec, specPath, host) {
  const main = specPath.replace(/\\/g, '/');
  const specDir = path.dirname(main);
  const issues = [];
  const docs = new Map([[main, spec]]);

  const load = (file) => {
    if (!docs.has(file)) {
      let doc = null;
      const read = host.readRef(file); // { text } or { outside: true } or {}
      if (read.text !== undefined) {
        try {
          doc = yaml.load(read.text);
        } catch {}
      }
      if (doc === null || typeof doc !== 'object') {
        const name = './' + path.relative(specDir, file);
        issues.push(
          read.outside
            ? `${name} is outside the spec's folder and was not read, so what uses it was left out`
            : `Could not read ${name}, so what uses it was left out`
        );
        doc = {};
      }
      docs.set(file, doc);
    }
    return docs.get(file);
  };

  const walk = (node, file, open) => {
    if (Array.isArray(node)) return node.map((n) => walk(n, file, open));
    if (!node || typeof node !== 'object') return node;
    const ref = node.$ref;
    if (typeof ref === 'string') {
      const [target, hash = ''] = ref.split('#');
      let next = file;
      if (target) {
        if (SCHEME.test(target)) return node;
        let decoded = target;
        try {
          decoded = decodeURIComponent(target);
        } catch {}
        next = path.resolve(path.dirname(file), decoded);
      }
      // A pointer within the spec itself is the converter's to follow.
      if (next === main) return { ...node, $ref: '#' + hash };
      const key = next + '#' + hash;
      if (open.has(key)) return {}; // a cycle
      const found = pointer(load(next), hash);
      if (found === undefined) {
        issues.push(`Could not resolve ${ref}, so this part of the spec was left out`);
        return {};
      }
      return walk(found, next, new Set(open).add(key));
    }
    const out = {};
    for (const [k, v] of Object.entries(node)) out[k] = walk(v, file, open);
    return out;
  };

  return { spec: walk(spec, main, new Set()), issues };
}
