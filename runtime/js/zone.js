import { Sync } from './effect.js';
import { Ok } from './cause.js';

// The host's time-zone database, read through Intl (design.md#time). A zone's offset
// at an instant is a fact of that database, so it is the one part of the time library
// Quill does not compute. A formatter is slow to build, so one is kept per zone.
const formatters = new Map();

function formatterFor(id) {
  let format = formatters.get(id);
  if (format === undefined) {
    format = new Intl.DateTimeFormat('en-US', {
      timeZone: id,
      calendar: 'gregory',
      numberingSystem: 'latn',
      hourCycle: 'h23',
      era: 'short',
      year: 'numeric',
      month: 'numeric',
      day: 'numeric',
      hour: 'numeric',
      minute: 'numeric',
      second: 'numeric',
    });
    formatters.set(id, format);
  }
  return format;
}

// ZoneKnown says whether the host has a zone with this identifier.
function ZoneKnown(id) {
  try {
    formatterFor(id);
    return true;
  } catch (error) {
    if (error instanceof RangeError) return false;
    throw error;
  }
}

// ZoneOffset is the zone's offset from UTC at the instant ms, in milliseconds,
// positive east of UTC. The host reports the zone's wall clock to the second, so the
// offset is the wall clock read as if it were UTC, less the instant cut to the
// second. An instant before the common era has a year the host numbers from 1
// downwards, which is turned back into a proleptic year.
function ZoneOffset(id, ms) {
  const parts = {};
  for (const { type, value } of formatterFor(id).formatToParts(ms)) parts[type] = value;
  const year = parts.era === 'B' || parts.era === 'BC' ? 1 - Number(parts.year) : Number(parts.year);
  const wall = new Date(0);
  wall.setUTCFullYear(year, Number(parts.month) - 1, Number(parts.day));
  wall.setUTCHours(Number(parts.hour), Number(parts.minute), Number(parts.second), 0);
  return wall.getTime() - Math.floor(ms / 1000) * 1000 + 0;
}

// LocalZone is the identifier of the zone the host runs in.
function LocalZone() {
  return Sync(() => Ok(new Intl.DateTimeFormat().resolvedOptions().timeZone));
}

export { ZoneKnown, ZoneOffset, LocalZone };
