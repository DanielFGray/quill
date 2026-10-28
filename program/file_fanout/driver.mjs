// Owner-test driver for program/file_fanout. Wraps the production filesystem
// service to hold read delivery deterministically and observe real open / close /
// cancel. Does not replace production I/O or inject module-global config.
import { createFsService } from './fs_runtime.mjs';
import { $run } from './fanout.js';

function usage() {
  console.error('usage: node driver.mjs <scenario> <root> <cacheRoot> <limit>');
  console.error('scenarios: summary | fail | concurrency | race | fail-fast');
  process.exit(2);
}

const scenario = process.argv[2];
const root = process.argv[3];
const cacheRoot = process.argv[4];
const limit = Number(process.argv[5] ?? '2');
if (!scenario || !root || !cacheRoot || !Number.isSafeInteger(limit) || limit <= 0) usage();

const lines = [];
const observation = {
  opened: [],
  closed: [],
  readStarted: [],
  readCompleted: [],
  readCancelled: [],
  peakSource: 0,
  limit,
};

let sourceOpen = 0;

function basename(path) {
  return path.split(/[/\\]/).at(-1);
}

function snapshot() {
  return {
    scenario,
    lines,
    observation,
    pending: gate ? [...gate.pending.keys()] : [],
  };
}

class Gate {
  constructor() {
    this.pending = new Map();
    this.waiters = [];
  }

  register(operation) {
    this.pending.set(operation.id, operation);
    this.wake();
  }

  unregister(operation) {
    this.pending.delete(operation.id);
    this.wake();
  }

  wake() {
    const ready = [];
    this.waiters = this.waiters.filter((waiter) => {
      if (waiter.predicate(this)) {
        ready.push(waiter);
        return false;
      }
      return true;
    });
    for (const waiter of ready) waiter.resolve();
  }

  when(predicate) {
    if (predicate(this)) return Promise.resolve();
    return new Promise((resolve) => {
      this.waiters.push({ predicate, resolve });
    });
  }

  ofKind(kind) {
    return [...this.pending.values()].filter((operation) => operation.kind === kind);
  }
}

const gated = scenario === 'concurrency' || scenario === 'race' || scenario === 'fail-fast';
const gate = gated ? new Gate() : null;
const inner = createFsService({ root, cacheRoot });
const retireReads = new Map();

function trackOpen(handle) {
  observation.opened.push({ path: handle.path, id: handle.id, kind: handle.kind, fd: handle.fd });
  if (handle.kind === 'source') {
    sourceOpen += 1;
    if (sourceOpen > observation.peakSource) observation.peakSource = sourceOpen;
  }
  gate?.wake();
  return handle;
}

function trackClose(handle, usableAfterClose) {
  observation.closed.push({
    path: handle.path,
    id: handle.id,
    kind: handle.kind,
    fd: handle.fd,
    usableAfterClose,
  });
  if (handle.kind === 'source') sourceOpen -= 1;
  gate?.wake();
}

// Hold read delivery until the scenario resumes it. close() on the handle
// retires the registration (Quill waiter cancel + resource cleanup contract).
function wrapFs(base) {
  return {
    listNames(dir) {
      return base.listNames(dir);
    },
    async open(name) {
      return trackOpen(await base.open(name));
    },
    async openCached(name) {
      return trackOpen(await base.openCached(name));
    },
    read(handle) {
      if (!gate) {
        return base.read(handle).then((content) => {
          observation.readCompleted.push({
            path: handle.path, id: handle.id, kind: handle.kind, bytes: content.bytes,
          });
          return content;
        });
      }
      return new Promise((resolve, reject) => {
        let settled = false;
        const settle = (fn, value) => {
          if (settled) return;
          settled = true;
          retireReads.delete(handle.id);
          fn(value);
        };
        const operation = {
          id: handle.id,
          handle,
          kind: handle.kind,
          deliver() {
            gate.unregister(operation);
            base.read(handle).then(
              (content) => {
                observation.readCompleted.push({
                  path: handle.path, id: handle.id, kind: handle.kind, bytes: content.bytes,
                });
                settle(resolve, content);
              },
              (thrown) => settle(reject, thrown),
            );
          },
          fail(thrown) {
            gate.unregister(operation);
            settle(reject, thrown);
          },
        };
        retireReads.set(handle.id, () => {
          if (settled) return;
          gate.unregister(operation);
          observation.readCancelled.push({
            path: handle.path, id: handle.id, kind: handle.kind,
          });
          gate.wake();
          // Leave the Promise pending: Adopt drops the late answer after interrupt.
          // Rejection is reserved for explicit fail(); close only retires registration.
          settled = true;
          retireReads.delete(handle.id);
        });
        observation.readStarted.push({ path: handle.path, id: handle.id, kind: handle.kind });
        gate.register(operation);
      });
    },
    async close(handle) {
      retireReads.get(handle.id)?.();
      await base.close(handle);
      let usableAfterClose = false;
      try {
        await handle._fh.stat();
        usableAfterClose = true;
      } catch (error) {
        if (error.code !== 'EBADF') throw error;
      }
      trackClose(handle, usableAfterClose);
    },
  };
}

