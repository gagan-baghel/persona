// @vitest-environment jsdom
// The plan card's per-task choice: off renders nothing; turning the pipeline on reports an enabled spec and mounts the
// lazy composer only then.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { RolePipelinePlanSpec } from "../../lib/role-pipeline";

const api = vi.hoisted(() => vi.fn());
vi.mock("../../lib/api", async (orig) => ({ ...(await orig<typeof import("../../lib/api")>()), api }));
import { getState } from "../../lib/store";
import PlanPipelineChoice from "./PlanPipelineChoice";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); });

it("draws nothing and loads no catalog while collaboration_roles is off", async () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: false, conversations: [] } });
  const onChange = vi.fn();
  await act(async () => { root.render(<PlanPipelineChoice manager="assistant" onChange={onChange} />); });
  expect(host.textContent).toBe("");
  expect(api).not.toHaveBeenCalled();
  expect(onChange).not.toHaveBeenCalled();
});

it("reports the single-agent default, then an enabled pipeline and its composed stages", async () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] } });
  api.mockResolvedValue({ roles: [
    { role: "@codeinsight", name: "Code Insight", purpose: "", capability: "investigate", kind: "investigate", default_kind: "investigate",
      runtime: "claude", readonly: true, worktree: false, default_contract: { artifact: true } },
    { role: "@dev", name: "Developer", purpose: "", capability: "implement", kind: "implement", default_kind: "implement",
      runtime: "claude", readonly: false, worktree: true, default_contract: { commit: true } },
    { role: "@review", name: "Reviewer", purpose: "", capability: "review", kind: "review", default_kind: "review",
      runtime: "claude", readonly: true, worktree: false, default_contract: { commit: true, verdict: true } },
  ] });
  const changes: (RolePipelinePlanSpec | undefined)[] = [];
  await act(async () => { root.render(<PlanPipelineChoice manager="assistant" onChange={(next) => changes.push(next)} />); });
  const radio = (label: string) => [...host.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find((b) => b.textContent === label)!;
  expect(radio(t("role-pipeline.single_agent")).getAttribute("aria-checked")).toBe("true");
  await act(async () => { radio(t("role-pipeline.role_pipeline")).click(); });
  expect(changes[changes.length - 1]).toEqual({ enabled: true });
  expect(host.querySelector("[data-plan-pipeline-summary]")?.textContent).toBe(t("role-pipeline.default_stages"));
  expect(host.querySelector("[data-role-stage-composer]")).toBeNull();
  await act(async () => { host.querySelector<HTMLButtonElement>("[data-plan-pipeline-customize]")!.click(); });
  await act(async () => { await vi.dynamicImportSettled(); });
  await vi.waitFor(() => expect(host.querySelector("[data-role-stage-composer]")).not.toBeNull());
  expect(host.querySelectorAll("[data-composer-stage]")).toHaveLength(3);
  expect(changes[changes.length - 1]?.enabled).toBe(true);
  expect(changes[changes.length - 1]?.stages).toHaveLength(3);
});
