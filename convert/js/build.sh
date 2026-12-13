#!/bin/sh
# Rebuilds ../bundle.js.gz. Needs Node, only here: brugo itself runs the result.
set -e
cd "$(dirname "$0")"
npm install --ignore-scripts --no-audit --no-fund
npx esbuild entry.js --bundle --format=iife --platform=browser --target=es2017 --minify \
  --legal-comments=eof --inject:shim.js --define:global=globalThis \
  --alias:path=path-browserify --alias:node:path=path-browserify \
  --alias:stream=stream-browserify --alias:timers=timers-browserify \
  --alias:fs=./stubs/empty.js --alias:os=./stubs/os.js --alias:node:os=./stubs/os.js \
  --alias:crypto=./stubs/crypto.js \
  --alias:worker_threads=./stubs/worker.js --alias:node:worker_threads=./stubs/worker.js \
  --metafile=meta.json --outfile=bundle.js
cat prelude.js bundle.js | gzip -9n > ../bundle.js.gz
node licenses.js > ../LICENSES-bundled.txt
rm bundle.js meta.json
ls -l ../bundle.js.gz
