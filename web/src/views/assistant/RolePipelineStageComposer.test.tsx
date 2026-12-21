// @vitest-environment jsdom
// The shared stage composer: presets come from the owner's catalog, stages are reorderable, readonly ceilings hold, and
// a parent's fresh inline onChange must not re-fire (the plan card passes one every render).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { CollaborationRole, RolePipelineStage } from "../../lib/role-pipeline";

const api = vi.hoisted(() => vi.fn());
vi.mock("../../lib/api", async (orig) => ({ ...(await orig<typeof import("../../lib/api")>()), api }));
import RolePipelineStageComposer from "./RolePipelineStageComposer";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  api.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); });

const role = (slug: string, name: string, capability: CollaborationRole["capability"], extra: Partial<CollaborationRole> = {}): CollaborationRole => ({
  role: slug, name, purpose: "", capability, kind: capability, default_kind: capability, runtime: "claude",
  readonly: false, worktree: false, default_contract: {}, ...extra,
});
const ROLES = [
  role("@codeinsight", "Code Insight", "investigate", { readonly: true, default_contract: { artifact: true } }),
  role("@dev", "Developer", "implement", { worktree: true, default_contract: { commit: true } }),
  role("@review", "Reviewer", "review", { readonly: true, default_contract: { commit: true, verdict: true } }),
  role("@qa", "QA", "verify", { custom: true, default_contract: { verdict: true } }),
];

async function draw(onChange?: (stages: RolePipelineStage[]) => void) {
  await act(async () => { root.render(<RolePipelineStageComposer manager="assistant" onChange={onChange} />); });
}

it("offers only the presets the configured catalog can express", async () => {
  api.mockResolvedValue({ roles: ROLES });
  await draw();
  const presets = [...host.querySelectorAll("[data-composer-preset]")].map((b) => b.getAttribute("data-composer-preset"));
  expect(presets).toEqual(["full", "custom"]);
  expect(host.querySelectorAll("[data-composer-stage]")).toHaveLength(3);
  expect(host.textContent).toContain("@codeinsight");
  expect(host.textContent).toContain("@review");
});

it("adds, reorders and removes stages within one to six", async () => {
  api.mockResolvedValue({ roles: ROLES });
  await draw();
  const add = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("role-pipeline.composer_add"))!;
  act(() => add.click());
  expect(host.querySelectorAll("[data-composer-stage]")).toHaveLength(4);
  const values = () => [...host.querySelectorAll<HTMLSelectElement>(`[data-composer-stage] select[aria-label="${t("role-pipeline.composer_role")}"]`)].map((s) => s.value);
  expect(values()).toEqual(["@codeinsight", "@dev", "@review", "@codeinsight"]);
  act(() => host.querySelector<HTMLButtonElement>(`[data-composer-stage="3"] button[aria-label="${t("role-pipeline.composer_up")}"]`)!.click());
  expect(values()).toEqual(["@codeinsight", "@dev", "@codeinsight", "@review"]);
  const remove = host.querySelector<HTMLButtonElement>(`[data-composer-stage="3"] button[aria-label="${t("role-pipeline.composer_remove")}"]`)!;
  act(() => remove.click());
  expect(host.querySelectorAll("[data-composer-stage]")).toHaveLength(3);
});

it("blocks a commit contract on a read-only investigation", async () => {
  api.mockResolvedValue({ roles: ROLES });
  await draw();
  const commit = host.querySelector<HTMLButtonElement>('[data-composer-stage="0"] [data-composer-contract="commit"]')!;
  expect(commit.disabled).toBe(true);
  expect(commit.getAttribute("title")).toBeTruthy();
});

it("does not re-fire onChange when the parent passes a fresh callback for the same stages", async () => {
  api.mockResolvedValue({ roles: ROLES });
  const calls: RolePipelineStage[][] = [];
  await draw((stages) => calls.push(stages));
  const afterLoad = calls.length;
  expect(afterLoad).toBeGreaterThan(0);
  await act(async () => { root.render(<RolePipelineStageComposer manager="assistant" onChange={(stages) => calls.push(stages)} />); });
  expect(calls.length).toBe(afterLoad);
});

