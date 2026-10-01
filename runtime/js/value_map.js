'use strict';

const { dataTokens, equalTokens, hashTokens } = require('./data.js');

class ValueMap {
  constructor() { this.buckets = new Map(); }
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
  entries.push({ key: tokens, value });
  table.buckets.set(hash, entries);
  return null;
}

function find(table, key) {
  const tokens = dataTokens(key);
  const entries = table.buckets.get(hashTokens(tokens)) || [];
  return entries.find(entry => equalTokens(entry.key, tokens));
}

module.exports = { MapNew, MapHas, MapGet, MapSet };
