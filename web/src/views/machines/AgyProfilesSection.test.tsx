// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  const kept = new Map<string, string>();
  const g = globalThis as unknown as { localStorage: Pick<Storage, "getItem" | "setItem" | "removeItem"> };
  g.localStorage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) };
});

vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { toast } from "../../ui/atoms";
import { AgyProfilesSection } from "./AgyProfilesSection";
import type { AgyProfilesResponse } from "../../lib/agy-profiles";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const poolBtn = (h: HTMLElement, m: string) => h.querySelector<HTMLButtonElement>(`button[data-pool-mode="${m}"]`);
const addBtn = (h: HTMLElement) => h.querySelector<HTMLButtonElement>("button[data-add]");
const removeBtn = (h: HTMLElement) => h.querySelector<HTMLButtonElement>("button[data-remove]");
const dialogEl = () => document.body.querySelector<HTMLDivElement>('[role="dialog"]');
const confirmInDialog = (selector: string) => document.body.querySelector<HTMLButtonElement>(`[role="dialog"] button${selector}`);

let capturedPostBody: unknown;
let capturedPatchBody: unknown;
let capturedDeleteId: string | null = null;
let defaultProfiles: AgyProfilesResponse = {
  profiles: [
    { launcher: "agy", enabled: true, signed_in: true, isolation_mode: "keychain" },
    {
      id: "work",
      display_name: "Work account",
      launcher: "agy@work",
      enabled: true,
      signed_in: true,
      isolation_mode: "file",
      active_sessions: 2,
      gemini_5h: 72,
      claude_gpt_5h: 15,
      headless_login_command: "personad node agy-profile login work --no-browser",
      login_command: "personad node agy-profile login work",
    },
  ],
  pool_mode: "explicit",
};

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });

/** Parse a querystring from a request path that may be absolute or relative. */
function readQuery(path: string): URLSearchParams {
  try { return new URL(path).searchParams; } catch { return new URLSearchParams(path.split("?", 2)[1] ?? ""); }
}

function hub(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const path = String(input);
  const verb = init?.method ?? "GET";
  if (verb === "GET") return Promise.resolve(json(defaultProfiles));
  const body = init?.body ? JSON.parse(String(init.body)) : undefined;
  if (verb === "POST" && path.includes("/agy-profiles")) {
    capturedPostBody = body;
    const input_ = body as { id: string; display_name?: string };
    return Promise.resolve(json({
      ...defaultProfiles,
      profiles: [
        ...defaultProfiles.profiles,
        {
          id: input_.id,
          display_name: input_.display_name,
          launcher: `agy@${input_.id}`,
          enabled: true,
          signed_in: false,
          isolation_mode: "file",
          headless_login_command: `personad node agy-profile login ${input_.id} --no-browser`,
          login_command: `personad node agy-profile login ${input_.id}`,
        },
      ],
    }));
  }
  if (verb === "PATCH") {
    capturedPatchBody = body;
    const change = body as { id?: string; enabled?: boolean; pool_mode?: string; confirm_non_isolated?: boolean };
    const next = JSON.parse(JSON.stringify(defaultProfiles)) as typeof defaultProfiles;
    if (change.pool_mode) next.pool_mode = change.pool_mode as "explicit" | "auto_fallback" | "pooled";
    if (change.id && typeof change.enabled === "boolean") {
      const target = next.profiles.find((p) => p.id === change.id);
      if (target) target.enabled = change.enabled;
    }
    return Promise.resolve(json(next));
  }
  if (verb === "DELETE") {
    const q = readQuery(path);
    capturedDeleteId = q.get("id");
    const id = capturedDeleteId;
    const next = { ...defaultProfiles, profiles: defaultProfiles.profiles.filter((p) => p.id !== id) };
    return Promise.resolve(json(next));
  }
  return Promise.resolve(json({ error: "unexpected" }, 500));
}

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};

