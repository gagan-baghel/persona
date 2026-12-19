/**
 * Builds server/internal/pageruntime/runtime.min.js from server/internal/pageruntime/runtime.js
 * using Vite's built-in Oxc minifier (pinned in web/package-lock.json).
 *
 * Usage:
 *   node scripts/gen/page_runtime.mjs          # write runtime.min.js
 *   node scripts/gen/page_runtime.mjs --check  # exit 1 if runtime.min.js is stale
 */
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
export const SOURCE_PATH = path.join(REPO_ROOT, "server", "internal", "pageruntime", "runtime.js");
export const OUTPUT_PATH = path.join(REPO_ROOT, "server", "internal", "pageruntime", "runtime.min.js");

const SENTINEL_CALL = "(window,__PERSONA_PAGE_CFG__);";

async function loadViteMinify() {
  const candidates = [
    path.join(REPO_ROOT, "web", "node_modules", "vite", "dist", "node", "index.js"),
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) {
      const mod = await import(pathToFileURL(candidate).href);
      if (typeof mod.minify === "function") return mod.minify;
    }
  }
  const require = createRequire(import.meta.url);
  const viteEntry = require.resolve("vite", { paths: [path.join(REPO_ROOT, "web")] });
  const mod = await import(pathToFileURL(viteEntry).href);
  if (typeof mod.minify !== "function") {
    throw new Error("vite.minify is not available");
  }
  return mod.minify;
}

export async function buildPageRuntime(source = fs.readFileSync(SOURCE_PATH, "utf8")) {
  const match = source.match(/\bexport\s+function\s+initPageRuntime\s*\(/);
  if (!match) {
    throw new Error("runtime.js must export function initPageRuntime(win, cfg)");
  }
  const fnExpr = source.replace(/\bexport\s+function\s+initPageRuntime\s*\(/, "(function(");
  const wrapped = `${fnExpr.trimEnd()})${SENTINEL_CALL}`;
  const minify = await loadViteMinify();
  const out = await minify("runtime.js", wrapped, {
    compress: { target: "es2022" },
    mangle: true,
  });
  if (out.errors && out.errors.length > 0) {
    throw new Error(`minify runtime.js failed: ${out.errors.map((e) => e.message).join("; ")}`);
  }
  let code = out.code.trim();
  if (!code.endsWith(SENTINEL_CALL)) {
    throw new Error(`minified output did not end with expected call suffix: ${code.slice(-64)}`);
  }
  code = code.slice(0, -SENTINEL_CALL.length);
  if (/<\/script/i.test(code) || code.includes("<!--") || code.includes("-->")) {
    throw new Error("minified runtime contains unsafe HTML script sequence");
  }
  return code;
}

async function main() {
  const check = process.argv.includes("--check");
  const built = await buildPageRuntime();
  if (check) {
    const existing = fs.existsSync(OUTPUT_PATH) ? fs.readFileSync(OUTPUT_PATH, "utf8") : "";
    if (existing !== built) {
      console.error("server/internal/pageruntime/runtime.min.js is stale; run: node scripts/gen/page_runtime.mjs");
      process.exit(1);
    }
    console.log(`page_runtime: up to date (${Buffer.byteLength(built, "utf8")} B)`);
    return;
  }
  fs.writeFileSync(OUTPUT_PATH, built, "utf8");
  console.log(`wrote ${path.relative(REPO_ROOT, OUTPUT_PATH)} (${Buffer.byteLength(built, "utf8")} B)`);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((err) => {
    console.error(err?.stack || String(err));
    process.exit(1);
  });
}
