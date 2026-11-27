import assert from 'node:assert/strict';
import { concurrency, renderReasons, withRestore } from './concurrency.js';
// runner.js runs each corpus program through the JavaScript runtime and
// checks the result against the case's literal expected report.
//
// The corpus arrives on stdin. The Go test gate passes cases.json to this runner;
// to run it by hand:
//
//	node runtime/conformance/runner.js < runtime/conformance/cases.json
//
// The vocabulary of program nodes is written down at the top of cases.json.
//
// The runtime is reached through rt rather than destructured, because the runtime
// exports a combinator called Map and the host's row of primitives is a Map. Both
// names exist and only one of them is the language's.

// Map here is the language's, and the runtime's combinator of the same name is
// rt.Map, so a reader is never left wondering which one a line means.
import * as rt from '../js/index.js';
import { array, gen } from '../js/emitter.js';
import { dataMapResult } from './data_map.js';

// The corpus's value shapes. A value is null, a whole number, text, or one of
// these classes.
class Clock {
  constructor(hour) {
    this.hour = hour;
  }
}

class Log {
  constructor(level) {
    this.level = level;
  }
}

// NotFound and Invalid are the two cases of the corpus's error union. Each is a flat
// object whose string `_tag` is what CatchTag narrows on.
const notFound = (key) => ({ _tag: 'NotFound', key });
const invalid = (why) => ({ _tag: 'Invalid', why });

// ZERO_EFFECT is the zero Effect of a function that returned one: a description
// with no program in it. Go writes it as a zero struct whose program field is a nil
// interface, and the machine reads a nil interface as no case of its type switch.
// The same description has to reach the same answer, which is why fiber.js tests
// for a missing program before it reads a tag off one.
const ZERO_EFFECT = { program: null };

// buildValue turns a value from the corpus into the value it stands for, and
// renderValue is the other way. Between them they are the whole boundary the
// corpus crosses.
function buildValue(raw) {
  if (raw === null) {
    return null;
  }
  if (typeof raw === 'number' || typeof raw === 'string' || typeof raw === 'boolean') {
    return raw;
  }
  if (typeof raw !== 'object') {
    throw new Error(`a corpus value of ${typeof raw} is not one the corpus has`);
  }
  if (Array.isArray(raw)) return raw.map(buildValue);
  switch (raw.tag) {
    case 'Clock':
      return new Clock(raw.hour);
    case 'Log':
      return new Log(raw.level);
    case 'NotFound':
      return notFound(raw.key);
    case 'Invalid':
      return invalid(raw.why);
    case 'JsError':
      return hostError(raw.name, raw.message);
  }
  if (raw.tag === undefined) {
    return Object.fromEntries(Object.entries(raw).map(([key, value]) => [key, buildValue(value)]));
  }
  throw new Error(`the corpus has no value of the shape ${JSON.stringify(raw.tag)}`);
}

// hostError is the thrown value a JS host raises. The runtime turns it into a
// JsError, and a JsError keeps this value as its original, so a case can name the
// throw it made and check that the value came back out unchanged. The stack is a
// string the host produced, so a case never states it: a case states the name, the
// message and that a stack was carried.
function hostError(name, message) {
  const error = new Error(message);
  error.name = name;
  return error;
}

// jsErrorFields is what a case asserts about a JsError. The stack is real and is not
// stable across runs, so it is reported as the fact of carrying one rather than as
// its text.
function jsErrorOf(value) {
  if (value === null || typeof value !== 'object' || value._tag !== 'JsError') {
    throw new Error(`a JsError was expected and ${JSON.stringify(value)} is not one`);
  }
  return { tag: 'JsError', name: value.name, message: value.message, hasStack: typeof value.stack === 'string' && value.stack.length > 0 };
}

function buildError(raw) {
  const value = buildValue(raw);
  if (value === null || typeof value._tag !== 'string') {
    throw new Error(`a failure has to be a case of the error union, and ${JSON.stringify(raw)} is not one: it carries no tag`);
  }
  return value;
}

