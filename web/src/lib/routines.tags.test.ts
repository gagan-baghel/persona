import { describe, expect, it } from "vitest";
import { blankTask, sameTask, taskBody } from "./routines";

describe("routine tags", () => {
 it("preserves old backends and supports explicit clearing", () => {
  const task = blankTask();
  expect(taskBody(task)).not.toHaveProperty("tags");
  expect(sameTask(task, { ...task, tags: [] })).toBe(true);
  const tagged = { ...task, tags: ["work"] };
  expect(sameTask(task, tagged)).toBe(false);
  expect(taskBody({ ...tagged, tags: [] }, tagged).tags).toEqual([]);
  expect(taskBody(tagged).tags).toEqual(["work"]);
 });
});
