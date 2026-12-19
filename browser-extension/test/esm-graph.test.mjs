import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const read = (rel) => readFileSync(join(root, rel), "utf8");

// url-rules.js / annotation-logic.js are classic content scripts AND node:test
// modules: they install on globalThis and intentionally have no ESM exports.
// Importing a named binding from such a file makes a Manifest V3 module service
// worker fail to link, so background messaging would silently die. Pin the rule
// that ESM entry points only load them for side effects.
test("globalThis-installed logic files expose no ESM exports and are side-effect imported", () => {
  for (const f of ["lib/url-rules.js", "lib/compatibility.js", "lib/annotation-logic.js"]) {
    const src = read(f);
    assert.equal(/^\s*export\s+/m.test(src), false, `${f} must stay export-free (globalThis install)`);
  }
  for (const entry of ["background.js", "popup.js"]) {
    const src = read(entry);
    for (const logicFile of ["url-rules.js"]) {
      const named = new RegExp(`import\\s*\\{[^}]*\\}\\s*from\\s*["'][^"']*${logicFile.replace(".", "\\.")}["']`);
      assert.equal(named.test(src), false, `${entry} must not use named imports from export-free ${logicFile}`);
      const sideEffect = new RegExp(`import\\s*["'][^"']*${logicFile.replace(".", "\\.")}["']`);
      assert.ok(sideEffect.test(src), `${entry} should side-effect import ${logicFile}`);
    }
  }
});

// Actually link background.js's import graph in Node: module resolution/export
// mismatches throw at link time before any chrome.* reference executes.
test("background.js ESM graph links (no missing named exports)", async () => {
  try {
    await import("../background.js");
  } catch (err) {
    // chrome is undefined in Node — that runtime ReferenceError is expected and
    // proves linking succeeded; only SyntaxError/link errors are failures.
    assert.ok(
      err instanceof ReferenceError || /chrome|self is not defined|window is not defined/i.test(String(err?.message)),
      `expected a chrome runtime error, got: ${err?.name}: ${err?.message}`,
    );
  }
});