function renderValue(value) {
  if (value === null || typeof value === 'number' || typeof value === 'string' || typeof value === 'boolean') {
    return value;
  }
  if (Array.isArray(value)) return value.map(renderValue);
  if (value instanceof Error) {
    return { tag: 'JsError', name: value.name, message: value.message, hasStack: typeof value.stack === 'string' && value.stack.length > 0 };
  }
  if (value instanceof Clock) {
    return { tag: 'Clock', hour: value.hour };
  }
  if (value instanceof Log) {
    return { tag: 'Log', level: value.level };
  }
  if (value._tag === 'NotFound') {
    return { tag: 'NotFound', key: value.key };
  }
  if (value._tag === 'Invalid') {
    return { tag: 'Invalid', why: value.why };
  }
  // A JsError is the runtime's own value, not one the corpus spells, so it is
  // projected: name, message, and that a stack came with it.
  if (value._tag === 'JsError') return jsErrorOf(value);
  if (typeof value === 'object') return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, renderValue(item)]));
  throw new Error(`a corpus value the harness cannot render back: ${value}`);
}

// fieldOf reads a named field off one of the corpus's value shapes.
function fieldOf(value, name) {
  if (value === null || typeof value !== 'object' || !(name in value)) {
    throw new Error(`no corpus value has a field ${JSON.stringify(name)}`);
  }
  return value[name];
}

