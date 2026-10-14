export function isNull(v) {
  return v === null;
}

export function asInt(v) {
  return typeof v === "number" && Number.isSafeInteger(v) ? v : null;
}

export function asArray(v) {
  return Array.isArray(v) ? v : null;
}

export function showUnknown(v) {
  return JSON.stringify(v) ?? String(v);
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
  } catch {
    return false;
  }
}
