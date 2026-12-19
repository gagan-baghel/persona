// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { WatchStallSettings } from "./WatchStallSettings";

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
  stored = {
    manager: "assistant",
    watch_stall_guard: true,
    watch_max_wait_minutes: 240,
    watch_stall_after_minutes: 90,
    watch_stall_escalate_minutes: 30,
  };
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
  await act(async () => root.render(<WatchStallSettings manager="assistant" profile={profile} />));
  await flush();
}

describe("WatchStallSettings", () => {
  it("renders effective bounds and writes the switch alone", async () => {
    await render();
    expect(host.textContent).toContain("Watch stall guard");
    const toggle = host.querySelector<HTMLButtonElement>('[role="switch"]')!;
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    const numbers = host.querySelectorAll<HTMLInputElement>('input[type="number"]');
    expect(numbers.length).toBe(3);
    expect(numbers[0].value).toBe("240");
    expect(numbers[1].value).toBe("90");
    expect(numbers[2].value).toBe("30");
    await act(async () => { toggle.click(); });
    await flush();
    expect(writes).toEqual([{ watch_stall_guard: false }]);
  });

  it("writes a valid bound on blur and ignores out-of-range values", async () => {
    await render();
    const first = host.querySelectorAll<HTMLInputElement>('input[type="number"]')[0];
    const setValue = (el: HTMLInputElement, value: string) => {
      const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")!.set!;
      setter.call(el, value);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    };
    await act(async () => { setValue(first, "120"); first.focus(); first.blur(); });
    await flush();
    expect(writes).toEqual([{ watch_max_wait_minutes: 120 }]);

    writes = [];
    await act(async () => { setValue(first, "99999"); first.focus(); first.blur(); });
    await flush();
    expect(writes).toEqual([]);
  });

  it("does not persist a cleared number field as zero and restores the saved value", async () => {
    await render();
    const first = host.querySelectorAll<HTMLInputElement>('input[type="number"]')[0];
    const setValue = (el: HTMLInputElement, value: string) => {
      const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")!.set!;
      setter.call(el, value);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    };
    await act(async () => { setValue(first, ""); first.focus(); first.blur(); });
    await flush();
    // Number("") === 0 must not turn into a disable-the-detector write.
    expect(writes).toEqual([]);
    expect(first.value).toBe("240");
  });

  it("rolls the guard switch back when the save is refused", async () => {
    await render();
    const toggle = host.querySelector<HTMLButtonElement>('[role="switch"]')!;
    expect(toggle.getAttribute("aria-checked")).toBe("true");

    fail = true;
    await act(async () => { toggle.click(); });
    await flush();
    expect(writes).toEqual([{ watch_stall_guard: false }]);
    // The optimistic off state must be restored to the effective on value.
    expect(toggle.getAttribute("aria-checked")).toBe("true");
  });

  it("is absent on an older hub without the effective field", async () => {
    await render({ manager: "assistant" });
    expect(host.textContent).toBe("");
  });
});
