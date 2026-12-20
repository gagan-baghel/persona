// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { TaskPlan } from "../../lib/feed";
import { loadPages } from "../../lib/lazy-page";
import { AUTO_MACHINE } from "../../lib/plan-edits";
import { getState } from "../../lib/store";
import { PlanEditDialog } from "./PlanEdit";

const startPlan = vi.fn(async (..._args: unknown[]): Promise<TaskPlan | undefined> => undefined);
const dismissPlan = vi.fn(async (..._args: unknown[]) => {});

vi.mock("../../lib/feed-actions", async (orig) => ({
  ...(await orig<typeof import("../../lib/feed-actions")>()),
  startPlan: (...args: unknown[]) => startPlan(...args),
  dismissPlan: (...args: unknown[]) => dismissPlan(...args),
}));

const { PlanCard } = await import("./Tasks");
beforeAll(() => loadPages(), 60_000);
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

const MACHINES = [
  { id: "hub", name: "Main Hub", online: true },
  { id: "box", name: "Box", online: true },
  { id: "computer-c", name: "Computer C", online: true },
  { id: "laptop", name: "Laptop", online: false },
];

const beforeState = { ...getState() };
let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};

async function changeControl(element: HTMLInputElement | HTMLSelectElement, value: string) {
  const proto = element instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
  await act(async () => {
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(element, value);
    element.dispatchEvent(new Event(element instanceof HTMLInputElement ? "input" : "change", { bubbles: true }));
  });
  await flush();
}

