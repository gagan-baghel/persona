// @vitest-environment jsdom
// Settings › Persona › Direction notes (#10086): each current direction is listed with its notes; an edit enables Save,
// which PUTs that direction's notes and shows what the hub kept; Revert goes back; a failed save keeps the edit and says
// so; ended directions are left out; no directions says how to make one; the settings search finds the group.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { searchSettings } from "./search";

const toast = vi.fn();
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast: (...a: unknown[]) => toast(...a) }));

const { DirectionNotes, directionNotesDeps } = await import("./DirectionNotes");
import type { DirectionNotesDeps, DirectionNotesEntry } from "./DirectionNotes";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  toast.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const LEADERS: DirectionNotesEntry[] = [
  { id: "conv_a", name: "Weather", project: "weather-app", notes: "Readings: build number", notes_at: new Date().toISOString() },
  { id: "conv_b", title: "Infra" },
  { id: "conv_c", name: "Old", ended: true, notes: "gone" },
];

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function setValue(el: HTMLTextAreaElement, value: string) {
  const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
  set.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
}

async function mount(deps: DirectionNotesDeps) {
  await act(async () => root.render(<DirectionNotes deps={deps} />));
}

const area = (id: string) => host.querySelector<HTMLTextAreaElement>(`[data-direction="${id}"] textarea`)!;
const button = (id: string, label: string) =>
  [...host.querySelectorAll<HTMLButtonElement>(`[data-direction="${id}"] button`)].find((b) => b.textContent === label)!;

