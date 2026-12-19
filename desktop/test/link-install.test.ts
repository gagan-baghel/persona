import assert from "node:assert/strict";
import test from "node:test";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import type { AddressInfo } from "node:net";
import { homedir, tmpdir } from "node:os";
import { join, posix } from "node:path";
import {
  MAC_BUNDLED_PERSONA_LINK,
  linkInstalled,
  linkStatus,
  macServiceProfilePath,
  personaLinkDataDir,
  personaLinkEnvironment,
  personaLinkExecutable,
  runPersonaLink,
} from "../src/link.js";

const name = process.platform === "win32" ? "persona-link.exe" : "persona-link";

test("the connector is a fixed separate installation, not a renderer-chosen executable", () => {
  const opts = { env: {}, exists: () => false, readFile: () => { throw new Error("ENOENT"); } };
  assert.equal(personaLinkExecutable(join("home", "example"), opts), join("home", "example", ".persona", "bin", name));
});

test("the connector is looked up in the person's home directory on every platform", () => {
  // Windows has no HOME variable by default; an empty home would make the path relative to the working directory.
  const opts = { env: {}, exists: () => false, readFile: () => { throw new Error("ENOENT"); } };
  assert.equal(personaLinkExecutable(undefined, opts), join(homedir(), ".persona", "bin", name));
  assert.notEqual(homedir(), "");
});

test("mac-service.json, PERSONA_HOME, and macOS bundle fallback resolve cleanly across platforms", () => {
  const home = "/Users/example";
  const customXdg = "/Users/example/xdg";
  const serviceRoot = "/Users/example/.persona-custom";
  const profileFile = macServiceProfilePath(home, { XDG_CONFIG_HOME: customXdg });
  assert.equal(profileFile, "/Users/example/xdg/persona/mac-service.json");

  const files = new Map<string, string>([
    [profileFile, JSON.stringify({ persona_home: serviceRoot })],
  ]);
  const readFile = (p: string): string => {
    const content = files.get(p);
    if (content === undefined) throw new Error(`ENOENT: ${p}`);
    return content;
  };

  const env = { XDG_CONFIG_HOME: customXdg };
  assert.equal(personaLinkDataDir(home, { env, platform: "darwin", readFile }), serviceRoot);
  assert.deepEqual(personaLinkEnvironment(home, { env, platform: "darwin", readFile }), {
    ...env,
    PERSONA_HOME: serviceRoot,
  });

  // Linux/Windows ignore mac-service.json.
  assert.equal(personaLinkDataDir(home, { env, platform: "linux", readFile }), posix.join(home, ".persona"));
  assert.deepEqual(personaLinkEnvironment(home, { env, platform: "linux", readFile }), env);
  assert.equal(personaLinkDataDir("C:\\Users\\example", { env, platform: "win32", readFile }), "C:\\Users\\example\\.persona");
  assert.deepEqual(personaLinkEnvironment("C:\\Users\\example", { env, platform: "win32", readFile }), env);

  // Explicit PERSONA_HOME wins over mac-service.json.
  const explicitRoot = "/Users/example/.persona-explicit";
  const explicitEnv = { ...env, PERSONA_HOME: explicitRoot };
  assert.equal(personaLinkDataDir(home, { env: explicitEnv, platform: "darwin", readFile }), explicitRoot);
  assert.deepEqual(personaLinkEnvironment(home, { env: explicitEnv, platform: "darwin", readFile }), explicitEnv);

  // When <persona_home>/bin/persona-link does not exist, darwin falls back to the app bundle helper.
  const existsBundledOnly = (p: string): boolean => p === MAC_BUNDLED_PERSONA_LINK;
  assert.equal(
    personaLinkExecutable(home, { env, platform: "darwin", readFile, exists: existsBundledOnly }),
    MAC_BUNDLED_PERSONA_LINK,
  );
  assert.equal(
    linkInstalled(home, { env, platform: "darwin", readFile, exists: existsBundledOnly }),
    true,
  );

  // Non-darwin platforms do not fall back to the macOS .app bundle.
  assert.equal(
    personaLinkExecutable(home, { env, platform: "linux", readFile, exists: existsBundledOnly }),
    posix.join(home, ".persona", "bin", "persona-link"),
  );
  assert.equal(
    personaLinkExecutable("C:\\Users\\example", { env, platform: "win32", readFile, exists: existsBundledOnly }),
    "C:\\Users\\example\\.persona\\bin\\persona-link.exe",
  );

  // Existing <persona_home>/bin/persona-link preserves precedence over the bundled helper.
  const installed = posix.join(serviceRoot, "bin", "persona-link");
  const existsBoth = (p: string): boolean => p === installed || p === MAC_BUNDLED_PERSONA_LINK;
  assert.equal(
    personaLinkExecutable(home, { env, platform: "darwin", readFile, exists: existsBoth }),
    installed,
  );
});