// build is one node of the corpus's vocabulary, as the program it stands for. A
// value node becomes a computation of that value, because a continuation that
// returns a value is a continuation that returns the computation of it.
//
// A corpus the harness cannot build is a bug in the corpus. A JavaScript
// continuation can throw, so the machine catches the error and reports a defect.
function build(ctx, node, arg) {
  const restore = ctx.restore;
  const concurrent = concurrency(ctx, node, arg, build, kindOf, buildError);
  if (concurrent !== null) return concurrent;
  switch (node.tag) {
    case 'generator': {
      const steps = node.steps.map((step) => build(ctx, step, arg));
      const result = build(ctx, node.result, arg);
      return gen(function* () {
        for (const step of steps) yield* step;
        return result;
      });
    }
    case 'effect': return namedEffect(ctx, node.name);
    case 'defer': return deferredEffect(ctx, node, arg);
    case 'dataMap': return rt.Succeed(dataMapResult(node.name, node.depth));
    case 'ref': {
      const cell = rt.RefNew(node.value);
      switch (node.name) {
        case 'get':
          return rt.Succeed(rt.RefGet(cell));
        case 'set':
          rt.RefSet(cell, node.by);
          return rt.Succeed(rt.RefGet(cell));
        case 'eq-same':
          return rt.Succeed(rt.RefEq(cell, cell));
        case 'eq-distinct':
          return rt.Succeed(rt.RefEq(cell, rt.RefNew(node.value)));
        default:
          throw new Error(`the ref node names unknown operation ${JSON.stringify(node.name)}`);
      }
    }
    // yieldNow, settle and sleep are the clock's runtime members: yieldNow orders two
    // ready fibers, settle waits for a moment with nothing runnable, and sleep waits
    // ms milliseconds.
    case 'yieldNow': return rt.YieldNow();
    case 'settle': return rt.Settle();
    case 'sleep': return rt.Sleep(node.ms);
    case 'succeed':
      return rt.Succeed(buildValue(node.value));
    case 'fail':
      return rt.Fail(buildError(node.error));
    case 'die':
      return rt.Die(node.defect);
    case 'interrupt':
      return rt.Interrupt();
    case 'zeroEffect':
      return ZERO_EFFECT;
    case 'step':
      return buildStep(node);
    case 'callback':
      return rt.Callback((done) => {
        ctx.parked.push(done);
        if (node.name) { ctx.namedParked ??= new Map(); ctx.namedParked.set(node.name, done); }
      });
    // lateCallback is a host operation the harness itself answers on a later turn of
    // the event loop, which is the shape a foreign call has. Nothing in the script
    // wakes it: the wake comes from outside the program, so a case using this node
    // can only go through Run, where the scheduler is driven by the host.
    case 'lateCallback':
      return rt.Callback((done) => {
        setImmediate(() => done(
          'error' in node ? rt.Fail(buildError(node.error)) : rt.Succeed(buildValue(node.value)),
        ));
      });
    // adopt is a host answer the boundary waits for: a value already in hand, or a
    // promise that answers later. as names the channel a rejection takes, which is
    // the declared E the boundary wrapper reads.
    case 'adopt':
      return rt.Adopt(hostAnswer(node), node.as !== 'defect');
    // captureSync is a host call that throws before it answers. as names the channel
    // the throw takes.
    case 'captureSync':
      return rt.CaptureSync(() => { throw hostError(node.error.name, node.error.message); }, node.as !== 'defect');
    // perform is a WHOLE host call, which is what the emitter writes for every
    // foreign member whose declared result is an Effect: the call itself, then the
    // capture of what it throws and the adoption of what it answers. throw names a
    // call that throws before it answers, promise names the answer it gives, and as
    // names the channel the failure takes on BOTH sides, because they report one
    // failure.
    case 'perform': {
      const typed = node.as !== 'defect';
      return rt.Perform(() => {
        if (node.throw !== undefined) throw hostError(node.throw.name, node.throw.message);
        return hostAnswer(node);
      }, typed);
    }
    // runWith and runExitWith run an Effect from outside the scheduler: the node makes
    // a runner, calls the run form from here, and adopts the answer. The run is a
    // fiber of the same scheduler, in that Scope, with that row, so a service the
    // caller provided is the service the run reads. A rejection is adopted as a typed
    // JsError, which is what a rejected promise is to a program.
    case 'runWith':
      return rt.FlatMap(rt.MakeRunner(), (runner) =>
        rt.Adopt(rt.RunWith(runner, build(ctx, node.of, arg))));
    case 'runExitWith':
      return rt.FlatMap(rt.MakeRunner(), (runner) =>
        rt.Adopt(rt.RunExitWith(runner, build(ctx, node.of, arg))));
    // makeRunner hands the runner to the harness and leaves it there, so a script step
    // can call it from outside the scheduler the way JS would: after the main fiber has
    // parked or finished.
    case 'makeRunner':
      return rt.Map(rt.MakeRunner(), (runner) => {
        ctx.runner = runner;
        return runner;
      });
    case 'note':
      return recorded(ctx, node.name, node.then === undefined ? rt.Succeed(null) : build(ctx, node.then, null));
    case 'map':
      return rt.Map(build(ctx, node.of, arg), (held) => readValue(ctx, node.with, held));
    case 'flatMap':
      return rt.FlatMap(build(ctx, node.of, arg), (value) => withRestore(ctx, restore, () => continuation(ctx, node.then, value)));
    case 'catch':
      return rt.Catch(build(ctx, node.of, arg), (caught) => withRestore(ctx, restore, () => continuation(ctx, node.then, caught)));
    case 'catchTag':
      return rt.CatchTag(build(ctx, node.of, arg), node.tags, (caught) => withRestore(ctx, restore, () => continuation(ctx, node.then, caught)));
    case 'bracket':
      return rt.AcquireUseRelease(
        build(ctx, node.acquire, arg),
        (held) => build(ctx, node.use, held),
        (held, _exit) => build(ctx, node.release, held),
      );
    case 'provide':
      return rt.Provide(build(ctx, node.of, arg), node.key, buildValue(node.value));
    // provideLayers is a provide of several layers, each a program whose value is the
    // service: the run builds each layer value once through one memo, as an emitted
    // provide of two or more keys does. fresh of is a layer no memo keeps. A named
    // effect is one value, so two layers that name it share a build.
    case 'provideLayers':
      return rt.Scoped(rt.FlatMap(rt.LayerMemo(), (memo) => provideLayers(ctx, node, memo, 0)));
    case 'fresh':
      return rt.Fresh(build(ctx, node.of, arg));
    // lazy is the lazy form of a layer, which a provideLayers key supplies as it would
    // any layer value.
    case 'lazy':
      return rt.Lazy(build(ctx, node.of, arg));
    // mapLayer is the layer of with each build's members read through with.
    case 'mapLayer':
      return rt.MapLayer(build(ctx, node.of, arg), (held) => readValue(ctx, node.with, held));
    // provideLazy provides key from a lazy build of layer: the build runs at the first
    // read of key, in the provide's Scope, under the provide's row.
    case 'provideLazy':
      return rt.Scoped(rt.FlatMap(rt.Lazy(build(ctx, node.layer, arg)),
        (cell) => rt.Provide(build(ctx, node.of, arg), node.key, cell)));
    // cached makes a cached form of of and builds use with it in hand; each cachedRun
    // inside use runs that one cached effect.
    case 'cached':
      return rt.FlatMap(rt.Cached(build(ctx, node.of, arg)), (cached) => withRestore(ctx, restore, () => {
        ctx.cached = cached;
        return build(ctx, node.use, null);
      }));
    case 'cachedRun':
      return ctx.cached;
    case 'service':
      return rt.Service(node.key);
    case 'onInterrupt':
      return rt.OnInterrupt(build(ctx, node.of, arg), () => build(ctx, node.finalizer, null));
    case 'nestedBrackets':
      return nest(ctx, node.depth, leafOf(node.ending));
    case 'deepChain':
      return deepChain(node.links);
    case 'literal':
    case 'array':
    case 'arrayFlatMap':
    case 'arraySort':
    case 'arrayZip':
    case 'same':
    case 'arg':
    case 'field':
    case 'add':
    case 'mul':
    case 'prefix':
    case 'clock':
      return rt.Succeed(readValue(ctx, node, arg));
  }
  throw new Error(`the corpus has no program tagged ${JSON.stringify(node.tag)}`);
}

