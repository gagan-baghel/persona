// @vitest-environment jsdom
// Machine detail's Launchers (#5029): a Persona-managed provider by its display name with its startup ID beside it in small
// mono; an rc alias without one by its ID in mono, as before.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Machine } from "../../lib/types";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  const kept = new Map<string, string>();
  g.localStorage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) };
});

const fake = vi.hoisted(() => ({ machines: [] as Machine[] }));
vi.mock("../../lib/store", async (importOriginal) => {
  const real = await importOriginal<typeof import("../../lib/store")>();
  return { ...real, useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T) => select({ ...real.getState(), loaded: true, machines: fake.machines }) };
});

const { MachineDetail } = await import("./MachineDetail");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });
const LAUNCHERS = [
  { name: "relay-example-com", display_name: "我的中转 站", model: "glm-5" },
  { name: "cc_glm", agent: "claude" },
];

beforeEach(() => {
  fake.machines = [{ id: "mac", name: "Mac", online: true, os: "darwin" } as Machine];
  vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => Promise.resolve(
    String(input).endsWith("/machines/mac/launchers") ? json({ launchers: LAUNCHERS }) : json({ error: "not found" }, 404),
  )));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("MachineDetail launchers", () => {
  it("keeps the discovered launcher and model inside the read-only account card on a legacy node", async () => {
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      const path = String(input);
      if (path.endsWith("/agy-profiles")) return json({ error: "unsupported" }, 409);
      if (path.endsWith("/launchers")) return json({ launchers: [{ name: "agy", display_name: "Antigravity CLI", model: "gemini-test" }] });
      return json({});
    });
    await act(async () => root.render(<MachineDetail subview="management" mid="mac" onToggleSidebar={() => {}} />));
    const card = host.querySelector("#agy-accounts")!;
    expect(card.textContent).toContain("Antigravity CLI");
    expect(card.textContent).toContain("gemini-test");
    expect(host.textContent?.match(/gemini-test/g)).toHaveLength(1);
    expect(card.querySelector<HTMLButtonElement>("[data-add]")?.disabled).toBe(true);
    expect(card.querySelector('[role="alert"] button')).toBeTruthy();
  });

  it("keeps the account card outside an empty launcher list and links channel health to disabled accounts", async () => {
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      const path = String(input);
      if (path.endsWith("/agy-profiles")) return json({ profiles: [{ id: "work", launcher: "agy@work", enabled: false }] });
      if (path.endsWith("/launchers")) return json({ launchers: [] });
      if (path.includes("health")) return json({ records: [{ launcher: "agy", state: "error" }] });
      return json({});
    });
    act(() => root.render(<MachineDetail subview="management" mid="mac" onToggleSidebar={() => {}} />));
    const card = host.querySelector("#agy-accounts");
    expect(card).toBeTruthy();
    await flush();
    expect(card?.textContent).toContain("agy@work");
    expect(host.querySelector('[data-channel-health] a')?.getAttribute("href")).toBe("#agy-accounts");
    fake.machines = [{ ...fake.machines[0], online: false }];
    act(() => root.render(<MachineDetail subview="management" mid="mac" onToggleSidebar={() => {}} />));
    expect(host.querySelector("#agy-accounts")).toBe(card);
    expect(card?.querySelector<HTMLButtonElement>("[data-add]")?.disabled).toBe(true);
  });
  it("names a provider by its display name with its ID beside it, an rc alias by its ID", async () => {
    act(() => root.render(<MachineDetail subview="management" mid="mac" onToggleSidebar={() => {}} />));
    await flush();
    const row = (key: string) => [...host.querySelectorAll<HTMLElement>(".divide-y > div")].find((r) => r.textContent?.includes(key))!;
    const [title, id, model] = [...row("我的中转 站").querySelectorAll("span")].filter((s) => s.textContent);
    expect([title.textContent, title.className.includes("font-mono")]).toEqual(["我的中转 站", false]);
    expect([id.textContent, id.className.includes("font-mono"), id.className.includes("text-ink-3")]).toEqual(["relay-example-com", true, true]);
    expect(model.textContent).toBe("glm-5");
    const alias = [...row("cc_glm").querySelectorAll("span")].filter((s) => s.textContent);
    expect(alias.map((s) => [s.textContent, s.className.includes("font-mono")])).toEqual([["cc_glm", true]]);
  });
});
