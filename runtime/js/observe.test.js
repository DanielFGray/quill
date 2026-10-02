import { test } from 'node:test';
import assert from 'node:assert/strict';

import { Succeed, Fail, Die, FlatMap, CatchTag, Service, Run, Observe } from './index.js';
import { NotFound, Invalid } from './fixture.js';

// observed builds a program with an observer installed, so the nodes it builds are
// the observed ones, and returns what the observer heard. A site is the number of the
// node in construction order, which lets a test say which node reported.
function observed(build) {
  const heard = [];
  let sites = 0;
  const restore = Observe({
    site: () => ++sites,
    report: (event) => heard.push(event),
  });
  const program = build();
  restore();
  return { heard, exit: Run(program, new Map([['host', 1]])) };
}

const handled = () => Succeed(1);

test('a failure the second catchTag handles reports raised, passed, caught', () => {
  const { heard, exit } = observed(() => {
    const first = CatchTag(Fail(new NotFound('k')), 'Invalid', handled);
    return CatchTag(first, 'NotFound', handled);
  });
  assert.deepEqual(heard, [
    { kind: 'raised', value: new NotFound('k'), site: 1 },
    { kind: 'passed', tag: 'NotFound', handles: 'Invalid', site: 2 },
    { kind: 'caught', tag: 'NotFound', handles: 'NotFound', site: 3 },
  ]);
  assert.equal(exit.isSuccess(), true);
});

test('a failure no catchTag handles ends the run after every passed', () => {
  const { heard, exit } = observed(() => {
    const first = CatchTag(Fail(new Invalid('x')), 'NotFound', handled);
    return CatchTag(first, 'Other', handled);
  });
  assert.deepEqual(heard.map(({ kind, tag, handles }) => [kind, tag, handles]), [
    ['raised', undefined, undefined],
    ['passed', 'Invalid', 'NotFound'],
    ['passed', 'Invalid', 'Other'],
  ]);
  assert.equal(exit.isSuccess(), false);
});

test('a defect is raised and no catchTag sees it', () => {
  const { heard } = observed(() => CatchTag(Die('bug'), 'NotFound', handled));
  assert.deepEqual(heard, [{ kind: 'raised', value: 'bug', defect: true, site: 1 }]);
});

test('a service read reports a lookup labelled with its key', () => {
  const { heard } = observed(() => Service('host'));
  assert.deepEqual(heard, [{ kind: 'lookup', label: 'host', site: 1 }]);
});

test('unwinding through flatMaps reports nothing between raised and caught', () => {
  const { heard } = observed(() => {
    let chain = Fail(new NotFound('k'));
    for (let i = 0; i < 50; i++) {
      chain = FlatMap(chain, () => Succeed(0));
    }
    return CatchTag(chain, 'NotFound', handled);
  });
  assert.deepEqual(heard.map((e) => e.kind), ['raised', 'caught']);
});

test('with no site function the site is the raw stack of the construction', () => {
  const heard = [];
  const restore = Observe({ report: (event) => heard.push(event) });
  const program = Fail(new NotFound('k'));
  restore();
  Run(program);
  assert.equal(typeof heard[0].site, 'string');
  assert.match(heard[0].site, /observe\.test\.js/);
});

test('a node built with no observer reports nothing even if one is installed when it runs', () => {
  const program = CatchTag(Fail(new NotFound('k')), 'NotFound', handled);
  const heard = [];
  const restore = Observe({ report: (event) => heard.push(event) });
  Run(program);
  restore();
  assert.deepEqual(heard, []);
});

test('restore gives the next program the observer before it', () => {
  const outer = [];
  const inner = [];
  const restoreOuter = Observe({ report: (e) => outer.push(e) });
  const restoreInner = Observe({ report: (e) => inner.push(e) });
  Run(Fail(new NotFound('a')));
  restoreInner();
  Run(Fail(new NotFound('b')));
  restoreOuter();
  Run(Fail(new NotFound('c')));
  assert.equal(inner.length, 1);
  assert.equal(outer.length, 1);
});
