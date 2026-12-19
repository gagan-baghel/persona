// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { setToken } from "../../lib/api";
import { setRosterDefault } from "../../lib/manager-choice";
import { MemoryPage } from "./MemoryPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

async function flush(times = 10) {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
  setToken("synthetic-credential");
  setRosterDefault("assistant");
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  setToken("");
});

describe("MemoryPage", () => {
  it("guards toggles against rapid double-clicks, validates manager on task_lessons, and suppresses post-unmount updates", async () => {
    const puts: Array<Record<string, unknown>> = [];
    let resolveDreaming!: (res: Response) => void;
    let taskLessonsReply: Record<string, unknown> = { manager: "other-manager", task_lessons: true };

    vi.stubGlobal("fetch", vi.fn<typeof globalThis.fetch>(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url.includes("/assistant/memory/dreams")) return json({ runs: [] });
      if (url.includes("/assistant/directions/notes")) return json({ directions: [] });
      if (url.includes("/assistant/memory?view=cards")) return json({ files: [] });
      if (url.endsWith("/assistant") && method === "GET") {
        return json({
          manager: "assistant",
          notes: "",
          memory_dreaming: false,
          memory_extension_standing_bytes: 4096,
          task_lessons: false,
        });
      }
      if (url.endsWith("/assistant") && method === "PUT") {
        const body = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
        puts.push(body);
        if ("memory_dreaming" in body) {
          return new Promise<Response>((resolve) => { resolveDreaming = resolve; });
        }
        if ("task_lessons" in body) {
          return json(taskLessonsReply);
        }
      }
      return json({});
    }));

    await act(async () => root.render(<MemoryPage manager="assistant" onOpenPermissions={() => {}} />));
    await flush();

    // 1. Cross-manager response for task_lessons must be rejected and rolled back.
    const lessonsSwitch = host.querySelector<HTMLButtonElement>('[data-settings-row="task-lessons"] [role="switch"]')!;
    expect(lessonsSwitch.getAttribute("aria-checked")).toBe("false");
    await act(async () => lessonsSwitch.click());
    await flush();
    expect(puts.filter((p) => "task_lessons" in p)).toHaveLength(1);
    expect(lessonsSwitch.getAttribute("aria-checked")).toBe("false");

    // 2. Valid manager confirmation persists task_lessons.
    taskLessonsReply = { manager: "assistant", task_lessons: true };
    await act(async () => lessonsSwitch.click());
    await flush();
    expect(lessonsSwitch.getAttribute("aria-checked")).toBe("true");

    // 3. Rapid double-click on memory_dreaming sends only one PUT request.
    const dreamSwitch = host.querySelector<HTMLButtonElement>('[data-settings-row="memory-dreaming-switch"] [role="switch"]')!;
    await act(async () => {
      dreamSwitch.click();
      dreamSwitch.click();
    });
    expect(puts.filter((p) => "memory_dreaming" in p)).toHaveLength(1);

    // 4. Unmounting while PUT is in flight suppresses late resolution errors/state updates cleanly.
    await act(async () => root.unmount());
    await act(async () => {
      resolveDreaming(json({ error: "late failure" }, 500));
      await Promise.resolve();
    });
  });

  it("surfaces memory refresh errors over cached entries and passes live refreshed entries to MemoryDialog", async () => {
    let memoryCall = 0;
    let failNextMemoryLoad = false;
    let serverBody = "**Initial body**";
    let serverRevision = "rev-1";

    vi.stubGlobal("fetch", vi.fn<typeof globalThis.fetch>(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url.includes("/assistant/memory/dreams")) return json({ runs: [] });
      if (url.includes("/assistant/directions/notes")) return json({ directions: [] });
      if (url.includes("/assistant/memory?view=cards")) {
        memoryCall += 1;
        if (failNextMemoryLoad) return json({ error: "memory refresh boom" }, 500);
        return json({
          files: [{
            name: "note.md",
            content: "",
            card: { title: "Work note", category: "project", body: serverBody, revision: serverRevision, edit_metadata: true },
          }],
        });
      }
      if (url.includes("/assistant/memory/note.md") && method === "PATCH") {
        // Simulate a 409 conflict while the server now has rev-2.
        serverBody = "**Refreshed body from server**";
        serverRevision = "rev-2";
        return json({ error: "revision conflict" }, 409);
      }
      if (url.endsWith("/assistant")) {
        return json({ manager: "assistant", notes: "" });
      }
      return json({});
    }));

    await act(async () => root.render(<MemoryPage manager="assistant" onOpenPermissions={() => {}} />));
    await flush();

    // Open the memory dialog, edit, hit 409 (which triggers loadMemory -> rev-2), then cancel to inspect fresh entry.
    const rowBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Work note"))!;
    await act(async () => rowBtn.click());
    await flush();

    const dialogBtn = (label: string) =>
      [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')].find((b) => b.textContent?.trim() === label)!;
    await act(async () => dialogBtn("Edit").click());
    const textarea = document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(textarea, "My conflicting edit");
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => dialogBtn("Save").click());
    await flush();
    expect(memoryCall).toBe(2);

    await act(async () => dialogBtn("Cancel").click());
    await flush();
    expect(document.querySelector('[role="dialog"]')?.textContent).toContain("**Refreshed body from server**");

    // Next refresh fails while cached entries remain: error must be surfaced with Retry, and Retry clears it.
    failNextMemoryLoad = true;
    await act(async () => dialogBtn("Edit").click());
    const ta2 = document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(ta2, "Another edit");
      ta2.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => dialogBtn("Save").click());
    await flush();
    // Close dialog to inspect memory card group error banner.
    const closeBtn = document.querySelector<HTMLButtonElement>('[role="dialog"] button[aria-label="Close"]') ?? dialogBtn("Cancel");
    await act(async () => closeBtn.click());
    await flush();

    expect(host.textContent).toContain("memory refresh boom");
    expect(host.textContent).toContain("Work note");

    failNextMemoryLoad = false;
    const retryBtn = [...host.querySelectorAll<HTMLButtonElement>('[data-settings-group="memory-files"] button')].find((b) => b.textContent?.includes("Retry"))!;
    await act(async () => retryBtn.click());
    await flush();
    expect(host.textContent).not.toContain("memory refresh boom");
  });

  it("wires MemoryQualityControls with MemoryDreams so enabling style gate refreshes proposal evidence immediately", async () => {
    let qualitySettings = {
      quality_report: false,
      task_outcome_evidence: false,
      preference_source_evidence: false,
      weighted_lexical_ranking: false,
      unique_project_alias: false,
      repeat_memory_cooldown: false,
      style_regression_gate: false,
      budget_fairness: false,
    };
    let proposalFetches = 0;

    vi.stubGlobal("fetch", vi.fn<typeof globalThis.fetch>(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url.endsWith("/assistant/memory/settings") && method === "GET") {
        return json(qualitySettings);
      }
      if (url.endsWith("/assistant/memory/settings") && method === "PUT") {
        qualitySettings = JSON.parse(String(init?.body ?? "{}")) as typeof qualitySettings;
        return json(qualitySettings);
      }
      if (url.endsWith("/assistant/memory/dreams/proposals")) {
        proposalFetches += 1;
        return json({
          proposals: [
            {
              id: "prop-style-live",
              scope: "entity_style",
              status: "pending",
              entity_key: "chats:team",
              entity_label: "Weekly Sync",
              entity_kind: "chats",
              lang: "en",
              after: "Short updates",
              pairs: [{ before: "Hello everyone, quick note.", after: "Quick note." }],
              summary: "1 tone example",
              created_at: "2026-12-15T10:00:00Z",
              ...(qualitySettings.style_regression_gate
                ? {
                    regression: {
                      status: "missing",
                      pass: 0,
                      fail: 0,
                      unverified: 0,
                      executable: 0,
                      hard_block: 0,
                      required_executable: 20,
                    },
                  }
                : {}),
            },
          ],
          regression_count: 4,
          ...(qualitySettings.preference_source_evidence
            ? { preference_evidence: { status: "verified", source_message_count: 3 } }
            : {}),
        });
      }
      if (url.endsWith("/assistant/memory/dreams")) {
        return json({ current: { state: "waiting" }, history: [] });
      }
      if (url.includes("/assistant/directions/notes")) return json({ directions: [] });
      if (url.includes("/assistant/memory?view=cards")) return json({ files: [] });
      if (url.endsWith("/assistant")) {
        return json({
          manager: "assistant",
          notes: "",
          memory_dreaming: true,
          memory_extension_standing_bytes: 4096,
          task_lessons: false,
        });
      }
      return json({});
    }));

    await act(async () => root.render(<MemoryPage manager="assistant" onOpenPermissions={() => {}} />));
    await flush(15);

    expect(proposalFetches).toBe(1);
    expect(host.querySelector('[data-testid="memory-dream-proposal-regression"]')).toBeNull();

    // Turning on style_regression_gate triggers an immediate MemoryDreams refresh showing the gate status.
    const gateSwitch = host.querySelector<HTMLButtonElement>(
      '[data-settings-row="memory-quality-style-regression-gate"] [role="switch"]',
    )!;
    await act(async () => gateSwitch.click());
    await flush(15);

    expect(proposalFetches).toBe(2);
    expect(host.querySelector('[data-testid="memory-dream-proposal-regression"]')?.textContent).toContain(
      "Replay check needed",
    );
  });
});
