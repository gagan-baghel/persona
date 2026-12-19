/// <reference types="node" />
// Load the By-to-do sidebar tree only when that grouping is needed.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");

describe("board-sidebar-tree", () => {
  it("keeps the v2 board adapter and goal folding behind the sidebar's dynamic import", () => {
    const sidebar = read("../../views/shell/navigation/Sidebar.tsx");
    expect(/^import\s+(?!type\b)[^;]*from\s+["'](\.\.\/)+features\/tasks\/board-sidebar-tree["']/m.test(sidebar)).toBe(false);
    expect(sidebar).toMatch(/import\(["'](?:\.\.\/)+features\/tasks\/board-sidebar-tree["']\)/);
    expect(read("../../lib/todo-tree.ts")).not.toContain("foldTreeGoals");
  });

  it("keeps saved to-do links from loading the sidebar chunk", () => {
    for (const file of ["../../views/TodosSplitGate.tsx", "../../views/TodosLinkPages.tsx", "./todo-reads.ts"]) {
      expect(read(file)).not.toContain("/board-sidebar-tree");
    }
  });
});
