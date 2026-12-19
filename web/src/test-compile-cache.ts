// Vitest setup (vite.config.ts): Node's compile cache for the test workers (#23131). Every test file runs in a fresh
// worker process that loads jsdom, React and Vitest's own runtime again; with NODE_COMPILE_CACHE set for the workers
// (test-scheduling.ts testCompileCacheEnv), Node reuses the code V8 compiled for those files instead of compiling them
// once per file. Node writes what it compiled when the process exits, but Vitest stops each worker with SIGTERM, so
// the cache would never fill: this writes it as the file's tests end. The code run is the same either way.
import module from "node:module";
import { afterAll } from "vitest";

afterAll(() => {
  module.flushCompileCache?.();
});
