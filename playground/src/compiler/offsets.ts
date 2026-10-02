import type { Position } from "./contract";

/**
 * The compiler counts bytes of UTF-8; CodeMirror counts UTF-16 code units. They agree on
 * ASCII and part ways at the first multi-byte character, so every span crosses this function
 * before it reaches an editor.
 */
export function byteToIndex(source: string, byteOffset: number): number {
  let bytes = 0;
  let index = 0;
  while (index < source.length && bytes < byteOffset) {
    const point = source.codePointAt(index) ?? 0;
    bytes += point < 0x80 ? 1 : point < 0x800 ? 2 : point < 0x10000 ? 3 : 4;
    index += point > 0xffff ? 2 : 1;
  }
  return index;
}

export const indexOf = (source: string, position: Position) => byteToIndex(source, position.offset);
