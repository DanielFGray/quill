export default (io) => ({
  sensors: {
    fuel() {
      return 97;
    },
    oxidiser() {
      return 94;
    },
  },
  range: {
    clear(pad) {
      return true;
    },
  },
  weather: {
    calm(pad) {
      return true;
    },
  },
  engine: {
    ignite(pad) {
      io.print("ignition on " + pad);
    },
  },
  out: {
    printLine(line) {
      io.print(line);
    },
  },
});
