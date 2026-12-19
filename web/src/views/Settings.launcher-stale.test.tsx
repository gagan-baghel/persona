// @vitest-environment jsdom
// The provider detail dialog stays mounted from one launcher to the next (#5374): an answer for the launcher it showed
// before, arriving last, used to replace the one it shows, so Delete went to the other launcher under this one's title.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} });
});

type Pending = { path: string; method: string; json?: unknown; resolve: (v: unknown) => void };
const pending: Pending[] = [];

vi.mock("../lib/api", async (orig) => ({
  ...(await orig<typeof import("../lib/api")>()),
  api: vi.fn((path: string, init?: { method?: string; json?: unknown }) => new Promise((resolve) => pending.push({ path, method: init?.method ?? "GET", json: init?.json, resolve }))),
}));

const { LauncherDetailDialog } = await import("./settings/ModelProviders");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const launcher = (name: string) => ({ launcher: { name, source: "persona", kind: "api", model: `model-${name}`, base_url: "https://api.example.com" } });
const answer = async (path: string, method: string, v: unknown) => {
  const i = pending.findIndex((p) => p.path === path && p.method === method);
  expect(i).toBeGreaterThanOrEqual(0);
  const [p] = pending.splice(i, 1);
  await act(async () => p.resolve(v));
};
const button = (text: string) => [...document.querySelectorAll("button")].find((b) => b.textContent?.includes(text))!;

let root: Root;
const show = (name: string | null) => act(() => root.render(<LauncherDetailDialog name={name} onClose={() => {}} onChanged={() => {}} onEdit={() => {}} />));

beforeEach(() => {
  pending.length = 0;
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  document.body.innerHTML = "";
});

describe("the provider detail dialog", () => {
  it("keeps the launcher it shows when the one before answers last, and deletes that one", async () => {
    show("a");
    show(null);
    show("b");
    await answer("/launchers/b", "GET", launcher("b"));
    await answer("/launchers/a", "GET", launcher("a")); // the slow one, last
    expect(document.body.textContent).toContain("model-b");
    expect(document.body.textContent).not.toContain("model-a");

    act(() => button("删除供应商").click());
    act(() => button("确认删除").click());
    expect(pending.map((p) => `${p.method} ${p.path}`)).toContain("DELETE /launchers/b");
    expect(pending.map((p) => `${p.method} ${p.path}`)).not.toContain("DELETE /launchers/a");
  });

  it("drops a test result that comes after switching to another launcher", async () => {
    show("a");
    await answer("/launchers/a", "GET", launcher("a"));
    act(() => button("测试").click());
    show("b");
    await answer("/launchers/b", "GET", launcher("b"));
    await answer("/launchers/a/check", "POST", { check: { ok: false, millis: 5, error: "check of a failed" } });
    expect(document.body.textContent).toContain("model-b");
    expect(document.body.textContent).not.toContain("check of a failed");
  });

  it("refreshes a saved catalog with immediate feedback and keeps the last good view on failure", async () => {
    const changed = vi.fn();
    act(() => root.render(<LauncherDetailDialog name="a" onClose={() => {}} onChanged={changed} onEdit={() => {}} />));
    const first = {
      ...launcher("a").launcher,
      model_sync: { state: "ready", synced_at: "2026-01-01T01:00:00Z", unlisted_models: ["former-triage-model"] },
    };
    await answer("/launchers/a", "GET", { launcher: first });
    expect(document.body.textContent).toContain("网关未列出");
    expect(document.body.textContent).toContain("former-triage-model");
    const time = () => document.querySelector("time")?.dateTime;
    expect(time()).toBe(first.model_sync.synced_at);

    act(() => button("刷新模型").click());
    const busy = button("正在刷新模型");
    expect(busy.disabled).toBe(true);
    expect(time()).toBe(first.model_sync.synced_at);
    const refreshed = {
      ...first,
      models: [{ id: "new-catalog-model" }, { id: "former-triage-model" }],
      model_sync: { ...first.model_sync, synced_at: "2026-01-01T01:01:00Z" },
    };
    await answer("/launchers/a/refresh-models", "POST", { launcher: refreshed });
    expect(changed).toHaveBeenCalledTimes(1);
    expect(time()).toBe(refreshed.model_sync.synced_at);
    expect(document.body.textContent).toContain("new-catalog-model");

    act(() => button("刷新模型").click());
    await answer("/launchers/a/refresh-models", "POST", { launcher: { ...refreshed, model_sync: { ...refreshed.model_sync, state: "failed" } } });
    expect(document.querySelector('[role="alert"]')?.textContent).toContain("暂时无法刷新模型");
    expect(time()).toBe(refreshed.model_sync.synced_at);
    expect(document.body.textContent).toContain("new-catalog-model");
    expect(button("刷新模型").disabled).toBe(false);
    expect(changed).toHaveBeenCalledTimes(1);
  });

  it("leaves an older hub's provider unchanged when a previous provider's refresh finishes", async () => {
    show("a");
    const syncing = { ...launcher("a").launcher, model_sync: { state: "ready" } };
    await answer("/launchers/a", "GET", { launcher: syncing });
    act(() => button("刷新模型").click());
    show("b");
    await answer("/launchers/b", "GET", launcher("b"));
    await answer("/launchers/a/refresh-models", "POST", { launcher: { ...syncing, model: "late-model" } });
    expect(document.body.textContent).toContain("model-b");
    expect(document.body.textContent).not.toContain("late-model");
    expect(button("刷新模型")).toBeUndefined();
  });

  it("lists what still names an rc-file launcher when its hide is confirmed (#4661)", async () => {
    show("wrap");
    await answer("/launchers/wrap", "GET", { launcher: { name: "wrap", source: "zshrc", model: "" } });
    act(() => button("在 Persona 中隐藏").click());
    await answer("/launchers/wrap/uses", "GET", { uses: ["主对话", "档位 review"] });
    expect(document.body.textContent).toContain("当前仍被 主对话, 档位 review 使用");
    expect(button("确认隐藏")).toBeTruthy();
  });

  it("edits Cursor launcher default permission mode and saves via PUT", async () => {
    const changed = vi.fn();
    act(() => root.render(<LauncherDetailDialog name="cursor" onClose={() => {}} onChanged={changed} onEdit={() => {}} />));
    await answer("/launchers/cursor", "GET", {
      launcher: { name: "cursor", agent: "cursor", source: "zshrc", model: "", default_permission_mode: "bypassPermissions" },
    });
    const select = document.querySelector<HTMLSelectElement>("#cursor-default-permission-mode")!;
    expect(select).toBeTruthy();
    expect(select.value).toBe("bypassPermissions");

    act(() => {
      select.value = "acceptEdits";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const putReq = pending.find((p) => p.path === "/launchers/cursor" && p.method === "PUT");
    expect(putReq?.json).toEqual({ default_permission_mode: "acceptEdits" });
    await answer("/launchers/cursor", "PUT", {
      launcher: { name: "cursor", agent: "cursor", source: "zshrc", model: "", default_permission_mode: "acceptEdits" },
    });
    expect(select.value).toBe("acceptEdits");
    expect(changed).toHaveBeenCalledTimes(1);
  });
});
