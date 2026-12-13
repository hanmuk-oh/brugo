// Prints the licences of every package that went into the bundle.
const fs = require('fs');
const path = require('path');

const dirs = new Set();
for (const input of Object.keys(require('./meta.json').inputs)) {
  if (input.startsWith("(")) continue; // left empty by the bundler
  const m = input.match(/^.*node_modules\/(?:@[^/]+\/)?[^/]+/);
  if (m) dirs.add(m[0]);
}
console.log('Packages built into bundle.js.gz, with their licences.\n');
const seen = new Set();
for (const dir of [...dirs].sort()) {
  const pkg = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
  if (seen.has(`${pkg.name}@${pkg.version}`)) continue;
  seen.add(`${pkg.name}@${pkg.version}`);
  console.log('='.repeat(78));
  console.log(`${pkg.name} ${pkg.version} (${pkg.license || 'see below'})`);
  const file = fs.readdirSync(dir).find((f) => /^(licen[sc]e|copying)/i.test(f));
  if (file) console.log('\n' + fs.readFileSync(path.join(dir, file), 'utf8').trim());
  console.log();
}