const fs = wrapFs(inner);

const services = new Map([
  ['args', {
    root() { return root; },
    cacheRoot() { return cacheRoot; },
    limit() { return limit; },
  }],
  ['fs', fs],
  ['out', { printLine(line) { lines.push(line); } }],
]);

function fail(message) {
  throw new Error(`${message}: ${JSON.stringify(snapshot())}`);
}

async function finishByEvents(run, allow) {
  for (;;) {
    const step = await Promise.race([
      run.then((exit) => ({ tag: 'done', exit })),
      gate.when((g) => [...g.pending.values()].some(allow)).then(() => ({ tag: 'parked' })),
    ]);
    if (step.tag === 'done') return step.exit;
    const next = [...gate.pending.values()].find(allow);
    if (!next) fail('finishByEvents: predicate passed but no allowed operation');
    next.deliver();
  }
}

async function drive(run) {
  if (scenario === 'summary' || scenario === 'fail') {
    return run;
  }

  if (scenario === 'concurrency') {
    await gate.when((g) => g.ofKind('source').length === limit);
    if (observation.peakSource !== limit) {
      fail(`concurrency peak ${observation.peakSource}, want ${limit}`);
    }
    gate.ofKind('source')[0].deliver();
    await gate.when((g) => (
      g.ofKind('source').length === limit
      || observation.opened.filter((row) => row.kind === 'source').length > limit
    ));
    if (observation.peakSource > limit) {
      fail(`concurrency exceeded: peak ${observation.peakSource}`);
    }
    return finishByEvents(run, () => true);
  }

  if (scenario === 'race') {
    const initialReads = (await inner.listNames(root)).length;
    const isInitialRead = (operation) => operation.kind === 'source' && operation.id <= initialReads;
    for (;;) {
      // Finish the initial scan, then park both race participants before
      // delivering the cache. Filesystem completion order is not predictable.
      await gate.when((g) => [...g.pending.values()].some(isInitialRead)
        || (g.ofKind('cache').length > 0 && g.ofKind('source').some((operation) => !isInitialRead(operation))));
      const initial = [...gate.pending.values()].find(isInitialRead);
      if (initial) {
        initial.deliver();
        continue;
      }
      gate.ofKind('cache')[0].deliver();
      break;
    }
    await gate.when(() => observation.readCancelled.length > 0);
    return finishByEvents(run, (operation) => (
      !observation.readCancelled.some((row) => row.id === operation.id)
    ));
  }

  if (scenario === 'fail-fast') {
    const names = await inner.listNames(root);
    await gate.when((g) => g.ofKind('source').length === limit);
    const error = new Error('deliberate read failure');
    error.name = 'ReadBreak';
    gate.ofKind('source')[0].fail(error);
    await gate.when(() => {
      const startedIds = new Set(
        observation.opened.filter((row) => row.kind === 'source').map((row) => row.id),
      );
      const closedIds = new Set(
        observation.closed.filter((row) => row.kind === 'source').map((row) => row.id),
      );
      return startedIds.size > 0 && [...startedIds].every((id) => closedIds.has(id));
    });
    const exit = await run;
    const sourceOpened = observation.opened.filter((row) => row.kind === 'source');
    if (sourceOpened.length !== limit) {
      fail(`fail-fast opened ${sourceOpened.length} source handles, want ${limit}`);
    }
    if (observation.readCancelled.length === 0) {
      fail('fail-fast expected a cancelled pending read via close');
    }
    const startedNames = new Set(sourceOpened.map((row) => basename(row.path)));
    if (!names.some((name) => !startedNames.has(name))) {
      fail('fail-fast expected unstarted names');
    }
    return exit;
  }

  return run;
}

const run = $run(services);
let exit;
try {
  exit = await drive(run);
} catch (thrown) {
  console.error(String(thrown && thrown.stack ? thrown.stack : thrown));
  console.error(JSON.stringify(snapshot()));
  process.exit(1);
}

const [cause, failed] = exit.cause();
if (failed) {
  console.error('file_fanout defect: ' + JSON.stringify(cause));
  console.error(JSON.stringify(snapshot()));
  process.exit(1);
}

for (const row of observation.closed) {
  if (row.usableAfterClose) {
    console.error('descriptor still usable after close: ' + JSON.stringify(row));
    process.exit(1);
  }
}

process.stdout.write(JSON.stringify({
  report: lines.join('\n'),
  observation,
}));
