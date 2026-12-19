// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { ParkWatchAutoApprove } from "./ParkWatchAutoApprove";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
let host: HTMLDivElement;
let writes: Record<string, unknown>[];
let fail: boolean;
let stored: Record<string, unknown>;
const flush = async () => { for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); }); };

beforeEach(async () => {
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  writes = [];
  fail = false;
  stored = { manager: "assistant", park_watch_auto_approve: false };
  vi.stubGlobal("fetch", vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
    if (init?.method === "PUT") {
      const body = JSON.parse(String(init.body));
      writes.push(body);
      if (fail) return new Response(JSON.stringify({ error: "refused" }), { status: 400 });
      stored = { ...stored, ...body };
    }
    return new Response(JSON.stringify(stored), { status: 200 });
  }));
});

afterEach(() => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

async function render(profile: object | null = stored) {
  await act(async () => root.render(<ParkWatchAutoApprove manager="assistant" profile={profile} />));
  await flush();
}

describe("ParkWatchAutoApprove", () => {
  it("writes one field and rolls back a refused change", async () => {
    await render();
    const label = t("settings-park-watch.auto_approve");
    const toggle = host.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${label}"]`)!;
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    await act(async () => { toggle.click(); });
    await flush();
    expect(writes).toEqual([{ park_watch_auto_approve: true }]);
    expect(toggle.getAttribute("aria-checked")).toBe("true");

    fail = true;
    await act(async () => { toggle.click(); });
    await flush();
    expect(writes.at(-1)).toEqual({ park_watch_auto_approve: false });
    expect(toggle.getAttribute("aria-checked")).toBe("true");
  });

  it("is absent on an older hub and read-only for another manager", async () => {
    await render({ manager: "assistant" });
    expect(host.textContent).toBe("");
    await render({ manager: "other", park_watch_auto_approve: false });
    const toggle = host.querySelector<HTMLButtonElement>('[role="switch"]')!;
    expect((toggle as HTMLButtonElement).disabled).toBe(true);
  });
});