beforeEach(() => {
  startPlan.mockReset();
  dismissPlan.mockReset();
  Object.assign(getState(), { features: [], machines: MACHINES });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  Object.assign(getState(), beforeState);
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("PlanCard auto-placement recommendation display", () => {
  it("requests task-aware recommendation for default auto tasks and shows auto pick + headroom", async () => {
    const requests: { url: string; body: Record<string, unknown> }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/assistant/placement/recommend")) {
        requests.push({ url, body: JSON.parse(String(init?.body ?? "{}")) });
        return json({
          auto_machine_id: "computer-c",
          auto_machine_name: "Computer C",
          auto_reason: "auto-selected: 24 GiB free RAM, 0 active",
          hub_fallback: false,
          pinned_local: false,
          pinned_reason: "",
          recommendations: [
            { machine_id: "computer-c", name: "Computer C", eligible: true, rank: 1, summary: "24 GiB free RAM, 0 active" },
            { machine_id: "box", name: "Box", eligible: true, rank: 2, summary: "8 GiB free RAM, 2 active" },
          ],
        });
      }
      return json({});
    }));

    const plan: TaskPlan = {
      id: "plan-auto",
      conversation: "conv-1",
      state: "open",
      tasks: [{
        title: "Run tests",
        prompt: "Run the unit tests",
        machine: "",
        cwd: "/work/repo",
        launcher: "claude",
        tier: "fast",
        placement_constraints: { os: "linux", capabilities: ["docker"] },
      }],
    };
    await act(async () => root.render(<PlanCard plan={plan} />));
    await flush();

    expect(requests).toHaveLength(1);
    expect(requests[0].body).toEqual({
      plan_id: "plan-auto",
      task_index: 0,
      os: "linux",
      capabilities: ["docker"],
      launcher: "claude",
      tier: "fast",
      cwd: "/work/repo",
      check_cwd: true,
    });
    expect(host.textContent).toContain(t("assistant-tasks.plan_machine_auto_recommended", { name: "Computer C" }));
    const note = host.querySelector<HTMLElement>('[data-testid="plan-task-placement"]');
    expect(note?.textContent).toContain("24 GiB free RAM, 0 active");
    expect(note?.dataset.placementTone).toBe("muted");
  });

  it("forwards manifest-only placement constraints from PlanCard to POST /placement/recommend", async () => {
    const requests: { url: string; body: Record<string, unknown> }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/assistant/placement/recommend")) {
        requests.push({ url, body: JSON.parse(String(init?.body ?? "{}")) });
        return json({
          auto_machine_id: "computer-c",
          auto_machine_name: "Computer C",
          auto_reason: "auto-selected: swift 6.1 ready",
          hub_fallback: false,
          pinned_local: false,
          pinned_reason: "",
          recommendations: [
            { machine_id: "computer-c", name: "Computer C", eligible: true, rank: 1, summary: "swift 6.1 ready" },
          ],
        });
      }
      return json({});
    }));

    const plan: TaskPlan = {
      id: "plan-manifest-only",
      conversation: "conv-1",
      state: "open",
      tasks: [{
        title: "Build iOS",
        prompt: "Build and test Swift package",
        machine: "",
        cwd: "/work/repo",
        placement_constraints: {
          required_clis: ["swift>=6.0"],
          required_repo_origin: "github.com/nwverse/persona",
          required_egress_class: "us-direct",
          required_skill_fingerprint: "s1-abc123",
        },
      }],
    };
    await act(async () => root.render(<PlanCard plan={plan} />));
    await flush();

    expect(requests).toHaveLength(1);
    expect(requests[0].body).toEqual({
      plan_id: "plan-manifest-only",
      task_index: 0,
      required_clis: ["swift>=6.0"],
      required_repo_origin: "github.com/nwverse/persona",
      required_egress_class: "us-direct",
      required_skill_fingerprint: "s1-abc123",
      cwd: "/work/repo",
      check_cwd: true,
    });
    expect(host.textContent).toContain(t("assistant-tasks.plan_machine_auto_recommended", { name: "Computer C" }));
  });

  it("shows honest hub_fallback and pinned_local explanations and degrades gracefully on 403/503", async () => {
    vi.stubGlobal("fetch", vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      const body = JSON.parse(String(init?.body ?? "{}"));
      if (body.plan_id === "plan-hub") {
        return json({
          auto_machine_id: "hub",
          auto_machine_name: "Main Hub",
          auto_reason: "auto-selected hub fallback: 12 GiB free RAM",
          hub_fallback: true,
          pinned_local: false,
          pinned_reason: "",
          recommendations: [{ machine_id: "hub", name: "Main Hub", eligible: true, rank: 1, is_hub: true, summary: "12 GiB free RAM" }],
        });
      }
      if (body.plan_id === "plan-pinned") {
        return json({
          auto_machine_id: "hub",
          auto_machine_name: "Main Hub",
          auto_reason: "12 GiB free RAM",
          hub_fallback: false,
          pinned_local: true,
          pinned_reason: "require_hub",
          recommendations: [{ machine_id: "hub", name: "Main Hub", eligible: true, rank: 1, is_hub: true, summary: "12 GiB free RAM" }],
        });
      }
      return json({ error: "forbidden" }, 403);
    }));

    const mkPlan = (id: string): TaskPlan => ({
      id,
      conversation: "conv-1",
      state: "open",
      tasks: [{ title: "Deploy check", prompt: "Check status", machine: "", cwd: "/work/repo" }],
    });

    await act(async () => root.render(<PlanCard plan={mkPlan("plan-hub")} />));
    await flush();
    expect(host.querySelector<HTMLElement>('[data-testid="plan-task-placement"]')?.dataset.placementTone).toBe("warn");
    expect(host.textContent).toContain("auto-selected hub fallback: 12 GiB free RAM");

    await act(async () => root.render(<PlanCard plan={mkPlan("plan-pinned")} />));
    await flush();
    expect(host.textContent).toContain(t("assistant-tasks.plan_machine_pinned_hub"));

    await act(async () => root.render(<PlanCard plan={mkPlan("plan-denied")} />));
    await flush();
    expect(host.textContent).toContain(t("assistant-tasks.plan_machine_auto"));
    expect(host.querySelector<HTMLButtonElement>('[data-testid="plan-primary"]')?.disabled).toBe(false);
  });

  it("discards stale PlanCard recommendation when switching plans before earlier response returns", async () => {
    const pending: { planId: string; signal?: AbortSignal | null; resolve: (r: Response) => void }[] = [];
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith("/assistant/placement/recommend")) {
        const body = JSON.parse(String(init?.body ?? "{}"));
        return new Promise<Response>((resolve) => pending.push({ planId: body.plan_id, signal: init?.signal, resolve }));
      }
      return Promise.resolve(json({}));
    }));

    const mkPlan = (id: string): TaskPlan => ({
      id,
      conversation: "conv-1",
      state: "open",
      tasks: [{ title: `Task ${id}`, prompt: "Do work", machine: "", cwd: "/work/repo" }],
    });

    await act(async () => root.render(<PlanCard plan={mkPlan("plan-a")} />));
    await flush();
    expect(pending).toHaveLength(1);

    await act(async () => root.render(<PlanCard plan={mkPlan("plan-b")} />));
    await flush();
    expect(pending).toHaveLength(2);
    expect(pending[0].signal?.aborted).toBe(true);

    await act(async () => pending[1].resolve(json({
      auto_machine_id: "box",
      auto_machine_name: "Box",
      auto_reason: "Plan B headroom",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [{ machine_id: "box", name: "Box", eligible: true, rank: 1, summary: "Plan B headroom" }],
    })));
    await flush();
    expect(host.textContent).toContain("Plan B headroom");

    await act(async () => pending[0].resolve(json({
      auto_machine_id: "computer-c",
      auto_machine_name: "Computer C",
      auto_reason: "Stale Plan A headroom",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [{ machine_id: "computer-c", name: "Computer C", eligible: true, rank: 1, summary: "Stale Plan A headroom" }],
    })));
    await flush();
    expect(host.textContent).toContain("Plan B headroom");
    expect(host.textContent).not.toContain("Stale Plan A headroom");
  });
});

