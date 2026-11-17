import { dataTokens, equalTokens, hashTokens } from './data.js';

// A table keeps its entries in buckets by key hash. Each entry carries the order
// its key was first inserted in, so values, keys and entries list them in that order however the
// hashes fall, and an overwrite keeps the place of the key it replaces.
class ValueMap {
  constructor() { this.buckets = new Map(); this.inserted = 0; }
}

function MapNew() { return new ValueMap(); }

function MapHas(table, key) { return find(table, key) !== undefined; }

function MapGet(table, key, fallback) {
  const entry = find(table, key);
  return entry === undefined ? fallback : entry.value;
}

function MapSet(table, key, value) {
  const tokens = dataTokens(key);
  const hash = hashTokens(tokens);
  const entries = table.buckets.get(hash) || [];
  for (const entry of entries) {
    if (equalTokens(entry.key, tokens)) { entry.value = value; return null; }
  }
  entries.push({ key: tokens, original: key, value, order: table.inserted++ });
  table.buckets.set(hash, entries);
  return null;
}

// MapRemove drops the key and reports whether it was there. An emptied bucket is
// deleted, so a table that churns keys does not keep their hashes.
function MapRemove(table, key) {
  const tokens = dataTokens(key);
  const hash = hashTokens(tokens);
  const entries = table.buckets.get(hash);
  if (entries === undefined) return false;
  const index = entries.findIndex(entry => equalTokens(entry.key, tokens));
  if (index < 0) return false;
  entries.splice(index, 1);
  if (entries.length === 0) table.buckets.delete(hash);
  return true;
}

// MapValues, MapKeys and MapEntries list the table in the order its keys were first
// inserted. Each returns a new array, so a later MapSet does not change it.
function MapValues(table) { return ordered(table).map(entry => entry.value); }

function MapKeys(table) { return ordered(table).map(entry => entry.original); }

// An entry is a tuple, which is a two-element JavaScript array.
function MapEntries(table) { return ordered(table).map(entry => [entry.original, entry.value]); }

function ordered(table) {
  const entries = [];
  for (const bucket of table.buckets.values()) for (const entry of bucket) entries.push(entry);
  return entries.sort((a, b) => a.order - b.order);
}

function find(table, key) {
  const tokens = dataTokens(key);
  const entries = table.buckets.get(hashTokens(tokens)) || [];
  return entries.find(entry => equalTokens(entry.key, tokens));
}

export { MapNew, MapHas, MapGet, MapSet, MapRemove, MapValues, MapKeys, MapEntries };
