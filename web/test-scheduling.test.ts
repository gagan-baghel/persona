import { expect, it } from "vitest";
import module from "node:module";
import { testCompileCacheEnv, testWorkerLimit, testWorkers } from "./test-scheduling";

it("bounds file workers without leaving a small machine serial", () => {
  expect(testWorkers(1)).toBe(1);
  expect(testWorkers(2)).toBe(1);
  expect(testWorkers(4)).toBe(3);
  expect(testWorkers(9)).toBe(8);
  expect(testWorkers(64)).toBe(8);
  expect(testWorkers(128)).toBe(8);
});

it("keeps an explicit caller or project worker limit", () => {
  expect(testWorkers(64, 2)).toBe(2);
  expect(testWorkers(64, "50%")).toBe("50%");
  expect(testWorkerLimit().config?.call({}, { test: { maxWorkers: 2 } }, {} as never)).toBeUndefined();
  expect(testWorkerLimit().config?.call({}, { test: { maxWorkers: "50%" } }, {} as never)).toBeUndefined();
});

it("sets a default through Vite's config hook without replacing other test options", () => {
  expect(testWorkerLimit(64).config?.call({}, { test: { isolate: true } }, {} as never)).toEqual({ test: { maxWorkers: 8 } });
});

it("keeps the test workers' compile cache under node_modules/.cache unless the caller chose one", () => {
  expect(testCompileCacheEnv({}).NODE_COMPILE_CACHE).toMatch(/[\\/]node_modules[\\/]\.cache[\\/]node-compile-cache$/);
  expect(testCompileCacheEnv({ NODE_COMPILE_CACHE: "/elsewhere" })).toEqual({ NODE_COMPILE_CACHE: "/elsewhere" });
});

it("runs this test file's worker with the compile cache on", () => {
  if (process.env.NODE_DISABLE_COMPILE_CACHE) return;
  expect(module.getCompileCacheDir?.()).toBeTruthy();
});
