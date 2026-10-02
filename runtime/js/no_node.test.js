import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';

// The runtime also runs in a browser Worker, which has no node built-ins. A single
// node: import or CommonJS loader in a runtime module would break that silently
// under node, so this test reads the sources and refuses both.
const here = new URL('./', import.meta.url);
const modules = readdirSync(here).filter((f) => f.endsWith('.js') && !f.endsWith('.test.js') && f !== 'fixture.js');

test('runtime modules import nothing from node: and use no CommonJS', () => {
  assert.ok(modules.length > 0);
  for (const file of modules) {
    const source = readFileSync(new URL(file, here), 'utf8');
    assert.doesNotMatch(source, /['"]node:/, `${file} imports a node: module`);
    assert.doesNotMatch(source, /\brequire\s*\(|module\.exports|createRequire/, `${file} uses CommonJS`);
  }
});
