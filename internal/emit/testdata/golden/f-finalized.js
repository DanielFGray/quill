import { gen } from "../../../../runtime/js/emitter.js";
import { FlatMap, Service, Sync, Ok, Succeed, Fail, Catch } from "../../../../runtime/js/index.js";

export const readFile = (path) => FlatMap(Service("file"), ($cap) => Sync(() => Ok($cap.readFile(path))));
export const printLine = (text) => FlatMap(Service("out"), ($cap) => Sync(() => Ok($cap.printLine(text))));

export const parse = (text) => {
  if (text === "") return Fail({ _tag: "ParseError", message: "empty input", line: 1 });
  if (text === "missing") return Fail({ _tag: "NoSuchFile", path: "in.txt" });
  return Succeed({ _tag: "Line", number: 1, text });
};

export const main = /* @__PURE__ */ gen(function* () {
  const raw = yield* readFile("in.txt");
  const handled = Catch(parse(raw), (error) => {
    switch (error._tag) {
      case "ParseError":
        return Succeed({ _tag: "Line", number: 0, text: error.message });
      case "NoSuchFile":
        return Succeed({ _tag: "Line", number: 0, text: error.path });
    }
  });
  const line = yield* handled;
  yield* printLine(line.text);
});
