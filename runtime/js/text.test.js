// Utf8Decoder, Utf8Decode and Utf8Encode carry UTF-8 between bytes and strings for
// quill/bytes. The cases that matter are a character cut across two chunks, bytes
// that are not UTF-8, a character the stream ends inside, and a byte-order mark.
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { Run, FlatMap, Succeed, Utf8Decoder, Utf8Decode, Utf8Encode } from './index.js';
import { value } from './fixture.js';

// decodeAll feeds each chunk to one decoder, then flushes it, and answers the pieces.
function decodeAll(chunks) {
  return FlatMap(Utf8Decoder(), (decoder) => {
    const step = (i, pieces) =>
      i === chunks.length
        ? FlatMap(Utf8Decode(decoder, new Uint8Array(0), false), (rest) => Succeed([...pieces, rest]))
        : FlatMap(Utf8Decode(decoder, chunks[i], true), (text) => step(i + 1, [...pieces, text]));
    return step(0, []);
  });
}

test('a character cut across two chunks decodes once, whole, with the chunk that ends it', async () => {
  const bytes = Utf8Encode('a€b');
  assert.deepEqual([...bytes], [0x61, 0xe2, 0x82, 0xac, 0x62]);
  const pieces = value(assert, await Run(decodeAll([bytes.subarray(0, 2), bytes.subarray(2, 3), bytes.subarray(3)])));
  assert.deepEqual(pieces, ['a', '', '€b', '']);
});

test('bytes that are not UTF-8 decode as U+FFFD, and the text around them is kept', async () => {
  const pieces = value(assert, await Run(decodeAll([Uint8Array.of(0x61, 0xff, 0x62, 0xc0, 0x80)])));
  assert.equal(pieces.join(''), 'a�b��');
});

test('a character the stream ends inside decodes as U+FFFD at the flush', async () => {
  const pieces = value(assert, await Run(decodeAll([Uint8Array.of(0x61, 0xe2, 0x82)])));
  assert.deepEqual(pieces, ['a', '�']);
});

test('one byte-order mark that opens the text is dropped, and a second is kept', async () => {
  const mark = [0xef, 0xbb, 0xbf];
  const pieces = value(assert, await Run(decodeAll([Uint8Array.of(...mark, 0x61), Uint8Array.of(...mark)])));
  assert.equal(pieces.join(''), 'a﻿');
});

test('two decoders hold their partial characters apart', async () => {
  const euro = Utf8Encode('€');
  const both = FlatMap(Utf8Decoder(), (first) =>
    FlatMap(Utf8Decoder(), (second) =>
      FlatMap(Utf8Decode(first, euro.subarray(0, 1), true), () =>
        FlatMap(Utf8Decode(second, Utf8Encode('x'), true), (x) =>
          FlatMap(Utf8Decode(first, euro.subarray(1), true), (e) => Succeed([x, e]))))));
  assert.deepEqual(value(assert, await Run(both)), ['x', '€']);
});

test('Utf8Encode writes UTF-8, and a lone surrogate as U+FFFD', () => {
  assert.deepEqual([...Utf8Encode('é')], [0xc3, 0xa9]);
  assert.deepEqual([...Utf8Encode('\uD800')], [0xef, 0xbf, 0xbd]);
});