function provideLayers(ctx, node, memo, index) {
  if (index === node.layers.length) return build(ctx, node.of, null);
  const layer = node.layers[index];
  return rt.FlatMap(rt.Built(memo, build(ctx, layer.of, null)), (value) =>
    rt.Provide(provideLayers(ctx, node, memo, index + 1), layer.key, value));
}

function namedEffect(ctx, name) {
  const effect = ctx.effects.get(name);
  if (!effect) throw new Error(`unknown named effect ${JSON.stringify(name)}`);
  return effect;
}

function deferredEffect(ctx, node, arg) {
  const restore = ctx.restore;
  return rt.FlatMap(rt.Succeed(null), () => withRestore(ctx, restore, () => {
    if (node.note !== undefined) ctx.log.note(node.note);
    return build(ctx, node.of, arg);
  }));
}

// hostAnswer is the answer a host gives the boundary: a value already in hand, or a
// promise that settles later. A rejection is a host error the boundary turns into a
// JsError, so the case states the name and message of what the host raised.
function hostAnswer(node) {
  if (node.promise === 'resolve') return Promise.resolve(buildValue(node.value));
  if (node.promise === 'reject') return Promise.reject(hostError(node.error.name, node.error.message));
  return buildValue(node.value);
}

// buildStep is a host step: a plain function that reports an outcome when the fiber
// reaches it. The three outcomes are the three things a host operation can report,
// and the third is a bug in the host, which the machine turns into a defect.
function buildStep(node) {
  if (node.throw !== undefined) {
    return rt.Sync(() => {
      throw new Error(node.throw);
    });
  }
  if (node.error !== undefined) {
    const error = buildError(node.error);
    return rt.Sync(() => rt.Err(error));
  }
  const value = buildValue(node.value);
  return rt.Sync(() => rt.Ok(value));
}