it("assigns a specific personal conversation without replacing the role or its contract", async () => {
  const agent = { account_id: "a", session_key: "chat", name: "Team · Review" };
  api.mockResolvedValue({ roles: ROLES, personal_agents: [agent] });
  let stages: RolePipelineStage[] = [];
  await draw((s) => { stages = s; });
  const picker = (index: number) => host.querySelector<HTMLSelectElement>(`[data-composer-stage="${index}"] select`)!;
  expect(picker(1).textContent).not.toContain(agent.name);
  expect(picker(2).value).toBe("@review");
  const choose = (value: string) => act(() => {
    const select = picker(2);
    select.value = value;
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  const session = [...picker(2).options].find((o) => o.textContent?.includes(agent.name));
  expect(session?.parentElement?.getAttribute("label")).toContain("Ensemble");
  act(() => host.querySelector<HTMLButtonElement>('[data-composer-stage="2"] [data-composer-contract="summary"]')!.click());
  choose(session!.value);
  expect(stages[2]).toMatchObject({ personal_agent: agent, role: "@review", readonly: true, contract: { commit: true, verdict: true, summary: true } });
  expect(stages[0].personal_agent).toBeUndefined();
  choose("@review");
  expect(stages[2].personal_agent).toBeUndefined();
  expect(stages[2].contract.summary).toBe(true);
});

function pick(select: HTMLSelectElement, value: string) {
  const set = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!;
  act(() => {
    set.call(select, value);
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
}

it("adds optional parallel read-only checks only on review or verify stages", async () => {
  api.mockResolvedValue({ roles: ROLES });
  const calls: RolePipelineStage[][] = [];
  await draw((stages) => calls.push(stages));
  expect(host.querySelector('[data-composer-stage="0"] [data-composer-parallel]')).toBeNull();
  expect(host.querySelector('[data-composer-stage="1"] [data-composer-parallel]')).toBeNull();
  const review = host.querySelector('[data-composer-stage="2"]')!;
  const latest = () => calls.at(-1)!.find((s) => s.kind === "review")!;
  expect(latest().parallel_roles).toBeUndefined();
  pick(review.querySelector<HTMLSelectElement>("[data-composer-parallel-add]")!, "@codeinsight");
  expect(latest().parallel_roles).toEqual(["@review", "@codeinsight"]);
  expect(latest().readonly).toBe(true);
  expect(latest().worktree).toBe(false);
  pick(host.querySelector<HTMLSelectElement>("[data-composer-parallel-add]")!, "@qa");
  expect(latest().parallel_roles).toEqual(["@review", "@codeinsight", "@qa"]);
  expect(host.querySelectorAll("[data-composer-parallel-seat]")).toHaveLength(2);
  pick(host.querySelector<HTMLSelectElement>('[data-composer-parallel-seat="@codeinsight"]')!, "");
  expect(latest().parallel_roles).toEqual(["@review", "@qa"]);
  pick(host.querySelector<HTMLSelectElement>('[data-composer-parallel-seat="@qa"]')!, "");
  expect(latest().parallel_roles).toBeUndefined();
  expect(latest().role).toBe("@review");
});
it("keeps a valid parallel seat group when the primary role becomes one of its seats", async () => {
  api.mockResolvedValue({ roles: ROLES });
  const calls: RolePipelineStage[][] = [];
  await draw((stages) => calls.push(stages));
  const lastStage = () => calls.at(-1)![2];
  const roleSelect = () => host.querySelector<HTMLSelectElement>(`[data-composer-stage="2"] select[aria-label="${t("role-pipeline.composer_role")}"]`)!;
  pick(host.querySelector<HTMLSelectElement>('[data-composer-stage="2"] [data-composer-parallel-add]')!, "@qa");
  expect(lastStage().parallel_roles).toEqual(["@review", "@qa"]);
  pick(roleSelect(), "@qa");
  expect(lastStage().role).toBe("@qa");
  expect(lastStage().parallel_roles).toEqual(["@qa", "@review"]);
  expect(lastStage().parallel_roles!.length).toBeGreaterThanOrEqual(2);
  expect(new Set(lastStage().parallel_roles).size).toBe(lastStage().parallel_roles!.length);
  expect(lastStage().readonly).toBe(true);
  expect(lastStage().worktree).toBe(false);
  pick(roleSelect(), "@review");
  expect(lastStage().parallel_roles).toEqual(["@review", "@qa"]);
});
