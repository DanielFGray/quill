import { Sync } from './effect.js';
import { Ok } from './cause.js';

// UTF-8 between bytes and strings, for quill/bytes (design.md#bytes). The host's
// TextDecoder and TextEncoder do the work in every host; Quill's foreign imports
// cannot call a constructor, so the runtime makes them.
//
// A decoder keeps the bytes of a character that a chunk cut short and finishes the
// character with the next chunk, so making one and feeding it are Effects. Bytes
// that are not UTF-8 decode as U+FFFD, and one byte-order mark that opens the text
// is dropped, as the WHATWG UTF-8 decode does.
const encoder = new TextEncoder();

// Utf8Decoder makes a decoder with nothing held.
function Utf8Decoder() {
  return Sync(() => Ok(new TextDecoder('utf-8')));
}

// Utf8Decode decodes bytes after what decoder holds. With more true, a character
// the bytes cut short is held for the next call; with more false, it decodes as
// U+FFFD and the decoder is empty again.
function Utf8Decode(decoder, bytes, more) {
  return Sync(() => Ok(decoder.decode(bytes, { stream: more })));
}

// Utf8Encode writes text as UTF-8. A lone surrogate is written as U+FFFD.
function Utf8Encode(text) {
  return encoder.encode(text);
}

export { Utf8Decoder, Utf8Decode, Utf8Encode };
