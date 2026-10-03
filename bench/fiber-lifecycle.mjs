import * as Q from '../runtime/js/index.js';

// A request scope holds a pool while 64 child jobs hold individual leases.
// Cancellation closes the jobs, waits for asynchronous lease disposal, then
// closes the pool. Delayed host responses must not finish disposed jobs.
const jobs = 64;
const scheduler = new Q.Scheduler();
const responses = [];
const disposal = [];
const released = [];
let completed = 0;
let poolClosed = 0;
const poolKey = Symbol('pool');
const pool = { open: true };

function job(id) {
  return Q.Scoped(Q.FlatMap(Q.Service(poolKey), (pool) => Q.FlatMap(
    Q.AcquireRelease(Q.Succeed(id), (lease, exit) => {
      if (!exit.cause()[0].isInterrupted()) throw new Error('lease was not cancelled');
      return Q.FlatMap(Q.Callback((done) => { disposal.push(() => done(Q.Succeed(null))); }), () => Q.Sync(() => {
        if (!pool.open) throw new Error('pool closed before its lease');
        released.push(lease);
        return Q.Ok(null);
      }));
    }),
    () => Q.FlatMap(Q.Callback((done) => { responses.push(() => done(Q.Succeed(id))); }), () => Q.Sync(() => {
      completed++;
      return Q.Ok(id);
    })),
  )));
}
let startJobs = Q.Succeed(null);
for (let id = 0; id < jobs; id++) {
  startJobs = Q.FlatMap(startJobs, () => Q.ForkScoped(job(id)));
}
const request = Q.Scoped(Q.Provide(Q.FlatMap(
  Q.AcquireRelease(Q.Succeed(pool), (pool) => Q.Sync(() => {
    pool.open = false;
    poolClosed++;
    return Q.Ok(null);
  })),
  () => Q.FlatMap(startJobs, () => Q.Callback(() => {})),
), poolKey, pool));
const owner = scheduler.Fork(request);
scheduler.Run();
if (responses.length !== jobs) throw new Error('jobs did not start');
owner.interruptUnsafe();
scheduler.Run();
let disposed = 0;
while (!owner.exit()[1]) {
  // Closing is sequential. Deliver the cancelled job's delayed response while
  // its own disposal is parked, then let scope close reach the next job.
  responses[jobs - disposed - 1]();
  scheduler.Run();
  const next = disposal.shift();
  if (!next) throw new Error('cancellation stopped making progress');
  next();
  disposed++;
  scheduler.Run();
}
for (const response of responses) response();
scheduler.Run();
if (completed !== 0 || disposed !== jobs || poolClosed !== 1) {
  throw new Error(`completed=${completed}, disposed=${disposed}, poolClosed=${poolClosed}`);
}
for (let i = 0; i < jobs; i++) {
  if (released[i] !== jobs - i - 1) throw new Error('leases closed out of order');
}
console.log(`64 child jobs disposed in reverse order; 0 late responses completed; pool closed once after all leases`);
