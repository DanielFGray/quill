import { describe, expect, it } from "vitest";
import { checkProbes, type ProbeImage } from "./probes";

const image: ProbeImage = {
  width: 4,
  height: 4,
  data: [
    0, 0, 0, 255, 0, 0, 0, 255, 255, 255, 255, 255, 255, 255, 255, 255, 0, 0, 0, 255, 203, 48, 52,
    255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255,
    255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255,
    255, 255, 255,
  ],
};

describe("checkProbes", () => {
  it("passes exact and near pixels, and reports the actual color", () => {
    expect(
      checkProbes(image, [
        { name: "black", x: 0, y: 0, rgba: [0, 0, 0, 255], tolerance: 0 },
        { name: "near red", x: 1, y: 1, rgba: [200, 50, 50, 255], tolerance: 5 },
        { name: "white", x: 3, y: 3, rgba: [255, 255, 255, 255], tolerance: 0 },
      ]),
    ).toEqual([
      { name: "black", ok: true, actual: [0, 0, 0, 255] },
      { name: "near red", ok: true, actual: [203, 48, 52, 255] },
      { name: "white", ok: true, actual: [255, 255, 255, 255] },
    ]);
  });
  it("fails a wrong probe and a probe outside the image, naming both", () => {
    expect(
      checkProbes(image, [
        { name: "blue", x: 0, y: 0, rgba: [0, 0, 255, 255], tolerance: 5 },
        { name: "outside", x: 9, y: 9, rgba: [0, 0, 0, 255], tolerance: 0 },
      ]),
    ).toEqual([
      { name: "blue", ok: false, actual: [0, 0, 0, 255] },
      { name: "outside", ok: false, actual: [] },
    ]);
  });
});
