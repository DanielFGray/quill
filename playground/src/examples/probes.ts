// Pixel probes: named points of the frame's screenshot an example asserts.
// The runner never touches the program's canvas (the program owns its WebGL
// context and its preserveDrawingBuffer), so the TEST reads pixels from the
// screen: it screenshots the frame element, decodes the PNG, and checks each
// probe here. Tolerance is the largest accepted per-channel difference, so
// antialiasing and color rounding do not fail a probe that a person would
// call right.
import type { Probe } from "./define";

export interface ProbeResult {
  readonly name: string;
  readonly ok: boolean;
  readonly actual: ReadonlyArray<number>;
}

export interface ProbeImage {
  readonly width: number;
  readonly height: number;
  /** Row-major RGBA bytes, as a PNG decoder hands them out. */
  readonly data: ReadonlyArray<number>;
}

export const checkProbes = (
  image: ProbeImage,
  expected: ReadonlyArray<Probe>,
): ReadonlyArray<ProbeResult> =>
  expected.map((probe) => {
    const at = (probe.y * image.width + probe.x) * 4;
    if (
      probe.x < 0 ||
      probe.y < 0 ||
      probe.x >= image.width ||
      probe.y >= image.height ||
      at + 3 >= image.data.length
    ) {
      return { name: probe.name, ok: false, actual: [] };
    }
    const actual = [
      image.data[at] ?? 0,
      image.data[at + 1] ?? 0,
      image.data[at + 2] ?? 0,
      image.data[at + 3] ?? 0,
    ];
    const worst = Math.max(
      ...actual.map((channel, index) => Math.abs(channel - (probe.rgba[index] ?? 0))),
    );
    return { name: probe.name, ok: worst <= probe.tolerance, actual };
  });
