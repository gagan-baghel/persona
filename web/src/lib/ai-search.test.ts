// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  AI_SEARCH_LOCAL_MODEL_ID,
  AI_SEARCH_MODEL_STORAGE_KEY,
  collectAiSearchCandidates,
  filterAndOrderAiSearchModels,
  isAllowedAiSearchModel,
  readPreferredAiSearchModel,
  resolveSelectedAiSearchModel,
  runAiSessionSearch,
  savePreferredAiSearchModel,
  type AiSearchModelOption,
} from "./ai-search";
import type { Machine, Session } from "./types";

beforeEach(() => {
  localStorage.clear();
  vi.restoreAllMocks();
});

describe("ai-search client helpers", () => {
  it("prioritizes fast models by default and honors server-configured blocked_families", () => {
    const raw: AiSearchModelOption[] = [
      { id: "m1", label: "Claude Opus 4", provider: "anthropic", model: "claude-opus-4" },
      { id: "m2", label: "Restricted Proxy", provider: "restricted", model: "restricted-chat" },
      { id: "m3", label: "Claude Haiku 4", provider: "anthropic", model: "claude-haiku-4" },
      { id: "m4", label: "Gemini Flash", provider: "google", model: "gemini-2.5-flash" },
      { id: "m5", label: "DeepSeek Chat", provider: "deepseek", model: "deepseek-chat" },
    ];

    // Without exclusions, all configured models are kept with fast models prioritized before flagship Opus.
    const allOrdered = filterAndOrderAiSearchModels(raw);
    expect(allOrdered.map((m) => m.id)).toEqual(["m5", "m4", "m3", "m2", "m1"]);
    expect(allOrdered[0]?.default).toBe(true);
    expect(allOrdered[4]?.default).toBe(false);

    // With server-provided exclusions, matching families are filtered out.
    const filtered = filterAndOrderAiSearchModels(raw, ["opus", "restricted"]);
    expect(filtered.map((m) => m.id)).toEqual(["m5", "m4", "m3"]);
    expect(isAllowedAiSearchModel(raw[0]!, ["opus"])).toBe(false);
    expect(isAllowedAiSearchModel(raw[2]!, ["opus"])).toBe(true);
  });

  it("persists model preferences and ignores entries matching configured exclusions", () => {
    savePreferredAiSearchModel("claude-opus-4", ["opus"]);
    expect(localStorage.getItem(AI_SEARCH_MODEL_STORAGE_KEY)).toBeNull();

    savePreferredAiSearchModel("env:deepseek-chat");
    expect(readPreferredAiSearchModel()).toBe("env:deepseek-chat");

    localStorage.setItem(AI_SEARCH_MODEL_STORAGE_KEY, "anthropic/claude-opus-4");
    expect(readPreferredAiSearchModel(["opus"])).toBe("");
    expect(readPreferredAiSearchModel()).toBe("anthropic/claude-opus-4");
  });

  it("resolves preferred model when available, otherwise falls back to recommended default", () => {
    const models = filterAndOrderAiSearchModels([
      { id: "gem", label: "Gemini Flash", provider: "env", model: "gemini-2.5-flash" },
      { id: "ds", label: "DeepSeek Chat", provider: "env", model: "deepseek-chat" },
    ]);
    expect(resolveSelectedAiSearchModel(models, "")).toBe("ds");
    expect(resolveSelectedAiSearchModel(models, "gem")).toBe("gem");
    expect(resolveSelectedAiSearchModel(models, AI_SEARCH_LOCAL_MODEL_ID)).toBe(AI_SEARCH_LOCAL_MODEL_ID);
    expect(resolveSelectedAiSearchModel([], "")).toBe(AI_SEARCH_LOCAL_MODEL_ID);
    expect(resolveSelectedAiSearchModel(models, "missing")).toBe("ds");
    expect(resolveSelectedAiSearchModel(models, "claude-opus-4", "", ["opus"])).toBe("ds");
  });

  it("collects rich candidates from both Agent sessions and Persona conversations", () => {
    const machines: Machine[] = [{ id: "mac-1", name: "Work Mac", online: true } as Machine];
    const sessions: Session[] = [
      {
        machine_id: "mac-1",
        session_id: "s1",
        title: "Private chat server key",
        space_name: "Chat",
        cwd: "/code/chat",
        status: "idle",
        state: "idle",
        last_text: "Checking private key configuration",
        updated_at: "2026-12-06T09:00:00Z",
      } as Session,
    ];
    const chats: Session[] = [
      {
        machine_id: "hub",
        session_id: "c1",
        title: "Travel notes",
        status: "idle",
        state: "idle",
        assistant: true,
        last_text: "Flight itinerary",
        updated_at: "2026-12-06T08:00:00Z",
      } as Session,
    ];

    const candidates = collectAiSearchCandidates(sessions, chats, machines);
    expect(candidates).toHaveLength(2);
    expect(candidates[0]).toMatchObject({
      id: "s:mac-1/s1",
      title: "Private chat server key",
      cwd: "/code/chat",
      assistant: false,
    });
    expect(candidates[1]).toMatchObject({
      id: "j:c1",
      title: "Travel notes",
      assistant: true,
    });
  });

  it("recalls matching older historical sessions and reserves assistant conversations when total exceeds candidate cap", () => {
    const machines: Machine[] = [{ id: "mac-1", name: "Work Mac", online: true } as Machine];
    const sessions: Session[] = Array.from({ length: 460 }, (_, i) => ({
      machine_id: "mac-1",
      session_id: `s-${i}`,
      title: i === 455 ? "多语言语义检索架构综述" : `日常任务 ${i}`,
      status: "idle",
      state: "idle",
      updated_at: new Date(Date.UTC(2026, 11, 6, 10, 0, 0) - i * 60_000).toISOString(),
    })) as Session[];
    const chats: Session[] = [
      {
        machine_id: "hub",
        session_id: "persona-chat-1",
        title: "Persona daily brief",
        status: "idle",
        state: "idle",
        assistant: true,
        updated_at: "2026-12-05T08:00:00Z",
      } as Session,
    ];

    const candidates = collectAiSearchCandidates(sessions, chats, machines, false, "语义检索综述");
    expect(candidates.length).toBeLessThanOrEqual(400);
    expect(candidates.some((c) => c.id === "s:mac-1/s-455")).toBe(true);
    expect(candidates.some((c) => c.id === "j:persona-chat-1")).toBe(true);
  });

  it("normalizes null or missing server matches arrays safely to []", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify({
            engine: "local-hybrid",
            took_ms: 12,
            matches: null,
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        ),
      ),
    );
    const resp = await runAiSessionSearch({
      query: "nonexistent",
      candidates: [{ id: "s:mac/1", title: "chat" }],
    });
    expect(resp.matches).toEqual([]);
  });
});
