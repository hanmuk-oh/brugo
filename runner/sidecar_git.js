
// ---- parsing file versions for the Git diff (gitparse.go) ----

function gitParse({ files }) {
  const parsers = {
    request: 'parseRequest',
    folder: 'parseFolder',
    collection: 'parseCollection',
    environment: 'parseEnvironment'
  };
  const docs = (files || []).map(({ kind, format, text }) => {
    try {
      // The parsers report failures on the console too; those are not the user's scripts.
      const { error, log, warn } = console;
      console.error = console.log = console.warn = () => {};
      try {
        return { doc: filestore[parsers[kind]](String(text).replace(/\r\n/g, '\n'), { format }) };
      } finally {
        Object.assign(console, { error, log, warn });
      }
    } catch (err) {
      return { error: String(err?.message || err).slice(0, 300) };
    }
  });
  return { docs };
}

// Registered once every part of this script has run: extraOps don't queue behind a run.
process.nextTick(() => Object.assign(extraOps, { gitParse }));