describe("PlanEditDialog auto-selection, ranking, machine='auto', pinned_local, fallback, and ABA races", () => {
  it("defaults auto tasks to Auto (Recommended), ranks candidates with headroom, and supports manual override", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json({
      auto_machine_id: "computer-c",
      auto_machine_name: "Computer C",
      auto_reason: "auto-selected: 32 GiB free RAM, 0 active",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [
        { machine_id: "computer-c", name: "Computer C", eligible: true, rank: 1, summary: "32 GiB free RAM, 0 active" },
        { machine_id: "box", name: "Box", eligible: true, rank: 2, summary: "8 GiB free RAM, 3 active" },
        { machine_id: "hub", name: "Main Hub", eligible: false, is_hub: true, summary: "excluded by default" },
        { machine_id: "laptop", name: "Laptop", eligible: false, summary: "offline" },
      ],
    })));

    const onStart = vi.fn();
    const autoPlan: TaskPlan = {
      id: "plan-edit-auto",
      conversation: "conv-1",
      state: "open",
      tasks: [{ title: "Build release", prompt: "Build and test", machine: "", cwd: "/work/app" }],
    };

    await act(async () => root.render(<PlanEditDialog plan={autoPlan} original={autoPlan} onStart={onStart} onClose={() => {}} />));
    await flush();

    const select = document.querySelector<HTMLSelectElement>("#plan-plan-edit-auto-0-machine")!;
    expect(select.value).toBe("");
    const optionValues = [...select.options].map((o) => o.value);
    expect(optionValues).toEqual(["", "computer-c", "box", "hub", "laptop"]);
    expect(select.options[0].textContent).toBe(t("assistant-tasks.plan_machine_auto_recommended", { name: "Computer C" }));
    expect(select.options[1].textContent).toContain("32 GiB free RAM, 0 active");
    expect(select.options[4].textContent).toContain("offline");

    const status = document.querySelector<HTMLElement>('[data-testid="plan-edit-machine-status-0"]')!;
    expect(status.textContent).toContain(t("assistant-taskeditor.plan_edit_machine_recommended_badge", { name: "Computer C" }));
    expect(status.textContent).toContain("32 GiB free RAM, 0 active");

    // Pick explicit computer Box and submit.
    await changeControl(select, "box");
    expect(status.textContent).toContain("8 GiB free RAM, 3 active");
    expect(status.textContent).toContain(t("assistant-taskeditor.plan_edit_machine_auto_suggests", { name: "Computer C" }));
    const startBtn = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("assistant-tasks.plan_start"))!;
    await act(async () => startBtn.click());
    expect(onStart).toHaveBeenCalledWith([expect.objectContaining({ machine: "box" })]);
  });

  it("lets an explicitly assigned task switch back to Auto and sends machine='auto'", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json({
      auto_machine_id: "computer-c",
      auto_machine_name: "Computer C",
      auto_reason: "auto-selected: 32 GiB free RAM",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [
        { machine_id: "computer-c", name: "Computer C", eligible: true, rank: 1, summary: "32 GiB free RAM" },
        { machine_id: "box", name: "Box", eligible: false, summary: "RAM below 4 GiB" },
      ],
    })));

    const onStart = vi.fn();
    const explicitPlan: TaskPlan = {
      id: "plan-explicit",
      conversation: "conv-1",
      state: "open",
      tasks: [{ title: "Fix bug", prompt: "Fix login", machine: "box", cwd: "/work/app" }],
    };

    await act(async () => root.render(<PlanEditDialog plan={explicitPlan} original={explicitPlan} onStart={onStart} onClose={() => {}} />));
    await flush();

    const status = document.querySelector<HTMLElement>('[data-testid="plan-edit-machine-status-0"]')!;
    expect(status.textContent).toContain("RAM below 4 GiB");

    const restoreBtn = document.querySelector<HTMLButtonElement>('[data-testid="plan-edit-restore-auto-0"]')!;
    expect(restoreBtn).not.toBeNull();
    await act(async () => restoreBtn.click());
    await flush();

    const select = document.querySelector<HTMLSelectElement>("#plan-plan-explicit-0-machine")!;
    expect(select.value).toBe("");

    const startBtn = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("assistant-tasks.plan_start"))!;
    await act(async () => startBtn.click());
    expect(onStart).toHaveBeenCalledWith([expect.objectContaining({ machine: AUTO_MACHINE })]);
  });

  it("displays pinned_local explanation and protects local-bound workspaces from switching to Auto", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/workspaces")) return json({ workspaces: [] });
      if (url.includes("/workspace-preview")) {
        return json({ plan: { id: "plan-local", tasks: [{ workspace_resolved: { machine: "hub", path: "/local/checkout" } }] } });
      }
      return json({
        auto_machine_id: "hub",
        auto_machine_name: "Main Hub",
        auto_reason: "16 GiB free RAM",
        hub_fallback: false,
        pinned_local: true,
        pinned_reason: "require_hub",
        recommendations: [{ machine_id: "hub", name: "Main Hub", eligible: true, rank: 1, is_hub: true, summary: "16 GiB free RAM" }],
      });
    }));

    const pinnedPlan: TaskPlan = {
      id: "plan-local",
      conversation: "conv-1",
      state: "open",
      tasks: [{
        title: "Local repo fix",
        prompt: "Update local branch",
        machine: "hub",
        cwd: "/local/checkout",
        workspace: { existing: "/local/checkout" },
        workspace_inferred: false,
      }],
    };

    await act(async () => root.render(<PlanEditDialog plan={pinnedPlan} original={pinnedPlan} onStart={() => {}} onClose={() => {}} />));
    await flush();

    const pinnedEl = document.querySelector<HTMLElement>('[data-testid="plan-edit-pinned-0"]');
    expect(pinnedEl?.textContent).toContain(t("assistant-taskeditor.plan_edit_machine_pinned_hub"));
    const select = document.querySelector<HTMLSelectElement>("#plan-plan-local-0-machine")!;
    expect([...select.options].some((o) => o.value === "")).toBe(false);
    expect(document.querySelector('[data-testid="plan-edit-restore-auto-0"]')).toBeNull();
  });

  it("keeps Auto hidden for an inferred existing checkout sent as an explicit workspace override", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).includes("/workspaces")) return json({ workspaces: [] });
      return json({
        auto_machine_id: "m2",
        auto_machine_name: "Second",
        auto_reason: "24 GiB free RAM",
        hub_fallback: false,
        pinned_local: false,
        pinned_reason: "",
        recommendations: [{ machine_id: "m2", name: "Second", eligible: true, rank: 1, summary: "24 GiB free RAM" }],
      });
    }));

    const inferredPlan: TaskPlan = {
      id: "plan-inferred-existing",
      conversation: "conv-1",
      state: "open",
      tasks: [{
        title: "Update existing checkout",
        prompt: "Run the checks",
        machine: "m1",
        cwd: "/a",
        workspace: { existing: "/a" },
        workspace_inferred: true,
      }],
    };

    await act(async () => root.render(<PlanEditDialog plan={inferredPlan} original={inferredPlan} onStart={() => {}} onClose={() => {}} />));
    await flush();

    const select = document.querySelector<HTMLSelectElement>("#plan-plan-inferred-existing-0-machine")!;
    expect([...select.options].some((o) => o.value === "")).toBe(false);
    expect(document.querySelector('[data-testid="plan-edit-restore-auto-0"]')).toBeNull();
    expect(document.querySelector('[data-testid="plan-edit-pinned-0"]')?.textContent).toContain(t("assistant-taskeditor.plan_edit_machine_local_bound"));
  });

  it("shows hub_fallback clearly and recovers via Retry after a transient 503 failure", async () => {
    let calls = 0;
    vi.stubGlobal("fetch", vi.fn(async () => {
      calls++;
      if (calls === 1) return json({ error: "temporary overload" }, 503);
      return json({
        auto_machine_id: "hub",
        auto_machine_name: "Main Hub",
        auto_reason: "auto-selected hub fallback: 10 GiB free RAM",
        hub_fallback: true,
        pinned_local: false,
        pinned_reason: "",
        recommendations: [{ machine_id: "hub", name: "Main Hub", eligible: true, rank: 1, is_hub: true, summary: "10 GiB free RAM" }],
      });
    }));

    const autoPlan: TaskPlan = {
      id: "plan-retry",
      conversation: "conv-1",
      state: "open",
      tasks: [{ title: "Audit", prompt: "Check metrics", machine: "", cwd: "/work/app" }],
    };

    await act(async () => root.render(<PlanEditDialog plan={autoPlan} original={autoPlan} onStart={() => {}} onClose={() => {}} />));
    await flush();

    const status = document.querySelector<HTMLElement>('[data-testid="plan-edit-machine-status-0"]')!;
    expect(status.textContent).toContain(t("assistant-taskeditor.plan_edit_machine_unavailable"));
    const retryBtn = document.querySelector<HTMLButtonElement>('[data-testid="plan-edit-retry-recommend-0"]')!;
    await act(async () => retryBtn.click());
    await flush();

    expect(status.textContent).toContain(t("assistant-taskeditor.plan_edit_machine_fallback_badge", { name: "Main Hub" }));
    expect(status.textContent).toContain("auto-selected hub fallback: 10 GiB free RAM");
  });

  it("guards against ABA race when cwd changes rapidly and an older response returns last", async () => {
    vi.useFakeTimers();
    const pending: { cwd: string; resolve: (r: Response) => void }[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: RequestInfo | URL, init?: RequestInit) =>
      new Promise<Response>((resolve) => {
        const body = JSON.parse(String(init?.body ?? "{}"));
        pending.push({ cwd: body.cwd, resolve });
      })));

    const autoPlan: TaskPlan = {
      id: "plan-race",
      conversation: "conv-1",
      state: "open",
      tasks: [{ title: "Race check", prompt: "Verify", machine: "", cwd: "/work/a" }],
    };

    await act(async () => root.render(<PlanEditDialog plan={autoPlan} original={autoPlan} onStart={() => {}} onClose={() => {}} />));
    await flush();
    expect(pending).toHaveLength(1);
    expect(pending[0].cwd).toBe("/work/a");

    // Expand advanced options and change cwd to /work/b.
    const advBtn = document.querySelector<HTMLButtonElement>('[data-testid="plan-edit-advanced-0"] > button[aria-expanded]')!;
    await act(async () => advBtn.click());
    const cwdInput = document.querySelector<HTMLInputElement>("#plan-plan-race-0-cwd")!;
    await changeControl(cwdInput, "/work/b");
    await act(async () => { vi.advanceTimersByTime(250); });
    await flush();
    expect(pending).toHaveLength(2);
    expect(pending[1].cwd).toBe("/work/b");

    // Resolve newer /work/b first, then resolve stale /work/a last.
    await act(async () => pending[1].resolve(json({
      auto_machine_id: "box",
      auto_machine_name: "Box",
      auto_reason: "Box has /work/b",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [{ machine_id: "box", name: "Box", eligible: true, rank: 1, summary: "Box has /work/b" }],
    })));
    await flush();
    expect(document.querySelector('[data-testid="plan-edit-machine-status-0"]')?.textContent).toContain("Box");

    await act(async () => pending[0].resolve(json({
      auto_machine_id: "computer-c",
      auto_machine_name: "Computer C",
      auto_reason: "Stale /work/a",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [{ machine_id: "computer-c", name: "Computer C", eligible: true, rank: 1, summary: "Stale /work/a" }],
    })));
    await flush();
    const finalStatus = document.querySelector('[data-testid="plan-edit-machine-status-0"]')?.textContent ?? "";
    expect(finalStatus).toContain("Box");
    expect(finalStatus).not.toContain("Stale /work/a");
  });
});