// continuation is what a flatMap, a catch or a catchTag does next: note a name, and
// return a program. It carries no tag of its own, because it is not a program: it
// is what a program does once one has finished.
function continuation(ctx, node, arg) {
  if (node.tag !== undefined) {
    throw new Error(`a continuation is a note and a return, and ${JSON.stringify(node.tag)} is neither`);
  }
  if (node.return === undefined) {
    throw new Error('a continuation has no return, and a continuation that returns nothing is a bug');
  }
  return recorded(ctx, node.note, build(ctx, node.return, arg));
}

// recorded is a step that writes a name to the log and then carries on. A note is a
// step and not a side effect, so a name in the log means the fiber reached it,
// which is what both the count of a release and the order of events rest on.
function recorded(ctx, name, effect) {
  if (name === undefined) {
    return effect;
  }
  const note = rt.Sync(() => {
    ctx.log.note(name);
    return rt.Ok(null);
  });
  return rt.FlatMap(note, () => effect);
}

// readValue is one value node of the corpus, read against the value its
// continuation received. It is not called value because a continuation's own
// parameter is one, and a harness that shadows its own reader is a harness that
// reads nothing.
function readValue(ctx, node, arg) {
  switch (node.tag) {
    case 'literal':
      return buildValue(node.value);
    case 'array':
      return node.items.map((item) => readValue(ctx, item, arg));
    case 'arrayFlatMap':
      return array.flatMap(readValue(ctx, node.of, arg), (value, index) =>
        readValue(ctx, node.with, { value, index }));
    case 'arraySort':
      return array.sort(readValue(ctx, node.of, arg), (a, b) => fieldOf(a, node.by) - fieldOf(b, node.by));
    case 'arrayZip':
      return array.zip(readValue(ctx, node.left, arg), readValue(ctx, node.right, arg));
    case 'same':
      return readValue(ctx, node.left, arg) === readValue(ctx, node.right, arg);
    case 'arg':
      return arg;
    case 'field':
      return fieldOf(readValue(ctx, node.of, arg), node.name);
    case 'add':
      return readValue(ctx, node.of, arg) + node.by;
    case 'mul':
      return readValue(ctx, node.of, arg) * node.by;
    case 'prefix':
      return node.text + readValue(ctx, node.of, arg);
    case 'clock':
      return new Clock(readValue(ctx, node.of, arg));
  }
  throw new Error(`${JSON.stringify(node.tag)} is not a value, so it cannot be read as one`);
}

// deepChain builds a chain of links, every one of them a step that adds one, so the
// machine really does run all of them rather than collapsing them at build time.
function deepChain(links) {
  let chain = rt.Succeed(0);
  for (let i = 0; i < links; i++) {
    chain = rt.FlatMap(chain, (n) => rt.Sync(() => rt.Ok(n + 1)));
  }
  return chain;
}

// nest builds the nesting by recursion at construction time, which is the shape a
// program of nested scopes has. Every release is a note, so the count of releases
// is the count of the scopes that ran on the way out, whatever the depth.
function nest(ctx, depth, leaf) {
  if (depth === 0) {
    return leaf;
  }
  return rt.AcquireUseRelease(
    rt.Succeed('resource'),
    () => nest(ctx, depth - 1, leaf),
    (_resource, _exit) => recorded(ctx, 'release', rt.Succeed(null)),
  );
}

// leafOf is the innermost use of a nest of brackets, ending in the named way.
function leafOf(how) {
  switch (how) {
    case 'success':
      return rt.Succeed('leaf');
    case 'typed-failure':
      return rt.Fail(invalid('the leaf failed'));
    case 'defect':
      return rt.Die('a bug in the leaf');
    case 'interruption':
      return rt.Interrupt();
  }
  throw new Error(`${JSON.stringify(how)} is not a way for a computation to end, so it cannot be the end of a nest of them`);
}

// eventLog records the order things happened in. A case asserts the order and the
// counts from it, so nothing in the corpus depends on time passing.
class eventLog {
  constructor() {
    this.entries = [];
    // heard is what the observer reported, in the shape a result carries it.
    this.heard = [];
  }

