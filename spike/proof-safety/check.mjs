import assert from "node:assert/strict";
import { readdirSync } from "node:fs";
import { join, basename } from "node:path";
import { pathToFileURL } from "node:url";

const directory = process.argv[2];
let failures = 0;
for (const name of ["map", "overflow", "permission"]) {
  try {
    const output = join(directory, name);
    const entry = readdirSync(output, { recursive: true })
      .find(path => basename(path) === `${name}.js`);
    const { $run: run } = await import(pathToFileURL(join(output, entry)).href);
    if (name === "permission") {
      let allowed = true;
      let reads = 0;
      const exit = await run(new Map([
        ["policy", { owns: () => allowed }],
        ["file", {
          revoke: () => { allowed = false; },
          read: () => { reads++; return "secret"; },
        }],
      ]));
      assert.equal(allowed, false, "probe must revoke permission");
      assert.equal(reads, 0, `read ran after revocation; exit=${String(exit)}`);
    } else {
      const exit = await run();
      const [value, success] = exit.value();
      assert.equal(success, true, "probe must return an observable result");
      assert.equal(value, true, name === "map"
        ? "lookup must find the stored key"
        : "the runtime result must agree with the accepted lemma");
    }
    console.log(`PASS ${name}`);
  } catch (error) {
    failures++;
    console.error(`FAIL ${name}: ${error.message}`);
  }
}
process.exitCode = failures === 0 ? 0 : 1;
