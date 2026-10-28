// Production Node host for program/file_fanout. Real async file-handle I/O.
// Scenario control lives in driver.mjs for the owner test.
import { createFsService } from './fs_runtime.mjs';
import { $run } from './fanout.js';

function usage() {
  console.error('usage: node host.mjs <root> <cacheRoot> <limit>');
  process.exit(2);
}

const root = process.argv[2];
const cacheRoot = process.argv[3];
const limit = Number(process.argv[4] ?? '2');
if (!root || !cacheRoot || !Number.isSafeInteger(limit) || limit <= 0) usage();

const lines = [];
const services = new Map([
  ['args', {
    root() { return root; },
    cacheRoot() { return cacheRoot; },
    limit() { return limit; },
  }],
  ['fs', createFsService({ root, cacheRoot })],
  ['out', { printLine(line) { lines.push(line); } }],
]);

const exit = await $run(services);
const [cause, failed] = exit.cause();
if (failed) {
  console.error('file_fanout defect: ' + JSON.stringify(cause));
  process.exit(1);
}
process.stdout.write(lines.join('\n'));
