import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

test("both builds finish the main bundle before starting the viewers", () => {
  const { scripts } = JSON.parse(readFileSync(new URL("../package.json", import.meta.url)));
  for (const [name, mode] of [["build", ""], ["build:development", " --mode development-update"]]) {
    assert.deepEqual(scripts[name].split(" && ").slice(-2), [
      "node scripts/heap.mjs vite build" + mode, "node scripts/build-subapps.mjs",
    ]);
  }
});

test("both heap launchers run together, forward output and preserve either failure", (t) => {
  const root = mkdtempSync(join(tmpdir(), "viewers-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(join(root, "scripts"));
  copyFileSync(new URL("./build-subapps.mjs", import.meta.url), join(root, "scripts/build-subapps.mjs"));
  // Each launcher can finish only once its peer has started.
  writeFileSync(join(root, "scripts/heap.mjs"), `
    import { existsSync, watch, writeFileSync } from "node:fs";
    const config = process.argv.at(-1);
    const other = config.includes("public") ? "vite.review.config.ts" : "vite.public.config.ts";
    const watcher = watch(".", check);
    function check() { if (existsSync(other)) watcher.close(); }
    writeFileSync(config, "");
    check();
    console.log(process.argv.slice(2).join(" "));
    console.error("stderr " + config);
    process.exitCode = Number(process.env[config.includes("public") ? "SHARE" : "REVIEW"]);
  `);
  for (const [share, review] of [[0, 0], [7, 0], [0, 9]]) {
    for (const app of ["public", "review"]) rmSync(join(root, `vite.${app}.config.ts`), { force: true });
    const result = spawnSync(process.execPath, ["scripts/build-subapps.mjs"], {
      cwd: root, env: { ...process.env, SHARE: share, REVIEW: review }, encoding: "utf8", timeout: 10000,
    });
    assert.equal(result.status, share || review, result.stderr);
    for (const app of ["public", "review"]) {
      assert.ok(result.stdout.includes(`vite build --config vite.${app}.config.ts`));
      assert.ok(result.stderr.includes(`stderr vite.${app}.config.ts`));
    }
  }
});