describe("DirectionNotes", () => {
  it("lists current directions and saves one direction's notes", async () => {
    const save = vi.fn(async (_id: string, notes: string) => notes.trim());
    await mount({ list: async () => LEADERS, save });
    expect(host.querySelectorAll("[data-direction]")).toHaveLength(2);
    expect(host.textContent).toContain("Weather");
    expect(host.textContent).toContain("Infra");
    expect(host.textContent).not.toContain("Old");
    expect(area("conv_a").value).toBe("Readings: build number");
    expect(button("conv_a", t("common.save")).disabled).toBe(true);

    await act(async () => setValue(area("conv_b"), "  Back up first  "));
    expect(button("conv_b", t("common.save")).disabled).toBe(false);
    await act(async () => button("conv_b", t("common.save")).click());
    expect(save).toHaveBeenCalledWith("conv_b", "  Back up first  ");
    expect(area("conv_b").value).toBe("Back up first");
    expect(toast).toHaveBeenCalledWith(t("settings-directionnotes.saved", { name: "Infra" }), "ok");
    expect(button("conv_b", t("common.save")).disabled).toBe(true);
  });

  it("reverts an edit, and keeps it when the save fails", async () => {
    await mount({ list: async () => LEADERS, save: async () => { throw new Error("hub down"); } });
    await act(async () => setValue(area("conv_a"), "changed"));
    await act(async () => button("conv_a", t("settings-assistantsettings.revert")).click());
    expect(area("conv_a").value).toBe("Readings: build number");
    await act(async () => setValue(area("conv_a"), "changed"));
    await act(async () => button("conv_a", t("common.save")).click());
    expect(area("conv_a").value).toBe("changed");
    expect(toast.mock.calls.at(-1)?.[1]).toBe("error");
  });

  it("says how to make a direction when there is none, and why when the list fails", async () => {
    await mount({ list: async () => [], save: vi.fn() });
    expect(host.textContent).toContain(t("settings-directionnotes.empty"));
    act(() => root.unmount());
    root = createRoot(host);
    await mount({ list: async () => { throw new Error("hub down"); }, save: vi.fn() });
    expect(host.textContent).toContain("hub down");
  });

  it("calls the hub's routes and merges pinned ordinary conversations with 404 fallback", async () => {
    const calls: { path: string; init?: { method?: string; json?: unknown } }[] = [];
    const { ApiError } = await import("../../lib/api");
    const fake = (async (path: string, init?: { method?: string; json?: unknown }) => {
      calls.push({ path, init });
      if (path === "/assistant/leaders") return { leaders: LEADERS };
      if (path === "/assistant") {
        return {
          main: "main-1",
          background_supervisor: "bg-1",
          pinned_conversations: [
            { conversation_id: "conv_a", machine_id: "hub" },
            { conversation_id: "pin_notes", machine_id: "hub" },
            { conversation_id: "pin_legacy_404", machine_id: "hub" },
            { conversation_id: "main-1", machine_id: "hub" },
          ],
          conversations: [
            { session_id: "pin_notes", machine_id: "hub", title: "Release checklist", status: "idle", assistant: true },
            { session_id: "pin_legacy_404", machine_id: "hub", title: "Legacy pinned chat", status: "idle", assistant: true },
          ],
        };
      }
      if (path === "/assistant/directions/pin_notes") {
        return { name: "Release checklist", project: "ops", notes: "Verify staging", notes_at: "2026-12-25T00:00:00Z" };
      }
      if (path === "/assistant/directions/pin_legacy_404") {
        throw new ApiError(404, "not found", { code: "direction_not_found" });
      }
      if (path.endsWith("/auto-review-policy")) return { auto_review_policy: "before_leader" };
      return path.endsWith("/notes") ? { notes: "kept" } : {};
    }) as unknown as Parameters<typeof directionNotesDeps>[0];
    const deps = directionNotesDeps(fake);
    const listed = await deps.list();
    // 3 leader entries (conv_a, conv_b, ended conv_c) + 2 deduplicated pinned chats (conv_a deduped, main-1 excluded)
    expect(listed.map((d) => d.id)).toEqual(["conv_a", "conv_b", "conv_c", "pin_notes", "pin_legacy_404"]);
    expect(listed.find((d) => d.id === "pin_notes")).toMatchObject({ name: "Release checklist", project: "ops", notes: "Verify staging" });
    expect(listed.find((d) => d.id === "pin_legacy_404")).toMatchObject({ title: "Legacy pinned chat", notes: "" });

    expect(await deps.save("conv a", "x")).toBe("kept");
    expect(calls.find((c) => c.path === "/assistant/directions/conv%20a/notes")).toMatchObject({
      init: { method: "PUT", json: { notes: "x" } },
    });
    expect(await deps.savePolicy!("conv a", "before_leader")).toBe("before_leader");
    expect(calls.find((c) => c.path === "/assistant/directions/conv%20a/auto-review-policy")).toMatchObject({
      init: { method: "PUT", json: { auto_review_policy: "before_leader" } },
    });
  });

  it("blocks saving on transient 500/network pinned-note read errors and recovers via Retry", async () => {
    const { ApiError } = await import("../../lib/api");
    let failOnce = true;
    const fake = (async (path: string, init?: { method?: string; json?: unknown }) => {
      if (path === "/assistant/leaders") return { leaders: [] };
      if (path === "/assistant") {
        return {
          main: "main-1",
          pinned_conversations: [{ conversation_id: "pin_500", machine_id: "hub" }],
          conversations: [{ session_id: "pin_500", machine_id: "hub", title: "Production ops", status: "idle", assistant: true }],
        };
      }
      if (path === "/assistant/directions/pin_500") {
        if (failOnce) {
          failOnce = false;
          throw new ApiError(500, "database timeout", {});
        }
        return { name: "Production ops", notes: "Never skip canary", notes_at: "2026-12-25T01:00:00Z" };
      }
      if (path.endsWith("/notes") && init?.method === "PUT") return { notes: String((init.json as { notes?: string })?.notes ?? "") };
      throw new ApiError(404, "not found", {});
    }) as unknown as Parameters<typeof directionNotesDeps>[0];

    const deps = directionNotesDeps(fake);
    await mount(deps);

    // On 500 failure, the row shows an inline error alert, omits the editable textarea/save button, and offers Retry.
    const errEl = host.querySelector('[data-direction-load-error="pin_500"]');
    expect(errEl).not.toBeNull();
    expect(errEl!.textContent).toContain("database timeout");
    expect(host.querySelector('[data-direction="pin_500"] textarea')).toBeNull();

    const retryBtn = host.querySelector<HTMLButtonElement>('[data-direction-retry="pin_500"]')!;
    expect(retryBtn).not.toBeNull();
    await act(async () => { retryBtn.click(); });

    expect(host.querySelector('[data-direction-load-error="pin_500"]')).toBeNull();
    expect(area("pin_500").value).toBe("Never skip canary");
    expect(button("pin_500", t("common.save")).disabled).toBe(true);
  });

  it("changes and reverts direction auto_review_policy on save failure", async () => {
    const savePolicy = vi.fn(async (_id: string, policy: "" | "off" | "on_demand" | "before_leader") => policy);
    await mount({
      list: async () => [{ ...LEADERS[0], auto_review_policy: "on_demand" }, LEADERS[1]],
      save: vi.fn(),
      savePolicy,
    });
    const sel = host.querySelector<HTMLSelectElement>('[data-direction="conv_a"] select')!;
    expect(sel.value).toBe("on_demand");
    await act(async () => {
      sel.value = "before_leader";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(savePolicy).toHaveBeenCalledWith("conv_a", "before_leader");
    expect(sel.value).toBe("before_leader");
    expect(toast).toHaveBeenCalledWith(t("settings-directionnotes.policy_saved", { name: "Weather" }), "ok");

    savePolicy.mockRejectedValueOnce(new Error("forbidden"));
    await act(async () => {
      sel.value = "off";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(sel.value).toBe("before_leader");
    expect(toast.mock.calls.at(-1)?.[1]).toBe("error");
  });

  it("opens the shared new-conversation permission setting from a direction", async () => {
    const openPermissions = vi.fn();
    const deps: DirectionNotesDeps = { list: async () => LEADERS, save: vi.fn() };
    const props = { deps, onOpenPermissions: openPermissions } as unknown as { deps: DirectionNotesDeps };
    await act(async () => root.render(<DirectionNotes {...props} />));
    const link = host.querySelector<HTMLButtonElement>('[data-settings-row="direction-permissions"]');
    expect(link).not.toBeNull();
    expect(link!.textContent).toContain(t("settings-directionnotes.permissions"));
    await act(async () => link!.click());
    expect(openPermissions).toHaveBeenCalledOnce();
  });

  it("is found by the settings search", () => {
    expect(searchSettings(t("settings-directionnotes.title")).groups.some((r) => r.anchor === "direction-notes")).toBe(true);
    expect(searchSettings(t("settings-directionnotes.title")).groups.some((r) => r.anchor === "default-permissions")).toBe(true);
  });

  it("clears stale error and previous rows when deps scope changes", async () => {
    const failedDeps: DirectionNotesDeps = {
      list: async () => { throw new Error("hub down"); },
      save: vi.fn(),
    };
    await mount(failedDeps);
    expect(host.textContent).toContain("hub down");

    const emptyDeps: DirectionNotesDeps = {
      list: async () => [],
      save: vi.fn(),
    };
    await mount(emptyDeps);
    expect(host.textContent).not.toContain("hub down");
    expect(host.textContent).toContain(t("settings-directionnotes.empty"));

    const loadedDeps: DirectionNotesDeps = {
      list: async () => LEADERS,
      save: vi.fn(),
    };
    await mount(loadedDeps);
    expect(host.querySelectorAll("[data-direction]")).toHaveLength(2);

    const pending = deferred<DirectionNotesEntry[]>();
    const switchingDeps: DirectionNotesDeps = {
      list: () => pending.promise,
      save: vi.fn(),
    };
    await mount(switchingDeps);
    expect(host.querySelectorAll("[data-direction]")).toHaveLength(0);

    await act(async () => {
      pending.resolve([{ id: "conv_new", name: "Next Scope", notes: "fresh" }]);
      await pending.promise;
    });
    expect(host.querySelectorAll("[data-direction]")).toHaveLength(1);
    expect(area("conv_new").value).toBe("fresh");
  });

  it("preserves newer draft edits typed while a note save is in flight", async () => {
    const pending = deferred<string>();
    const save = vi.fn(() => pending.promise);
    await mount({ list: async () => LEADERS, save });

    await act(async () => setValue(area("conv_b"), "  first draft  "));
    await act(async () => {
      button("conv_b", t("common.save")).click();
    });
    expect(save).toHaveBeenCalledWith("conv_b", "  first draft  ");

    await act(async () => setValue(area("conv_b"), "first draft + newer edit"));

    await act(async () => {
      pending.resolve("first draft");
      await pending.promise;
    });

    expect(area("conv_b").value).toBe("first draft + newer edit");
    expect(button("conv_b", t("common.save")).disabled).toBe(false);
    expect(toast).toHaveBeenCalledWith(t("settings-directionnotes.saved", { name: "Infra" }), "ok");

    await act(async () => button("conv_b", t("settings-assistantsettings.revert")).click());
    expect(area("conv_b").value).toBe("first draft");
    expect(button("conv_b", t("common.save")).disabled).toBe(true);
  });

  it("ignores same-tick duplicate clicks on Save and policy changes", async () => {
    const noteSave = deferred<string>();
    const policySave = deferred<"" | "off" | "on_demand" | "before_leader">();
    const save = vi.fn(() => noteSave.promise);
    const savePolicy = vi.fn(() => policySave.promise);
    await mount({
      list: async () => [{ ...LEADERS[0], auto_review_policy: "on_demand" }],
      save,
      savePolicy,
    });

    await act(async () => setValue(area("conv_a"), "updated note"));
    await act(async () => {
      const btn = button("conv_a", t("common.save"));
      btn.click();
      btn.click();
    });
    expect(save).toHaveBeenCalledTimes(1);

    await act(async () => {
      const sel = host.querySelector<HTMLSelectElement>('[data-direction="conv_a"] select')!;
      sel.value = "before_leader";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
      sel.value = "off";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(savePolicy).toHaveBeenCalledTimes(1);
    expect(savePolicy).toHaveBeenCalledWith("conv_a", "before_leader");

    await act(async () => {
      noteSave.resolve("updated note");
      policySave.resolve("before_leader");
      await Promise.all([noteSave.promise, policySave.promise]);
    });
    expect(host.querySelector<HTMLSelectElement>('[data-direction="conv_a"] select')!.value).toBe("before_leader");
  });

  it("suppresses stale toasts when unmounted while note or policy saves are in flight", async () => {
    const noteSave = deferred<string>();
    const policySave = deferred<"" | "off" | "on_demand" | "before_leader">();
    await mount({
      list: async () => [{ ...LEADERS[0], auto_review_policy: "on_demand" }],
      save: () => noteSave.promise,
      savePolicy: () => policySave.promise,
    });

    await act(async () => setValue(area("conv_a"), "pending save"));
    await act(async () => {
      button("conv_a", t("common.save")).click();
      const sel = host.querySelector<HTMLSelectElement>('[data-direction="conv_a"] select')!;
      sel.value = "off";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });

    act(() => root.unmount());

    await act(async () => {
      noteSave.resolve("pending save");
      policySave.reject(new Error("aborted"));
      await Promise.allSettled([noteSave.promise, policySave.promise]);
    });

    expect(toast).not.toHaveBeenCalled();
  });
});
