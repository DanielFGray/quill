export default (io) => ({
  file: {
    readFile(path) { return "hello"; },
  },
  out: {
    printLine(line) { io.print(line); },
  },
});
