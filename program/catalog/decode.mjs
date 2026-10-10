export function hasField(obj, key) {
  return obj !== null && typeof obj === "object" && !(obj instanceof Array) && key in Object(obj);
}

export function getField(obj, key) {
  return obj[key];
}

export function isNull(v) {
  return v === null;
}

// Each asX answers with the value or with null, and the declared
// Option<Result> turns null into None at the boundary.
export function asString(v) {
  return typeof v === "string" ? v : null;
}

export function asInt(v) {
  return typeof v === "number" && Number.isInteger(v) ? v : null;
}

export function asFloat(v) {
  return typeof v === "number" ? v : null;
}

export function asArray(v) {
  return v instanceof Array ? v : null;
}

export function strLen(s) {
  return s.length;
}

export function showInt(n) {
  return String(n);
}

export function showFloat(x) {
  return String(x);
}

export function toFloat(n) {
  return Number(n);
}

export function isDateString(s) {
  return Number.isNaN(Date.parse(s)) === false;
}

export function isUrl(s) {
  try {
    return new URL(s).protocol === "https:";
  } catch (e) {
    return false;
  }
}
