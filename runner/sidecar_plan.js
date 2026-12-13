// ---- appended to sidecar.js: the Runner's plan, sequential and parallel folders ----

// Every request runs in this one process, on one collection, one set of variables and one cookie
// jar. Side by side ("branch" holds which one is running) two things would go wrong:
//  - bru puts a snapshot of the variables back some ticks after a script ended, which would drop
//    what a sibling wrote in between, in memory and in the environment file;
//  - each request holds its own copy of the collection variables, so saving one would drop another's.
// Called by sidecar.js before run-single-request takes its own references.
function patchVariables() {
  const patch = (id, wrap) => {
    const file = cliRequire.resolve(id);
    cliRequire(file);
    cliRequire.cache[file].exports = wrap(cliRequire.cache[file].exports);
  };
  const copy = (v) => {
    try {
      return JSON.parse(JSON.stringify(v));
    } catch {
      return { ...v };
    }
  };
  const seen = new WeakMap(); // request -> the collection variables it last saw

  patch('./runner/prepare-request', (prepare) => async (item, collection) => {
    const out = await prepare(item, collection);
    if (branch.getStore()) seen.set(out, { collection, vars: copy(out.collectionVariables || {}) });
    return out;
  });

  patch('./utils/persist-variables', (m) => ({
    ...m,
    applyVariableUpdates: (result, ctx) => {
      if (result && branch.getStore()) {
        // Scripts write into the shared maps directly: what is there now is the newest.
        if (result.envVariables && ctx.envVariables) result.envVariables = copy(ctx.envVariables);
        if (result.runtimeVariables && ctx.runtimeVariables) result.runtimeVariables = copy(ctx.runtimeVariables);
        if (result.globalEnvironmentVariables && ctx.globalEnvVars) result.globalEnvironmentVariables = copy(ctx.globalEnvVars);
        const before = result.collectionVariables && seen.get(ctx.request);
        if (before) {
          // Only what this request changed goes on top of what the collection holds now.
          const now = {};
          for (const v of before.collection.root?.request?.vars?.req || []) if (v.enabled) now[v.name] = v.value;
          const mine = result.collectionVariables;
          for (const [k, v] of Object.entries(mine)) if (k !== '__name__' && JSON.stringify(v) !== JSON.stringify(before.vars[k])) now[k] = v;
          for (const k of Object.keys(before.vars)) if (!(k in mine)) delete now[k];
          before.vars = copy(now);
          result.collectionVariables = now;
        }
      }
      return m.applyVariableUpdates(result, ctx);
    }
  }));
}

// The ordered requests as steps to take one after another. A step is a request, or the members of
// a parallel folder, which start together; each member is again a list of steps. Folders that run
// in order are simply part of the list around them.
function planSteps(items, parallel) {
  const root = { dir: '', kids: [] };
  const open = [root];
  for (const item of items) {
    const parts = rel(item.pathname).split('/').slice(0, -1);
    let depth = 0;
    while (depth < parts.length && depth + 1 < open.length && open[depth + 1].name === parts[depth]) depth++;
    open.length = depth + 1;
    for (; depth < parts.length; depth++) {
      const folder = { name: parts[depth], dir: parts.slice(0, depth + 1).join('/'), kids: [] };
      open[depth].kids.push(folder);
      open.push(folder);
    }
    open[depth].kids.push({ item });
  }
  const steps = (node) => {
    if (!parallel.has(node.dir)) return node.kids.flatMap((k) => (k.item ? [k] : steps(k)));
    return node.kids.length ? [{ members: node.kids.map((k) => (k.item ? { steps: [k], single: true } : { steps: steps(k) })) }] : [];
  };
  return steps(root);
}

function limiter(free) {
  const waiting = [];
  return {
    async acquire() {
      if (free > 0) free--;
      else await new Promise((resolve) => waiting.push(resolve));
    },
    release() {
      const next = waiting.shift();
      if (next) next();
      else free++;
    }
  };
}

// The loop of `bru run` over an explicit list: iterations, delay, bail, and scripts that jump
// or stop, plus folders whose members run side by side. Returns why it halted early, '' if it didn't.
async function runPlan(id, plan, collection, items, runItem, signal) {
  const total = Math.max(1, plan.iterations || 1);
  const steps = planSteps(items, new Set(plan.parallel || []));
  const slots = limiter(Math.max(1, plan.concurrency || 8));
  let halt = '';
  let count = 0;
  const over = () => !!halt || signal.aborted;

  // Runs one request and reports it. `order` sorts it among the others however they finish.
  const request = async (item, iteration, order, beside) => {
    await slots.acquire();
    try {
      if (over()) return null;
      const slot = ++count;
      send({ id, event: 'start', result: { rel: rel(item.pathname), iteration, slot, order } });
      let result;
      if (beside) {
        const mine = { name: item.name, lines: [] };
        try {
          result = await branch.run(mine, () => runItem(item));
        } finally {
          logBuf.push(...mine.lines); // one block per request in the run's log
        }
      } else result = await runItem(item);
      send({ id, event: 'result', result: { ...result, iterationIndex: iteration, slot, order } });
      if (!halt && plan.bail && failed(result)) halt = 'failure';
      else if (!halt && result.shouldStopRunnerExecution) halt = 'script';
      return result;
    } finally {
      slots.release();
    }
  };

  // Steps one after another. `member` is a request that is itself a member of a parallel folder.
  const sequence = async (list, iteration, order, beside, member) => {
    let jumps = 0;
    let taken = 0;
    for (let at = 0; at < list.length && !over(); ) {
      if (taken && plan.delay > 0) await pause(plan.delay, signal);
      if (over()) break;
      const step = list[at];
      const here = [...order, taken++];
      if (step.members) {
        const ended = await Promise.allSettled(step.members.map((m, i) => sequence(m.steps, iteration, [...here, i], true, m.single)));
        const bad = ended.find((e) => e.status === 'rejected');
        if (bad) throw bad.reason;
        at++;
        continue;
      }
      const result = await request(step.item, iteration, here, beside);
      if (!result) break;
      const next = result.nextRequestName;
      if (next === undefined) {
        at++;
        continue;
      }
      if (member) {
        capture('warn', `bru.setNextRequest in '${step.item.name}' is ignored: it runs in parallel with its siblings`);
        break;
      }
      if (next === null) break;
      if (++jumps > 10000) throw new Error('too many jumps, possible infinite loop');
      const to = list.findIndex((s) => s.item?.name === next);
      if (to < 0) capture('warn', `Could not find request with name '${next}'${beside || list.some((s) => s.members) ? ' outside parallel folders in this sequence' : ''}`);
      at = to < 0 ? at + 1 : to;
    }
  };

  for (let i = 0; i < total && !over(); i++) {
    // What bru.runner.iterationIndex and totalIterations read.
    collection.runnerIterationDetails = { iterationIndex: i, iterationData: {}, totalIterations: total };
    if (i && plan.delay > 0) await pause(plan.delay, signal);
    if (over()) break;
    await sequence(steps, i, [i], false, false);
  }
  return halt;
}
