export default (io) => ({
  policy: {
    isPublic(path) {
      return path === "in.txt";
    },
    owns(user, path) {
      return user === "ana" && path === "notes.txt";
    },
  },
  file: {
    readFile(user, path) {
      if (path === "in.txt") return "hello";
      return "note";
    },
  },
  count: {
    countChars(s) {
      return s.length;
    },
  },
  out: {
    printLine(line) {
      io.print(line);
    },
  },
});