  note(name) {
    this.entries.push(name);
  }

  // observe is the runtime's observer for a case. The site is left null: the
  // runtimes do not share a notion of a place in a program, so the sites are not
  // what the corpus compares, and runtime/js/observe.test.js is where they are
  // checked.
  observe() {
    this.heard = [];
    return rt.Observe({
      site: () => null,
      report: (event) => this.heard.push(reportedEvent(event)),
    });
  }

  count(name) {
    let total = 0;
    for (const entry of this.entries) {
      if (entry === name) {
        total++;
      }
    }
    return total;
  }

  // order is what happened, in the order it happened, and it is empty rather than
  // absent when nothing did, because a case that says nothing ran is asserting that.
  order() {
    return this.entries.slice();
  }
}

// reportedEvent is an event in the shape the runner reports.
function reportedEvent(event) {
  switch (event.kind) {
    case 'raised':
      return event.defect
        ? { kind: 'raised', value: renderValue(event.value), defect: true }
        : { kind: 'raised', value: renderValue(event.value) };
    case 'caught':
      return { kind: 'caught', tag: event.tag };
    case 'passed':
      return { kind: 'passed', tag: event.tag, handles: event.handles };
    case 'lookup':
      return { kind: 'lookup', label: event.label };
  }
  throw new Error(`the runtime reported an event of kind ${JSON.stringify(event.kind)}, which is not one of the four`);
}

// counts is the count of each named event, and an event nobody named is not
// reported, so a case says what it is about.
function counts(log, names) {
  const out = {};
  for (const name of names) {
    out[name] = log.count(name);
  }
  return out;
}

// perform is one step of the script. A wake goes to the operation the program
// parked on most recently, and parking is not undone by a wake, so a case can wake
// the same operation twice and see whether the machine drops the second. A runWith,
// runExitWith or forkWith calls the runner the program left behind, the way JS would:
// from outside the scheduler, on its own turn.
async function perform(ctx, step, fiber) {
  if (step.cancel === true) {
    fiber.interruptUnsafe();
    return;
  }
  for (const form of ['runWith', 'runExitWith', 'forkWith']) {
    if (step[form] === undefined) continue;
    if (!ctx.runner) throw new Error(`a script calls ${form}, and the program built no runner`);
    const call = rt[form[0].toUpperCase() + form.slice(1)](ctx.runner, build(ctx, step[form], null));
    // forkWith answers nothing, so only a run form that answers a promise is reported.
    if (form !== 'forkWith') (ctx.hostCalls ??= []).push(settledOutcome(call));
    return;
  }
  if (step.drain === true) {
    // The host answers and the machine comes back on its own: one turn of the event
    // loop, then whatever the answered wake made runnable.
    await new Promise((resolve) => setImmediate(resolve));
    return;
  }
  const deferred = step.wake.name ? ctx.deferreds?.get(step.wake.name) : undefined;
  if (deferred !== undefined) {
    const completion = 'value' in step.wake
      ? deferred.done(rt.Succeeded(buildValue(step.wake.value)))
      : deferred.fail(buildError(step.wake.error));
    fiber.scheduler.Fork(completion);
    return;
  }
  if (ctx.parked.length === 0) {
    throw new Error('a script step wakes an operation that was never parked');
  }
  const done = step.wake.name ? ctx.namedParked?.get(step.wake.name) : ctx.parked[ctx.parked.length - 1];
  if (!done) throw new Error('unknown parked operation ' + step.wake.name);
  if ('value' in step.wake) {
    done(rt.Succeed(buildValue(step.wake.value)));
    return;
  }
  done(rt.Fail(buildError(step.wake.error)));
}

