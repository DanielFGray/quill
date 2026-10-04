export default (io) => ({
  io: {
    getName() { return "Ada"; },
  },
  count: {
    countChars(s) { return s.length; },
  },
  render: {
    describe(name, n) { return name + " has " + String(n) + " chars"; },
  },
  out: {
    printLine(line) { io.print(line); },
  },
});
