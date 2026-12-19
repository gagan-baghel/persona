import { describe, expect, it } from "vitest";
import { rolePipelineStop, shortHead } from "./role-pipeline";

describe("role pipeline", () => {
  it("names commits by a short prefix", () => {
    expect(shortHead("0123456789abcdef0123456789abcdef01234567")).toBe("0123456789");
    expect(shortHead(undefined)).toBe("");
  });

  // #33033: the document stays `running` until a receipt, so a stage whose Agent stopped takes the task's own status.
  it("takes the task's stopped status while the pipeline is still active", () => {
    for (const state of ["ready", "running", "rework"] as const) {
      expect(rolePipelineStop(state, "interrupted")).toBe("interrupted");
      expect(rolePipelineStop(state, "usage_limit")).toBe("usage_limit");
      expect(rolePipelineStop(state, "failed")).toBe("failed");
    }
  });

  it("keeps the pipeline's own word for a task that works, waits or asks", () => {
    for (const status of ["working", "waiting", "needs_you", "unread", "follow_up", "not_started", "queued", "done", undefined]) {
      expect(rolePipelineStop("running", status)).toBeUndefined();
    }
  });

  it("keeps a pipeline that waits for review, passed, needs the user or ended as it is", () => {
    for (const state of ["pending_review", "completed", "needs_user", "cancelled", undefined] as const) {
      expect(rolePipelineStop(state, "interrupted")).toBeUndefined();
    }
  });
});
