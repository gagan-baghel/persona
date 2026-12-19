import { afterEach, describe, expect, it, vi } from "vitest";

const calls = vi.hoisted(() => [] as { path: string; init?: { method?: string; json?: unknown } }[]);
vi.mock("./api", async (original) => {
  const real = await original<typeof import("./api")>();
  return {
    ...real,
    api: vi.fn(async (path: string, init?: { method?: string; json?: unknown }) => {
      calls.push({ path, init });
      return { conversation_id: "c 1", project: (init?.json as { project?: string } | undefined)?.project ?? "" };
    }),
  };
});

import { conversationProjectChoices, loadConversationProject, saveConversationProject } from "./conversation-project";

const list = [
  { slug: "weather", name: "Weather app", long: true },
  { slug: "release", name: "Release train", long: false },
  { slug: "garden", name: "Garden", long: false },
];

afterEach(() => { calls.length = 0; });

describe("conversation project (#31854)", () => {
  it("reads and writes the binding at the conversation's project route", async () => {
    await loadConversationProject("c 1");
    await saveConversationProject("c 1", "weather");
    await saveConversationProject("c 1", "");
    expect(calls.map((c) => [c.path, c.init?.method ?? "GET", c.init?.json])).toEqual([
      ["/assistant/conversations/c%201/project", "GET", undefined],
      ["/assistant/conversations/c%201/project", "PUT", { project: "weather" }],
      ["/assistant/conversations/c%201/project", "PUT", { project: "" }],
    ]);
  });

  it("lists the suggestions first, in the hub's order, then the rest by name", () => {
    const view = { conversation_id: "c", project: "", suggestions: [{ project: "release", name: "Release train" }, { project: "weather", name: "Weather app" }] };
    expect(conversationProjectChoices(view, list).map((p) => p.slug)).toEqual(["release", "weather", "garden"]);
  });

  it("keeps the bound project first even when the list does not have it", () => {
    const view = { conversation_id: "c", project: "old-area", name: "Old area" };
    expect(conversationProjectChoices(view, list).map((p) => [p.slug, p.name])).toEqual([
      ["old-area", "Old area"], ["garden", "Garden"], ["release", "Release train"], ["weather", "Weather app"],
    ]);
    expect(conversationProjectChoices(undefined, []).length).toBe(0);
  });
});