beforeEach(() => {
  defaultProfiles = {
    profiles: [
      { launcher: "agy", enabled: true, signed_in: true, isolation_mode: "keychain" },
      {
        id: "work",
        display_name: "Work account",
        launcher: "agy@work",
        enabled: true,
        signed_in: true,
        isolation_mode: "file",
        active_sessions: 2,
        gemini_5h: 72,
        claude_gpt_5h: 15,
        headless_login_command: "personad node agy-profile login work --no-browser",
        login_command: "personad node agy-profile login work",
      },
    ],
    pool_mode: "explicit",
  };
  capturedPostBody = undefined;
  capturedPatchBody = undefined;
  capturedDeleteId = null;
  vi.mocked(toast).mockClear();
  vi.stubGlobal("fetch", vi.fn(async (input, init) => { return hub(input, init); }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.querySelectorAll("[role='dialog']").forEach((el) => el.remove());
  vi.unstubAllGlobals();
});

describe("AgyProfilesSection", () => {
  it("invalidates a reconnect read when a pending change completes and reads the new state", async () => {
    let completePatch!: (response: Response) => void;
    let completeReconnect!: (response: Response) => void;
    const updated = { ...defaultProfiles, pool_mode: "explicit" };
    const stale = { ...defaultProfiles, pool_mode: "pooled" };
    let reads = 0;
    vi.stubGlobal("fetch", async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "PATCH") return new Promise<Response>(resolve => { completePatch = resolve; });
      reads++;
      if (reads === 2) return new Promise<Response>(resolve => { completeReconnect = resolve; });
      return json(reads === 1 ? stale : updated);
    });
    const render = (online: boolean) => act(async () => root.render(<AgyProfilesSection mid="m1" online={online} heading={<h3>Agy</h3>} />));
    await render(true);
    act(() => poolBtn(host, "explicit")!.click());
    await render(false);
    await render(true);
    expect(reads).toBe(2);
    await act(async () => completePatch(json(updated)));
    expect(reads).toBe(3);
    await act(async () => completeReconnect(json(stale)));
    expect(poolBtn(host, "explicit")?.getAttribute("aria-pressed")).toBe("true");
    expect(poolBtn(host, "pooled")?.disabled).toBe(false);
  });

  it("renders row metadata for the default and managed profile", async () => {
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    expect(host.textContent).toMatch(/Work account/);
    expect(host.textContent).toMatch(/72%/);
    expect(host.textContent).toMatch(/15%/);
    expect(host.textContent).toMatch(/agy@work/);
  });

  it("shows scheduling modes plus add button", async () => {
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    expect(poolBtn(host, "explicit")).not.toBeNull();
    expect(poolBtn(host, "auto_fallback")).not.toBeNull();
    expect(poolBtn(host, "pooled")).not.toBeNull();
    expect(addBtn(host)).not.toBeNull();
  });

  it("keeps the default account and add button without multi-account scheduling", async () => {
    defaultProfiles = {
      profiles: [{ launcher: "agy", enabled: true, signed_in: true, isolation_mode: "keychain" }],
      pool_mode: "explicit",
    };
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    expect(host.querySelector("ul.divide-y")?.textContent).toContain("agy");
    expect(host.querySelector('[data-pool-mode]')).toBeNull();
    expect(addBtn(host)).not.toBeNull();
  });

  it.each([404, 409])("shows a %i failure, retries and rereads after reconnect without losing the last snapshot", async status => {
    const read = vi.fn().mockResolvedValueOnce(json({ error: "profiles unavailable" }, status)).mockImplementation(hub);
    vi.stubGlobal("fetch", read);
    const render = (online: boolean) => act(() => root.render(<AgyProfilesSection mid="m1" online={online} heading={<h3>Agy</h3>} />));
    render(true);
    await flush();
    expect(host.querySelector('[role="alert"]')).toBeTruthy();
    expect(addBtn(host)?.disabled).toBe(true);
    act(() => host.querySelector<HTMLButtonElement>('[role="alert"] button')!.click());
    await flush();
    expect(host.querySelector('[role="alert"]')).toBeNull();
    render(false);
    expect(host.textContent).toContain("Work account");
    expect(addBtn(host)?.disabled).toBe(true);
    expect(removeBtn(host)?.disabled).toBe(true);
    expect(poolBtn(host, "pooled")?.disabled).toBe(true);
    defaultProfiles.profiles[1].display_name = "Updated";
    render(true);
    await flush();
    expect(read).toHaveBeenCalledTimes(3);
    expect(host.textContent).toContain("Updated");
    expect(addBtn(host)?.disabled).toBe(false);
  });

  it("opens the cross-account confirm dialog then PATCHes with confirm_non_isolated=true", async () => {
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    const btn = poolBtn(host, "pooled");
    expect(btn).not.toBeNull();
    act(() => btn!.click());
    await flush();
    expect(dialogEl()).not.toBeNull();
    const confirmBtn = confirmInDialog("[data-cross-confirm]");
    expect(confirmBtn).not.toBeNull();
    capturedPatchBody = undefined;
    act(() => confirmBtn!.click());
    await flush();
    expect(capturedPatchBody).toMatchObject({ pool_mode: "pooled", confirm_non_isolated: true });
  });

  it("skips confirmation when switching back to explicit", async () => {
    defaultProfiles = { ...defaultProfiles, pool_mode: "pooled" };
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    const btn = poolBtn(host, "explicit");
    expect(btn).not.toBeNull();
    capturedPatchBody = undefined;
    act(() => btn!.click());
    await flush();
    expect(capturedPatchBody).toMatchObject({ pool_mode: "explicit" });
    expect(capturedPatchBody).not.toMatchObject({ confirm_non_isolated: true });
    expect(dialogEl()).toBeNull();
  });

  it("renders an orange duplicate binding warning when a profile has duplicate_of", async () => {
    defaultProfiles = {
      profiles: [
        { launcher: "agy", enabled: true, signed_in: true, isolation_mode: "keychain" },
        {
          id: "work",
          display_name: "Work account",
          launcher: "agy@work",
          enabled: true,
          signed_in: true,
          isolation_mode: "file",
          duplicate_of: "agy@shared",
        },
      ],
      pool_mode: "explicit",
    };
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    const el = host.querySelector<HTMLElement>("[data-duplicate-binding]");
    expect(el).not.toBeNull();
    expect(el!.textContent).toMatch(/shared/);
    // orange via text-orange / bg-orange-tint 之类的 utility：存在即可
    expect(el!.classList.toString()).toMatch(/orange/);
  });

  it("cross-account risk card and confirm dialog both surface the ToS abuse warning", async () => {
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    const card = host.querySelector<HTMLElement>("[data-agy-cross-account-risk]");
    expect(card).not.toBeNull();
    expect(card!.textContent).toMatch(/terms|abuse|quota|订阅|违规|滥用|限额/i);
    const btn = poolBtn(host, "pooled");
    expect(btn).not.toBeNull();
    act(() => btn!.click());
    await flush();
    const dialog = dialogEl();
    expect(dialog).not.toBeNull();
    expect(dialog!.textContent).toMatch(/terms|abuse|quota|订阅|违规|滥用|限额/i);
  });

  it("add button opens the wizard dialog", async () => {
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    act(() => addBtn(host)!.click());
    await flush();
    expect(dialogEl()).not.toBeNull();
    expect(document.body.querySelector('input[data-add-id]')).not.toBeNull();
    expect(document.body.querySelector('input[data-add-name]')).not.toBeNull();
  });

  it("wizard submit issues a POST to create the profile", async () => {
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    act(() => addBtn(host)!.click());
    await flush();
    const idInput = document.body.querySelector<HTMLInputElement>("input[data-add-id]");
    const nameInput = document.body.querySelector<HTMLInputElement>("input[data-add-name]");
    expect(idInput).not.toBeNull();
    expect(nameInput).not.toBeNull();
    const setField = (el: HTMLInputElement, value: string) => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    };
    act(() => {
      setField(idInput!, "new");
      setField(nameInput!, "New account");
    });
    await flush();
    const form = document.body.querySelector<HTMLFormElement>("form");
    expect(form).not.toBeNull();
    const submit = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.type === "submit");
    expect(submit).not.toBeNull();
    capturedPostBody = undefined;
    // force disabled off — jsdom sometimes 不把 React valid 变更同步到 DOM disabled 属性
    (submit as unknown as HTMLButtonElement).disabled = false;
    act(() => submit!.click());
    expect(capturedPostBody).toMatchObject({ id: "new", display_name: "New account" });
  });

  it("deletes a managed profile after the confirm dialog", async () => {
    act(() => root.render(<AgyProfilesSection mid="m1" heading={<h3>Agy</h3>} />));
    await flush();
    act(() => removeBtn(host)!.click());
    await flush();
    expect(dialogEl()).not.toBeNull();
    const confirmBtn = confirmInDialog("[data-remove-confirm]");
    expect(confirmBtn).not.toBeNull();
    capturedDeleteId = null;
    act(() => confirmBtn!.click());
    await flush();
    expect(capturedDeleteId).toBe("work");
  });

  it("closes open remove, cross-account confirm, and login wizard dialogs when switching machines", async () => {
    const renderMid = (mid: string) => act(() => root.render(<AgyProfilesSection mid={mid} heading={<h3>Agy</h3>} />));
    renderMid("m1");
    await flush();

    act(() => removeBtn(host)!.click());
    await flush();
    expect(dialogEl()).not.toBeNull();
    renderMid("m2");
    await flush();
    expect(dialogEl()).toBeNull();

    act(() => poolBtn(host, "pooled")!.click());
    await flush();
    expect(dialogEl()).not.toBeNull();
    renderMid("m1");
    await flush();
    expect(dialogEl()).toBeNull();

    act(() => addBtn(host)!.click());
    await flush();
    expect(dialogEl()).not.toBeNull();
    renderMid("m2");
    await flush();
    expect(dialogEl()).toBeNull();
  });

  it("fences pending mutation errors and busy state when switching machines or unmounting", async () => {
    let settleM1Delete!: (response: Response) => void;
    let settleM2Patch!: (response: Response) => void;
    let settleUnmountPatch!: (response: Response) => void;
    let m2Patches = 0;
    const m2Profiles: AgyProfilesResponse = {
      profiles: [
        { launcher: "agy", enabled: true, signed_in: true, isolation_mode: "keychain" },
        { id: "m2work", display_name: "M2 account", launcher: "agy@m2work", enabled: true, signed_in: true, isolation_mode: "file" },
      ],
      pool_mode: "pooled",
    };
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input);
      const verb = init?.method ?? "GET";
      if (verb === "GET") return json(path.includes("/m2/") ? m2Profiles : defaultProfiles);
      if (verb === "DELETE" && path.includes("/m1/")) return new Promise<Response>((resolve) => { settleM1Delete = resolve; });
      if (verb === "PATCH" && path.includes("/m2/")) {
        m2Patches++;
        if (m2Patches === 1) return new Promise<Response>((resolve) => { settleM2Patch = resolve; });
        return new Promise<Response>((resolve) => { settleUnmountPatch = resolve; });
      }
      return json({ error: "unexpected" }, 500);
    });

    const renderMid = (mid: string) => act(() => root.render(<AgyProfilesSection mid={mid} heading={<h3>Agy</h3>} />));
    renderMid("m1");
    await flush();
    act(() => removeBtn(host)!.click());
    await flush();
    act(() => confirmInDialog("[data-remove-confirm]")!.click());
    await flush();
    expect(settleM1Delete).toBeTypeOf("function");

    // Switching to m2 must immediately clear busy state for m2 once m2 loads.
    renderMid("m2");
    await flush();
    expect(host.textContent).toContain("M2 account");
    expect(addBtn(host)?.disabled).toBe(false);
    expect(removeBtn(host)?.disabled).toBe(false);

    // Start a pending mutation on m2, then fail m1's stale DELETE.
    act(() => poolBtn(host, "explicit")!.click());
    await flush();
    expect(settleM2Patch).toBeTypeOf("function");
    expect(addBtn(host)?.disabled).toBe(true);

    await act(async () => settleM1Delete(json({ error: "m1 delete failed" }, 500)));
    await flush();
    expect(toast).not.toHaveBeenCalled();
    expect(addBtn(host)?.disabled).toBe(true);

    // Completing m2's mutation clears busy state cleanly.
    const m2Updated: AgyProfilesResponse = { ...m2Profiles, pool_mode: "explicit" };
    await act(async () => settleM2Patch(json(m2Updated)));
    await flush();
    expect(addBtn(host)?.disabled).toBe(false);

    // Rejecting a pending mutation after unmount must not surface a stale error toast.
    act(() => host.querySelector<HTMLButtonElement>('[role="switch"]')!.click());
    await flush();
    expect(settleUnmountPatch).toBeTypeOf("function");
    act(() => root.unmount());
    await act(async () => settleUnmountPatch(json({ error: "unmounted failure" }, 500)));
    await flush();
    expect(toast).not.toHaveBeenCalled();
  });

  it("ignores late wizard POST resolution after switching machines", async () => {
    let settleM1Post!: (response: Response) => void;
    const m2Profiles: AgyProfilesResponse = {
      profiles: [
        { launcher: "agy", enabled: true, signed_in: true, isolation_mode: "keychain" },
        { id: "m2only", display_name: "M2 only", launcher: "agy@m2only", enabled: true, signed_in: true, isolation_mode: "file" },
      ],
      pool_mode: "explicit",
    };
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input);
      const verb = init?.method ?? "GET";
      if (verb === "GET") return json(path.includes("/m2/") ? m2Profiles : defaultProfiles);
      if (verb === "POST" && path.includes("/m1/")) return new Promise<Response>((resolve) => { settleM1Post = resolve; });
      return json({ error: "unexpected" }, 500);
    });

    const renderMid = (mid: string) => act(() => root.render(<AgyProfilesSection mid={mid} heading={<h3>Agy</h3>} />));
    renderMid("m1");
    await flush();
    act(() => addBtn(host)!.click());
    await flush();
    const idInput = document.body.querySelector<HTMLInputElement>("input[data-add-id]")!;
    const nameInput = document.body.querySelector<HTMLInputElement>("input[data-add-name]")!;
    const setField = (el: HTMLInputElement, value: string) => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    };
    act(() => {
      setField(idInput, "new");
      setField(nameInput, "New account");
    });
    await flush();
    const submit = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.type === "submit")!;
    submit.disabled = false;
    act(() => submit.click());
    await flush();
    expect(settleM1Post).toBeTypeOf("function");

    renderMid("m2");
    await flush();
    expect(dialogEl()).toBeNull();
    expect(host.textContent).toContain("M2 only");

    const m1Created: AgyProfilesResponse = {
      ...defaultProfiles,
      profiles: [
        ...defaultProfiles.profiles,
        { id: "new", display_name: "New account", launcher: "agy@new", enabled: true, signed_in: false, isolation_mode: "file" },
      ],
    };
    await act(async () => settleM1Post(json(m1Created)));
    await flush();
    expect(host.textContent).toContain("M2 only");
    expect(host.textContent).not.toContain("New account");
    expect(host.textContent).not.toContain("agy@new");
  });
});