// render is what one case ended in. Counts and order are projected through the
// case, so the report contains only fields that the case asserts.
function render(spec, log, exit, snapshots) {
  const out = { name: spec.name, kind: kindOf(exit) };
  switch (out.kind) {
    case 'multi-cause': out.reasons = renderReasons(exit.cause()[0], renderValue); break;
    case 'success':
      out.value = renderValue(exit.value()[0]);
      break;
    case 'typed-failure':
      out.value = renderValue(exit.cause()[0].typed()[0]);
      break;
    case 'defect':
      out.payload = rt.DefectText(exit.cause()[0].defect()[0]);
      break;
    case 'interruption':
      out.by = exit.cause()[0].interruptedBy()[0];
      break;
  }
  const want = spec.expected;
  if (want.releases) {
    out.releases = counts(log, Object.keys(want.releases));
  }
  if (want.releasesAfterEachRun) {
    out.releasesAfterEachRun = {};
    for (const name of Object.keys(want.releasesAfterEachRun)) {
      out.releasesAfterEachRun[name] = snapshots.map((snapshot) => snapshot[name]);
    }
  }
  if (want.order) {
    out.order = orderGroups(log.order(), want.order, spec.name);
  }
  if (spec.observed) {
    out.events = log.heard;
  }
  return out;
}

// A group constrains phase membership without fixing the order of siblings.
// Every event must belong to a phase, so extra events cannot disappear.
function orderGroups(events, pattern, name) {
  let offset = 0;
  const groups = pattern.map((part) => {
    const size = Array.isArray(part) ? part.length : 1;
    const phase = events.slice(offset, offset + size);
    offset += size;
    return Array.isArray(part) ? phase.sort() : phase[0];
  });
  assert.equal(offset, events.length, `case ${JSON.stringify(name)}: order pattern must cover ${JSON.stringify(events)}`);
  return groups;
}

function expectedReport(spec) {
  const expected = spec.expected;
  const want = { name: spec.name, kind: expected.kind };
  if (expected.kind === 'success' || expected.kind === 'typed-failure') {
    want.value = expected.value;
  } else if (expected.kind === 'defect') {
    want.payload = expected.message || expected.value;
  } else if (expected.kind === 'interruption') {
    want.by = expected.by;
  } else if (expected.kind === 'multi-cause') {
    want.reasons = expected.reasons;
  }
  for (const key of ['releases', 'releasesAfterEachRun', 'order', 'hostCalls']) {
    if (expected[key] === undefined) continue;
    want[key] = key === 'order'
      ? expected.order.map((part) => Array.isArray(part) ? [...part].sort() : part)
      : expected[key];
  }
  if (spec.observed) {
    want.events = expected.events;
  }
  return want;
}

function checkCorpus(cases, results) {
  assert.equal(results.length, cases.length, 'the runner must report one result for every corpus case');
  const channels = new Set();
  const bracketPaths = new Set();
  for (let i = 0; i < cases.length; i++) {
    const spec = cases[i];
    const actual = results[i];
    assert.equal(spec.why.trim().length > 0, true, `case ${JSON.stringify(spec.name)} must say what it settles`);
    assert.deepStrictEqual(actual, expectedReport(spec), `case ${JSON.stringify(spec.name)}: ${spec.why}`);
    if (spec.expected.kind !== 'success') channels.add(spec.expected.kind);
    const program = spec.program;
    if (program.tag !== 'bracket' || !program.use || program.then !== undefined) continue;
    const ending = { succeed: 'succeed', fail: 'fail', die: 'die', interrupt: 'interrupt' }[program.use.tag];
    if (!ending) continue;
    bracketPaths.add(ending);
    const releases = Object.entries(spec.expected.releases || {});
    assert.equal(releases.length, 1, `case ${JSON.stringify(spec.name)}: ${ending} bracket must assert one release`);
    for (const [name, count] of releases) {
      assert.equal(count, 1, `case ${JSON.stringify(spec.name)}: release ${JSON.stringify(name)} must be expected exactly once`);
      assert.equal(actual.releases?.[name], 1, `case ${JSON.stringify(spec.name)}: release ${JSON.stringify(name)} must run exactly once`);
    }
  }
  for (const channel of ['typed-failure', 'defect', 'interruption']) {
    assert.ok(channels.has(channel), `the corpus must contain a ${channel} case`);
  }
  for (const ending of ['succeed', 'fail', 'die', 'interrupt']) {
    assert.ok(bracketPaths.has(ending), `the corpus must contain a bracket ending in ${ending}`);
  }
}

