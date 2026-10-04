export default (io) => ({
  file: {
    readFile(path) {
      if (path === "in.txt") return "hello";
      return "note";
    },
  },
  count: {
    countChars(s) { return s.length; },
  },
  out: {
    printLine(line) { io.print(line); },
  },
});
