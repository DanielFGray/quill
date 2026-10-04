export default (io) => ({
  out: {
    printLine(line) {
      io.print(line);
    },
  },
});
