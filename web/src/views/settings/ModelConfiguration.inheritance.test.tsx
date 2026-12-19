// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
vi.mock("./ConfigurationManager", () => ({ ConfigurationManager: ({ children }: { children: (id: string) => unknown }) => children("assistant") }));
vi.mock("./ModelProfiles", () => ({ ModelProfiles: () => null }));
vi.mock("./SafetyApprovalsSettings", () => ({ SafetyApprovalsSettings: () => null }));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { initI18n } from "../../i18n";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import type { ModelConfigurationBody } from "../../lib/model-config";
import { modelPurposeID } from "../../lib/model-inheritance-wire";
import { getState, reset as resetStore } from "../../lib/store";
import { toast } from "../../ui/atoms";
import { ModelConfiguration } from "./ModelConfiguration";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const sharedFixture = JSON.parse(
  readFileSync(resolve(import.meta.dirname, "../../../../spec/fixtures/model-inheritance/catalogs.json"), "utf8"),
) as {
  legacy: ModelConfigurationBody;
  inheritance: ModelConfigurationBody;
};

const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });

function cloneCatalog(overrideWrites = true): ModelConfigurationBody {
  const copy = structuredClone(sharedFixture.inheritance);
  copy.override_writes = overrideWrites;
  return copy;
}

describe("ModelConfiguration unified inheritance layout and reversible resets (#29755)", () => {
  let host: HTMLDivElement;
  let root: Root;

  const flush = async () => {
    for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
  };

  async function renderPage(initialOpen: string | null = null, expandAdvanced = false) {
    function Harness() {
      const [open, onOpen] = useState<string | null>(initialOpen);
      return <ModelConfiguration open={open} onOpen={onOpen} onProviders={() => {}} />;
    }
    await act(async () => root.render(<Harness />));
    await flush();
    if (expandAdvanced) {
      const header = host.querySelector<HTMLButtonElement>('[data-testid="model-config-advanced-overrides"] > button[aria-expanded="false"]');
      if (header) {
        await act(async () => header.click());
        await flush();
      }
    }
  }

  beforeEach(async () => {
    await initI18n("en");
    resetStore();
    Object.assign(getState(), { features: [], machines: [], sessions: {}, assistant: undefined });
    vi.mocked(toast).mockClear();
    localStorage.clear();
    sessionStorage.clear();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
    resetStore();
    await initI18n("zh-Hans");
  });

  it("shows zero override count when all three roots are fully configured and all children inherit", async () => {
    await initI18n("zh-Hans");
    const catalog = cloneCatalog(true);
    catalog.counts = { total: 0, by_root: { assistant: 0, "agent.new": 0, kb: 0 }, plugins: 0 };
    catalog.purposes = catalog.purposes.map((p) => {
      if (p.inheritance?.kind === "root") return p;
      return {
        ...p,
        override: {},
        inheritance: p.inheritance
          ? {
              ...p.inheritance,
              model_state: p.inheritance.kind === "child" ? "inherited" : p.inheritance.model_state === "disabled" ? "disabled" : "default",
              overridden_fields: [],
              reset: undefined,
            }
          : undefined,
      };
    });

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/model-config")) return json(catalog);
      return json({ error: "not found" }, 404);
    }));

    await renderPage(null, false);

    // Everyday card always shows the 3 unified roots.
    const primary = [...host.querySelectorAll<HTMLElement>("[data-primary-purpose]")];
    expect(primary.map((el) => el.dataset.primaryPurpose)).toEqual(["assistant", "agent.new", "kb"]);
    expect(primary.map((el) => el.textContent)).toEqual([
      expect.stringContaining("Persona 对话默认"),
      expect.stringContaining("编程与执行 Agent 默认"),
      expect.stringContaining("后台轻量处理默认"),
    ]);

    // Advanced overrides collapsed by default with zero-override wording.
    const adv = host.querySelector<HTMLElement>('[data-testid="model-config-advanced-overrides"]')!;
    expect(adv.querySelector<HTMLButtonElement>(":scope > button")!.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector('[data-testid="advanced-configured-count"]')?.textContent).toBe("全部跟随上方默认");

    // Expanding shows no Reset All button when total === 0.
    await act(async () => adv.querySelector<HTMLButtonElement>(":scope > button")!.click());
    await flush();
    expect(host.querySelector('[data-testid="reset-all-overrides"]')).toBeNull();
  });

  it("counts an explicit same-value child override as 1 and keeps server counts stable across search and collapse", async () => {
    const catalog = cloneCatalog(true);
    // inbox.triage explicitly picks launcher.screening (same as kb) -> server counts it as 1.
    const seenUrls: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      seenUrls.push(url);
      if (url.includes("/model-config")) return json(catalog);
      return json({ error: "not found" }, 404);
    }));

    await renderPage(null, true);

    expect(seenUrls[0]).toContain("/api/v1/model-config?view=inheritance");
    expect(host.querySelector('[data-testid="advanced-configured-count"]')?.textContent).toBe("11 configured");
    expect(host.querySelector('[data-testid="root-count-assistant"]')?.textContent).toBe("5 configured");
    expect(host.querySelector('[data-testid="root-count-agent.new"]')?.textContent).toBe("1 configured");
    expect(host.querySelector('[data-testid="root-count-kb"]')?.textContent).toBe("5 configured");
    expect(host.querySelector('[data-testid="plugins-configured-count"]')?.textContent).toBe("1 configured");

    // Explicit same-value override on inbox.triage still shows single overridden status.
    const triageRow = host.querySelector<HTMLElement>('[data-model-purpose="inbox.triage"]')!;
    expect(triageRow.querySelector('[data-testid="purpose-status-label"]')?.textContent).toBe("Custom provider");

    // Search filters visible rows without changing the server total count.
    const search = host.querySelector<HTMLInputElement>('input[aria-label="Search model uses"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(search, "translation");
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    expect(host.querySelector('[data-testid="advanced-configured-count"]')?.textContent).toBe("11 configured");
    expect(host.querySelector('[data-model-purpose="translate"]')).not.toBeNull();
    expect(host.querySelector('[data-model-purpose="meeting.room"]')).toBeNull();
  });

  it("renders a single primary status on Background supervisor with partial override, eliminating the 3-badge conflict", async () => {
    await initI18n("zh-Hans");
    const catalog = cloneCatalog(true);
    catalog.purposes = catalog.purposes.map((p) =>
      p.id === "assistant.supervise"
        ? {
            ...p,
            name: "后台督办",
            override: { model: "claude-opus-5-5", effort: "high" },
            effective: { provider: "launcher.shared", model: "claude-opus-5-5", effort: "high" },
            inherited_from: "对话默认值",
            effective_resolved: {
              provider: "launcher.shared",
              provider_name: "shared",
              model: "claude-opus-5-5",
              effort: "high",
              origin_label: "为“后台督办”单独指定",
            },
            inheritance: {
              kind: "child",
              root_id: "assistant",
              parent_id: modelPurposeID("assistant"),
              model_state: "overridden",
              overridden_fields: ["model", "effort"],
              reset: {
                target_kind: "purpose",
                target_id: modelPurposeID("assistant"),
                effective_resolved: { provider: "launcher.shared", provider_name: "shared", model: "gemini-pro-orchestrator" },
                compatible: true,
                reason_code: "supervision_defaults",
                reason: "重置后也会清除后台督办角色的速度和回退模型。",
              },
            },
          }
        : p,
    );

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/purposes/assistant.supervise")) {
        return json({ purpose: catalog.purposes.find((p) => p.id === "assistant.supervise"), providers: catalog.providers });
      }
      if (url.includes("/model-config")) return json(catalog);
      return json({ error: "not found" }, 404);
    }));

    await renderPage(null, true);

    const row = host.querySelector<HTMLElement>('[data-model-purpose="assistant.supervise"]')!;
    expect(row.querySelector('[data-testid="purpose-status-label"]')?.textContent).toBe("已自定义模型和思考强度");
    // No competing pinned badge, legacy follows label, or redundant origin label on the row.
    expect(row.querySelector('[data-testid="purpose-pinned-badge"]')).toBeNull();
    expect(row.querySelector('[data-testid="purpose-origin"]')).toBeNull();
    expect(row.textContent).not.toContain("跟随 对话默认值");
    expect(row.textContent).not.toContain("为“后台督办”单独指定");
    // Supervision side-effect note is disclosed calmly.
    expect(row.querySelector('[data-testid="purpose-reset-note"]')?.textContent).toContain("速度和回退模型");

    // Opening editor shows the unified single status and keeps origin details inside In effect.
    await act(async () => row.querySelector("button")!.click());
    await flush();
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
    expect(dialog.querySelector('[data-testid="editor-primary-status"]')?.textContent).toBe("已自定义模型和思考强度");
    expect(dialog.querySelector('[data-testid="effective-resolved-origin"]')?.textContent).toBe("为“后台督办”单独指定");
  });

  it("places Lark under assistant, Inbox AI twin under agent.new, nested triage children under kb, plugins apart, and review models in Advanced", async () => {
    const catalog = cloneCatalog(true);
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).includes("/model-config")) return json(catalog);
      return json({ error: "not found" }, 404);
    }));

    await renderPage(null, true);

    const assistantGroup = host.querySelector<HTMLElement>('[data-inheritance-root-group="assistant"]')!;
    const agentGroup = host.querySelector<HTMLElement>('[data-inheritance-root-group="agent.new"]')!;
    const kbGroup = host.querySelector<HTMLElement>('[data-inheritance-root-group="kb"]')!;
    const pluginsGroup = host.querySelector<HTMLElement>('[data-testid="model-config-plugins"]')!;

    // Real parent grouping.
    expect(assistantGroup.querySelector('[data-model-purpose="lark.agent"]')).not.toBeNull();
    expect(assistantGroup.querySelector('[data-model-purpose="assistant.main"]')).not.toBeNull();
    expect(assistantGroup.querySelector('[data-model-purpose="meeting.room"]')).not.toBeNull();
    expect(assistantGroup.querySelector('[data-model-purpose="task.morning"]')).not.toBeNull();
    expect(assistantGroup.textContent).toContain("Applies to: Scheduled tasks");

    expect(agentGroup.querySelector('[data-model-purpose="inbox.agent"]')).not.toBeNull();
    expect(agentGroup.querySelector('[data-model-purpose="lark.agent"]')).toBeNull();

    // Nested triage children under kb explicitly target Sorting and preview derived Haiku / Opus models.
    expect(kbGroup.querySelector('[data-model-purpose="meeting.minutes"]')).not.toBeNull();
    expect(kbGroup.querySelector('[data-model-purpose="inbox.triage"]')).not.toBeNull();
    expect(kbGroup.querySelector('[data-model-purpose="extension.stored-example"]')).not.toBeNull();

    const translateRow = kbGroup.querySelector<HTMLElement>('[data-model-purpose="translate"]')!;
    expect(translateRow.dataset.nestedChild).toBe("true");
    const translateReset = translateRow.querySelector<HTMLButtonElement>('[data-testid="purpose-reset-pinned-translate"]')!;
    expect(translateReset.textContent).toBe("Follow “Sorting”");
    expect(translateReset.title).toContain("claude-haiku-custom");

    const delegateRow = kbGroup.querySelector<HTMLElement>('[data-model-purpose="agent.delegate"]')!;
    expect(delegateRow.dataset.nestedChild).toBe("true");
    const delegateReset = delegateRow.querySelector<HTMLButtonElement>('[data-testid="purpose-reset-pinned-agent.delegate"]')!;
    expect(delegateReset.textContent).toBe("Follow “Sorting”");
    expect(delegateReset.title).toContain("Opus 5.5");

    // Independent voice plugins live in their own section.
    expect(pluginsGroup.querySelector('[data-model-purpose="plugin.fixture-voice"]')).not.toBeNull();
    expect(pluginsGroup.querySelector('[data-model-purpose="plugin.other-voice"]')).not.toBeNull();
    expect(pluginsGroup.querySelector('[data-testid="reset-plugins-overrides"]')?.textContent).toBe("Reset to plugin default");

    // Independent review models live in bottom Advanced section, excluded from 3-root counts.
    expect(host.querySelector('[data-testid="model-config-advanced-overrides"] [data-model-purpose="review.code"]')).toBeNull();
    const advSection = host.querySelector<HTMLElement>('[data-testid="model-config-advanced"]')!;
    await act(async () => advSection.querySelector<HTMLButtonElement>(":scope > button")!.click());
    await flush();
    const reviewGroup = advSection.querySelector<HTMLElement>('[data-testid="model-config-independent-review"]')!;
    expect(reviewGroup.querySelector('[data-model-purpose="review.code"]')).not.toBeNull();
    expect(reviewGroup.querySelector('[data-model-purpose="review.plan"] [data-testid="purpose-status-label"]')?.textContent).toBe("Off");
  });

  it("keeps agent.new in Everyday models when collaboration roles are enabled and links to the effective default role", async () => {
    Object.assign(getState(), {
      features: ["model_roles"],
      assistant: { manager: "assistant", collaboration_roles: true },
    });
    const catalog = cloneCatalog(true);
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input).split("?")[0];
      if (path.endsWith("/model-config")) return json(catalog);
      if (path.endsWith("/model-roles")) {
        return json({
          revision: 3,
          effective_default_role: "dev",
          roles: {
            dev: { launcher: "claude", display_name: "Dev", role_kind: "worker" },
            supervise: { launcher: "claude", built_in: true, display_name: "Supervise" },
          },
        });
      }
      return json({ error: "not found" }, 404);
    }));

    await renderPage(null, false);

    // All 3 everyday roots stay visible!
    const primary = [...host.querySelectorAll<HTMLElement>("[data-primary-purpose]")];
    expect(primary.map((el) => el.dataset.primaryPurpose)).toEqual(["assistant", "agent.new", "kb"]);

    const agentSlot = host.querySelector<HTMLElement>('[data-testid="overview-slot-coding"]')!;
    expect(agentSlot.textContent).toContain("Manually started Agents use this default");
    const roleLink = agentSlot.querySelector<HTMLButtonElement>('[data-testid="agent-dispatch-role-link"]')!;
    expect(roleLink).not.toBeNull();
    expect(roleLink.textContent).toBe("Dispatch uses @Dev");

    // Clicking the link focuses the target role in the Collaboration Roles card.
    const devRoleBtn = host.querySelector<HTMLButtonElement>('[data-testid="collaboration-role-dev"]')!;
    const scrollSpy = vi.fn();
    devRoleBtn.scrollIntoView = scrollSpy;
    await act(async () => roleLink.click());
    expect(scrollSpy).toHaveBeenCalled();
  });

  it("supports top-bar, group, plugin, and single-row reset with partial skip reasons, in-memory signed undo, and 409/410/422 handling", async () => {
    let catalog = cloneCatalog(true);
    const resetCalls: { body: Record<string, unknown>; manager: string | null }[] = [];
    const restoreCalls: { body: Record<string, unknown>; manager: string | null }[] = [];
    let nextResetStatus = 200;
    let nextRestoreStatus = 200;

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      const headers = new Headers(init?.headers);
      if (path.endsWith("/model-config/overrides/reset") && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        resetCalls.push({ body, manager: headers.get(MANAGER_HEADER) });
        if (nextResetStatus === 409) return json({ error: "revision conflict" }, 409);
        if (nextResetStatus === 422) {
          return json({ code: "triage_model_in_use", error: "Extension Mail needs triage" }, 422);
        }
        const scope = body.scope as { kind: string; id?: string };
        if (scope.kind === "plugins") {
          catalog = {
            ...catalog,
            overrides_revision: "rev-after-plugin-reset",
            counts: { ...catalog.counts!, plugins: 0 },
          };
          return json({
            revision: "rev-after-plugin-reset",
            planned: [{ id: "plugin.fixture-voice", target_id: "plugin.fixture-voice", effective_resolved: { model: "speech-default" } }],
            applied: [{ id: "plugin.fixture-voice", after_revision: 4 }],
            skipped: [],
            unchanged: [],
            counts: catalog.counts,
            undo_receipt: "signed-plugin-receipt",
          });
        }
        // Simulate partial reset: 5 applied, 1 skipped (incompatible), counts updated to 6.
        catalog = {
          ...catalog,
          overrides_revision: "rev-after-reset",
          counts: { total: 6, by_root: { assistant: 5, "agent.new": 1, kb: 0 }, plugins: 1 },
        };
        return json({
          revision: "rev-after-reset",
          planned: [{ id: "translate", target_id: "inbox.triage", effective_resolved: { model: "claude-haiku-custom" } }],
          applied: [
            { id: "inbox.triage", after_revision: 4 },
            { id: "agent.delegate", after_revision: 4 },
            { id: "translate", after_revision: 4 },
            { id: "meeting.minutes", after_revision: 4 },
            { id: "owner_words.triage", after_revision: 4 },
          ],
          skipped: [
            {
              id: "meeting.room",
              code: "meeting_guest_isolation_required",
              reason: "The default cannot keep meeting guests isolated.",
            },
          ],
          unchanged: [],
          counts: catalog.counts,
          undo_receipt: "signed-mem-only-receipt",
        });
      }
      if (path.endsWith("/model-config/overrides/restore") && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        restoreCalls.push({ body, manager: headers.get(MANAGER_HEADER) });
        if (nextRestoreStatus === 409) return json({ error: "conflict on undo" }, 409);
        if (nextRestoreStatus === 410) return json({ code: "undo_receipt_expired", error: "The time to undo this reset has passed." }, 410);
        catalog = cloneCatalog(true);
        return json({
          revision: catalog.overrides_revision,
          restored: [{ id: "translate", after_revision: 5 }],
          counts: catalog.counts,
        });
      }
      if (path.endsWith("/model-config")) return json(catalog);
      return json({ error: "not found" }, 404);
    }));

    await renderPage(null, true);

    // Impact preview before reset: 5 compatible (kb's 5 children), 6 kept (assistant's 5 + inbox.agent).
    expect(host.querySelector('[data-testid="reset-all-impact"]')?.textContent).toBe("Will reset 5, keep 6");
    // Incompatible meeting.room shows server reason right on the row and disables inline reset.
    const meetingRow = host.querySelector<HTMLElement>('[data-model-purpose="meeting.room"]')!;
    expect(meetingRow.querySelector('[data-testid="purpose-reset-reason"]')?.textContent).toContain("guest isolation");
    expect(meetingRow.querySelector<HTMLButtonElement>('[data-testid="purpose-reset-pinned-meeting.room"]')!.disabled).toBe(true);

    // 1. Trigger Reset All -> partial skip feedback + Undo receipt held only in memory.
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="reset-all-overrides"]')!.click());
    await flush();
    expect(resetCalls).toHaveLength(1);
    expect(resetCalls[0]).toEqual({
      manager: "assistant",
      body: { scope: { kind: "all" }, expected_revision: sharedFixture.inheritance.overrides_revision, dry_run: false },
    });
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);

    const feedback = host.querySelector<HTMLElement>('[data-testid="override-reset-feedback"]')!;
    expect(feedback.textContent).toContain("Reset 5, kept 1");
    expect(feedback.querySelector('[data-testid="override-reset-skipped-list"]')?.textContent).toContain("In-meeting conversation");
    expect(feedback.querySelector('[data-testid="override-reset-skipped-list"]')?.textContent).toContain("cannot keep meeting guests isolated");
    expect(host.querySelector('[data-testid="advanced-configured-count"]')?.textContent).toBe("6 configured");

    // 2. Undo via inline button restores via POST /overrides/restore.
    await act(async () => feedback.querySelector<HTMLButtonElement>('[data-testid="override-reset-undo"]')!.click());
    await flush();
    expect(restoreCalls).toEqual([{ manager: "assistant", body: { undo_receipt: "signed-mem-only-receipt" } }]);
    expect(host.querySelector('[data-testid="advanced-configured-count"]')?.textContent).toBe("11 configured");
    expect(host.querySelector('[data-testid="override-reset-feedback"]')).toBeNull();

    // 3. Plugin group reset sends scope { kind: "plugins" }.
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="reset-plugins-overrides"]')!.click());
    await flush();
    expect(resetCalls[1].body.scope).toEqual({ kind: "plugins" });

    // 4. 410 expired undo receipt clears Undo button and surfaces error.
    nextRestoreStatus = 410;
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="override-reset-undo"]')!.click());
    await flush();
    expect(host.querySelector('[data-testid="override-reset-error"]')?.textContent).toContain("time to undo");
    expect(host.querySelector('[data-testid="override-reset-undo"]')).toBeNull();

    // 5. 409 conflict on reset shows Refresh button and never silently overwrites.
    nextResetStatus = 409;
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="reset-root-kb"]')!.click());
    await flush();
    expect(host.querySelector('[data-testid="override-reset-error"]')?.textContent).toContain("updated elsewhere");
    const refreshBtn = host.querySelector<HTMLButtonElement>('[data-testid="override-conflict-refresh"]')!;
    expect(refreshBtn).not.toBeNull();
    nextResetStatus = 200;
    await act(async () => refreshBtn.click());
    await flush();
    expect(host.querySelector('[data-testid="override-reset-error"]')).toBeNull();

    // 6. 422 triage_model_in_use surfaces the server message.
    nextResetStatus = 422;
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="purpose-reset-pinned-inbox.triage"]')!.click());
    await flush();
    expect(host.querySelector('[data-testid="override-reset-error"]')?.textContent).toContain("Extension Mail needs triage");
  });

  it("degrades cleanly on older Managers without layout_version or without override_writes without simulating batch PATCH", async () => {
    // Case A: legacy Manager omits layout_version completely.
    const requests: { method: string; path: string }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      requests.push({ method: init?.method ?? "GET", path });
      if (path.endsWith("/model-config")) return json(sharedFixture.legacy);
      return json({ error: "not found" }, 404);
    }));

    await renderPage(null, true);
    expect(host.querySelector('[data-testid="reset-all-overrides"]')).toBeNull();
    expect(host.querySelector('[data-testid="reset-root-assistant"]')).toBeNull();
    expect(host.querySelector('[data-testid="reset-plugins-overrides"]')).toBeNull();
    expect(requests.some((r) => r.method === "PATCH")).toBe(false);

    // Case B: read-only PR 3 Manager has layout_version: 1 but override_writes: false.
    act(() => root.unmount());
    root = createRoot(host);
    const readOnlyCatalog = cloneCatalog(false);
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).includes("/model-config")) return json(readOnlyCatalog);
      return json({ error: "not found" }, 404);
    }));

    await renderPage(null, true);
    expect(host.querySelector('[data-testid="advanced-configured-count"]')?.textContent).toBe("11 configured");
    expect(host.querySelector('[data-testid="reset-all-overrides"]')).toBeNull();
    expect(host.querySelector('[data-testid="reset-root-kb"]')).toBeNull();
    expect(host.querySelector('[data-testid="reset-plugins-overrides"]')).toBeNull();
    expect(host.querySelector('[data-testid="purpose-reset-pinned-translate"]')).toBeNull();
  });

  it("Main chat shortcut and Advanced Overrides row share state and single count", async () => {
    const catalog = cloneCatalog(true);
    let openedId: string | null = null;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).includes("/purposes/assistant.main")) {
        return json({ purpose: catalog.purposes.find((p) => p.id === "assistant.main"), providers: catalog.providers });
      }
      if (String(input).includes("/model-config")) return json(catalog);
      return json({ error: "not found" }, 404);
    }));

    function Harness() {
      const [open, setOpen] = useState<string | null>(null);
      openedId = open;
      return <ModelConfiguration open={open} onOpen={setOpen} onProviders={() => {}} />;
    }
    await act(async () => root.render(<Harness />));
    await flush();

    // Main chat shortcut under Persona chat default shows single overridden status and incompatible reason.
    const shortcut = host.querySelector<HTMLElement>('[data-testid="overview-main-chat-shortcut"]')!;
    expect(shortcut.querySelector('[data-testid="main-chat-shortcut-status"]')?.textContent).toBe("Custom model");
    expect(shortcut.querySelector('[data-testid="main-chat-reset-reason"]')?.textContent).toContain("cannot run this conversation in the background");
    // Click opens assistant.main editor.
    await act(async () => shortcut.querySelector<HTMLButtonElement>('[data-testid="overview-main-chat-open"]')!.click());
    await flush();
    expect(openedId).toBe("assistant.main");
    expect(document.querySelector('[role="dialog"]')?.textContent).toContain("Main chat");
    // Server count counts assistant.main once (total = 11, assistant = 5).
    expect(host.querySelector('[data-testid="advanced-configured-count"]')?.textContent).toBe("11 configured");
  });

  it("leaves out an origin line that only repeats the row's provider", async () => {
    const catalog = cloneCatalog(true);
    const claude = { provider: "launcher.claude", provider_name: "Claude Code default", model: "claude-opus-5-5", model_name: "Opus 5.5" };
    catalog.purposes = catalog.purposes.map((p) => {
      if (p.id === "assistant") return { ...p, effective_resolved: { ...claude, origin_kind: "native_default", origin_label: "Claude Code default" } };
      if (p.id === "agent.new") {
        return { ...p, effective_resolved: { ...claude, origin_kind: "local_cli", origin_label: "Claude Code local config (~/.claude/settings.json)" } };
      }
      return p;
    });
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/model-config")) return json(catalog);
      return json({ error: "not found" }, 404);
    }));

    await renderPage(null, false);

    const assistant = host.querySelector<HTMLElement>('[data-primary-purpose="assistant"]')!;
    expect(assistant.textContent?.split("Claude Code default").length).toBe(2);
    expect(assistant.textContent).toContain("Claude Code default · Opus 5.5 (claude-opus-5-5)");
    const coding = host.querySelector<HTMLElement>('[data-primary-purpose="agent.new"]')!;
    expect(coding.textContent).toContain("Claude Code local config (~/.claude/settings.json)");
  });
});
