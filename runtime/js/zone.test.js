// The host's time-zone database answers ZoneOffset and ZoneKnown, and the host's own
// zone comes from LocalZone. The expected offsets are the ones a current tzdata holds
// for the zones named; the cases that matter are a daylight-saving change to the
// millisecond, a zone offset by half an hour, an instant before the epoch and one
// before the common era.
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { Run, ZoneKnown, ZoneOffset, LocalZone } from './index.js';
import { value } from './fixture.js';

const HOUR = 3600000;

test('ZoneOffset follows a daylight-saving change to the millisecond', () => {
  // Berlin moves forward at 2026-03-29T01:00:00Z and back at 2026-10-25T01:00:00Z.
  const forward = Date.UTC(2026, 2, 29, 1);
  assert.equal(ZoneOffset('Europe/Berlin', forward - 1), HOUR);
  assert.equal(ZoneOffset('Europe/Berlin', forward), 2 * HOUR);
  const back = Date.UTC(2026, 9, 25, 1);
  assert.equal(ZoneOffset('Europe/Berlin', back - 1), 2 * HOUR);
  assert.equal(ZoneOffset('Europe/Berlin', back), HOUR);
});

test('ZoneOffset reports a half-hour zone, a zone west of UTC and UTC itself', () => {
  const instant = Date.UTC(2026, 0, 1);
  assert.equal(ZoneOffset('Asia/Kolkata', instant), 5.5 * HOUR);
  assert.equal(ZoneOffset('America/Los_Angeles', instant), -8 * HOUR);
  assert.equal(ZoneOffset('UTC', instant), 0);
});

test('ZoneOffset reads an instant before the epoch by its second, not its millisecond', () => {
  assert.equal(ZoneOffset('UTC', -1), 0);
  assert.equal(ZoneOffset('Asia/Kolkata', -1), 5.5 * HOUR);
  assert.equal(Object.is(ZoneOffset('UTC', 0), 0), true, 'an int is never -0');
});

test('ZoneOffset reads an instant before the common era', () => {
  // Berlin before 1893 keeps local mean time, +0:53:28.
  const before = new Date(0);
  before.setUTCFullYear(-100, 0, 1);
  assert.equal(ZoneOffset('Europe/Berlin', before.getTime()), (53 * 60 + 28) * 1000);
});

test('ZoneKnown accepts an identifier in the host database and refuses one that is not', () => {
  assert.equal(ZoneKnown('Europe/Berlin'), true);
  assert.equal(ZoneKnown('UTC'), true);
  assert.equal(ZoneKnown('Mars/Olympus_Mons'), false);
  assert.equal(ZoneKnown(''), false);
});

test('LocalZone is an Effect that reads the identifier of the host zone when it runs', async () => {
  const id = value(assert, await Run(LocalZone()));
  assert.equal(id, new Intl.DateTimeFormat().resolvedOptions().timeZone);
  assert.equal(ZoneKnown(id), true);
});
