// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MANAGER_HEADER, resetManagerChoice } from "../manager-choice";
import { currentRoster, resetRoster, setRoster, type Manager } from "../managers";
import { reset as resetStore } from "../store";
import type { AssistantModulesView } from "./manager-modules";
import { useManagerModules } from "./use-manager-modules";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const empty: AssistantModulesView = {
  enabled: [],
  disabled: [],
  opt_in: ["personal-todos", "task-workspace"],
  loaded: [],
  restart_required: false,
};
const workspace = "task-workspace";
let root: Root;
let modules: ReturnType<typeof useManagerModules>;

function Harness({ manager }: { manager: string }) {
  modules = useManagerModules(manager);
  return null;
}

function render(manager: string) {
  return act(async () => root.render(<Harness manager={manager} />));
}

function roster(record: Manager) {
  setRoster({ managers: [record], default: "assistant" });
}

function mockFetch(
  handle: (request: { path: string; method: string; manager: string | null; body: unknown }) => Response | Promise<Response>,
) {
  const requests = vi.fn(handle);
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    if (path.endsWith("/api/v1/managers")) return Response.json(currentRoster());
    return requests({
      path,
      method: init?.method ?? "GET",
      manager: new Headers(init?.headers).get(MANAGER_HEADER),
      body: init?.body ? JSON.parse(String(init.body)) : null,
    });
  });
  return requests;
}

beforeEach(() => {
  root = createRoot(document.createElement("div"));
});

afterEach(() => {
  act(() => root.unmount());
  resetStore();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

it("recovers a failed read, saves a disable as pending, and reloads only after the target reconnects", async () => {
  const manager = { id: "work", name: "Work", online: true, since: "2026-11-01T00:00:00Z" };
  roster(manager);
  let view = { ...empty, enabled: [workspace], loaded: [workspace] };
  let loadFailed = true;
  const requests = mockFetch(({ method, path }) => {
    if (method === "POST") return Response.json({ ok: true, manager: "work" });
    expect(path).toBe("/api/v1/assistant/modules");
    if (method === "PUT") view = { ...view, enabled: [], disabled: [workspace], restart_required: true };
    if (loadFailed) return Response.json({ error: "Access denied" }, { status: 403 });
    return Response.json(view);
  });

  await render("work");
  expect(modules).toMatchObject({ status: "error", loadError: expect.stringContaining("Access denied") });
  loadFailed = false;
  await act(async () => { await modules.reload(); });
  expect(modules).toMatchObject({ status: "ready", loadError: null });
  expect(modules.getModule(workspace)).toMatchObject({ enabled: true, loaded: true, pendingRestart: false });

  await act(async () => { expect(await modules.setEnabled(workspace, false)).toBe(true); });
  expect(requests).toHaveBeenLastCalledWith({
    method: "PUT", path: "/api/v1/assistant/modules", manager: "work", body: { module: workspace, state: "disabled" },
  });
  expect(modules.getModule(workspace)).toMatchObject({ enabled: false, loaded: true, pendingRestart: true });
  expect(modules.restartRequired).toBe(true);

  await act(async () => { await modules.restart(); });
  expect(requests).toHaveBeenLastCalledWith(expect.objectContaining({ method: "POST", path: "/api/v1/managers/work/restart" }));
  expect(modules.restartPhase).toBe("restarting");
  act(() => roster({ ...manager, online: false }));
  expect(modules.restartPhase).toBe("restarting");
  view = { ...view, loaded: [], restart_required: false };
  await act(async () => roster({ ...manager, since: "2026-11-01T00:01:00Z" }));

  expect(requests).toHaveBeenLastCalledWith(expect.objectContaining({ method: "GET", manager: "work" }));
  expect(modules).toMatchObject({ restartRequired: false, restartPhase: "restarted" });
  expect(modules.getModule(workspace)).toMatchObject({ enabled: false, loaded: false, pendingRestart: false });
});

it("reads the current config once after a 409 and never repeats the refused write", async () => {
  let view = empty;
  const requests = mockFetch(({ method }) => {
    if (method === "PUT") {
      view = { ...empty, enabled: ["personal-todos"], restart_required: true };
      return Response.json({ code: "configuration_conflict", error: "Modules changed" }, { status: 409 });
    }
    return Response.json(view);
  });

  await render("work");
  await act(async () => {
    await expect(modules.setEnabled(workspace, true)).rejects.toMatchObject({ status: 409, code: "configuration_conflict" });
  });

  expect(requests.mock.calls.map(([request]) => [request.method, request.manager])).toEqual([
    ["GET", "work"], ["PUT", "work"], ["GET", "work"],
  ]);
  expect(modules.getModule(workspace)).toMatchObject({ enabled: false, saving: false });
  expect(modules.getModule("personal-todos")).toMatchObject({ enabled: true, loaded: false, pendingRestart: true });
  expect(modules.restartRequired).toBe(true);
});

it("retires an in-flight save when the hook switches Managers without remounting", async () => {
  let saved!: (response: Response) => void;
  const saving = new Promise<Response>((resolve) => { saved = resolve; });
  mockFetch(({ method, manager }) => {
    if (method === "PUT") return saving;
    return Response.json(manager === "other" ? { ...empty, enabled: ["personal-todos"], loaded: ["personal-todos"] } : empty);
  });
  await render("work");
  let result!: Promise<boolean>;
  act(() => { result = modules.setEnabled(workspace, true); });
  expect(modules.getModule(workspace)).toMatchObject({ enabled: true, saving: true });

  await render("other");
  await act(async () => {
    saved(Response.json({ ...empty, enabled: [workspace], restart_required: true }));
    expect(await result).toBe(false);
  });

  expect(modules.getModule(workspace)).toMatchObject({ enabled: false, saving: false });
  expect(modules.getModule("personal-todos")).toMatchObject({ enabled: true, loaded: true });
  expect(modules.restartRequired).toBe(false);
});