test("real filesystem resolution works on host platform and POSIX mac-service files", () => {
  const tempHome = mkdtempSync(join(tmpdir(), "persona-link-test-"));
  try {
    const defaultInstalled = join(tempHome, ".persona", "bin", name);
    mkdirSync(join(tempHome, ".persona", "bin"), { recursive: true });
    writeFileSync(defaultInstalled, "stub", "utf8");
    assert.equal(personaLinkExecutable(tempHome, { env: {} }), defaultInstalled);
    assert.equal(linkInstalled(tempHome, { env: {} }), true);

    if (process.platform !== "win32") {
      const customXdg = join(tempHome, "xdg");
      const serviceRoot = join(tempHome, ".persona-custom");
      const profileFile = macServiceProfilePath(tempHome, { XDG_CONFIG_HOME: customXdg });
      mkdirSync(join(customXdg, "persona"), { recursive: true });
      writeFileSync(profileFile, JSON.stringify({ persona_home: serviceRoot }), "utf8");

      const bundled = join(tempHome, "Applications", "Persona Link.app", "Contents", "Helpers", "persona-link");
      mkdirSync(join(tempHome, "Applications", "Persona Link.app", "Contents", "Helpers"), { recursive: true });
      writeFileSync(bundled, "#!/bin/sh\n", "utf8");
      chmodSync(bundled, 0o755);

      const env = { XDG_CONFIG_HOME: customXdg };
      assert.equal(
        personaLinkExecutable(tempHome, { env, platform: "darwin", bundledExecutable: bundled }),
        bundled,
      );

      const customInstalled = join(serviceRoot, "bin", "persona-link");
      mkdirSync(join(serviceRoot, "bin"), { recursive: true });
      writeFileSync(customInstalled, "#!/bin/sh\n", "utf8");
      chmodSync(customInstalled, 0o755);

      assert.equal(
        personaLinkExecutable(tempHome, { env, platform: "darwin", bundledExecutable: bundled }),
        customInstalled,
      );
    }
  } finally {
    rmSync(tempHome, { recursive: true, force: true });
  }
});

test("invalid mac-service.json payloads fall back cleanly and bundled constant stays canonical", () => {
  assert.equal(MAC_BUNDLED_PERSONA_LINK, "/Applications/Persona Link.app/Contents/Helpers/persona-link");
  for (const bad of ["{bad", "{}", "{\"persona_home\":\"relative\"}", "{\"persona_home\":\"/tmp/../escape\"}", "{\"persona_home\":\"/\"}"]) {
    const exe = personaLinkExecutable("/Users/example", {
      env: {},
      platform: "darwin",
      readFile: () => bad,
      exists: path => path === MAC_BUNDLED_PERSONA_LINK,
    });
    assert.equal(exe, MAC_BUNDLED_PERSONA_LINK);
    assert.equal(
      personaLinkDataDir("/Users/example", { env: {}, platform: "darwin", readFile: () => bad }),
      posix.join("/Users/example", ".persona"),
    );
  }
});

test("personaLinkDataDir expands backslash tilde PERSONA_HOME on win32", () => {
  assert.equal(
    personaLinkDataDir("C:\\Users\\example", { env: { PERSONA_HOME: "~\\custom-persona" }, platform: "win32" }),
    "C:\\Users\\example\\custom-persona",
  );
  assert.equal(
    personaLinkDataDir("C:\\Users\\example", { env: { PERSONA_HOME: "~/custom-persona" }, platform: "win32" }),
    "C:\\Users\\example\\custom-persona",
  );
});

test("runPersonaLink handles missing executables and early-closing helpers without unhandled stdin errors", async () => {
  const tempDir = mkdtempSync(join(tmpdir(), "persona-link-run-"));
  try {
    const missing = await runPersonaLink(
      { action: "pair-active", value: "persona://link?token=example" },
      join(tempDir, "missing-persona-link"),
      {},
    );
    assert.equal(missing.ok, false);

    if (process.platform !== "win32") {
      const earlyExit = join(tempDir, "early-exit");
      writeFileSync(earlyExit, "#!/bin/sh\nexec 0<&-\nsleep 0.05\nexit 1\n", "utf8");
      chmodSync(earlyExit, 0o755);
      const largeToken = "persona://link?token=" + "a".repeat(256 * 1024);
      const result = await runPersonaLink({ action: "pair-active", value: largeToken }, earlyExit, {});
      assert.equal(result.ok, false);
    }
    await new Promise<void>(resolve => setImmediate(resolve));
  } finally {
    rmSync(tempDir, { recursive: true, force: true });
  }
});

