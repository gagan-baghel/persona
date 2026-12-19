import { availableParallelism } from "node:os";
import { fileURLToPath } from "node:url";
import type { Plugin } from "vite";

/**
 * The test workers' environment for Node's compile cache (src/test-compile-cache.ts): a directory under
 * node_modules/.cache, or the one the caller already chose. NODE_DISABLE_COMPILE_CACHE=1 still turns it off.
 */
export function testCompileCacheEnv(env: Record<string, string | undefined> = process.env): Record<string, string> {
  return { NODE_COMPILE_CACHE: env.NODE_COMPILE_CACHE || fileURLToPath(new URL("./node_modules/.cache/node-compile-cache", import.meta.url)) };
}

// Every isolated file loads the shared catalog and its own module graph. Spawning one
// process per host CPU makes small runners spend their CPU on initialization and
// scheduling instead of the suite (vitest run --maxWorkers=8 measured in #12458).
export function testWorkers(parallelism = availableParallelism(), configured?: number | string): number | string {
  if (configured !== undefined) return configured;
  return Math.min(8, Math.max(parallelism - 1, 1));
}

export const testWorkerLimit = (parallelism?: number): Plugin => ({
  name: "persona-test-worker-limit",
  config(config) {
    if (config.test?.maxWorkers === undefined) return { test: { maxWorkers: testWorkers(parallelism) } };
  },
});
