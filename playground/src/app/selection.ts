/**
 * Makes the latest selection the only one that writes. A selection's load can finish
 * after a later selection has started, so each selection takes a number when it
 * starts and writes only if no later selection has started since.
 *
 * `write` receives the loaded value. The caller puts every write for a selection in
 * `write`, so one check covers all of them.
 */
export function createSelections<T>(write: (loaded: T) => void) {
  let latest = 0;
  return (start: () => Promise<T>): void => {
    const id = ++latest;
    void start().then((loaded) => {
      if (id === latest) write(loaded);
    });
  };
}
