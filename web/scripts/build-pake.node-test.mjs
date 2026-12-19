import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

test("PAKE reuses only matching inputs and intact outputs, unless forced", (t) => {
  const root = mkdtempSync(join(tmpdir(), "pake-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  for (const dir of ["web/scripts", "server/cmd/password-wasm", "dep", "lib/wasm"]) {
    mkdirSync(join(root, dir), { recursive: true });
  }
  for (const script of ["build-pake.mjs", "go-license.mjs"]) {
    copyFileSync(new URL(script, import.meta.url), join(root, "web/scripts", script));
  }
  const inputs = ["server/cmd/password-wasm/main.go", "dep/lib.go", "dep/LICENSE", "server/go.mod", "server/go.sum",
    "lib/wasm/wasm_exec.js", "LICENSE"];
  for (const file of inputs) writeFileSync(join(root, file), file);
  // Stub the Go executable in the child so this exercises the CLI even on hosts without a Go toolchain.
  writeFileSync(join(root, "go.mjs"), `
    import assert from "node:assert/strict";
    import childProcess from "node:child_process";
    import { appendFileSync, writeFileSync } from "node:fs";
    import { syncBuiltinESMExports } from "node:module";
    import { resolve } from "node:path";
    childProcess.execFileSync = (command, args, { env }) => {
      assert.equal(command, "go");
      assert.equal(env.GOOS + "/" + env.GOARCH, "js/wasm");
      if (args[0] === "env") return JSON.stringify({ GOROOT: process.cwd(), GOVERSION: env.TEST_GO });
      if (args[0] === "list") {
        assert.ok(args.includes("-deps"));
        return [
          { Dir: resolve("dep"), ImportPath: "dep", GoFiles: ["lib.go"], Module: { Path: "dep", Dir: resolve("dep"), Version: "v1" } },
          { Dir: resolve("server/cmd/password-wasm"), ImportPath: "main", GoFiles: ["main.go"], Module: { Main: true } },
        ].map((pkg) => JSON.stringify(pkg, null, 2)).join("\\n");
      }
      assert.equal(args[0], "build");
      appendFileSync("builds", "x");
      writeFileSync(args[args.indexOf("-o") + 1], "wasm");
    };
    syncBuiltinESMExports();
  `);
  const output = join(root, "web/public/pake");
  const stamp = join(output, ".pake-build-stamp.json");
  let version = "go1";
  let builds = 0;
  function run(rebuild, ...args) {
    execFileSync(process.execPath, ["--import", "./go.mjs", "web/scripts/build-pake.mjs", ...args],
      { cwd: root, env: { ...process.env, TEST_GO: version } });
    if (rebuild) builds++;
    assert.equal(readFileSync(join(root, "builds"), "utf8").length, builds);
    assert.ok(JSON.parse(readFileSync(stamp)).input);
  }
  run(true);
  run(false);
  for (const file of inputs) {
    writeFileSync(join(root, file), "changed");
    run(true);
  }
  version = "go2";
  run(true);
  for (const file of ["client.wasm", "wasm_exec.js", "THIRD_PARTY_NOTICES.txt"]) {
    rmSync(join(output, file));
    run(true);
    writeFileSync(join(output, file), "corrupt");
    run(true);
  }
  writeFileSync(stamp, "{");
  run(true);
  run(true, "--force");
  run(false);
});
