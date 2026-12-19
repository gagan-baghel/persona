import { describe, expect, it } from "vitest";
import { MountReferences } from "./mount-references";

describe("MountReferences", () => {
  it("keeps a key mounted until every owner releases it", () => {
    const mounts = new MountReferences();
    mounts.retain("chat");
    mounts.retain("chat");
    expect(mounts.has("chat")).toBe(true);
    mounts.release("chat");
    expect(mounts.has("chat")).toBe(true);
    mounts.release("chat");
    expect(mounts.has("chat")).toBe(false);
  });
});