test("PERSONA_HOME trims whitespace and linkStatus checks installation and rejects non-object JSON", async () => {
  assert.equal(
    personaLinkDataDir("/Users/example", { env: { PERSONA_HOME: "   " }, platform: "linux" }),
    "/Users/example/.persona",
  );
  assert.equal(
    personaLinkDataDir("/Users/example", { env: { PERSONA_HOME: "  ~/custom-dir  " }, platform: "linux" }),
    "/Users/example/custom-dir",
  );
  const serviceRoot = "/Users/example/.persona-service";
  const profileFile = macServiceProfilePath("/Users/example", {});
  const readFile = (p: string): string => {
    if (p === profileFile) return JSON.stringify({ persona_home: serviceRoot });
    throw new Error("ENOENT");
  };
  assert.deepEqual(
    personaLinkEnvironment("/Users/example", { env: { PERSONA_HOME: "   " }, platform: "darwin", readFile }),
    { PERSONA_HOME: serviceRoot },
  );

  if (process.platform !== "win32") {
    const tempHome = mkdtempSync(join(tmpdir(), "persona-link-status-"));
    try {
      const binDir = join(tempHome, ".persona", "bin");
      mkdirSync(binDir, { recursive: true });
      const sentinel = join(tempHome, "spawned-sentinel");
      const binPath = join(binDir, name);
      writeFileSync(binPath, `#!/bin/sh\ntouch "${sentinel}"\nprintf 'null\\n'\n`, "utf8");
      chmodSync(binPath, 0o755);

      const uninStatus = await linkStatus(tempHome, { env: {}, exists: () => false, bundledExecutable: binPath });
      assert.equal(uninStatus.available, false);
      assert.equal(existsSync(sentinel), false);

      const nullStatus = await linkStatus(tempHome, { env: {} });
      assert.equal(nullStatus.available, false);
      assert.equal(nullStatus.healthy, false);
    } finally {
      rmSync(tempHome, { recursive: true, force: true });
    }
  }
});

test("runPersonaLink decodes multi-byte UTF-8 split across stdout and stderr chunks", async () => {
  if (process.platform === "win32") return;
  const tempDir = mkdtempSync(join(tmpdir(), "persona-link-utf8-"));
  try {
    const helperJs = join(tempDir, "utf8-helper.mjs");
    const wrapper = join(tempDir, "persona-link");
    writeFileSync(
      helperJs,
      [
        "const out = Buffer.from('{\"machine\":\"你好🚀\"}\\n', 'utf8');",
        "const err = Buffer.from('错误⚠️', 'utf8');",
        "const prefixEnd = Buffer.from('{\"machine\":\"', 'utf8').length;",
        "// Split inside the 3-byte '你' and 4-byte '🚀' sequences across separate writes.",
        "process.stdout.write(out.subarray(0, prefixEnd + 2));",
        "process.stderr.write(err.subarray(0, 2));",
        "setTimeout(() => {",
        "  process.stdout.write(out.subarray(prefixEnd + 2, prefixEnd + 8));",
        "  process.stderr.write(err.subarray(2, 7));",
        "  setTimeout(() => {",
        "    process.stdout.write(out.subarray(prefixEnd + 8));",
        "    process.stderr.write(err.subarray(7));",
        "  }, 25);",
        "}, 25);",
      ].join("\n") + "\n",
      "utf8",
    );
    writeFileSync(wrapper, `#!/bin/sh\nexec "$NODE_BIN" "$HELPER_JS"\n`, "utf8");
    chmodSync(wrapper, 0o755);

    const result = await runPersonaLink(
      { action: "status" },
      wrapper,
      { NODE_BIN: process.execPath, HELPER_JS: helperJs },
    );
    assert.equal(result.ok, true);
    assert.equal(result.stdout, "{\"machine\":\"你好🚀\"}\n");
    assert.equal(result.stderr, "错误⚠️");
  } finally {
    rmSync(tempDir, { recursive: true, force: true });
  }
});