// kindOf is the channel a computation ended in. Multiple reasons remain a
// multi-cause; a single reason names its own channel.
function kindOf(exit) {
  if (exit.isSuccess()) {
    return 'success';
  }
  const [cause] = exit.cause();
  if (cause.reasons().length > 1) return 'multi-cause';
  if (cause.isFailure()) {
    return 'typed-failure';
  }
  if (cause.isDefect()) {
    return 'defect';
  }
  return 'interruption';
}

// runCase is one case: build the program, do what the script does, and report what
// the computation ended in. A case with no script goes through Run, which is the
// entry a program reaches and which reports a computation that will never finish
// as a defect rather than waiting for it. A case with a script is forked, because
// waking an operation or cancelling a fiber is something a caller does to a fiber
// that is already running.
async function runCase(spec) {
  const ctx = { log: new eventLog(), parked: [] };
  // Held for the whole case and not only the build, because a continuation builds
  // the nodes of its own program when it runs.
  const restore = spec.observed ? ctx.log.observe() : () => {};
  try {
    return await runObserved(spec, ctx);
  } finally {
    restore();
  }
}

async function runObserved(spec, ctx) {
  ctx.effects = new Map();
  for (const [name, definition] of Object.entries(spec.effects || {})) {
    ctx.effects.set(name, build(ctx, definition, null));
  }
  const program = build(ctx, spec.program, null);
  const host = new Map((spec.services || []).map((entry) => [entry.key, buildValue(entry.value)]));
  const defaults = new Map((spec.defaults || []).map((entry) => [
    entry.key, { build: build(ctx, entry.program, null), pick: entry.pick ?? null },
  ]));
  const script = spec.script || [];
  if (script.length === 0) {
    return render(spec, ctx.log, await rt.Run(program, host, defaults), []);
  }

  const scheduler = new rt.Scheduler(host, defaults);
  const fiber = scheduler.ForkMain(program);
  const watched = Object.keys(spec.expected.releasesAfterEachRun || {});
  const snapshots = [];
  scheduler.Run();
  snapshots.push(counts(ctx.log, watched));
  for (const step of script) {
    await perform(ctx, step, fiber);
    scheduler.Run();
    snapshots.push(counts(ctx.log, watched));
  }
  const [exit, finished] = fiber.exit();
  if (!finished) {
    throw new Error('the fiber is still parked after the last step of the script, so there is nothing to report');
  }
  // A run the host started is a fiber of this scheduler that finished on its own
  // turn, so its outcome is not the main fiber's exit and is reported alongside it.
  const report = render(spec, ctx.log, exit, snapshots);
  if (ctx.hostCalls !== undefined) report.hostCalls = await Promise.all(ctx.hostCalls);
  return report;
}

// settledOutcome is how a promise a run form answered ended: the value it resolved
// with, or the error it rejected with and, for a RunFailure, the reasons it kept.
function settledOutcome(promise) {
  return promise.then(
    (value) => ({ resolved: renderValue(value) }),
    (error) => ({ rejected: error.name, ...(error.reasons ? { reasons: renderValue(error.reasons) } : {}) }),
  );
}

async function readStdin() {
  let corpus = '';
  process.stdin.setEncoding('utf8');
  for await (const chunk of process.stdin) {
    corpus += chunk;
  }
  return corpus;
}

main().catch((thrown) => {
  process.stderr.write(`${thrown && thrown.stack ? thrown.stack : thrown}\n`);
  process.exit(1);
});

async function main() {
  const corpus = JSON.parse(await readStdin());
  const results = [];
  for (const spec of corpus.cases) results.push(await runCase(spec));
  checkCorpus(corpus.cases, results);
  process.stdout.write(`${JSON.stringify({ results }, null, 2)}\n`);
}
