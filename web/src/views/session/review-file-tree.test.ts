// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { buildReviewFileTree, filterReviewFiles, reviewFileKeyStep, reviewStatusMark, type ReviewTreeFile } from "./review-file-tree";

const files: ReviewTreeFile[] = [
  { path: "server/internal/node/agent.go", status: "modified", added: 3, deleted: 1 },
  { path: "server/internal/node/runtime.go", status: "added", added: 12, deleted: 0 },
  { path: "README.md", status: "renamed", added: 1, deleted: 1 },
  { path: "docs/old.md", status: "deleted", added: 0, deleted: 8 },
  { path: "web/src/Retry.tsx", status: "modified", added: 2, deleted: 2 },
];

describe("review file tree model (#19588)", () => {
  it("folds single-child directory chains and keeps directory-first, alphabetical order", () => {
    const tree = buildReviewFileTree(files);
    expect(tree.map((node) => node.name)).toEqual(["docs", "server/internal/node", "web/src", "README.md"]);
    const node = tree.find((node) => node.name === "server/internal/node")!;
    expect(node.path).toBe("server/internal/node");
    expect(node.children.map((child) => child.name)).toEqual(["agent.go", "runtime.go"]);
    expect(node.files).toBe(2);
  });

  it("keeps M/A/D/R status and per-file line counts on the file entries", () => {
    const tree = buildReviewFileTree(files);
    const flat = (function walk(nodes: typeof tree): typeof tree {
      return nodes.flatMap((node) => (node.dir ? walk(node.children) : [node]));
    })(tree);
    expect(flat.map((node) => [node.name, reviewStatusMark(node.entry?.status)?.letter, node.entry?.additions, node.entry?.deletions])).toEqual([
      ["old.md", "D", 0, 8],
      ["agent.go", "M", 3, 1],
      ["runtime.go", "A", 12, 0],
      ["Retry.tsx", "M", 2, 2],
      ["README.md", "R", 1, 1],
    ]);
  });

  it("filters by full path without changing the review's file order", () => {
    expect(filterReviewFiles(files, "retry").map((file) => file.path)).toEqual(["web/src/Retry.tsx"]);
    expect(filterReviewFiles(files, "SERVER")).toHaveLength(2);
    expect(filterReviewFiles(files, "no-match")).toEqual([]);
  });

  it("builds a tree from filtered files only", () => {
    const tree = buildReviewFileTree(files, "retry");
    expect(tree).toHaveLength(1);
    expect(tree[0]!.name).toBe("web/src");
    expect(tree[0]!.children.map((node) => node.name)).toEqual(["Retry.tsx"]);
  });
});

describe("review file keyboard guard", () => {
  it("steps with left and right arrows outside editable controls", () => {
    expect(reviewFileKeyStep(new KeyboardEvent("keydown", { key: "ArrowLeft" }))).toBe(-1);
    expect(reviewFileKeyStep(new KeyboardEvent("keydown", { key: "ArrowRight" }))).toBe(1);
    expect(reviewFileKeyStep(new KeyboardEvent("keydown", { key: "ArrowDown" }))).toBe(0);
  });

  it("does not step while typing, composing IME text, or resizing the tree", () => {
    const input = document.createElement("input");
    const textarea = document.createElement("textarea");
    const editable = document.createElement("div");
    editable.setAttribute("contenteditable", "true");
    const separator = document.createElement("div");
    separator.setAttribute("role", "separator");
    const on = (target: EventTarget, init: Pick<KeyboardEvent, "isComposing" | "keyCode"> = { isComposing: false, keyCode: 0 }) => {
      const event = new KeyboardEvent("keydown", { key: "ArrowRight", ...init });
      Object.defineProperty(event, "target", { value: target });
      return reviewFileKeyStep(event as unknown as Parameters<typeof reviewFileKeyStep>[0]);
    };
    expect(on(input)).toBe(0);
    expect(on(textarea)).toBe(0);
    expect(on(editable)).toBe(0);
    expect(on(separator)).toBe(0);
    expect(reviewFileKeyStep(new KeyboardEvent("keydown", { key: "ArrowRight", isComposing: true }))).toBe(0);
    expect(reviewFileKeyStep(new KeyboardEvent("keydown", { key: "ArrowRight", keyCode: 229 }))).toBe(0);
  });
});
