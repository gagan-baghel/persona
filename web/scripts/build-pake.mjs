// Compile the same pinned RFC 9807 implementation used by the hub for the browser.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdirSync, copyFileSync, chmodSync, rmSync, readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { resolve } from "node:path";
import { goLicensePath } from "./go-license.mjs";

const server = fileURLToPath(new URL("../../server/", import.meta.url));
const output = fileURLToPath(new URL("../public/pake/", import.meta.url));
const target = "./cmd/password-wasm";
const stamp = resolve(output, ".pake-build-stamp.json");
const artifacts = ["client.wasm", "wasm_exec.js", "THIRD_PARTY_NOTICES.txt"];

function go(...args) {
  return execFileSync("go", args, {
    cwd: server, env: { ...process.env, GOOS: "js", GOARCH: "wasm" },
    encoding: "utf8", stdio: args[0] === "build" ? "inherit" : "pipe",
  });
}

function digest(file) {
  return createHash("sha256").update(readFileSync(file)).digest("hex");
}

function cached(input) {
  try {
    const saved = JSON.parse(readFileSync(stamp, "utf8"));
    return saved.input === input && artifacts.every((name) => saved.outputs[name] === digest(resolve(output, name)));
  } catch {
    return false; // Missing or incomplete stamp or outputs.
  }
}

const { GOROOT, ...settings } = JSON.parse(go("env", "-json", "GOROOT", "GOVERSION", "GOFLAGS", "GOWASM", "GOEXPERIMENT"));
const runtimeSource = resolve(GOROOT, "lib/wasm/wasm_exec.js");
// Use the same target and dependency graph for the fingerprint and the license notices.
// go list prints one indented JSON object per package, with each opening brace in column one.
const fields = ["GoFiles", "SFiles", "HFiles", "SysoFiles", "EmbedFiles"];
const packages = go("list", "-deps", "-json=Dir,ImportPath,Module," + fields.join(","), target)
  .trim().split(/\n(?=\{)/).map((item) => JSON.parse(item));
const licenses = new Map();
const sources = [];
for (const pkg of packages) {
  for (const field of fields) {
    for (const file of pkg[field] ?? []) sources.push([pkg.ImportPath, file, digest(resolve(pkg.Dir, file))]);
  }
  const mod = pkg.Module;
  if (mod && !mod.Main) {
    const name = `${mod.Path} ${mod.Version}`;
    if (!licenses.has(name)) licenses.set(name, readFileSync(resolve(mod.Dir, "LICENSE"), "utf8"));
  }
}
licenses.set(`Go runtime and standard library (${settings.GOVERSION})`, readFileSync(goLicensePath(GOROOT), "utf8"));
const notices = "Persona password login WebAssembly client\n\n" +
  [...licenses].sort(([a], [b]) => a.localeCompare(b)).map(([name, license]) => `${name}\n${"=".repeat(name.length)}\n\n${license.trim()}\n`).join("\n");
const input = createHash("sha256").update(JSON.stringify([
  digest(new URL(import.meta.url)), settings, digest(resolve(server, "go.mod")), digest(resolve(server, "go.sum")),
  sources.sort(), digest(runtimeSource), notices,
])).digest("hex");

if (!process.argv.includes("--force") && cached(input)) {
  console.log("pake: inputs and outputs unchanged, skipping build");
} else {
  mkdirSync(output, { recursive: true });
  go("build", "-trimpath", "-ldflags=-s -w", "-o", resolve(output, "client.wasm"), target);
  const runtime = resolve(output, "wasm_exec.js");
  rmSync(runtime, { force: true }); // Go module-cache files may be read-only, including a previous copy.
  copyFileSync(runtimeSource, runtime);
  chmodSync(runtime, 0o644);
  writeFileSync(resolve(output, "THIRD_PARTY_NOTICES.txt"), notices);
  const outputs = Object.fromEntries(artifacts.map((name) => [name, digest(resolve(output, name))]));
  writeFileSync(stamp, JSON.stringify({ input, outputs }) + "\n");
  console.log("pake: built client.wasm");
}
