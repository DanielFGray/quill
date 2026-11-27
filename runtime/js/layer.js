import { Ok } from './cause.js';
import { FlatMap, Map as MapEffect, Succeed, Sync } from './effect.js';
import { LazyCell } from './scope.js';

// A provide builds each layer value once, however many labels it supplies, so
// `provide { Clock: x, TestClock: x }` gives one clock under both labels
// (design.md#provide-a-module). The memo maps a layer to the record its build gave, and
// is keyed by the layer value itself, as Effect 4.0.2 packages/effect/src/Layer.ts
// MemoMap keys a build by the layer's reference. A provide makes one memo for each run,
// so two runs of one provide share nothing.
function LayerMemo() {
  return Sync(() => Ok(new Map()));
}

// Built is the build of layer under memo: the record an earlier build of the same
// layer gave, or a new build that memo then keeps. A provide builds its layers one
// after another, so no two builds of one layer race. A fresh layer is never kept.
function Built(memo, layer) {
  if (freshLayers.has(layer)) {
    return layer;
  }
  if (memo.has(layer)) {
    return Succeed(memo.get(layer));
  }
  return FlatMap(layer, (record) => {
    memo.set(layer, record);
    return Succeed(record);
  });
}

// Fresh is layer as a new value that no memo keeps, so each label a provide supplies
// with it gets its own instance. Effect 4.0.2 packages/effect/src/Layer.ts fresh builds
// its layer with a new MemoMap for the same reason.
function Fresh(layer) {
  const fresh = FlatMap(Succeed(null), () => layer);
  freshLayers.add(fresh);
  return fresh;
}

const freshLayers = new WeakSet();

// LayerOf is the layer whose build is effect. A Layer and an Effect are one value at
// run time; the checker keeps them apart (design.md#layer-type).
function LayerOf(effect) {
  return effect;
}

// MapLayer is layer with f applied to the members its build gives, built by layer's own
// strategy. A fresh layer stays fresh, so each key still gets its own build. A lazy
// layer gives a LazyCell, not the members, and the cell is new and unread each time the
// layer runs, so the map gives a cell over the mapped inner layer, which still builds at
// its first read. A checked build guards an assumed layer's members this way
// (design.md#checked-run).
function MapLayer(layer, f) {
  const mapped = MapEffect(layer, (built) => built instanceof LazyCell
    ? new LazyCell(MapLayer(built.layer, f), built.scope, built.services, built.host)
    : f(built));
  if (freshLayers.has(layer)) {
    freshLayers.add(mapped);
  }
  return mapped;
}

export { LayerMemo, Built, Fresh, LayerOf, MapLayer };
