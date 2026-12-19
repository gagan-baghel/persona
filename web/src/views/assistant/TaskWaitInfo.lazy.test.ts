import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { idleImports } from "../../startup-preload";

describe("watch card loading", () => {
  it("keeps command controls behind a render-only lazy boundary", () => {
    const source = readFileSync(new URL("./TaskWaitInfo.tsx", import.meta.url), "utf8");
    expect(source).toContain('lazyPage(() => import("./TaskWatchInfo").then((m) => m.TaskWatchInfo))');
    expect(idleImports(source)).not.toContain("./TaskWatchInfo");
    expect(source).not.toContain("controlWatch");
    expect(source).not.toContain('import { api, errorText }');
  });
});
