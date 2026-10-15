import { ModuleStarted as $ModuleStarted } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const pi = 3.141592653589793;

export const area = (shape) => {
  switch (shape._tag) {
    case "Circle": return pi * shape.radius * shape.radius;
    case "Square": return shape.side * shape.side;
    case "Rect": return shape.width * shape.height;
  }
};

export const total = /* @__PURE__ */ area({ _tag: "Rect", width: 2.0, height: 3.0 });
