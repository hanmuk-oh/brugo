
// ---- runtime variables: listing and deleting them (runtimevars.go) ----

// Longer values are cut, so one huge response kept in a variable can't bloat every listing.
const MAX_VAR_CHARS = 1 << 20;

// While a run is in flight these answer at once. Otherwise they take their turn, so that they
// see an open or a reset sent before them. `chain` is read here, at the time of the call.
const varsTurn = () => (state.abort ? null : chain);

function listVars() {
  const entries = Object.entries(state.runtimeVariables).map(([name, v]) => {
    let value;
    try {
      value = typeof v === 'string' ? v : JSON.stringify(v);
    } catch {}
    value = String(value ?? v);
    const out = { name, value: value.slice(0, MAX_VAR_CHARS), kind: v === null ? 'null' : typeof v };
    if (value.length > MAX_VAR_CHARS) out.cut = true;
    return out;
  });
  return { entries };
}

// Registered once every part of this script has run: extraOps don't queue behind a run.
process.nextTick(() =>
  Object.assign(extraOps, {
    async varList() {
      await varsTurn();
      return listVars();
    },
    async varDelete({ name }) {
      await varsTurn();
      delete state.runtimeVariables[name];
      return listVars();
    },
    async varClear() {
      await varsTurn();
      // In place: a run in flight holds this very object.
      for (const name of Object.keys(state.runtimeVariables)) delete state.runtimeVariables[name];
      return listVars();
    }
  })
);