async function createTimeoutHarness(tempDir: string) {
  const realSetTimeout = globalThis.setTimeout;
  const realClearTimeout = globalThis.clearTimeout;
  const server = createServer();
  const sockets = new Set<import("node:net").Socket>();
  const childPids = new Set<number>();
  const lines: string[] = [];
  const waiters = new Set<() => void>();

  server.on("connection", socket => {
    sockets.add(socket);
    socket.on("close", () => sockets.delete(socket));
    let buf = "";
    socket.setEncoding("utf8");
    socket.on("data", chunk => {
      buf += chunk;
      for (;;) {
        const nl = buf.indexOf("\n");
        if (nl === -1) break;
        const line = buf.slice(0, nl);
        buf = buf.slice(nl + 1);
        if (line.startsWith("READY:")) {
          const pid = Number(line.slice("READY:".length));
          if (Number.isInteger(pid) && pid > 1) childPids.add(pid);
        }
        lines.push(line);
        for (const fn of [...waiters]) fn();
      }
    });
  });
  await new Promise<void>(resolve => server.listen(0, "127.0.0.1", resolve));
  const port = (server.address() as AddressInfo).port;

  const helperJs = join(tempDir, "timeout-helper.mjs");
  const wrapper = join(tempDir, "persona-link");
  writeFileSync(
    helperJs,
    [
      "import { createConnection } from 'node:net';",
      "const port = Number(process.env.SIGNAL_PORT);",
      "const mode = process.env.HELPER_MODE;",
      "const sock = createConnection({ host: '127.0.0.1', port }, () => {",
      "  process.on('SIGTERM', () => {",
      "    if (mode === 'exit0') { process.exit(0); }",
      "    sock.write('TERM\\n');",
      "  });",
      "  sock.write(`READY:${process.pid}\\n`);",
      "});",
      "sock.on('close', () => process.exit(0));",
      "setInterval(() => {}, 1000);",
    ].join("\n") + "\n",
    "utf8",
  );
  writeFileSync(wrapper, `#!/bin/sh\nexec "$NODE_BIN" "$HELPER_JS"\n`, "utf8");
  chmodSync(wrapper, 0o755);

  const waitLine = (prefix: string): Promise<string> =>
    new Promise((resolve, reject) => {
      const check = () => {
        const idx = lines.findIndex(line => line.startsWith(prefix));
        if (idx === -1) return false;
        waiters.delete(onData);
        realClearTimeout(guard);
        resolve(lines.splice(idx, 1)[0]!);
        return true;
      };
      const onData = () => { check(); };
      const guard = realSetTimeout(() => {
        waiters.delete(onData);
        reject(new Error(`timed out waiting for ${prefix}`));
      }, 5_000);
      if (check()) return;
      waiters.add(onData);
    });

  const raceTimeout = async <T>(promise: Promise<T>, ms: number): Promise<T | "HUNG"> => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    try {
      return await Promise.race([
        promise,
        new Promise<"HUNG">(resolve => { timer = realSetTimeout(() => resolve("HUNG"), ms); }),
      ]);
    } finally {
      if (timer) realClearTimeout(timer);
    }
  };

  const cleanup = () => {
    for (const pid of childPids) {
      try { process.kill(pid, "SIGKILL"); } catch { /* already exited */ }
    }
    for (const socket of sockets) socket.destroy();
    server.close();
  };

  return {
    wrapper,
    env: (mode: string) => ({ NODE_BIN: process.execPath, HELPER_JS: helperJs, SIGNAL_PORT: String(port), HELPER_MODE: mode }),
    waitLine,
    raceTimeout,
    cleanup,
  };
}

test("runPersonaLink escalates timeout to SIGKILL and settles when helper ignores SIGTERM", async (t) => {
  if (process.platform === "win32") return;
  const tempDir = mkdtempSync(join(tmpdir(), "persona-link-timeout-ignore-"));
  const harness = await createTimeoutHarness(tempDir);
  try {
    t.mock.timers.enable({ apis: ["setTimeout"] });
    t.after(() => t.mock.timers.reset());

    const pending = runPersonaLink({ action: "status" }, harness.wrapper, harness.env("ignore"));
    await harness.waitLine("READY:");
    t.mock.timers.tick(120_000);
    await harness.waitLine("TERM");
    t.mock.timers.tick(2_000);

    const result = await harness.raceTimeout(pending, 500);
    assert.notEqual(result, "HUNG", "runPersonaLink must not hang when child ignores SIGTERM");
    if (result !== "HUNG") {
      assert.equal(result.ok, false);
      assert.equal(result.stderr, "Persona Link command timed out.");
    }
  } finally {
    harness.cleanup();
    rmSync(tempDir, { recursive: true, force: true });
  }
});

test("runPersonaLink reports timeout failure when helper traps SIGTERM and exits 0", async (t) => {
  if (process.platform === "win32") return;
  const tempDir = mkdtempSync(join(tmpdir(), "persona-link-timeout-exit0-"));
  const harness = await createTimeoutHarness(tempDir);
  try {
    t.mock.timers.enable({ apis: ["setTimeout"] });
    t.after(() => t.mock.timers.reset());

    const pending = runPersonaLink({ action: "status" }, harness.wrapper, harness.env("exit0"));
    await harness.waitLine("READY:");
    t.mock.timers.tick(120_000);

    const result = await harness.raceTimeout(pending, 1_000);
    assert.notEqual(result, "HUNG");
    if (result !== "HUNG") {
      assert.equal(result.ok, false);
      assert.equal(result.stderr, "Persona Link command timed out.");
    }
  } finally {
    harness.cleanup();
    rmSync(tempDir, { recursive: true, force: true });
  }
});
