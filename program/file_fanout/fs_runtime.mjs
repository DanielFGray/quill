// Production filesystem service: real async Node file handles. Host methods
// return raw values or Promises (and throw/reject on failure). The Quill
// boundary Perform/Adopt turns those into Effects — native Succeed/Fail/Callback
// objects must not be returned here.
import { open, readdir } from 'node:fs/promises';
import { join } from 'node:path';

export function createFsService({ root, cacheRoot }) {
  let nextId = 1;

  async function openIn(dir, name, kind) {
    const path = join(dir, name);
    const fh = await open(path, 'r');
    return {
      path,
      id: nextId++,
      fd: fh.fd,
      kind,
      _fh: fh,
      _controller: new AbortController(),
    };
  }

  return {
    listNames(dir) {
      return readdir(dir).then((names) => names.sort());
    },

    open(name) {
      return openIn(root, name, 'source');
    },

    openCached(name) {
      return openIn(cacheRoot, name, 'cache');
    },

    async read(handle) {
      const buffer = await handle._fh.readFile({ signal: handle._controller.signal });
      return { text: buffer.toString('utf8'), bytes: buffer.length };
    },

    // Abort further read work and wait for pending operations before closing.
    async close(handle) {
      handle._controller.abort();
      await handle._fh.close();
    },
  };
}
