import { $run, decodeProduct } from './catalog.mjs';
import { readFileSync } from 'node:fs';

if (process.argv[2] === 'schema') {
  const product = JSON.parse(readFileSync(process.argv[3], 'utf8'))[0];
  for (const change of JSON.parse(process.argv[4])) {
    let parent = product;
    for (const key of change.path.slice(0, -1)) parent = parent[key];
    const key = change.path.at(-1);
    if (change.remove) delete parent[key];
    else parent[key] = change.value;
  }
  const result = decodeProduct(product);
  process.stdout.write(JSON.stringify(result._tag === 'Ok' ? [] : result.cause.failures.map(f => f.path)));
  process.exit(0);
}

const lines = [];
const outcome = process.argv[2] === 'fetch-fail'
  ? { _tag: 'FetchFailed', message: 'could not read testdata/unreadable.json' }
  : { _tag: 'Fetched', data: JSON.parse(readFileSync(process.argv[3], 'utf8')) };
const exit = await $run(new Map([
  ['source', { fetchJson(url) { return outcome; } }],
  ['out', { printLine(line) { lines.push(line); } }],
]));
const [cause, failed] = exit.cause();
if (failed) throw new Error('catalog defect: ' + JSON.stringify(cause));
process.stdout.write(lines.join('\n'));
