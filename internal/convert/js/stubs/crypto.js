// Only used to make item ids, which are not written to the files.
const fill = (a) => {
  for (let i = 0; i < a.length; i++) a[i] = (Math.random() * 256) | 0;
  return a;
};
exports.randomFillSync = fill;
exports.randomBytes = (n) => fill(new Uint8Array(n));
exports.getRandomValues = fill;
exports.webcrypto = { getRandomValues: fill, subtle: {} };
